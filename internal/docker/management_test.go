package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

type mockManagementClient struct {
	containerListFn    func(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error)
	containerStartFn   func(ctx context.Context, containerID string, options client.ContainerStartOptions) (client.ContainerStartResult, error)
	containerStopFn    func(ctx context.Context, containerID string, options client.ContainerStopOptions) (client.ContainerStopResult, error)
	containerRestartFn func(ctx context.Context, containerID string, options client.ContainerRestartOptions) (client.ContainerRestartResult, error)
	containerInspectFn func(ctx context.Context, containerID string, options client.ContainerInspectOptions) (client.ContainerInspectResult, error)
	containerUpdateFn  func(ctx context.Context, containerID string, options client.ContainerUpdateOptions) (client.ContainerUpdateResult, error)
	execCreateFn       func(ctx context.Context, containerID string, options client.ExecCreateOptions) (client.ExecCreateResult, error)
	execAttachFn       func(ctx context.Context, execID string, options client.ExecAttachOptions) (client.ExecAttachResult, error)
	execInspectFn      func(ctx context.Context, execID string, options client.ExecInspectOptions) (client.ExecInspectResult, error)
	execResizeFn       func(ctx context.Context, execID string, options client.ExecResizeOptions) (client.ExecResizeResult, error)
	networkListFn      func(ctx context.Context, options client.NetworkListOptions) (client.NetworkListResult, error)
	networkInspectFn   func(ctx context.Context, networkID string, options client.NetworkInspectOptions) (client.NetworkInspectResult, error)
	volumeListFn       func(ctx context.Context, options client.VolumeListOptions) (client.VolumeListResult, error)
	volumeInspectFn    func(ctx context.Context, volumeID string, options client.VolumeInspectOptions) (client.VolumeInspectResult, error)
	imageListFn        func(ctx context.Context, options client.ImageListOptions) (client.ImageListResult, error)
	imagePullFn        func(ctx context.Context, refStr string, options client.ImagePullOptions) (client.ImagePullResponse, error)
	imageRemoveFn      func(ctx context.Context, imageID string, options client.ImageRemoveOptions) (client.ImageRemoveResult, error)
	imageBuildFn       func(ctx context.Context, buildContext io.Reader, options client.ImageBuildOptions) (client.ImageBuildResult, error)
	imageHistoryFn     func(ctx context.Context, imageID string, historyOpts ...client.ImageHistoryOption) (client.ImageHistoryResult, error)
}

func (m *mockManagementClient) ContainerList(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
	if m.containerListFn != nil {
		return m.containerListFn(ctx, options)
	}
	return client.ContainerListResult{}, nil
}

func (m *mockManagementClient) ContainerStart(ctx context.Context, containerID string, options client.ContainerStartOptions) (client.ContainerStartResult, error) {
	if m.containerStartFn != nil {
		return m.containerStartFn(ctx, containerID, options)
	}
	return client.ContainerStartResult{}, nil
}

func (m *mockManagementClient) ContainerStop(ctx context.Context, containerID string, options client.ContainerStopOptions) (client.ContainerStopResult, error) {
	if m.containerStopFn != nil {
		return m.containerStopFn(ctx, containerID, options)
	}
	return client.ContainerStopResult{}, nil
}

func (m *mockManagementClient) ContainerRestart(ctx context.Context, containerID string, options client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
	if m.containerRestartFn != nil {
		return m.containerRestartFn(ctx, containerID, options)
	}
	return client.ContainerRestartResult{}, nil
}

func (m *mockManagementClient) ContainerInspect(ctx context.Context, containerID string, options client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	if m.containerInspectFn != nil {
		return m.containerInspectFn(ctx, containerID, options)
	}
	return client.ContainerInspectResult{}, nil
}

func (m *mockManagementClient) ContainerUpdate(ctx context.Context, containerID string, options client.ContainerUpdateOptions) (client.ContainerUpdateResult, error) {
	if m.containerUpdateFn != nil {
		return m.containerUpdateFn(ctx, containerID, options)
	}
	return client.ContainerUpdateResult{}, nil
}

