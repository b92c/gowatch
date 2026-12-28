package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/pkg/metrics"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	hostLabelKey        = "gowatch.host"
	composeServiceLabel = "com.docker.compose.service"
)

// HostEndpoint describes a named Docker daemon endpoint.
type HostEndpoint struct {
	Name    string
	Address string
}

// HostStatus describes the reachability and latest collection error of a
// configured Docker host.
type HostStatus struct {
	Name   string
	Error  string
	Online bool
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

type namedHostClient struct {
	client *client.Client
	name   string
}

// MultiHostManager manages Docker API clients across multiple named hosts and
// collects container snapshots concurrently.
type MultiHostManager struct {
	hosts          []namedHostClient
	maxConcurrency int
}

// NewMultiHostManager creates a MultiHostManager with a Docker client for each
// configured endpoint. Supported address schemes are unix://, tcp://, http://,
// https://, and ssh://[user@]host[:port][/path].
func NewMultiHostManager(endpoints []HostEndpoint, maxConcurrency int) (*MultiHostManager, error) {
	if maxConcurrency <= 0 {
		maxConcurrency = defaultMaxConcurrency
	}

	mgr := &MultiHostManager{
		hosts:          make([]namedHostClient, 0, len(endpoints)),
		maxConcurrency: maxConcurrency,
	}

	for i, ep := range endpoints {
		name := strings.TrimSpace(ep.Name)
		if name == "" {
			_ = mgr.Close()
			return nil, fmt.Errorf("endpoint[%d]: host name must not be empty", i)
		}
		addr := strings.TrimSpace(ep.Address)
		if addr == "" {
			_ = mgr.Close()
			return nil, fmt.Errorf("endpoint %q: address must not be empty", name)
		}

		c, err := newHostClient(addr, maxConcurrency)
		if err != nil {
			_ = mgr.Close()
			return nil, fmt.Errorf("endpoint %q (%s): %w", name, redactAddress(addr), err)
		}
		mgr.hosts = append(mgr.hosts, namedHostClient{
			name:   name,
			client: c,
		})
	}

	return mgr, nil
}

// Close closes all managed Docker API clients.
func (m *MultiHostManager) Close() error {
	var errs []error
	for _, h := range m.hosts {
		if h.client != nil {
			if err := h.client.Close(); err != nil {
				errs = append(errs, fmt.Errorf("host %q: %w", h.name, err))
			}
		}
	}
	return errors.Join(errs...)
}

// ClientFor returns the Docker API client for the named host, if configured.
func (m *MultiHostManager) ClientFor(hostName string) (*client.Client, bool) {
	if m == nil {
		return nil, false
	}
	for _, h := range m.hosts {
		if h.name == hostName {
			return h.client, true
		}
	}
	return nil, false
}

// HostNames returns the names of all configured remote hosts in order.
func (m *MultiHostManager) HostNames() []string {
	if m == nil {
		return nil
	}
	names := make([]string, len(m.hosts))
	for i, h := range m.hosts {
		names[i] = h.name
	}
	return names
}

// CollectFromHosts polls all configured hosts concurrently and returns the
// combined containers, alert evaluation inputs, and aggregated host info.
// Each container's Service is prefixed with "<host>/" and its Labels map
// includes "gowatch.host": "<host>".
func (m *MultiHostManager) CollectFromHosts(ctx context.Context) ([]Container, []alert.ContainerEvaluatorData, metrics.HostInfo, error) {
	allContainers, allEvalData, aggHost, _, err := m.CollectFromHostsWithStatus(ctx)
	return allContainers, allEvalData, aggHost, err
}

// CollectFromHostsWithStatus polls all configured hosts concurrently and returns
// the combined containers, alert evaluation inputs, aggregated host info, and
// per-host status in configured host order.
func (m *MultiHostManager) CollectFromHostsWithStatus(ctx context.Context) ([]Container, []alert.ContainerEvaluatorData, metrics.HostInfo, []HostStatus, error) {
	if m == nil {
		return nil, nil, metrics.HostInfo{}, nil, nil
	}

	type hostResult struct {
		err        error
		containers []Container
		evalData   []alert.ContainerEvaluatorData
		hostInfo   metrics.HostInfo
	}

	results := make([]hostResult, len(m.hosts))
	var wg sync.WaitGroup

	for i, h := range m.hosts {
		wg.Add(1)
		go func(idx int, host namedHostClient) {
			defer wg.Done()
			c, e, info, err := m.collectHost(ctx, host)
			results[idx] = hostResult{
				containers: c,
				evalData:   e,
				hostInfo:   info,
				err:        err,
			}
		}(i, h)
	}
	wg.Wait()

	var (
		allContainers []Container
		allEvalData   []alert.ContainerEvaluatorData
		aggHost       metrics.HostInfo
		errs          []error
	)
	statuses := make([]HostStatus, len(m.hosts))

	for i, r := range results {
		statuses[i] = HostStatus{
			Name:   m.hosts[i].name,
			Error:  errString(r.err),
			Online: r.err == nil,
		}
		if r.err != nil {
			errs = append(errs, r.err)
		}
		allContainers = append(allContainers, r.containers...)
		allEvalData = append(allEvalData, r.evalData...)
		aggHost.CPUCount += r.hostInfo.CPUCount
		aggHost.MemTotal += r.hostInfo.MemTotal
		aggHost.MemFree += r.hostInfo.MemFree
	}

	return allContainers, allEvalData, aggHost, statuses, errors.Join(errs...)
}

func (m *MultiHostManager) collectHost(ctx context.Context, host namedHostClient) ([]Container, []alert.ContainerEvaluatorData, metrics.HostInfo, error) {
	cntList, err := host.client.ContainerList(ctx, client.ContainerListOptions{All: currentIncludeAllContainers()})
	if err != nil {
		return nil, nil, metrics.HostInfo{}, fmt.Errorf("host %q: list containers: %w", host.name, err)
	}

	tailLines := currentLogTailLines()
	containers := make([]Container, len(cntList.Items))
	evalData := make([]alert.ContainerEvaluatorData, len(cntList.Items))

	var (
		totalMemAtomic atomic.Uint64
		wg             sync.WaitGroup
	)
	sem := make(chan struct{}, m.maxConcurrency)

	for i, c := range cntList.Items {
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, cnt container.Summary) {
			defer func() {
				<-sem
				wg.Done()
			}()

			var stat metrics.ContainerStats
			if cnt.State != "exited" && cnt.State != "dead" {
				stat = getContainerStats(ctx, host.client, cnt.ID)
				totalMemAtomic.Add(stat.MemUsage)
			}
			logs := getContainerLogsWithTail(ctx, host.client, cnt.ID, tailLines)

			labels := make(map[string]string, len(cnt.Labels)+1)
			maps.Copy(labels, cnt.Labels)
			labels[hostLabelKey] = host.name

			item := Container{
				Labels:         labels,
				ID:             cnt.ID,
				Image:          cnt.Image,
				Status:         cnt.Status,
				State:          string(cnt.State),
				Command:        cnt.Command,
				DependsOn:      cnt.Labels["com.docker.compose.depends_on"],
				Service:        cnt.Labels[composeServiceLabel],
				SOVersion:      cnt.Labels["org.opencontainers.image.ref.name"] + " " + cnt.Labels["org.opencontainers.image.version"],
				WorkingDir:     cnt.Labels["com.docker.compose.project.working_dir"],
				ConfigFile:     cnt.Labels["com.docker.compose.project.config_files"],
				CreatedAt:      cnt.Created,
				CPUPercent:     stat.CPUPercent,
				MemUsage:       stat.MemUsage,
				NetRxBytes:     stat.NetRxBytes,
				NetTxBytes:     stat.NetTxBytes,
				NetRxPackets:   stat.NetRxPackets,
				NetTxPackets:   stat.NetTxPackets,
				DiskReadBytes:  stat.DiskReadBytes,
				DiskWriteBytes: stat.DiskWriteBytes,
				DiskReadOps:    stat.DiskReadOps,
				DiskWriteOps:   stat.DiskWriteOps,
				PIDsCurrent:    stat.PIDsCurrent,
				OOMEvents:      stat.OOMEvents,
				CPUHistory:     stat.CPUHistory,
				MemHistory:     stat.MemHistory,
				Log:            logs,
			}
			item.Service = host.name + "/" + serviceLabel(item)
			containers[idx] = item

			evalData[idx] = alert.ContainerEvaluatorData{
				ID:             cnt.ID,
				Service:        item.Service,
				State:          string(cnt.State),
				Logs:           logs,
				CPUPercent:     stat.CPUPercent,
				MemUsage:       stat.MemUsage,
				OOMEvents:      stat.OOMEvents,
				DiskReadBytes:  stat.DiskReadBytes,
				DiskWriteBytes: stat.DiskWriteBytes,
			}
		}(i, c)
	}
	wg.Wait()

	hostInfo := collectSingleHostInfo(ctx, host.client, totalMemAtomic.Load())
	return containers, evalData, hostInfo, nil
}

