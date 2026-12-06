package docker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

const (
	defaultShellPath     = "/bin/sh"
	defaultExecTimeout   = 30 * time.Second
	defaultStopTimeout   = 10 * time.Second
	maxExecOutputBytes   = 1 << 20 // 1 MiB per stream
	localHostDisplayName = "local"
)

// ErrReadOnly is returned when a mutating management operation is attempted
// while management.read_only is enabled.
var ErrReadOnly = errors.New("container management is disabled in read-only mode")

// ManagementClient defines the Moby Docker client methods used by Manager.
// *client.Client satisfies this interface directly.
type ManagementClient interface {
	ContainerList(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error)
	ContainerStart(ctx context.Context, containerID string, options client.ContainerStartOptions) (client.ContainerStartResult, error)
	ContainerStop(ctx context.Context, containerID string, options client.ContainerStopOptions) (client.ContainerStopResult, error)
	ContainerRestart(ctx context.Context, containerID string, options client.ContainerRestartOptions) (client.ContainerRestartResult, error)
	ContainerInspect(ctx context.Context, containerID string, options client.ContainerInspectOptions) (client.ContainerInspectResult, error)
	ContainerUpdate(ctx context.Context, containerID string, options client.ContainerUpdateOptions) (client.ContainerUpdateResult, error)
	ExecCreate(ctx context.Context, containerID string, options client.ExecCreateOptions) (client.ExecCreateResult, error)
	ExecAttach(ctx context.Context, execID string, options client.ExecAttachOptions) (client.ExecAttachResult, error)
	ExecInspect(ctx context.Context, execID string, options client.ExecInspectOptions) (client.ExecInspectResult, error)
	ExecResize(ctx context.Context, execID string, options client.ExecResizeOptions) (client.ExecResizeResult, error)
	NetworkList(ctx context.Context, options client.NetworkListOptions) (client.NetworkListResult, error)
	NetworkInspect(ctx context.Context, networkID string, options client.NetworkInspectOptions) (client.NetworkInspectResult, error)
	VolumeList(ctx context.Context, options client.VolumeListOptions) (client.VolumeListResult, error)
	VolumeInspect(ctx context.Context, volumeID string, options client.VolumeInspectOptions) (client.VolumeInspectResult, error)
	ImageList(ctx context.Context, options client.ImageListOptions) (client.ImageListResult, error)
	ImagePull(ctx context.Context, refStr string, options client.ImagePullOptions) (client.ImagePullResponse, error)
	ImageRemove(ctx context.Context, imageID string, options client.ImageRemoveOptions) (client.ImageRemoveResult, error)
	ImageBuild(ctx context.Context, buildContext io.Reader, options client.ImageBuildOptions) (client.ImageBuildResult, error)
	ImageHistory(ctx context.Context, imageID string, historyOpts ...client.ImageHistoryOption) (client.ImageHistoryResult, error)
}

// ManagerOptions configures container, resource, and image management behavior.
type ManagerOptions struct {
	DefaultShell   string
	ExecTimeout    time.Duration
	StopTimeout    time.Duration
	ReadOnly       bool
	ConfirmActions bool
}

// Manager coordinates container lifecycle, exec/shell, resource limits,
// networks/volumes inspection, and image management across local and remote hosts.
type Manager struct {
	local      ManagementClient
	hostLookup func(name string) (ManagementClient, bool)
	hostNames  func() []string
	opts       ManagerOptions
}

type namedTarget struct {
	client ManagementClient
	host   string
}

// ManagedContainer represents a container eligible for lifecycle management.
type ManagedContainer struct {
	Host     string
	ID       string
	Service  string
	Image    string
	State    string
	Status   string
	NanoCPUs int64
	Memory   int64
}

// ExecResult holds the captured output and exit status of a non-interactive exec.
type ExecResult struct {
	Stdout    string
	Stderr    string
	ExitCode  int
	Truncated bool
}

// NewManager creates a Manager backed by local and the global MultiHostManager.
func NewManager(local ManagementClient, opts ManagerOptions) *Manager {
	return NewManagerWithHosts(
		local,
		func(name string) (ManagementClient, bool) {
			mh := currentMultiHostManager()
			if mh == nil {
				return nil, false
			}
			c, ok := mh.ClientFor(name)
			if !ok || c == nil {
				return nil, false
			}
			return c, true
		},
		func() []string {
			mh := currentMultiHostManager()
			if mh == nil {
				return nil
			}
			return mh.HostNames()
		},
		opts,
	)
}

// NewManagerWithHosts creates a Manager with injectable host lookup functions.
func NewManagerWithHosts(local ManagementClient, lookup func(string) (ManagementClient, bool), names func() []string, opts ManagerOptions) *Manager {
	if strings.TrimSpace(opts.DefaultShell) == "" {
		opts.DefaultShell = defaultShellPath
	}
	if opts.ExecTimeout <= 0 {
		opts.ExecTimeout = defaultExecTimeout
	}
	if opts.StopTimeout <= 0 {
		opts.StopTimeout = defaultStopTimeout
	}
	return &Manager{
		local:      local,
		hostLookup: lookup,
		hostNames:  names,
		opts:       opts,
	}
}