func (m *mockManagementClient) ExecCreate(ctx context.Context, containerID string, options client.ExecCreateOptions) (client.ExecCreateResult, error) {
	if m.execCreateFn != nil {
		return m.execCreateFn(ctx, containerID, options)
	}
	return client.ExecCreateResult{ID: "exec-1"}, nil
}

func (m *mockManagementClient) ExecAttach(ctx context.Context, execID string, options client.ExecAttachOptions) (client.ExecAttachResult, error) {
	if m.execAttachFn != nil {
		return m.execAttachFn(ctx, execID, options)
	}
	return client.ExecAttachResult{}, errors.New("not implemented")
}

func (m *mockManagementClient) ExecInspect(ctx context.Context, execID string, options client.ExecInspectOptions) (client.ExecInspectResult, error) {
	if m.execInspectFn != nil {
		return m.execInspectFn(ctx, execID, options)
	}
	return client.ExecInspectResult{ExitCode: 0}, nil
}

func (m *mockManagementClient) ExecResize(ctx context.Context, execID string, options client.ExecResizeOptions) (client.ExecResizeResult, error) {
	if m.execResizeFn != nil {
		return m.execResizeFn(ctx, execID, options)
	}
	return client.ExecResizeResult{}, nil
}

func (m *mockManagementClient) NetworkList(ctx context.Context, options client.NetworkListOptions) (client.NetworkListResult, error) {
	if m.networkListFn != nil {
		return m.networkListFn(ctx, options)
	}
	return client.NetworkListResult{}, nil
}

func (m *mockManagementClient) NetworkInspect(ctx context.Context, networkID string, options client.NetworkInspectOptions) (client.NetworkInspectResult, error) {
	if m.networkInspectFn != nil {
		return m.networkInspectFn(ctx, networkID, options)
	}
	return client.NetworkInspectResult{}, nil
}

func (m *mockManagementClient) VolumeList(ctx context.Context, options client.VolumeListOptions) (client.VolumeListResult, error) {
	if m.volumeListFn != nil {
		return m.volumeListFn(ctx, options)
	}
	return client.VolumeListResult{}, nil
}

func (m *mockManagementClient) VolumeInspect(ctx context.Context, volumeID string, options client.VolumeInspectOptions) (client.VolumeInspectResult, error) {
	if m.volumeInspectFn != nil {
		return m.volumeInspectFn(ctx, volumeID, options)
	}
	return client.VolumeInspectResult{}, nil
}

func (m *mockManagementClient) ImageList(ctx context.Context, options client.ImageListOptions) (client.ImageListResult, error) {
	if m.imageListFn != nil {
		return m.imageListFn(ctx, options)
	}
	return client.ImageListResult{}, nil
}

func (m *mockManagementClient) ImagePull(ctx context.Context, refStr string, options client.ImagePullOptions) (client.ImagePullResponse, error) {
	if m.imagePullFn != nil {
		return m.imagePullFn(ctx, refStr, options)
	}
	return nil, nil
}

func (m *mockManagementClient) ImageRemove(ctx context.Context, imageID string, options client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
	if m.imageRemoveFn != nil {
		return m.imageRemoveFn(ctx, imageID, options)
	}
	return client.ImageRemoveResult{}, nil
}

func (m *mockManagementClient) ImageBuild(ctx context.Context, buildContext io.Reader, options client.ImageBuildOptions) (client.ImageBuildResult, error) {
	if m.imageBuildFn != nil {
		return m.imageBuildFn(ctx, buildContext, options)
	}
	return client.ImageBuildResult{}, nil
}

func (m *mockManagementClient) ImageHistory(ctx context.Context, imageID string, historyOpts ...client.ImageHistoryOption) (client.ImageHistoryResult, error) {
	if m.imageHistoryFn != nil {
		return m.imageHistoryFn(ctx, imageID, historyOpts...)
	}
	return client.ImageHistoryResult{}, nil
}

