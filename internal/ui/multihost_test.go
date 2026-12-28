package ui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/docker"
	"github.com/gdamore/tcell/v2"
)

func TestMultiHostHeaderRendering(t *testing.T) {
	t.Run("single-host mode keeps plain Docker Services title", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		d.Update(sampleContainers())

		if got := d.servicesTable.GetTitle(); got != " Docker Services " {
			t.Fatalf("title = %q, want %q", got, " Docker Services ")
		}
	})

	t.Run("multi-host mode renders per-host status with theme colors", func(t *testing.T) {
		for _, theme := range []Theme{darkTheme(), nordTheme()} {
			d := newTestDashboard(t, Options{Theme: &theme})
			c := sampleContainers()
			c.HostStatuses = []docker.HostStatus{
				{Name: "local", Online: false, Error: "dial unix: refused"},
				{Name: "vps", Online: true},
			}

			d.Update(c)
			shot := drawDashboard(t, d, 160, 40)

			if _, _, ok := shot.find("Docker Services | local: offline | vps: online"); !ok {
				t.Fatalf("multi-host header not rendered:\n%s", shot.text())
			}
			if fg, _ := shot.colorsOnRowOf(t, "Docker Services |", "local:"); fg != theme.Text {
				t.Errorf("local: color = %v, want Text %v", fg, theme.Text)
			}
			if fg, _ := shot.colorsOnRowOf(t, "Docker Services |", "offline"); fg != theme.StatusError {
				t.Errorf("offline color = %v, want StatusError %v", fg, theme.StatusError)
			}
			if fg, _ := shot.colorsOnRowOf(t, "Docker Services |", "| vps:"); fg != theme.Muted {
				t.Errorf("separator color = %v, want Muted %v", fg, theme.Muted)
			}
			if fg, _ := shot.colorsOnRowOf(t, "Docker Services |", "online"); fg != theme.StatusOK {
				t.Errorf("online color = %v, want StatusOK %v", fg, theme.StatusOK)
			}
		}
	})

	t.Run("escapes tview tags and control chars in host names", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		c := sampleContainers()
		c.HostStatuses = []docker.HostStatus{
			{Name: "edge[red]\n1", Online: true},
		}

		d.Update(c)
		shot := drawDashboard(t, d, 160, 40)

		if _, _, ok := shot.find("edge[red] 1: online"); !ok {
			t.Fatalf("sanitized host name missing from header:\n%s", shot.text())
		}
		if fg, _ := shot.colorsOnRowOf(t, "Docker Services |", "[red]"); fg != d.theme.Text {
			t.Errorf("escaped tag foreground = %v, want Text %v", fg, d.theme.Text)
		}
	})
}

func TestMultiHostResourcesPanelRendering(t *testing.T) {
	d := newTestDashboard(t, Options{})
	c := sampleContainers()
	longErr := "[red]ssh failed[-]\n" + strings.Repeat("x", 200)
	c.HostStatuses = []docker.HostStatus{
		{Name: "local", Online: false, Error: longErr},
		{Name: "vps", Online: true},
	}

	d.Update(c)
	shot := drawDashboard(t, d, 200, 40)
	txt := shot.text()

	if !strings.Contains(txt, "Hosts: local: offline | vps: online") {
		t.Fatalf("resources panel missing Hosts line:\n%s", txt)
	}
	if !strings.Contains(txt, "local offline: [red]ssh failed[-] ") {
		t.Fatalf("resources panel missing sanitized offline error line:\n%s", txt)
	}
	if fg, _ := shot.colorsOnRowOf(t, "local offline:", "[red]ssh"); fg != d.theme.Muted {
		t.Errorf("resources offline error color = %v, want Muted %v", fg, d.theme.Muted)
	}
	// Truncated to 160 runes (plus "..."), so not all 200 'x' characters appear.
	if strings.Contains(txt, strings.Repeat("x", 165)) {
		t.Errorf("resources offline error was not truncated:\n%s", txt)
	}
}

