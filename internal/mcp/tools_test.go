package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/internal/trace"
	"github.com/b92c/gowatch/pkg/metrics"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type mockDockerClient struct {
	containerInspectFn func(ctx context.Context, containerID string, options client.ContainerInspectOptions) (client.ContainerInspectResult, error)
	containerStartFn   func(ctx context.Context, containerID string, options client.ContainerStartOptions) (client.ContainerStartResult, error)
	containerStopFn    func(ctx context.Context, containerID string, options client.ContainerStopOptions) (client.ContainerStopResult, error)
	containerRestartFn func(ctx context.Context, containerID string, options client.ContainerRestartOptions) (client.ContainerRestartResult, error)
	containerUpdateFn  func(ctx context.Context, containerID string, options client.ContainerUpdateOptions) (client.ContainerUpdateResult, error)
	networkListFn      func(ctx context.Context, options client.NetworkListOptions) (client.NetworkListResult, error)
	volumeListFn       func(ctx context.Context, options client.VolumeListOptions) (client.VolumeListResult, error)
	imageListFn        func(ctx context.Context, options client.ImageListOptions) (client.ImageListResult, error)
}

func (m *mockDockerClient) ContainerList(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
	return client.ContainerListResult{}, nil
}
func (m *mockDockerClient) ContainerStart(ctx context.Context, id string, opts client.ContainerStartOptions) (client.ContainerStartResult, error) {
	if m.containerStartFn != nil {
		return m.containerStartFn(ctx, id, opts)
	}
	return client.ContainerStartResult{}, nil
}
func (m *mockDockerClient) ContainerStop(ctx context.Context, id string, opts client.ContainerStopOptions) (client.ContainerStopResult, error) {
	if m.containerStopFn != nil {
		return m.containerStopFn(ctx, id, opts)
	}
	return client.ContainerStopResult{}, nil
}
func (m *mockDockerClient) ContainerRestart(ctx context.Context, id string, opts client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
	if m.containerRestartFn != nil {
		return m.containerRestartFn(ctx, id, opts)
	}
	return client.ContainerRestartResult{}, nil
}
func (m *mockDockerClient) ContainerInspect(ctx context.Context, id string, opts client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	if m.containerInspectFn != nil {
		return m.containerInspectFn(ctx, id, opts)
	}
	return client.ContainerInspectResult{}, nil
}
func (m *mockDockerClient) ContainerUpdate(ctx context.Context, id string, opts client.ContainerUpdateOptions) (client.ContainerUpdateResult, error) {
	if m.containerUpdateFn != nil {
		return m.containerUpdateFn(ctx, id, opts)
	}
	return client.ContainerUpdateResult{}, nil
}
func (m *mockDockerClient) ExecCreate(context.Context, string, client.ExecCreateOptions) (client.ExecCreateResult, error) {
	return client.ExecCreateResult{}, nil
}
func (m *mockDockerClient) ExecAttach(context.Context, string, client.ExecAttachOptions) (client.ExecAttachResult, error) {
	return client.ExecAttachResult{}, nil
}
func (m *mockDockerClient) ExecInspect(context.Context, string, client.ExecInspectOptions) (client.ExecInspectResult, error) {
	return client.ExecInspectResult{}, nil
}
func (m *mockDockerClient) ExecResize(context.Context, string, client.ExecResizeOptions) (client.ExecResizeResult, error) {
	return client.ExecResizeResult{}, nil
}
func (m *mockDockerClient) NetworkList(ctx context.Context, opts client.NetworkListOptions) (client.NetworkListResult, error) {
	if m.networkListFn != nil {
		return m.networkListFn(ctx, opts)
	}
	return client.NetworkListResult{}, nil
}
func (m *mockDockerClient) NetworkInspect(context.Context, string, client.NetworkInspectOptions) (client.NetworkInspectResult, error) {
	return client.NetworkInspectResult{}, nil
}
func (m *mockDockerClient) VolumeList(ctx context.Context, opts client.VolumeListOptions) (client.VolumeListResult, error) {
	if m.volumeListFn != nil {
		return m.volumeListFn(ctx, opts)
	}
	return client.VolumeListResult{}, nil
}
func (m *mockDockerClient) VolumeInspect(context.Context, string, client.VolumeInspectOptions) (client.VolumeInspectResult, error) {
	return client.VolumeInspectResult{}, nil
}
func (m *mockDockerClient) ImageList(ctx context.Context, opts client.ImageListOptions) (client.ImageListResult, error) {
	if m.imageListFn != nil {
		return m.imageListFn(ctx, opts)
	}
	return client.ImageListResult{}, nil
}
func (m *mockDockerClient) ImagePull(context.Context, string, client.ImagePullOptions) (client.ImagePullResponse, error) {
	return nil, nil
}
func (m *mockDockerClient) ImageRemove(context.Context, string, client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
	return client.ImageRemoveResult{}, nil
}
func (m *mockDockerClient) ImageBuild(context.Context, io.Reader, client.ImageBuildOptions) (client.ImageBuildResult, error) {
	return client.ImageBuildResult{}, nil
}
func (m *mockDockerClient) ImageHistory(context.Context, string, ...client.ImageHistoryOption) (client.ImageHistoryResult, error) {
	return client.ImageHistoryResult{}, nil
}

