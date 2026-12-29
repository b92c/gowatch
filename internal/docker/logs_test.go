package docker

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
)

func logFrame(stream stdcopy.StdType, payload string) string {
	header := make([]byte, logFrameHeaderSize)
	header[0] = byte(stream)
	binary.BigEndian.PutUint32(header[logFramePayloadSizeAt:], uint32(len(payload))) // #nosec G115 -- short test payload
	return string(header) + payload
}

// logsDaemon serves the containers in list (the JSON of the list endpoint) and
// answers every logs request with logs. inspect is the JSON of any container.
func logsDaemon(t *testing.T, list, inspect string, logs http.HandlerFunc) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			if r.URL.Query().Get("all") != "1" {
				_, _ = io.WriteString(w, `[]`) // every test container is found only with all=1
				return
			}
			_, _ = io.WriteString(w, list)
		case strings.HasSuffix(r.URL.Path, "/logs"):
			logs(w, r)
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("Api-Version", "1.52")
		default:
			_, _ = io.WriteString(w, inspect)
		}
	}))
	t.Cleanup(srv.Close)
	return "tcp://" + strings.TrimPrefix(srv.URL, "http://")
}

func logsFetcherFor(t *testing.T, address string) *LogsFetcher {
	t.Helper()
	cli, err := client.New(client.WithHost(address), client.WithAPIVersion("1.52"))
	if err != nil {
		t.Fatalf("client.New() error = %v", err)
	}
	t.Cleanup(func() { _ = cli.Close() })
	return NewLogsFetcher(cli)
}

const (
	stoppedContainer = `[{"Id":"abc123","Names":["/shop-api-1"],"State":"exited","Labels":{"com.docker.compose.service":"api"}}]`
	noTTY            = `{"Config":{"Tty":false}}`
)