func collectSingleHostInfo(ctx context.Context, apiClient *client.Client, totalMemUsed uint64) metrics.HostInfo {
	info, err := apiClient.Info(ctx, client.InfoOptions{})
	if err != nil {
		return metrics.HostInfo{}
	}

	var memTotal uint64
	if info.Info.MemTotal >= 0 {
		memTotal = uint64(info.Info.MemTotal) // #nosec G115 -- MemTotal is checked to be non-negative above
	}

	var memFree uint64
	if memTotal > totalMemUsed {
		memFree = memTotal - totalMemUsed
	}

	return metrics.HostInfo{
		CPUCount: info.Info.NCPU,
		MemTotal: memTotal,
		MemFree:  memFree,
	}
}

func serviceLabel(c Container) string {
	if c.Service != "" {
		return c.Service
	}
	if len(c.ID) >= 12 {
		return c.ID[:12]
	}
	return c.ID
}

var (
	sshHostAllowlist   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
	sshUserAllowlist   = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9._-]*$`)
	sshSocketAllowlist = regexp.MustCompile(`^/[a-zA-Z0-9._/-]+$`)
)

func redactAddress(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return "<invalid>"
	}
	return u.Redacted()
}

func newHostClient(address string, maxConcurrency int) (*client.Client, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("invalid address: %w", err)
	}
	if u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			return nil, errors.New("embedded passwords in host URLs are not allowed")
		}
	}

	switch u.Scheme {
	case "unix":
		return client.New(
			client.WithHost(address),
		)
	case "tcp":
		return client.New(
			client.WithHost(address),
			client.WithScheme("http"),
			client.WithHTTPClient(NewPooledHTTPClient(maxConcurrency)),
		)
	case "http", "https":
		if u.Host == "" {
			return nil, fmt.Errorf("missing host in %q", redactAddress(address))
		}
		return client.New(
			client.WithHost("tcp://"+u.Host),
			client.WithScheme(u.Scheme),
			client.WithHTTPClient(NewPooledHTTPClient(maxConcurrency)),
		)
	case "ssh":
		args, err := parseSSHArgs(address)
		if err != nil {
			return nil, err
		}
		httpClient := NewPooledHTTPClient(maxConcurrency)
		if tr, ok := httpClient.Transport.(*http.Transport); ok {
			tr.DialContext = sshDialContext(args)
		}
		return client.New(
			client.WithHost("tcp://docker"),
			client.WithScheme("http"),
			client.WithHTTPClient(httpClient),
		)
	default:
		return nil, fmt.Errorf("unsupported scheme %q (expected unix, tcp, http, https, or ssh)", u.Scheme)
	}
}

// parseSSHArgs parses an ssh://[user@]host[:port][/path] URL and returns the
// argument list for ssh(1), validating host, user, and socket path with strict allowlists.
func parseSSHArgs(address string) ([]string, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("invalid ssh URL: %w", err)
	}
	if u.Scheme != "ssh" {
		return nil, fmt.Errorf("expected ssh scheme, got %q", u.Scheme)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("ssh URL must not contain query or fragment")
	}

	host := u.Hostname()
	if host == "" {
		return nil, errors.New("ssh URL missing host")
	}
	if net.ParseIP(host) == nil && (!sshHostAllowlist.MatchString(host) || strings.Contains(host, "..")) {
		return nil, fmt.Errorf("invalid ssh host %q", host)
	}

	target := host
	if u.User != nil {
		if _, hasPass := u.User.Password(); hasPass {
			return nil, errors.New("ssh URL must not contain an embedded password")
		}
		username := u.User.Username()
		if username != "" {
			if !sshUserAllowlist.MatchString(username) {
				return nil, fmt.Errorf("invalid ssh user %q", username)
			}
			target = username + "@" + host
		}
	}

	args := []string{
		"-o", "BatchMode=yes",
		"-o", "ClearAllForwardings=yes",
		"-o", "ConnectTimeout=10",
		"-T",
		"-e", "none",
	}
	if port := u.Port(); port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return nil, fmt.Errorf("invalid ssh port %q", port)
		}
		args = append(args, "-p", port)
	}

	remoteCmd := []string{"docker", "system", "dial-stdio"}
	if path := strings.TrimSpace(u.Path); path != "" && path != "/" {
		if !sshSocketAllowlist.MatchString(path) || slices.Contains(strings.Split(path, "/"), "..") {
			return nil, fmt.Errorf("invalid ssh socket path %q", path)
		}
		remoteCmd = []string{"docker", "-H", "'unix://" + path + "'", "system", "dial-stdio"}
	}

	args = append(args, "--", target)
	args = append(args, remoteCmd...)
	return args, nil
}

type cancelOnCloseConn struct {
	net.Conn
	cancel context.CancelFunc
}

func (c *cancelOnCloseConn) Close() error {
	err := c.Conn.Close()
	c.cancel()
	return err
}

func sshDialContext(args []string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		connCtx, cancel := context.WithCancel(context.Background())
		cmd := exec.CommandContext(connCtx, "ssh", args...) // #nosec G204 -- ssh args are strictly validated in parseSSHArgs
		cmd.WaitDelay = 2 * time.Second
		stdin, err := cmd.StdinPipe()
		if err != nil {
			cancel()
			return nil, fmt.Errorf("ssh stdin pipe: %w", err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			cancel()
			return nil, fmt.Errorf("ssh stdout pipe: %w", err)
		}
		if err := cmd.Start(); err != nil {
			cancel()
			return nil, fmt.Errorf("start ssh: %w", err)
		}

		clientConn, pipeConn := net.Pipe()

		var copyWG sync.WaitGroup
		copyWG.Add(2)
		go func() {
			defer copyWG.Done()
			_, _ = io.Copy(stdin, pipeConn)
			_ = stdin.Close()
		}()
		go func() {
			defer copyWG.Done()
			_, _ = io.Copy(pipeConn, stdout)
			_ = pipeConn.Close()
		}()
		go func() {
			copyWG.Wait()
			_ = cmd.Wait()
		}()

		return &cancelOnCloseConn{Conn: clientConn, cancel: cancel}, nil
	}
}