type fakeLogsProvider struct {
	lines []string
}

func (f fakeLogsProvider) ContainerLogs(_ context.Context, _, _ string, _ int) ([]string, error) {
	return f.lines, nil
}

func callToolJSON[T any](t *testing.T, session *sdkmcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		t.Fatalf("CallTool(%s) error = %v", name, err)
	}
	if res.IsError {
		t.Fatalf("CallTool(%s) returned error result: %+v", name, res.Content)
	}
	if len(res.Content) == 0 {
		t.Fatalf("CallTool(%s) returned empty content", name)
	}
	tc, ok := res.Content[0].(*sdkmcp.TextContent)
	if !ok {
		t.Fatalf("CallTool(%s) returned non-text content: %T", name, res.Content[0])
	}
	var out T
	if err := json.Unmarshal([]byte(tc.Text), &out); err != nil {
		t.Fatalf("CallTool(%s) unmarshal failed: %v (raw: %s)", name, err, tc.Text)
	}
	return out
}

func richSnapshot() docker.Containers {
	return docker.Containers{
		Host: metrics.HostInfo{
			CPUCount: 8,
			MemTotal: 16 * 1024 * 1024 * 1024,
			MemFree:  10 * 1024 * 1024 * 1024,
		},
		HostStatuses: []docker.HostStatus{
			{Name: "local", Online: true},
		},
		C: []docker.Container{
			{
				ID:         "c11111111111",
				Service:    "api",
				Image:      "example/api:1.0",
				State:      "running",
				Status:     "Up 2 hours",
				CPUPercent: 20.5,
				MemUsage:   512 * 1024 * 1024,
				Labels:     map[string]string{hostLabelKey: "local", "tier": "backend"},
				Log: []string{
					"\x1b[32mINFO\x1b[0m started api",
					"\x1b[31mERROR\x1b[0m timeout calling db",
				},
			},
			{
				ID:         "c22222222222",
				Service:    "worker",
				Image:      "example/worker:1.0",
				State:      "exited",
				Status:     "Exited (137) 1 minute ago",
				CPUPercent: 0,
				MemUsage:   0,
				OOMEvents:  1,
				Labels:     map[string]string{hostLabelKey: "local", "tier": "jobs"},
				Log:        []string{"FATAL out of memory"},
			},
		},
		Alerts: []alert.Alert{
			{
				ID:          "alert-1",
				ContainerID: "c11111111111",
				ServiceName: "api",
				RuleID:      "HIGH_CPU",
				Message:     "high cpu",
				Severity:    alert.SeverityWarning,
				Status:      alert.StatusFiring,
				FiredAt:     time.Now().UTC(),
				Value:       88.0,
			},
			{
				ID:          "alert-2",
				ContainerID: "c22222222222",
				ServiceName: "worker",
				RuleID:      "OOM_KILLED",
				Message:     "oom",
				Severity:    alert.SeverityCritical,
				Status:      alert.StatusResolved,
				FiredAt:     time.Now().UTC().Add(-time.Minute),
				Value:       1,
			},
		},
		Traces: []trace.Trace{
			{
				TraceID:   "tr-err-1",
				StartTime: time.Now().UTC(),
				Duration:  25 * time.Millisecond,
				HasError:  true,
				Spans: []*trace.Span{
					{
						TraceID:       "tr-err-1",
						SpanID:        "sp-1",
						ServiceName:   "api",
						OperationName: "GET /orders",
						StatusCode:    "ERROR",
						StartTime:     time.Now().UTC(),
						Duration:      25 * time.Millisecond,
					},
				},
			},
			{
				TraceID:   "tr-ok-2",
				StartTime: time.Now().UTC(),
				Duration:  5 * time.Millisecond,
				HasError:  false,
				Spans: []*trace.Span{
					{
						TraceID:       "tr-ok-2",
						SpanID:        "sp-2",
						ServiceName:   "worker",
						OperationName: "process",
						StatusCode:    "OK",
						StartTime:     time.Now().UTC(),
						Duration:      5 * time.Millisecond,
					},
				},
			},
		},
	}
}