func TestLogsFetcherReadsStoppedContainerFromTheRightHost(t *testing.T) {
	saveSettings(t)
	local := logsDaemon(t, stoppedContainer, noTTY, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, logFrame(stdcopy.Stdout, "from local\n"))
	})
	remote := logsDaemon(t, stoppedContainer, noTTY, func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("tail"); got != "120" {
			t.Errorf("tail = %q, want 120", got)
		}
		_, _ = io.WriteString(w, logFrame(stdcopy.Stderr, "from remote\n"))
	})
	Configure(Options{Hosts: []HostEndpoint{{Name: "far", Address: remote}}})
	f := logsFetcherFor(t, local)

	for _, tt := range []struct{ name, host, ref, want string }{
		{name: "local by ID", host: "local", ref: "abc123", want: "from local"},
		{name: "local is the default", ref: "abc123", want: "from local"},
		{name: "remote by ID", host: "far", ref: "abc123", want: "from remote"},
		{name: "host name in another case", host: "FAR", ref: "abc123", want: "from remote"},
		{name: "ID prefix", host: "far", ref: "abc", want: "from remote"},
		{name: "service", host: "far", ref: "api", want: "from remote"},
		{name: "service as listed for a remote host", host: "far", ref: "far/api", want: "from remote"},
		{name: "container name", host: "far", ref: "shop-api-1", want: "from remote"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := f.ContainerLogs(context.Background(), tt.host, tt.ref, 120)
			if err != nil {
				t.Fatalf("ContainerLogs() error = %v", err)
			}
			if !slices.Equal(got, []string{tt.want}) {
				t.Errorf("ContainerLogs() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLogsFetcherPrefersTheRunningContainerOfAService(t *testing.T) {
	list := `[{"Id":"old1","State":"exited","Labels":{"com.docker.compose.service":"api"}},
		{"Id":"new1","State":"running","Labels":{"com.docker.compose.service":"api"}}]`
	f := logsFetcherFor(t, logsDaemon(t, list, noTTY, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, logFrame(stdcopy.Stdout, r.URL.Path))
	}))
	got, err := f.ContainerLogs(context.Background(), "", "api", 10)
	if err != nil || len(got) != 1 || !strings.Contains(got[0], "/new1/") {
		t.Fatalf("ContainerLogs() = %q, %v; want the logs of new1", got, err)
	}
}

// A configured host may be called "local" too, or differ from another one only
// by case. The snapshot lists the containers of all of them under that name.
func TestLogsFetcherFindsContainersOfHostsSharingAName(t *testing.T) {
	saveSettings(t)
	daemon := func(id string) string {
		return logsDaemon(t, `[{"Id":"`+id+`","State":"running","Labels":{"com.docker.compose.service":"api"}}]`, noTTY,
			func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, logFrame(stdcopy.Stdout, "from "+id+"\n"))
			})
	}
	Configure(Options{Hosts: []HostEndpoint{
		{Name: "local", Address: daemon("remote1")},
		{Name: "prod", Address: daemon("lower1")},
		{Name: "PROD", Address: daemon("upper1")},
	}})
	online := logsFetcherFor(t, daemon("daemon1"))
	offline := logsFetcherFor(t, "unix:///nonexistent-gowatch-local.sock")

	for _, tt := range []struct {
		f                     *LogsFetcher
		name, host, ref, want string
	}{
		{name: "local daemon first", f: online, host: "local", ref: "api", want: "from daemon1"},
		{name: "remote host called local", f: online, host: "local", ref: "remote1", want: "from remote1"},
		{name: "remote host called local with no local daemon", f: offline, host: "local", ref: "local/api", want: "from remote1"},
		{name: "exact host name first", f: online, host: "PROD", ref: "api", want: "from upper1"},
		{name: "host name in another case", f: online, host: "prod", ref: "upper1", want: "from upper1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.f.ContainerLogs(context.Background(), tt.host, tt.ref, 10)
			if err != nil || !slices.Equal(got, []string{tt.want}) {
				t.Errorf("ContainerLogs() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}

	t.Run("an unreachable daemon is not reported as a missing container", func(t *testing.T) {
		_, err := offline.ContainerLogs(context.Background(), "local", "nope", 10)
		if err == nil || strings.Contains(err.Error(), "container not found") {
			t.Errorf("ContainerLogs() error = %v, want the connection failure", err)
		}
	})
}

func TestLogsFetcherDoesNotGuessBetweenContainers(t *testing.T) {
	list := `[{"Id":"abc111","Names":["/old-redis-1"],"State":"exited","Labels":{"com.docker.compose.service":"redis"}},
		{"Id":"abc222","Names":["/redis"],"State":"running"}]`
	f := logsFetcherFor(t, logsDaemon(t, list, noTTY, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, logFrame(stdcopy.Stdout, r.URL.Path))
	}))

	if got, err := f.ContainerLogs(context.Background(), "", "abc", 10); err == nil || !strings.Contains(err.Error(), "more than one container") {
		t.Errorf("ambiguous ID prefix: ContainerLogs() = %q, %v; want an error", got, err)
	}
	for ref, want := range map[string]string{"abc1": "/abc111/", "redis": "/abc222/"} {
		got, err := f.ContainerLogs(context.Background(), "", ref, 10)
		if err != nil || len(got) != 1 || !strings.Contains(got[0], want) {
			t.Errorf("ContainerLogs(%q) = %q, %v; want the logs of %s", ref, got, err, want)
		}
	}
}

func TestLogsFetcherReadsTTYContainer(t *testing.T) {
	f := logsFetcherFor(t, logsDaemon(t, stoppedContainer, `{"Config":{"Tty":true}}`, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "first\r\nsecond\r\n")
	}))
	got, err := f.ContainerLogs(context.Background(), "", "abc123", 10)
	if err != nil || !slices.Equal(got, []string{"first", "second"}) {
		t.Fatalf("ContainerLogs() = %q, %v", got, err)
	}
}

