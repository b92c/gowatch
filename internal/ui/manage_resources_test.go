package ui

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/docker"
	"github.com/gdamore/tcell/v2"
)

type mockResourcesUIManager struct {
	inspectNetworks map[string]docker.NetworkInfo
	inspectVolumes  map[string]docker.VolumeInfo
	networks        []docker.NetworkInfo
	volumes         []docker.VolumeInfo
	listNetCalls    int
	listVolCalls    int
}

func (m *mockResourcesUIManager) ReadOnly() bool       { return false }
func (m *mockResourcesUIManager) ConfirmActions() bool { return false }
func (m *mockResourcesUIManager) DefaultShell() string { return "/bin/sh" }

func (m *mockResourcesUIManager) ListManagedContainers(context.Context) ([]docker.ManagedContainer, error) {
	return nil, nil
}
func (m *mockResourcesUIManager) StartContainer(context.Context, string, string) error   { return nil }
func (m *mockResourcesUIManager) StopContainer(context.Context, string, string) error    { return nil }
func (m *mockResourcesUIManager) RestartContainer(context.Context, string, string) error { return nil }
func (m *mockResourcesUIManager) ExecCommand(context.Context, string, string, []string) (docker.ExecResult, error) {
	return docker.ExecResult{}, nil
}
func (m *mockResourcesUIManager) OpenInteractiveShell(context.Context, string, string, string, *os.File, io.Writer) error {
	return nil
}
func (m *mockResourcesUIManager) InspectContainerResources(context.Context, string, string) (docker.ContainerLimits, error) {
	return docker.ContainerLimits{}, nil
}
func (m *mockResourcesUIManager) UpdateContainerResources(context.Context, string, string, docker.ContainerLimits) error {
	return nil
}

func (m *mockResourcesUIManager) ListNetworks(context.Context) ([]docker.NetworkInfo, error) {
	m.listNetCalls++
	return append([]docker.NetworkInfo(nil), m.networks...), nil
}

func (m *mockResourcesUIManager) InspectNetwork(_ context.Context, _ string, networkID string) (docker.NetworkInfo, error) {
	if net, ok := m.inspectNetworks[networkID]; ok {
		return net, nil
	}
	for _, n := range m.networks {
		if n.ID == networkID || n.Name == networkID {
			return n, nil
		}
	}
	return docker.NetworkInfo{}, nil
}

func (m *mockResourcesUIManager) ListVolumes(context.Context) ([]docker.VolumeInfo, error) {
	m.listVolCalls++
	return append([]docker.VolumeInfo(nil), m.volumes...), nil
}

func (m *mockResourcesUIManager) InspectVolume(_ context.Context, _ string, name string) (docker.VolumeInfo, error) {
	if vol, ok := m.inspectVolumes[name]; ok {
		return vol, nil
	}
	for _, v := range m.volumes {
		if v.Name == name {
			return v, nil
		}
	}
	return docker.VolumeInfo{}, nil
}

func (m *mockResourcesUIManager) ListImages(context.Context) ([]docker.ImageInfo, error) {
	return nil, nil
}
func (m *mockResourcesUIManager) ImageLayers(context.Context, string, string) ([]docker.ImageLayer, error) {
	return nil, nil
}
func (m *mockResourcesUIManager) PullImage(context.Context, string, string, func(string)) error {
	return nil
}
func (m *mockResourcesUIManager) BuildImage(context.Context, string, docker.ImageBuildRequest, func(string)) error {
	return nil
}
func (m *mockResourcesUIManager) RemoveImage(context.Context, string, string, bool) ([]string, error) {
	return nil, nil
}