func TestReadOnlyToolsAndSecurityDefaults(t *testing.T) {
	secretEnvVal := "SUPER_SECRET_PASSWORD_XYZ"
	mock := &mockDockerClient{
		containerInspectFn: func(_ context.Context, id string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
			return client.ContainerInspectResult{
				Container: container.InspectResponse{
					ID:    id,
					Name:  "/api",
					State: &container.State{Status: container.StateRunning},
					Config: &container.Config{
						Image: "example/api:1.0",
						Env:   []string{"DB_PASSWORD=" + secretEnvVal, "PORT=8080"},
					},
				},
			}, nil
		},
		networkListFn: func(_ context.Context, _ client.NetworkListOptions) (client.NetworkListResult, error) {
			return client.NetworkListResult{
				Items: []network.Summary{
					{
						Network: network.Network{
							ID:     "net-1234567890",
							Name:   "backend",
							Driver: "bridge",
							Scope:  "local",
							IPAM: network.IPAM{
								Config: []network.IPAMConfig{
									{Subnet: netip.MustParsePrefix("172.20.0.0/16")},
								},
							},
						},
					},
				},
			}, nil
		},
		volumeListFn: func(_ context.Context, _ client.VolumeListOptions) (client.VolumeListResult, error) {
			return client.VolumeListResult{
				Items: []volume.Volume{
					{
						Name:       "pgdata",
						Driver:     "local",
						Mountpoint: "/var/lib/docker/volumes/pgdata/_data",
					},
				},
			}, nil
		},
		imageListFn: func(_ context.Context, _ client.ImageListOptions) (client.ImageListResult, error) {
			return client.ImageListResult{
				Items: []image.Summary{
					{
						ID:       "sha256:111111111111",
						RepoTags: []string{"example/api:1.0"},
						Size:     42 * 1024 * 1024,
					},
					{
						ID:       "sha256:222222222222",
						RepoTags: []string{"<none>:<none>"},
						Size:     10 * 1024 * 1024,
					},
				},
			}, nil
		},
	}

	mgr := docker.NewManagerWithHosts(mock, nil, nil, docker.ManagerOptions{ReadOnly: true})
	srv, err := NewServer(Options{
		Version:        "test",
		ReadOnly:       true,
		AllowMutations: false,
	}, SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
		return richSnapshot(), nil
	}), mgr)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	session := connectInMemory(t, srv)
	ctx := context.Background()

	// Security default: only the 12 read-only tools are registered.
	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	gotNames := make([]string, 0, len(toolsRes.Tools))
	for _, tool := range toolsRes.Tools {
		gotNames = append(gotNames, tool.Name)
	}
	slices.Sort(gotNames)
	wantReadTools := []string{
		"get_alerts",
		"get_audit_log",
		"get_container_logs",
		"get_system_resources",
		"get_trace",
		"inspect_container",
		"list_containers",
		"list_hosts",
		"list_images",
		"list_networks",
		"list_traces",
		"list_volumes",
	}
	if !reflect.DeepEqual(gotNames, wantReadTools) {
		t.Fatalf("ListTools() = %v, want %v", gotNames, wantReadTools)
	}

	// Ensure disallowed / mutation tools are absent.
	for _, forbidden := range []string{
		"start_container", "stop_container", "restart_container", "update_container_resources",
		"exec", "image_build", "image_remove",
	} {
		if slices.Contains(gotNames, forbidden) {
			t.Fatalf("forbidden tool %q exposed in read-only mode", forbidden)
		}
	}

	// 1. list_hosts
	hosts := callToolJSON[listHostsOutput](t, session, "list_hosts", nil)
	if len(hosts.Hosts) != 1 || hosts.Hosts[0].Name != "local" {
		t.Fatalf("list_hosts = %+v", hosts)
	}

	// 2. list_containers with filters
	allContainers := callToolJSON[listContainersOutput](t, session, "list_containers", nil)
	if allContainers.Count != 2 {
		t.Fatalf("list_containers count = %d, want 2", allContainers.Count)
	}
	filteredContainers := callToolJSON[listContainersOutput](t, session, "list_containers", map[string]any{
		"host":        "local",
		"status":      "running",
		"search":      "api",
		"label_key":   "tier",
		"label_value": "backend",
	})
	if filteredContainers.Count != 1 || filteredContainers.Containers[0].Service != "api" {
		t.Fatalf("filtered list_containers = %+v", filteredContainers)
	}

	// 3. get_container_logs (snapshot fallback, ANSI stripped, level + search)
	logs := callToolJSON[getContainerLogsOutput](t, session, "get_container_logs", map[string]any{
		"container_id": "c11111111111",
		"level":        "error",
		"search":       "timeout",
	})
	if len(logs.Lines) != 1 || strings.Contains(logs.Lines[0], "\x1b[") || !strings.Contains(logs.Lines[0], "timeout calling db") {
		t.Fatalf("get_container_logs = %+v", logs)
	}

	// 4. inspect_container redacts env values
	inspRes, err := session.CallTool(ctx, &sdkmcp.CallToolParams{
		Name:      "inspect_container",
		Arguments: map[string]any{"container_id": "c11111111111"},
	})
	if err != nil || inspRes.IsError {
		t.Fatalf("inspect_container failed: res=%+v err=%v", inspRes, err)
	}
	inspText := inspRes.Content[0].(*sdkmcp.TextContent).Text
	if strings.Contains(inspText, secretEnvVal) {
		t.Fatalf("inspect_container leaked secret env value: %s", inspText)
	}
	var insp SafeContainerInspect
	if err := json.Unmarshal([]byte(inspText), &insp); err != nil {
		t.Fatalf("inspect_container invalid JSON: %v", err)
	}
	if !reflect.DeepEqual(insp.EnvKeys, []string{"DB_PASSWORD", "PORT"}) {
		t.Fatalf("inspect_container EnvKeys = %v, want [DB_PASSWORD PORT]", insp.EnvKeys)
	}

	// 5. get_alerts
	alerts := callToolJSON[getAlertsOutput](t, session, "get_alerts", map[string]any{
		"status":   "firing",
		"severity": "warn",
		"host":     "local",
	})
	if alerts.Count != 1 || alerts.Alerts[0].ID != "alert-1" {
		t.Fatalf("get_alerts = %+v", alerts)
	}

	// 6. get_system_resources
	sysRes := callToolJSON[systemResourcesOutput](t, session, "get_system_resources", nil)
	if sysRes.TotalContainers != 2 || sysRes.RunningContainers != 1 || sysRes.Host.CPUCount != 8 {
		t.Fatalf("get_system_resources = %+v", sysRes)
	}

	// 7. list_traces
	traces := callToolJSON[listTracesOutput](t, session, "list_traces", map[string]any{
		"service":   "api",
		"has_error": true,
	})
	if traces.Count != 1 || traces.Traces[0].TraceID != "tr-err-1" {
		t.Fatalf("list_traces = %+v", traces)
	}

	// 8. get_trace
	tr := callToolJSON[trace.Trace](t, session, "get_trace", map[string]any{"trace_id": "tr-err-1"})
	if tr.TraceID != "tr-err-1" || !tr.HasError {
		t.Fatalf("get_trace = %+v", tr)
	}

	// 9. list_networks
	nets := callToolJSON[listNetworksOutput](t, session, "list_networks", map[string]any{"host": "local"})
	if nets.Count != 1 || nets.Networks[0].Name != "backend" {
		t.Fatalf("list_networks = %+v", nets)
	}

	// 10. list_volumes
	vols := callToolJSON[listVolumesOutput](t, session, "list_volumes", map[string]any{"host": "local"})
	if vols.Count != 1 || vols.Volumes[0].Name != "pgdata" {
		t.Fatalf("list_volumes = %+v", vols)
	}
	if vols.Volumes[0].Labels == nil || vols.Volumes[0].Options == nil {
		t.Fatalf("expected non-nil Labels and Options maps on volume, got %+v", vols.Volumes[0])
	}

	// 11. list_images
	imgs := callToolJSON[listImagesOutput](t, session, "list_images", map[string]any{"dangling_only": true})
	if imgs.Count != 1 || !imgs.Images[0].Dangling {
		t.Fatalf("list_images(dangling_only) = %+v", imgs)
	}

	// 12. get_audit_log
	auditOut := callToolJSON[getAuditLogOutput](t, session, "get_audit_log", map[string]any{"limit": 10})
	if auditOut.Count == 0 {
		t.Fatalf("expected audit log entries from prior tool calls")
	}
}