func TestPartialHostFailureStatusNotification(t *testing.T) {
	t.Run("single offline host notifies once without double-escaping and clears on recovery", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		d.messageDelay = time.Hour

		var mu sync.Mutex
		var msgs []string
		done := make(chan struct{}, 8)
		d.queueUpdate = func(fn func()) {
			fn()
			mu.Lock()
			msgs = append(msgs, d.helpBar.GetText(true))
			mu.Unlock()
			done <- struct{}{}
		}

		c := sampleContainers()
		c.HostStatuses = []docker.HostStatus{
			{Name: "local", Online: false, Error: "[red]dial refused[-]"},
			{Name: "vps", Online: true},
		}
		d.Update(c)

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for partial failure status notification")
		}

		shot := drawDashboard(t, d, 160, 40)
		want := "Host offline (local): [red]dial refused[-]"
		if _, _, ok := shot.find(want); !ok {
			t.Fatalf("helpBar missing %q:\n%s", want, shot.text())
		}
		if fg, _ := shot.colorsOnRowOf(t, "Host offline (local):", "[red]dial"); fg != d.theme.StatusError {
			t.Errorf("status error color = %v, want StatusError %v", fg, d.theme.StatusError)
		}

		// Duplicate tick with same failing signature must not re-notify.
		d.Update(c)
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		count := len(msgs)
		mu.Unlock()
		if count != 1 {
			t.Fatalf("expected 1 notification for repeated failure, got %d", count)
		}

		// Recovery clears lastHostFailureKey so a later failure notifies again.
		c.HostStatuses = []docker.HostStatus{
			{Name: "local", Online: true},
			{Name: "vps", Online: true},
		}
		d.Update(c)
		d.messageMu.Lock()
		keyAfterRecovery := d.lastHostFailureKey
		d.messageMu.Unlock()
		if keyAfterRecovery != "" {
			t.Fatalf("lastHostFailureKey = %q after recovery, want empty", keyAfterRecovery)
		}

		c.HostStatuses[0] = docker.HostStatus{Name: "local", Online: false, Error: "timeout"}
		d.Update(c)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for re-failure notification")
		}
	})

	t.Run("multiple offline hosts show partial host failure summary", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		d.messageDelay = time.Hour
		done := make(chan struct{}, 2)
		d.queueUpdate = func(fn func()) {
			fn()
			done <- struct{}{}
		}

		c := sampleContainers()
		c.HostStatuses = []docker.HostStatus{
			{Name: "local", Online: false, Error: "err1"},
			{Name: "vps1", Online: true},
			{Name: "vps2", Online: false, Error: "err2"},
		}
		d.Update(c)

		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for partial failure summary")
		}
		if got := d.helpBar.GetText(true); !strings.Contains(got, "Partial host failure (2 offline: local, vps2)") {
			t.Fatalf("helpBar = %q", got)
		}
	})

	t.Run("before Run buffers without committing lastHostFailureKey", func(t *testing.T) {
		restoreStyles(t)
		d := NewDashboard()
		d.logsView.SetChangedFunc(nil)
		d.messageDelay = time.Hour

		c := sampleContainers()
		c.HostStatuses = []docker.HostStatus{
			{Name: "local", Online: false, Error: "daemon stopped"},
			{Name: "vps", Online: true},
		}
		d.Update(c)

		d.messageMu.Lock()
		pending := d.pendingStatusError
		key := d.lastHostFailureKey
		d.messageMu.Unlock()
		if !strings.Contains(pending, "Host offline (local): daemon stopped") {
			t.Fatalf("pendingStatusError = %q", pending)
		}
		if key != "" {
			t.Fatalf("lastHostFailureKey = %q before Run, want empty", key)
		}

		screen := tcell.NewSimulationScreen("")
		d.app.SetScreen(screen)
		screen.SetSize(160, 40)
		exited := make(chan struct{})
		go func() {
			_ = d.Run()
			close(exited)
		}()
		t.Cleanup(func() {
			d.Stop()
			select {
			case <-exited:
			case <-time.After(liveTimeout):
				t.Error("the dashboard did not stop")
			}
		})

		waitUntil(t, "buffered partial host failure flushed onto helpBar", func() bool {
			return strings.Contains(helpBarTextOnLoop(t, d, exited), "Host offline (local): daemon stopped")
		})
	})
}

type partialFailureManager struct {
	*mockUIContainerManager
	containersErr error
	imagesErr     error
	networksErr   error
	volumesErr    error
}

func (m *partialFailureManager) ListManagedContainers(_ context.Context) ([]docker.ManagedContainer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.ManagedContainer, len(m.containers))
	copy(out, m.containers)
	return out, m.containersErr
}

func (m *partialFailureManager) ListImages(_ context.Context) ([]docker.ImageInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.ImageInfo, len(m.images))
	copy(out, m.images)
	return out, m.imagesErr
}

func (m *partialFailureManager) ListNetworks(_ context.Context) ([]docker.NetworkInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.NetworkInfo, len(m.networks))
	copy(out, m.networks)
	return out, m.networksErr
}