func newTestResourcesDashboard(t *testing.T, mgr ContainerManager) (*Dashboard, func(func() bool)) {
	t.Helper()
	d := newTestDashboard(t, Options{Manager: mgr})
	uiCh := make(chan func(), 64)
	d.queueUpdate = func(fn func()) {
		uiCh <- fn
	}
	waitUntil := func(cond func() bool) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for !cond() {
			select {
			case fn := <-uiCh:
				fn()
			case <-deadline:
				t.Fatal("timed out waiting for UI update condition")
			}
		}
	}
	return d, waitUntil
}

func TestResourcesModalOpenCloseCtrlVAndEsc(t *testing.T) {
	mgr := &mockResourcesUIManager{
		networks: []docker.NetworkInfo{
			{ID: "net-1", Name: "app_net", Driver: "bridge", Scope: "local", Subnets: []string{"172.20.0.0/16"}},
		},
	}
	d, waitUntil := newTestResourcesDashboard(t, mgr)

	if res := d.handleInput(tcell.NewEventKey(tcell.KeyCtrlV, 0, tcell.ModNone)); res != nil {
		t.Fatalf("Ctrl+V should be consumed, got %v", res)
	}
	if !d.showingResourcesModal {
		t.Fatal("expected showingResourcesModal to be true after Ctrl+V")
	}
	if front, _ := d.pages.GetFrontPage(); front != resourcesModalPage {
		t.Fatalf("front page = %q, want %q", front, resourcesModalPage)
	}
	if d.app.GetFocus() != d.resourcesTable {
		t.Fatal("expected focus on resourcesTable")
	}

	waitUntil(func() bool {
		return d.resourcesTable.GetRowCount() == 2 && d.resourcesTable.GetCell(1, 1).Text == "app_net"
	})

	if res := d.handleInput(tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)); res != nil {
		t.Fatalf("Esc should be consumed, got %v", res)
	}
	if d.showingResourcesModal {
		t.Fatal("expected showingResourcesModal to be false after Esc")
	}
	if front, _ := d.pages.GetFrontPage(); front != "dashboard" {
		t.Fatalf("front page = %q, want dashboard", front)
	}
	if d.app.GetFocus() != d.mainPanel() {
		t.Fatal("expected focus restored to mainPanel")
	}
}

func TestResourcesModalTabAndNumberSwitching(t *testing.T) {
	mgr := &mockResourcesUIManager{
		networks: []docker.NetworkInfo{
			{Host: "prod-1", ID: "net-1", Name: "frontend", Driver: "bridge", Scope: "local", Subnets: []string{"10.0.0.0/24"}, Attachable: true},
		},
		volumes: []docker.VolumeInfo{
			{Host: "prod-1", Name: "pg_data", Driver: "local", Scope: "local", SizeBytes: 2048, Mountpoint: "/var/lib/docker/volumes/pg_data/_data"},
		},
	}
	d, waitUntil := newTestResourcesDashboard(t, mgr)

	d.handleInput(tcell.NewEventKey(tcell.KeyCtrlV, 0, tcell.ModNone))
	waitUntil(func() bool {
		return d.resourcesTable.GetRowCount() == 2 && d.resourcesTable.GetCell(1, 1).Text == "frontend"
	})

	if got := d.resourcesTable.GetTitle(); !strings.Contains(got, "[Networks]") {
		t.Fatalf("title = %q, want [Networks]", got)
	}
	if got := d.resourcesTable.GetCell(0, 4).Text; got != "Subnets" {
		t.Fatalf("col 4 header = %q, want Subnets", got)
	}

	// Tab switches to Volumes.
	if res := d.handleInput(tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)); res != nil {
		t.Fatalf("Tab should be consumed, got %v", res)
	}
	if d.resourcesTab != resourcesTabVolumes {
		t.Fatalf("resourcesTab = %d, want %d", d.resourcesTab, resourcesTabVolumes)
	}
	if got := d.resourcesTable.GetTitle(); !strings.Contains(got, "[Volumes]") {
		t.Fatalf("title = %q, want [Volumes]", got)
	}
	if got := d.resourcesTable.GetCell(0, 4).Text; got != "Size" {
		t.Fatalf("col 4 header = %q, want Size", got)
	}
	if got := d.resourcesTable.GetCell(1, 1).Text; got != "pg_data" {
		t.Fatalf("row 1 name = %q, want pg_data", got)
	}

	// '1' switches back to Networks.
	if res := d.handleInput(tcell.NewEventKey(tcell.KeyRune, '1', tcell.ModNone)); res != nil {
		t.Fatalf("'1' should be consumed, got %v", res)
	}
	if d.resourcesTab != resourcesTabNetworks {
		t.Fatalf("resourcesTab = %d, want %d", d.resourcesTab, resourcesTabNetworks)
	}
	if got := d.resourcesTable.GetCell(1, 1).Text; got != "frontend" {
		t.Fatalf("row 1 name = %q, want frontend", got)
	}

	// '2' switches to Volumes.
	if res := d.handleInput(tcell.NewEventKey(tcell.KeyRune, '2', tcell.ModNone)); res != nil {
		t.Fatalf("'2' should be consumed, got %v", res)
	}
	if d.resourcesTab != resourcesTabVolumes {
		t.Fatalf("resourcesTab = %d, want %d", d.resourcesTab, resourcesTabVolumes)
	}
}

