package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

const (
	liveLogsTimeout = 15 * time.Second
	// maxLiveLogBytes bounds what one fetch reads. The daemon splits long
	// lines into 16 KiB entries, so 2000 entries of the maximum size fit.
	maxLiveLogBytes = 32 << 20
)

var (
	errLiveLogsTooLarge   = fmt.Errorf("logs exceed the %d MiB read limit, request a smaller tail", maxLiveLogBytes>>20)
	errContainerNotFound  = errors.New("container not found")
	errAmbiguousContainer = errors.New("ID prefix matches more than one container")
)

// LogsFetcher reads container logs straight from the local or a configured
// remote Docker host. It has no other access to the containers, so it is safe
// to use where management actions are disabled.
type LogsFetcher struct {
	local   *client.Client
	timeout time.Duration
}

// NewLogsFetcher creates a LogsFetcher backed by local and the hosts given to
// Configure.
func NewLogsFetcher(local *client.Client) *LogsFetcher {
	return &LogsFetcher{local: local, timeout: liveLogsTimeout}
}

// ContainerLogs returns up to tail of the newest log entries of a running or
// stopped container, oldest first and without blank lines. containerID may be
// an ID, an ID prefix, a Compose service or a container name.
func (f *LogsFetcher) ContainerLogs(ctx context.Context, host, containerID string, tail int) ([]string, error) {
	hosts := f.hostsNamed(host)
	if len(hosts) == 0 {
		return nil, fmt.Errorf("unknown docker host %q", host)
	}

	fetchCtx, cancel := context.WithTimeout(ctx, f.timeout)
	defer cancel()
	lines, err := fetchLogs(fetchCtx, hosts, containerID, tail)
	// Cancellation closes the stream under the reader, so the context tells
	// more about the failure than the read error does.
	if ctxErr := fetchCtx.Err(); ctxErr != nil {
		lines, err = nil, ctxErr
		if ctx.Err() == nil {
			err = fmt.Errorf("no complete answer from Docker within %s: %w", f.timeout, ctxErr)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("logs of container %q on host %q: %w", containerID, hosts[0].name, err)
	}
	return lines, nil
}

// hostsNamed returns the hosts that go by the given name, exact matches first.
// There can be several: names are compared without case, and a configured host
// may be called "local" like the local daemon.
func (f *LogsFetcher) hostsNamed(host string) []namedHostClient {
	h := strings.TrimSpace(host)
	if h == "" {
		h = localHostDisplayName
	}
	all := []namedHostClient{{name: localHostDisplayName, client: f.local}}
	if mh := currentMultiHostManager(); mh != nil {
		all = append(all, mh.hosts...)
	}
	var exact, others []namedHostClient
	for _, c := range all {
		if c.name == h {
			exact = append(exact, c)
		} else if strings.EqualFold(c.name, h) {
			others = append(others, c)
		}
	}
	return append(exact, others...)
}

// findContainerOnHosts returns the ID of the container ref stands for and the
// client of the first host that has it.
func findContainerOnHosts(ctx context.Context, hosts []namedHostClient, ref string) (*client.Client, string, error) {
	var errs []error
	for _, h := range hosts {
		list, err := h.client.ContainerList(ctx, client.ContainerListOptions{All: true})
		if err != nil {
			errs = append(errs, err)
			continue
		}
		// The snapshot shows the services of remote hosts as "<host>/<service>".
		id, err := resolveContainerID(list.Items, strings.TrimPrefix(ref, h.name+"/"))
		if errors.Is(err, errContainerNotFound) {
			continue
		}
		return h.client, id, err
	}
	if len(errs) > 0 {
		return nil, "", errors.Join(errs...)
	}
	return nil, "", errContainerNotFound
}

func fetchLogs(ctx context.Context, hosts []namedHostClient, containerID string, tail int) ([]string, error) {
	cli, id, err := findContainerOnHosts(ctx, hosts, containerID)
	if err != nil {
		return nil, err
	}
	inspect, err := cli.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, err
	}
	logs, err := cli.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Tail:       strconv.Itoa(max(tail, 1)),
	})
	if err != nil {
		return nil, err
	}
	defer logs.Close()

	tty := inspect.Container.Config != nil && inspect.Container.Config.Tty
	return readLogLines(logs, tty, maxLiveLogBytes)
}