func (m *partialFailureManager) ListVolumes(_ context.Context) ([]docker.VolumeInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.VolumeInfo, len(m.volumes))
	copy(out, m.volumes)
	return out, m.volumesErr
}

func newPartialTestDashboard(t *testing.T, mgr ContainerManager) (*Dashboard, chan struct{}) {
	t.Helper()
	d := newTestDashboard(t, Options{Manager: mgr})
	d.messageDelay = time.Hour
	d.SetupInputCapture()

	uiDone := make(chan struct{}, 32)
	var uiMu sync.Mutex
	d.queueUpdate = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
		select {
		case uiDone <- struct{}{}:
		default:
		}
	}
	return d, uiDone
}

func TestManagementModalsPartialHostFailure(t *testing.T) {
	t.Run("containers modal shows partial host failure while displaying available hosts", func(t *testing.T) {
		mgr := newMockUIContainerManager()
		wrapped := &partialFailureManager{
			mockUIContainerManager: mgr,
			containersErr:          errors.New("vps: ssh timeout"),
		}
		d, uiDone := newPartialTestDashboard(t, wrapped)

		d.handleInput(tcell.NewEventKey(tcell.KeyCtrlK, 0, tcell.ModNone))
		waitUI(t, uiDone, 1)

		if got := d.containersModal.GetRowCount(); got != 3 {
			t.Fatalf("containersModal rows = %d, want 3 (header + 2 containers)", got)
		}
		if got := d.helpBar.GetText(true); !strings.Contains(got, "Partial host failure (showing available hosts): vps: ssh timeout") {
			t.Fatalf("helpBar = %q", got)
		}
	})

	t.Run("containers modal full failure keeps list containers failed message", func(t *testing.T) {
		mgr := newMockUIContainerManager()
		mgr.containers = nil
		wrapped := &partialFailureManager{
			mockUIContainerManager: mgr,
			containersErr:          errors.New("all offline"),
		}
		d, uiDone := newPartialTestDashboard(t, wrapped)

		d.handleInput(tcell.NewEventKey(tcell.KeyCtrlK, 0, tcell.ModNone))
		waitUI(t, uiDone, 1)

		if got := d.helpBar.GetText(true); !strings.Contains(got, "List containers failed: all offline") {
			t.Fatalf("helpBar = %q", got)
		}
	})

	t.Run("images modal shows partial host failure while displaying available hosts", func(t *testing.T) {
		mgr := newMockUIContainerManager()
		mgr.images = []docker.ImageInfo{
			{Host: "local", ID: "sha256:1234567890ab", ShortID: "1234567890ab", RepoTags: []string{"alpine:3.20"}},
		}
		wrapped := &partialFailureManager{
			mockUIContainerManager: mgr,
			imagesErr:              errors.New("vps: unreachable"),
		}
		d, uiDone := newPartialTestDashboard(t, wrapped)

		d.handleInput(tcell.NewEventKey(tcell.KeyCtrlG, 0, tcell.ModNone))
		// 1 for ListImages, 1 for ImageLayers triggered by Select(1, 0)
		waitUI(t, uiDone, 2)

		if got := d.imagesTable.GetRowCount(); got != 2 {
			t.Fatalf("imagesTable rows = %d, want 2 (header + 1 image)", got)
		}
		if got := d.helpBar.GetText(true); !strings.Contains(got, "Partial host failure (showing available hosts): vps: unreachable") {
			t.Fatalf("helpBar = %q", got)
		}
	})

	t.Run("resources modal shows partial host failure for networks and volumes", func(t *testing.T) {
		mgr := newMockUIContainerManager()
		mgr.networks = []docker.NetworkInfo{{Host: "local", ID: "n1", Name: "bridge"}}
		mgr.volumes = []docker.VolumeInfo{{Host: "local", Name: "vol1"}}
		wrapped := &partialFailureManager{
			mockUIContainerManager: mgr,
			networksErr:            errors.New("vps: net err"),
			volumesErr:             errors.New("vps: vol err"),
		}
		d, uiDone := newPartialTestDashboard(t, wrapped)

		d.handleInput(tcell.NewEventKey(tcell.KeyCtrlV, 0, tcell.ModNone))
		waitUI(t, uiDone, 1)

		if got := d.resourcesTable.GetRowCount(); got != 2 {
			t.Fatalf("resourcesTable rows = %d, want 2", got)
		}
		if got := d.helpBar.GetText(true); !strings.Contains(got, "Partial host failure (showing available hosts): vps: vol err") {
			t.Fatalf("helpBar = %q", got)
		}
	})
}