func TestResourcesModalInspectNetworkAndVolumeDetails(t *testing.T) {
	mgr := &mockResourcesUIManager{
		networks: []docker.NetworkInfo{
			{ID: "net-abc", Name: "backend", Driver: "overlay", Scope: "swarm", Subnets: []string{"10.10.0.0/24"}},
		},
		inspectNetworks: map[string]docker.NetworkInfo{
			"net-abc": {
				ID:       "net-abc",
				Name:     "backend",
				Driver:   "overlay",
				Scope:    "swarm",
				Subnets:  []string{"10.10.0.0/24"},
				Gateways: []string{"10.10.0.1"},
				Internal: true,
				Containers: []docker.NetworkContainerEndpoint{
					{
						ID:          "c1",
						Name:        "api-server",
						IPv4Address: "10.10.0.5/24",
						IPv6Address: "fd00::5/64",
						MacAddress:  "02:42:0a:0a:00:05",
					},
				},
			},
		},
		volumes: []docker.VolumeInfo{
			{Name: "redis_data", Driver: "local", Scope: "local"},
		},
		inspectVolumes: map[string]docker.VolumeInfo{
			"redis_data": {
				Name:       "redis_data",
				Driver:     "local",
				Scope:      "local",
				Mountpoint: "/var/lib/docker/volumes/redis_data/_data",
				CreatedAt:  "2026-01-15T10:00:00Z",
				SizeBytes:  4096,
				RefCount:   2,
				Labels:     map[string]string{"env": "prod", "tier": "cache"},
				Options:    map[string]string{"type": "tmpfs", "device": "tmpfs"},
			},
		},
	}

	d, waitUntil := newTestResourcesDashboard(t, mgr)
	d.handleInput(tcell.NewEventKey(tcell.KeyCtrlV, 0, tcell.ModNone))

	waitUntil(func() bool {
		txt := d.resourcesDetail.GetText(true)
		return strings.Contains(txt, "api-server") &&
			strings.Contains(txt, "10.10.0.5/24") &&
			strings.Contains(txt, "fd00::5/64") &&
			strings.Contains(txt, "02:42:0a:0a:00:05")
	})

	// Switch to Volumes tab and verify InspectVolume details.
	d.handleInput(tcell.NewEventKey(tcell.KeyRune, '2', tcell.ModNone))
	waitUntil(func() bool {
		txt := d.resourcesDetail.GetText(true)
		return strings.Contains(txt, "/var/lib/docker/volumes/redis_data/_data") &&
			strings.Contains(txt, "env=prod") &&
			strings.Contains(txt, "tier=cache") &&
			strings.Contains(txt, "type=tmpfs")
	})
}