// ReadOnly reports whether mutating management actions are blocked.
func (m *Manager) ReadOnly() bool {
	return m == nil || m.opts.ReadOnly
}

// ConfirmActions reports whether destructive actions require confirmation.
func (m *Manager) ConfirmActions() bool {
	return m != nil && m.opts.ConfirmActions
}

// DefaultShell returns the configured default shell path.
func (m *Manager) DefaultShell() string {
	if m == nil || strings.TrimSpace(m.opts.DefaultShell) == "" {
		return defaultShellPath
	}
	return m.opts.DefaultShell
}

func (m *Manager) clientFor(host string) (ManagementClient, error) {
	if m == nil {
		return nil, errors.New("management client is not configured")
	}
	h := strings.TrimSpace(host)
	if h == "" || h == localHostDisplayName {
		if m.local == nil {
			return nil, errors.New("local docker client is not configured")
		}
		return m.local, nil
	}
	if m.hostLookup != nil {
		if c, ok := m.hostLookup(h); ok && c != nil {
			return c, nil
		}
	}
	return nil, fmt.Errorf("unknown docker host %q", host)
}

func (m *Manager) allTargets() []namedTarget {
	if m == nil {
		return nil
	}
	var targets []namedTarget
	if m.local != nil {
		targets = append(targets, namedTarget{host: localHostDisplayName, client: m.local})
	}
	if m.hostNames != nil && m.hostLookup != nil {
		for _, name := range m.hostNames() {
			if c, ok := m.hostLookup(name); ok && c != nil {
				targets = append(targets, namedTarget{host: name, client: c})
			}
		}
	}
	return targets
}

func (m *Manager) checkWritable(action, target string) error {
	if m.ReadOnly() {
		audit.Global().RecordAction(action+"_denied", target+" (read-only)")
		return ErrReadOnly
	}
	return nil
}

func targetLabel(host, id string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		h = localHostDisplayName
	}
	return h + "/" + id
}

// ListManagedContainers lists all containers (running and stopped) across local
// and configured remote hosts, sorted by host then service name.
func (m *Manager) ListManagedContainers(ctx context.Context) ([]ManagedContainer, error) {
	targets := m.allTargets()
	if len(targets) == 0 {
		return nil, nil
	}

	var (
		out  []ManagedContainer
		errs []error
	)
	for _, t := range targets {
		res, err := t.client.ContainerList(ctx, client.ContainerListOptions{All: true})
		if err != nil {
			errs = append(errs, fmt.Errorf("host %q: %w", t.host, err))
			continue
		}
		for _, c := range res.Items {
			svc := c.Labels[composeServiceLabel]
			if svc == "" && len(c.Names) > 0 {
				svc = strings.TrimPrefix(c.Names[0], "/")
			}
			if svc == "" {
				if len(c.ID) >= 12 {
					svc = c.ID[:12]
				} else {
					svc = c.ID
				}
			}
			out = append(out, ManagedContainer{
				Host:    t.host,
				ID:      c.ID,
				Service: svc,
				Image:   c.Image,
				State:   string(c.State),
				Status:  c.Status,
			})
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		if out[i].Service != out[j].Service {
			return out[i].Service < out[j].Service
		}
		return out[i].ID < out[j].ID
	})

	return out, errors.Join(errs...)
}