func TestListManagedContainers(t *testing.T) {
	var localAll, remoteAll bool

	localMock := &mockManagementClient{
		containerListFn: func(_ context.Context, opts client.ContainerListOptions) (client.ContainerListResult, error) {
			localAll = opts.All
			return client.ContainerListResult{
				Items: []container.Summary{
					{
						ID:     "c-z",
						Names:  []string{"/web"},
						Image:  "nginx:latest",
						State:  "running",
						Status: "Up 2 hours",
					},
					{
						ID:     "c-a",
						Labels: map[string]string{composeServiceLabel: "api"},
						Image:  "api:v1",
						State:  "exited",
						Status: "Exited (0) 5 minutes ago",
					},
				},
			}, nil
		},
	}

	remoteMock := &mockManagementClient{
		containerListFn: func(_ context.Context, opts client.ContainerListOptions) (client.ContainerListResult, error) {
			remoteAll = opts.All
			return client.ContainerListResult{
				Items: []container.Summary{
					{
						ID:     "1234567890abcdef",
						Image:  "redis:7",
						State:  "running",
						Status: "Up 1 day",
					},
				},
			}, nil
		},
	}

	mgr := NewManagerWithHosts(
		localMock,
		func(name string) (ManagementClient, bool) {
			if name == "edge-1" {
				return remoteMock, true
			}
			return nil, false
		},
		func() []string { return []string{"edge-1"} },
		ManagerOptions{},
	)

	got, err := mgr.ListManagedContainers(context.Background())
	if err != nil {
		t.Fatalf("ListManagedContainers() error = %v", err)
	}
	if !localAll || !remoteAll {
		t.Fatalf("expected ContainerListOptions{All: true} on all hosts, got local=%v remote=%v", localAll, remoteAll)
	}

	want := []ManagedContainer{
		{Host: "edge-1", ID: "1234567890abcdef", Service: "1234567890ab", Image: "redis:7", State: "running", Status: "Up 1 day"},
		{Host: "local", ID: "c-a", Service: "api", Image: "api:v1", State: "exited", Status: "Exited (0) 5 minutes ago"},
		{Host: "local", ID: "c-z", Service: "web", Image: "nginx:latest", State: "running", Status: "Up 2 hours"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListManagedContainers() mismatch:\ngot:  %+v\nwant: %+v", got, want)
	}
}

func TestContainerLifecycle(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("daemon failure")

	t.Run("success", func(t *testing.T) {
		var startedID, stoppedID, restartedID string
		var stopTimeout, restartTimeout int

		local := &mockManagementClient{
			containerStartFn: func(_ context.Context, id string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
				startedID = id
				return client.ContainerStartResult{}, nil
			},
			containerStopFn: func(_ context.Context, id string, opts client.ContainerStopOptions) (client.ContainerStopResult, error) {
				stoppedID = id
				if opts.Timeout != nil {
					stopTimeout = *opts.Timeout
				}
				return client.ContainerStopResult{}, nil
			},
			containerRestartFn: func(_ context.Context, id string, opts client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
				restartedID = id
				if opts.Timeout != nil {
					restartTimeout = *opts.Timeout
				}
				return client.ContainerRestartResult{}, nil
			},
		}

		mgr := NewManagerWithHosts(local, nil, nil, ManagerOptions{StopTimeout: 15 * time.Second})

		if err := mgr.StartContainer(ctx, localHostDisplayName, "c1"); err != nil {
			t.Fatalf("StartContainer() error = %v", err)
		}
		if err := mgr.StopContainer(ctx, "", "c2"); err != nil {
			t.Fatalf("StopContainer() error = %v", err)
		}
		if err := mgr.RestartContainer(ctx, localHostDisplayName, "c3"); err != nil {
			t.Fatalf("RestartContainer() error = %v", err)
		}

		if startedID != "c1" || stoppedID != "c2" || restartedID != "c3" {
			t.Fatalf("unexpected container IDs: start=%q stop=%q restart=%q", startedID, stoppedID, restartedID)
		}
		if stopTimeout != 15 || restartTimeout != 15 {
			t.Fatalf("unexpected timeouts: stop=%d restart=%d", stopTimeout, restartTimeout)
		}
	})

	t.Run("daemon error", func(t *testing.T) {
		local := &mockManagementClient{
			containerStartFn: func(_ context.Context, _ string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
				return client.ContainerStartResult{}, boom
			},
			containerStopFn: func(_ context.Context, _ string, _ client.ContainerStopOptions) (client.ContainerStopResult, error) {
				return client.ContainerStopResult{}, boom
			},
			containerRestartFn: func(_ context.Context, _ string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
				return client.ContainerRestartResult{}, boom
			},
		}
		mgr := NewManagerWithHosts(local, nil, nil, ManagerOptions{})

		if err := mgr.StartContainer(ctx, "local", "c1"); !errors.Is(err, boom) {
			t.Fatalf("StartContainer() err = %v, want %v", err, boom)
		}
		if err := mgr.StopContainer(ctx, "local", "c1"); !errors.Is(err, boom) {
			t.Fatalf("StopContainer() err = %v, want %v", err, boom)
		}
		if err := mgr.RestartContainer(ctx, "local", "c1"); !errors.Is(err, boom) {
			t.Fatalf("RestartContainer() err = %v, want %v", err, boom)
		}
	})

	t.Run("read-only", func(t *testing.T) {
		mgr := NewManagerWithHosts(&mockManagementClient{}, nil, nil, ManagerOptions{ReadOnly: true})

		if err := mgr.StartContainer(ctx, "local", "c1"); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("StartContainer() err = %v, want ErrReadOnly", err)
		}
		if err := mgr.StopContainer(ctx, "local", "c1"); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("StopContainer() err = %v, want ErrReadOnly", err)
		}
		if err := mgr.RestartContainer(ctx, "local", "c1"); !errors.Is(err, ErrReadOnly) {
			t.Fatalf("RestartContainer() err = %v, want ErrReadOnly", err)
		}
	})

	t.Run("unknown host", func(t *testing.T) {
		mgr := NewManagerWithHosts(&mockManagementClient{}, nil, nil, ManagerOptions{})

		for _, fn := range []func() error{
			func() error { return mgr.StartContainer(ctx, "missing", "c1") },
			func() error { return mgr.StopContainer(ctx, "missing", "c1") },
			func() error { return mgr.RestartContainer(ctx, "missing", "c1") },
		} {
			err := fn()
			if err == nil || !strings.Contains(err.Error(), "unknown docker host") {
				t.Fatalf("expected unknown docker host error, got %v", err)
			}
		}
	})
}