func TestLogsFetcherReportsFailures(t *testing.T) {
	saveSettings(t)
	f := logsFetcherFor(t, logsDaemon(t, stoppedContainer, noTTY, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"message":"logging driver does not support reading"}`)
	}))
	for _, tt := range []struct{ name, host, ref, want string }{
		{name: "daemon error", ref: "abc123", want: "logging driver does not support reading"},
		{name: "unknown container", ref: "nope", want: "container not found"},
		{name: "empty reference", ref: "local/", want: "container not found"},
		{name: "unknown host", host: "nowhere", ref: "abc123", want: `unknown docker host "nowhere"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := f.ContainerLogs(context.Background(), tt.host, tt.ref, 10)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("ContainerLogs() error = %v, want %q", err, tt.want)
			}
			if got != nil {
				t.Errorf("a failure returned lines: %q", got)
			}
		})
	}
}

func TestLogsFetcherStopsWaiting(t *testing.T) {
	// One line, and then a daemon that never finishes the answer.
	stuckFetcher := func(t *testing.T, streaming chan<- struct{}) *LogsFetcher {
		return logsFetcherFor(t, logsDaemon(t, stoppedContainer, noTTY, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, logFrame(stdcopy.Stdout, "partial\n"))
			_ = http.NewResponseController(w).Flush()
			close(streaming)
			<-r.Context().Done()
		}))
	}

	t.Run("timeout", func(t *testing.T) {
		f := stuckFetcher(t, make(chan struct{}))
		f.timeout = 200 * time.Millisecond
		got, err := f.ContainerLogs(context.Background(), "", "abc123", 10)
		if !errors.Is(err, context.DeadlineExceeded) || got != nil {
			t.Fatalf("ContainerLogs() = %q, %v; want a timeout", got, err)
		}
	})
	t.Run("canceled by the caller", func(t *testing.T) {
		streaming := make(chan struct{})
		f := stuckFetcher(t, streaming)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			select {
			case <-streaming:
			case <-ctx.Done():
			}
			cancel()
		}()
		got, err := f.ContainerLogs(ctx, "", "abc123", 10)
		if !errors.Is(err, context.Canceled) || got != nil {
			t.Fatalf("ContainerLogs() = %q, %v; want a cancellation", got, err)
		}
	})
}

func TestReadLogLines(t *testing.T) {
	for _, tt := range []struct {
		name    string
		in      string
		wantErr string
		want    []string
		limit   int64
		tty     bool
	}{
		{name: "empty", limit: 100},
		{name: "blank lines are dropped", in: logFrame(1, "a\n") + logFrame(1, "\n") + logFrame(2, "b\n"), limit: 100, want: []string{"a", "b"}},
		{name: "several lines in one frame", in: logFrame(1, "a\nb\n"), limit: 100, want: []string{"a", "b"}},
		{name: "entries of a long line are joined per stream", in: logFrame(1, "lo") + logFrame(2, "err\n") + logFrame(1, "ng\n"), limit: 100, want: []string{"err", "long"}},
		{name: "last line without a newline", in: logFrame(1, "a"), limit: 100, want: []string{"a"}},
		{name: "exactly at the limit", in: logFrame(1, "abc\n"), limit: 12, want: []string{"abc"}},
		{name: "over the limit", in: logFrame(1, "abcd\n"), limit: 12, wantErr: "smaller tail"},
		{name: "limit between frames", in: logFrame(1, "abc\n") + logFrame(1, "d\n"), limit: 14, wantErr: "smaller tail"},
		{name: "tty at the limit", in: "abc\n", tty: true, limit: 4, want: []string{"abc"}},
		{name: "tty over the limit", in: "abcd\n", tty: true, limit: 4, wantErr: "smaller tail"},
		{name: "stream cut inside a frame", in: logFrame(1, "abc\n")[:10], limit: 100, wantErr: "unexpected EOF"},
		{name: "stream cut inside a header", in: "\x01\x00", limit: 100, wantErr: "unexpected EOF"},
		{name: "unknown format", in: "plain text", limit: 100, wantErr: "unexpected log stream format"},
		{name: "daemon error in the stream", in: logFrame(stdcopy.Systemerr, "disk gone"), limit: 100, wantErr: "disk gone"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readLogLines(strings.NewReader(tt.in), tt.tty, tt.limit)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("readLogLines() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("readLogLines() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}