// resolveContainerID finds the container ref stands for. A running container
// of a service wins over a stopped one, and an ID prefix has to be unique.
func resolveContainerID(items []container.Summary, ref string) (string, error) {
	if ref == "" {
		return "", errContainerNotFound
	}
	for _, matches := range []func(c container.Summary) bool{
		func(c container.Summary) bool { return c.ID == ref },
		func(c container.Summary) bool {
			return c.Labels[composeServiceLabel] == ref && c.State == container.StateRunning
		},
		func(c container.Summary) bool { return slices.Contains(c.Names, "/"+ref) },
		func(c container.Summary) bool { return c.Labels[composeServiceLabel] == ref },
	} {
		if i := slices.IndexFunc(items, matches); i >= 0 {
			return items[i].ID, nil
		}
	}

	var id string
	for _, c := range items {
		if !strings.HasPrefix(c.ID, ref) {
			continue
		}
		if id != "" {
			return "", errAmbiguousContainer
		}
		id = c.ID
	}
	if id == "" {
		return "", errContainerNotFound
	}
	return id, nil
}

// readLogLines splits a log stream into lines. Unlike ParseLogs it reports
// failures, joins the entries of a long line and reads the raw stream of a
// container with a TTY.
func readLogLines(r io.Reader, tty bool, maxBytes int64) ([]string, error) {
	var (
		lines   []string
		pending [stdcopy.Systemerr + 1]bytes.Buffer
		frame   bytes.Buffer
	)
	flush := func(b *bytes.Buffer) {
		if line := strings.TrimSpace(b.String()); line != "" {
			lines = append(lines, line)
		}
		b.Reset()
	}
	add := func(b *bytes.Buffer, data []byte) {
		for {
			line, rest, found := bytes.Cut(data, []byte{'\n'})
			b.Write(line)
			if !found {
				return
			}
			flush(b)
			data = rest
		}
	}

	// One byte over the limit tells a stream that is too large from one that
	// ends exactly there.
	limited := &io.LimitedReader{R: r, N: maxBytes + 1}
	if tty {
		_, err := frame.ReadFrom(limited)
		if limited.N <= 0 {
			return nil, errLiveLogsTooLarge
		}
		if err != nil {
			return nil, err
		}
		add(&pending[stdcopy.Stdout], frame.Bytes())
		flush(&pending[stdcopy.Stdout])
		return lines, nil
	}

	header := make([]byte, logFrameHeaderSize)
	for {
		_, err := io.ReadFull(limited, header)
		if limited.N <= 0 {
			return nil, errLiveLogsTooLarge
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		stream := stdcopy.StdType(header[0])
		if stream > stdcopy.Systemerr || header[1] != 0 || header[2] != 0 || header[3] != 0 {
			return nil, errors.New("unexpected log stream format")
		}
		size := int64(binary.BigEndian.Uint32(header[logFramePayloadSizeAt:]))
		if size >= limited.N {
			return nil, errLiveLogsTooLarge
		}
		frame.Reset()
		if _, err := io.CopyN(&frame, limited, size); err != nil {
			if errors.Is(err, io.EOF) {
				err = io.ErrUnexpectedEOF
			}
			return nil, err
		}
		if stream == stdcopy.Systemerr {
			return nil, fmt.Errorf("docker daemon: %s", strings.TrimSpace(frame.String()))
		}
		add(&pending[stream], frame.Bytes())
	}
	for i := range pending {
		flush(&pending[i])
	}
	return lines, nil
}