func TestGetContainerLogsWithProviderAndTruncation(t *testing.T) {
	srv, err := NewServer(
		Options{
			Version:          "test",
			ReadOnly:         true,
			MaxResponseBytes: 24,
		},
		SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
			return docker.Containers{}, nil
		}),
		nil,
		WithLogsProvider(fakeLogsProvider{
			lines: []string{
				"\x1b[33mWARN\x1b[0m first message",
				"second message that exceeds byte cap",
			},
		}),
	)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	session := connectInMemory(t, srv)
	out := callToolJSON[getContainerLogsOutput](t, session, "get_container_logs", map[string]any{
		"container_id": "c1",
	})
	if !out.Truncated {
		t.Fatalf("expected truncated=true, got %+v", out)
	}
	if len(out.Lines) == 0 || strings.Contains(out.Lines[0], "\x1b[") {
		t.Fatalf("expected sanitized truncated line, got %+v", out.Lines)
	}
}

func TestAllowMutationsExposesToolsAndInvalidatesCache(t *testing.T) {
	var watchCalls atomic.Int32
	var started, stopped, restarted, updated atomic.Int32

	mock := &mockDockerClient{
		containerStartFn: func(_ context.Context, _ string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
			started.Add(1)
			return client.ContainerStartResult{}, nil
		},
		containerStopFn: func(_ context.Context, _ string, _ client.ContainerStopOptions) (client.ContainerStopResult, error) {
			stopped.Add(1)
			return client.ContainerStopResult{}, nil
		},
		containerRestartFn: func(_ context.Context, _ string, _ client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
			restarted.Add(1)
			return client.ContainerRestartResult{}, nil
		},
		containerUpdateFn: func(_ context.Context, _ string, _ client.ContainerUpdateOptions) (client.ContainerUpdateResult, error) {
			updated.Add(1)
			return client.ContainerUpdateResult{}, nil
		},
	}

	mgr := docker.NewManagerWithHosts(mock, nil, nil, docker.ManagerOptions{ReadOnly: false})
	srv, err := NewServer(Options{
		Version:        "test",
		ReadOnly:       false,
		AllowMutations: true,
		CacheTTL:       time.Minute,
	}, SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
		watchCalls.Add(1)
		return richSnapshot(), nil
	}), mgr)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	session := connectInMemory(t, srv)
	ctx := context.Background()

	// Prime cache.
	_ = callToolJSON[listHostsOutput](t, session, "list_hosts", nil)
	if watchCalls.Load() != 1 {
		t.Fatalf("expected 1 watch call, got %d", watchCalls.Load())
	}

	toolsRes, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(toolsRes.Tools) != 16 {
		t.Fatalf("expected 16 tools (12 read + 4 mutation), got %d", len(toolsRes.Tools))
	}

	for _, tc := range []struct {
		args   map[string]any
		name   string
		status string
	}{
		{name: "start_container", status: "started", args: map[string]any{"container_id": "c1"}},
		{name: "stop_container", status: "stopped", args: map[string]any{"container_id": "c1"}},
		{name: "restart_container", status: "restarted", args: map[string]any{"container_id": "c1"}},
		{name: "update_container_resources", status: "updated", args: map[string]any{"container_id": "c1", "cpus": 1.0, "memory_mb": 256}},
	} {
		out := callToolJSON[actionOutput](t, session, tc.name, tc.args)
		if out.Action != tc.name || out.Status != tc.status || out.Host != "local" {
			t.Fatalf("%s returned %+v", tc.name, out)
		}
	}

	if started.Load() != 1 || stopped.Load() != 1 || restarted.Load() != 1 || updated.Load() != 1 {
		t.Fatalf("unexpected mutation counts: start=%d stop=%d restart=%d update=%d",
			started.Load(), stopped.Load(), restarted.Load(), updated.Load())
	}

	// Cache should have been invalidated by mutation calls.
	_ = callToolJSON[listHostsOutput](t, session, "list_hosts", nil)
	if watchCalls.Load() != 2 {
		t.Fatalf("expected cache invalidation to trigger second Watch call, got %d", watchCalls.Load())
	}

	// Audit log should contain recorded tool calls.
	entries := audit.Global().Entries()
	found := false
	for _, e := range entries {
		if e.Action == "mcp_tool_call" && strings.Contains(e.Detail, "restart_container") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected audit entry for restart_container")
	}
}