func TestSplitCommand(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr string
		want    []string
	}{
		{
			name:  "simple args",
			input: "ls -la /var/log",
			want:  []string{"ls", "-la", "/var/log"},
		},
		{
			name:  "single and double quotes",
			input: `sh -c 'echo "hello world"' --flag="a b"`,
			want:  []string{"sh", "-c", `echo "hello world"`, "--flag=a b"},
		},
		{
			name:  "escapes outside and inside double quotes",
			input: `echo hello\ world "a\"b\\c"`,
			want:  []string{"echo", "hello world", `a"b\c`},
		},
		{
			name:    "empty",
			input:   "   \t\n ",
			wantErr: "command must not be empty",
		},
		{
			name:    "unterminated single quote",
			input:   "echo 'hello",
			wantErr: "unterminated quote",
		},
		{
			name:    "unterminated double quote",
			input:   `echo "hello`,
			wantErr: "unterminated quote",
		},
		{
			name:    "trailing backslash",
			input:   `echo hello\`,
			wantErr: "trailing backslash",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SplitCommand(tc.input)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("SplitCommand(%q) error = %v, want substring %q", tc.input, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("SplitCommand(%q) unexpected error = %v", tc.input, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("SplitCommand(%q) = %#v, want %#v", tc.input, got, tc.want)
			}
		})
	}
}

func writeStdFrame(w io.Writer, stream stdcopy.StdType, payload []byte) error {
	var hdr [8]byte
	hdr[0] = byte(stream)
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func TestExecCommand(t *testing.T) {
	ctx := context.Background()

	t.Run("stdout stderr demux and exit code", func(t *testing.T) {
		local := &mockManagementClient{
			execCreateFn: func(_ context.Context, id string, opts client.ExecCreateOptions) (client.ExecCreateResult, error) {
				if id != "c1" || opts.TTY || !opts.AttachStdout || !opts.AttachStderr {
					t.Fatalf("unexpected ExecCreateOptions: id=%q opts=%+v", id, opts)
				}
				return client.ExecCreateResult{ID: "exec-ok"}, nil
			},
			execAttachFn: func(_ context.Context, execID string, _ client.ExecAttachOptions) (client.ExecAttachResult, error) {
				clientConn, serverConn := net.Pipe()
				go func() {
					defer serverConn.Close()
					_ = writeStdFrame(serverConn, stdcopy.Stdout, []byte("out line\n"))
					_ = writeStdFrame(serverConn, stdcopy.Stderr, []byte("err line\n"))
				}()
				return client.ExecAttachResult{
					HijackedResponse: client.NewHijackedResponse(clientConn, "application/vnd.docker.raw-stream"),
				}, nil
			},
			execInspectFn: func(_ context.Context, _ string, _ client.ExecInspectOptions) (client.ExecInspectResult, error) {
				return client.ExecInspectResult{ExitCode: 42}, nil
			},
		}

		mgr := NewManagerWithHosts(local, nil, nil, ManagerOptions{})
		res, err := mgr.ExecCommand(ctx, "local", "c1", []string{"sh", "-c", "echo out"})
		if err != nil {
			t.Fatalf("ExecCommand() error = %v", err)
		}
		if res.Stdout != "out line\n" || res.Stderr != "err line\n" || res.ExitCode != 42 || res.Truncated {
			t.Fatalf("unexpected ExecResult: %+v", res)
		}
	})

	t.Run("truncates output above 1MiB", func(t *testing.T) {
		oversized := bytes.Repeat([]byte("a"), maxExecOutputBytes+512)
		local := &mockManagementClient{
			execAttachFn: func(_ context.Context, _ string, _ client.ExecAttachOptions) (client.ExecAttachResult, error) {
				clientConn, serverConn := net.Pipe()
				go func() {
					defer serverConn.Close()
					_ = writeStdFrame(serverConn, stdcopy.Stdout, oversized)
				}()
				return client.ExecAttachResult{
					HijackedResponse: client.NewHijackedResponse(clientConn, "application/vnd.docker.raw-stream"),
				}, nil
			},
		}

		mgr := NewManagerWithHosts(local, nil, nil, ManagerOptions{})
		res, err := mgr.ExecCommand(ctx, "local", "c1", []string{"cat", "bigfile"})
		if err != nil {
			t.Fatalf("ExecCommand() error = %v", err)
		}
		if !res.Truncated {
			t.Fatalf("expected Truncated=true")
		}
		if len(res.Stdout) != maxExecOutputBytes {
			t.Fatalf("len(Stdout) = %d, want %d", len(res.Stdout), maxExecOutputBytes)
		}
	})

	t.Run("read-only", func(t *testing.T) {
		mgr := NewManagerWithHosts(&mockManagementClient{}, nil, nil, ManagerOptions{ReadOnly: true})
		_, err := mgr.ExecCommand(ctx, "local", "c1", []string{"ls"})
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("ExecCommand() err = %v, want ErrReadOnly", err)
		}
	})

	t.Run("empty command", func(t *testing.T) {
		mgr := NewManagerWithHosts(&mockManagementClient{}, nil, nil, ManagerOptions{})
		_, err := mgr.ExecCommand(ctx, "local", "c1", nil)
		if err == nil || !strings.Contains(err.Error(), "command must not be empty") {
			t.Fatalf("ExecCommand() err = %v, want empty command error", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		local := &mockManagementClient{
			execAttachFn: func(_ context.Context, _ string, _ client.ExecAttachOptions) (client.ExecAttachResult, error) {
				clientConn, serverConn := net.Pipe()
				t.Cleanup(func() { _ = serverConn.Close() })
				return client.ExecAttachResult{
					HijackedResponse: client.NewHijackedResponse(clientConn, "application/vnd.docker.raw-stream"),
				}, nil
			},
		}
		mgr := NewManagerWithHosts(local, nil, nil, ManagerOptions{ExecTimeout: 30 * time.Millisecond})
		_, err := mgr.ExecCommand(ctx, "local", "c1", []string{"sleep", "10"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ExecCommand() err = %v, want context.DeadlineExceeded", err)
		}
	})
}

func TestOpenInteractiveShell(t *testing.T) {
	ctx := context.Background()

	t.Run("streams I/O over pipe", func(t *testing.T) {
		stdinR, stdinW, err := os.Pipe()
		if err != nil {
			t.Fatalf("os.Pipe() error = %v", err)
		}
		defer stdinR.Close()

		var stdout bytes.Buffer
		local := &mockManagementClient{
			execCreateFn: func(_ context.Context, id string, opts client.ExecCreateOptions) (client.ExecCreateResult, error) {
				if id != "c1" || !opts.TTY || !opts.AttachStdin || !opts.AttachStdout || !opts.AttachStderr {
					t.Fatalf("unexpected ExecCreateOptions: %+v", opts)
				}
				if !reflect.DeepEqual(opts.Cmd, []string{"/bin/zsh"}) {
					t.Fatalf("Cmd = %v, want [/bin/zsh]", opts.Cmd)
				}
				return client.ExecCreateResult{ID: "shell-1"}, nil
			},
			execAttachFn: func(_ context.Context, _ string, opts client.ExecAttachOptions) (client.ExecAttachResult, error) {
				if !opts.TTY {
					t.Fatalf("expected TTY=true on ExecAttach")
				}
				clientConn, serverConn := net.Pipe()
				go func() {
					defer serverConn.Close()
					buf := make([]byte, 64)
					n, _ := serverConn.Read(buf)
					_, _ = serverConn.Write([]byte("echo:" + string(buf[:n])))
				}()
				return client.ExecAttachResult{
					HijackedResponse: client.NewHijackedResponse(clientConn, "application/vnd.docker.raw-stream"),
				}, nil
			},
		}

		go func() {
			_, _ = stdinW.Write([]byte("whoami\n"))
			_ = stdinW.Close()
		}()

		mgr := NewManagerWithHosts(local, nil, nil, ManagerOptions{DefaultShell: "/bin/zsh"})
		if err := mgr.OpenInteractiveShell(ctx, "local", "c1", "", stdinR, &stdout); err != nil {
			t.Fatalf("OpenInteractiveShell() error = %v", err)
		}
		if stdout.String() != "echo:whoami\n" {
			t.Fatalf("stdout = %q, want %q", stdout.String(), "echo:whoami\n")
		}
	})

	t.Run("falls back to /bin/sh when configured shell fails", func(t *testing.T) {
		var attempts []string
		local := &mockManagementClient{
			execCreateFn: func(_ context.Context, _ string, opts client.ExecCreateOptions) (client.ExecCreateResult, error) {
				attempts = append(attempts, opts.Cmd[0])
				if opts.Cmd[0] == "/bin/bash" {
					return client.ExecCreateResult{}, errors.New("executable not found")
				}
				return client.ExecCreateResult{ID: "shell-fallback"}, nil
			},
			execAttachFn: func(_ context.Context, _ string, _ client.ExecAttachOptions) (client.ExecAttachResult, error) {
				clientConn, serverConn := net.Pipe()
				go func() {
					defer serverConn.Close()
					_, _ = serverConn.Write([]byte("$ "))
				}()
				return client.ExecAttachResult{
					HijackedResponse: client.NewHijackedResponse(clientConn, "application/vnd.docker.raw-stream"),
				}, nil
			},
		}

		var stdout bytes.Buffer
		mgr := NewManagerWithHosts(local, nil, nil, ManagerOptions{DefaultShell: "/bin/bash"})
		if err := mgr.OpenInteractiveShell(ctx, "local", "c1", "", nil, &stdout); err != nil {
			t.Fatalf("OpenInteractiveShell() error = %v", err)
		}
		if !reflect.DeepEqual(attempts, []string{"/bin/bash", "/bin/sh"}) {
			t.Fatalf("attempts = %v, want [/bin/bash /bin/sh]", attempts)
		}
		if stdout.String() != "$ " {
			t.Fatalf("stdout = %q, want %q", stdout.String(), "$ ")
		}
	})

	t.Run("read-only", func(t *testing.T) {
		mgr := NewManagerWithHosts(&mockManagementClient{}, nil, nil, ManagerOptions{ReadOnly: true})
		err := mgr.OpenInteractiveShell(ctx, "local", "c1", "", nil, io.Discard)
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("OpenInteractiveShell() err = %v, want ErrReadOnly", err)
		}
	})
}