// StartContainer starts a stopped container on the specified host.
func (m *Manager) StartContainer(ctx context.Context, host, containerID string) error {
	target := targetLabel(host, containerID)
	if err := m.checkWritable("container_start", target); err != nil {
		return err
	}
	cli, err := m.clientFor(host)
	if err != nil {
		return err
	}
	if _, err := cli.ContainerStart(ctx, containerID, client.ContainerStartOptions{}); err != nil {
		audit.Global().RecordAction("container_start_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}
	audit.Global().RecordAction("container_start", target)
	return nil
}

// StopContainer gracefully stops a running container using the configured StopTimeout.
func (m *Manager) StopContainer(ctx context.Context, host, containerID string) error {
	target := targetLabel(host, containerID)
	if err := m.checkWritable("container_stop", target); err != nil {
		return err
	}
	cli, err := m.clientFor(host)
	if err != nil {
		return err
	}
	timeoutSec := int(m.opts.StopTimeout.Seconds())
	if _, err := cli.ContainerStop(ctx, containerID, client.ContainerStopOptions{Timeout: &timeoutSec}); err != nil {
		audit.Global().RecordAction("container_stop_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}
	audit.Global().RecordAction("container_stop", target)
	return nil
}

// RestartContainer restarts a container using the configured StopTimeout.
func (m *Manager) RestartContainer(ctx context.Context, host, containerID string) error {
	target := targetLabel(host, containerID)
	if err := m.checkWritable("container_restart", target); err != nil {
		return err
	}
	cli, err := m.clientFor(host)
	if err != nil {
		return err
	}
	timeoutSec := int(m.opts.StopTimeout.Seconds())
	if _, err := cli.ContainerRestart(ctx, containerID, client.ContainerRestartOptions{Timeout: &timeoutSec}); err != nil {
		audit.Global().RecordAction("container_restart_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}
	audit.Global().RecordAction("container_restart", target)
	return nil
}

// SplitCommand tokenizes a command string into argv slices without invoking a
// host shell. It supports single quotes, double quotes, and backslash escapes.
func SplitCommand(input string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inToken := false
	inSingle := false
	inDouble := false
	escaped := false

	for _, r := range input {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
			inToken = true
		case inSingle:
			if r == '\'' {
				inSingle = false
			} else {
				cur.WriteRune(r)
			}
			inToken = true
		case inDouble:
			if r == '\\' {
				escaped = true
			} else if r == '"' {
				inDouble = false
			} else {
				cur.WriteRune(r)
			}
			inToken = true
		default:
			switch {
			case r == '\\':
				escaped = true
				inToken = true
			case r == '\'':
				inSingle = true
				inToken = true
			case r == '"':
				inDouble = true
				inToken = true
			case unicode.IsSpace(r):
				if inToken {
					args = append(args, cur.String())
					cur.Reset()
					inToken = false
				}
			default:
				cur.WriteRune(r)
				inToken = true
			}
		}
	}

	if escaped {
		return nil, errors.New("trailing backslash in command")
	}
	if inSingle || inDouble {
		return nil, errors.New("unterminated quote in command")
	}
	if inToken {
		args = append(args, cur.String())
	}
	if len(args) == 0 {
		return nil, errors.New("command must not be empty")
	}
	return args, nil
}

type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return origLen, nil
	}
	if len(p) > remaining {
		b.buf.Write(p[:remaining])
		b.truncated = true
		return origLen, nil
	}
	b.buf.Write(p)
	return origLen, nil
}

// ExecCommand executes a non-interactive command inside the target container
// and returns separated stdout, stderr, and exit code.
func (m *Manager) ExecCommand(ctx context.Context, host, containerID string, cmd []string) (ExecResult, error) {
	target := targetLabel(host, containerID)
	if err := m.checkWritable("container_exec", target); err != nil {
		return ExecResult{}, err
	}
	if len(cmd) == 0 {
		return ExecResult{}, errors.New("command must not be empty")
	}
	cli, err := m.clientFor(host)
	if err != nil {
		return ExecResult{}, err
	}

	execCtx, cancel := context.WithTimeout(ctx, m.opts.ExecTimeout)
	defer cancel()

	created, err := cli.ExecCreate(execCtx, containerID, client.ExecCreateOptions{
		AttachStdout: true,
		AttachStderr: true,
		TTY:          false,
		Cmd:          cmd,
	})
	if err != nil {
		audit.Global().RecordAction("container_exec_error", fmt.Sprintf("%s: %v", target, err))
		return ExecResult{}, fmt.Errorf("exec create: %w", err)
	}

	attached, err := cli.ExecAttach(execCtx, created.ID, client.ExecAttachOptions{TTY: false})
	if err != nil {
		audit.Global().RecordAction("container_exec_error", fmt.Sprintf("%s: %v", target, err))
		return ExecResult{}, fmt.Errorf("exec attach: %w", err)
	}
	defer attached.Close()

	stdoutBuf := &boundedBuffer{limit: maxExecOutputBytes}
	stderrBuf := &boundedBuffer{limit: maxExecOutputBytes}

	copyDone := make(chan error, 1)
	go func() {
		_, copyErr := stdcopy.StdCopy(stdoutBuf, stderrBuf, attached.Reader)
		copyDone <- copyErr
	}()

	select {
	case copyErr := <-copyDone:
		if copyErr != nil {
			audit.Global().RecordAction("container_exec_error", fmt.Sprintf("%s: %v", target, copyErr))
			return ExecResult{}, fmt.Errorf("exec output: %w", copyErr)
		}
	case <-execCtx.Done():
		attached.Close()
		<-copyDone
		audit.Global().RecordAction("container_exec_timeout", target)
		return ExecResult{}, execCtx.Err()
	}

	inspected, err := cli.ExecInspect(execCtx, created.ID, client.ExecInspectOptions{})
	if err != nil {
		return ExecResult{
			Stdout:    stdoutBuf.buf.String(),
			Stderr:    stderrBuf.buf.String(),
			Truncated: stdoutBuf.truncated || stderrBuf.truncated,
		}, fmt.Errorf("exec inspect: %w", err)
	}

	audit.Global().RecordAction("container_exec", fmt.Sprintf("%s cmd=%q argc=%d exit=%d", target, cmd[0], len(cmd), inspected.ExitCode))
	return ExecResult{
		Stdout:    stdoutBuf.buf.String(),
		Stderr:    stderrBuf.buf.String(),
		ExitCode:  inspected.ExitCode,
		Truncated: stdoutBuf.truncated || stderrBuf.truncated,
	}, nil
}