func TestRuntimeReadOnlyGuardDeniesMutations(t *testing.T) {
	mgr := docker.NewManagerWithHosts(&mockDockerClient{}, nil, nil, docker.ManagerOptions{ReadOnly: true})
	srv, err := NewServer(Options{
		Version:        "test",
		ReadOnly:       true,
		AllowMutations: false,
	}, SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
		return richSnapshot(), nil
	}), mgr)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	ctx := context.Background()
	if _, _, err := srv.handleStartContainer(ctx, nil, containerActionInput{ContainerID: "c1"}); err == nil {
		t.Fatalf("expected handleStartContainer to deny in read-only mode")
	}
	if _, _, err := srv.handleStopContainer(ctx, nil, containerActionInput{ContainerID: "c1"}); err == nil {
		t.Fatalf("expected handleStopContainer to deny in read-only mode")
	}
	if _, _, err := srv.handleRestartContainer(ctx, nil, containerActionInput{ContainerID: "c1"}); err == nil {
		t.Fatalf("expected handleRestartContainer to deny in read-only mode")
	}
	if _, _, err := srv.handleUpdateContainerResources(ctx, nil, updateResourcesInput{ContainerID: "c1", MemoryMB: 128}); err == nil {
		t.Fatalf("expected handleUpdateContainerResources to deny in read-only mode")
	}

	deniedFound := false
	for _, e := range audit.Global().Entries() {
		if e.Action == "mcp_tool_denied" && strings.Contains(e.Detail, "start_container") {
			deniedFound = true
			break
		}
	}
	if !deniedFound {
		t.Fatalf("expected mcp_tool_denied audit entry")
	}
}

func TestReadToolsHandleNilMapsAndEmptySlices(t *testing.T) {
	mock := &mockDockerClient{
		containerInspectFn: func(_ context.Context, id string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
			return client.ContainerInspectResult{
				Container: container.InspectResponse{ID: id, Name: "/bare"},
			}, nil
		},
		networkListFn: func(_ context.Context, _ client.NetworkListOptions) (client.NetworkListResult, error) {
			return client.NetworkListResult{
				Items: []network.Summary{
					{Network: network.Network{ID: "net-empty", Name: "none", Driver: "null", Scope: "local"}},
				},
			}, nil
		},
		volumeListFn: func(_ context.Context, _ client.VolumeListOptions) (client.VolumeListResult, error) {
			return client.VolumeListResult{
				Items: []volume.Volume{
					{Name: "vol-nil-maps", Driver: "local"},
				},
			}, nil
		},
		imageListFn: func(_ context.Context, _ client.ImageListOptions) (client.ImageListResult, error) {
			return client.ImageListResult{
				Items: []image.Summary{
					{ID: "sha256:untagged", RepoTags: nil},
				},
			}, nil
		},
	}

	mgr := docker.NewManagerWithHosts(mock, nil, nil, docker.ManagerOptions{ReadOnly: true})
	srv, err := NewServer(Options{
		Version:  "test",
		ReadOnly: true,
	}, SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
		return docker.Containers{
			C: []docker.Container{
				{ID: "c-bare", Service: "bare", State: "running"},
			},
			Traces: []trace.Trace{
				{TraceID: "tr-nil-spans", Spans: nil},
			},
		}, nil
	}), mgr)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	session := connectInMemory(t, srv)

	_ = callToolJSON[listHostsOutput](t, session, "list_hosts", nil)
	_ = callToolJSON[listContainersOutput](t, session, "list_containers", nil)
	logs := callToolJSON[getContainerLogsOutput](t, session, "get_container_logs", map[string]any{"container_id": "c-bare"})
	if logs.Lines == nil {
		t.Fatalf("expected non-nil Lines slice")
	}
	_ = callToolJSON[SafeContainerInspect](t, session, "inspect_container", map[string]any{"container_id": "c-bare"})
	_ = callToolJSON[getAlertsOutput](t, session, "get_alerts", nil)
	_ = callToolJSON[systemResourcesOutput](t, session, "get_system_resources", nil)
	traces := callToolJSON[listTracesOutput](t, session, "list_traces", nil)
	if len(traces.Traces) != 1 || traces.Traces[0].Spans == nil {
		t.Fatalf("expected non-nil Spans slice in list_traces, got %+v", traces)
	}
	tr := callToolJSON[trace.Trace](t, session, "get_trace", map[string]any{"trace_id": "tr-nil-spans"})
	if tr.Spans == nil {
		t.Fatalf("expected non-nil Spans slice in get_trace")
	}
	nets := callToolJSON[listNetworksOutput](t, session, "list_networks", nil)
	if len(nets.Networks) != 1 || nets.Networks[0].Subnets == nil || nets.Networks[0].Gateways == nil || nets.Networks[0].Containers == nil {
		t.Fatalf("expected non-nil slices on network, got %+v", nets.Networks)
	}
	vols := callToolJSON[listVolumesOutput](t, session, "list_volumes", nil)
	if len(vols.Volumes) != 1 || vols.Volumes[0].Labels == nil || vols.Volumes[0].Options == nil {
		t.Fatalf("expected non-nil maps on volume, got %+v", vols.Volumes)
	}
	imgs := callToolJSON[listImagesOutput](t, session, "list_images", nil)
	if len(imgs.Images) != 1 || imgs.Images[0].RepoTags == nil {
		t.Fatalf("expected non-nil RepoTags slice on image, got %+v", imgs.Images)
	}
	_ = callToolJSON[getAuditLogOutput](t, session, "get_audit_log", nil)
}
