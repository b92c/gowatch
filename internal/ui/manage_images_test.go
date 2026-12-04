package ui

import (
	"context"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/docker"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type mockImagesUIManager struct {
	layersByID map[string][]docker.ImageLayer
	pullCh     chan struct{}
	buildCh    chan struct{}
	removeCh   chan struct{}
	images     []docker.ImageInfo
	pullCalls  []struct{ host, ref string }
	buildCalls []struct {
		host string
		req  docker.ImageBuildRequest
	}
	removeCalls []struct {
		host, id string
		force    bool
	}
	mu             sync.Mutex
	readOnly       bool
	confirmActions bool
}

func newMockImagesUIManager() *mockImagesUIManager {
	return &mockImagesUIManager{
		confirmActions: true,
		layersByID:     make(map[string][]docker.ImageLayer),
		pullCh:         make(chan struct{}, 4),
		buildCh:        make(chan struct{}, 4),
		removeCh:       make(chan struct{}, 4),
	}
}

func (m *mockImagesUIManager) ReadOnly() bool       { return m.readOnly }
func (m *mockImagesUIManager) ConfirmActions() bool { return m.confirmActions }
func (m *mockImagesUIManager) DefaultShell() string { return "/bin/sh" }

func (m *mockImagesUIManager) ListManagedContainers(context.Context) ([]docker.ManagedContainer, error) {
	return nil, nil
}
func (m *mockImagesUIManager) StartContainer(context.Context, string, string) error   { return nil }
func (m *mockImagesUIManager) StopContainer(context.Context, string, string) error    { return nil }
func (m *mockImagesUIManager) RestartContainer(context.Context, string, string) error { return nil }
func (m *mockImagesUIManager) ExecCommand(context.Context, string, string, []string) (docker.ExecResult, error) {
	return docker.ExecResult{}, nil
}
func (m *mockImagesUIManager) OpenInteractiveShell(context.Context, string, string, string, *os.File, io.Writer) error {
	return nil
}
func (m *mockImagesUIManager) InspectContainerResources(context.Context, string, string) (docker.ContainerLimits, error) {
	return docker.ContainerLimits{}, nil
}
func (m *mockImagesUIManager) UpdateContainerResources(context.Context, string, string, docker.ContainerLimits) error {
	return nil
}
func (m *mockImagesUIManager) ListNetworks(context.Context) ([]docker.NetworkInfo, error) {
	return nil, nil
}
func (m *mockImagesUIManager) InspectNetwork(context.Context, string, string) (docker.NetworkInfo, error) {
	return docker.NetworkInfo{}, nil
}
func (m *mockImagesUIManager) ListVolumes(context.Context) ([]docker.VolumeInfo, error) {
	return nil, nil
}
func (m *mockImagesUIManager) InspectVolume(context.Context, string, string) (docker.VolumeInfo, error) {
	return docker.VolumeInfo{}, nil
}

func (m *mockImagesUIManager) ListImages(context.Context) ([]docker.ImageInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]docker.ImageInfo, len(m.images))
	copy(out, m.images)
	return out, nil
}

func (m *mockImagesUIManager) ImageLayers(_ context.Context, _ string, imageID string) ([]docker.ImageLayer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	layers := m.layersByID[imageID]
	out := make([]docker.ImageLayer, len(layers))
	copy(out, layers)
	return out, nil
}

func (m *mockImagesUIManager) PullImage(_ context.Context, host, ref string, onProgress func(string)) error {
	m.mu.Lock()
	m.pullCalls = append(m.pullCalls, struct{ host, ref string }{host: host, ref: ref})
	m.mu.Unlock()
	if onProgress != nil {
		onProgress("Pulling from library/" + ref)
	}
	m.pullCh <- struct{}{}
	return nil
}

func (m *mockImagesUIManager) BuildImage(_ context.Context, host string, req docker.ImageBuildRequest, onProgress func(string)) error {
	m.mu.Lock()
	m.buildCalls = append(m.buildCalls, struct {
		host string
		req  docker.ImageBuildRequest
	}{host: host, req: req})
	m.mu.Unlock()
	if onProgress != nil {
		onProgress("Step 1/2 : FROM alpine")
	}
	m.buildCh <- struct{}{}
	return nil
}

func (m *mockImagesUIManager) RemoveImage(_ context.Context, host, imageID string, force bool) ([]string, error) {
	m.mu.Lock()
	m.removeCalls = append(m.removeCalls, struct {
		host, id string
		force    bool
	}{host: host, id: imageID, force: force})
	m.mu.Unlock()
	m.removeCh <- struct{}{}
	return []string{"deleted: " + imageID}, nil
}

func newImagesTestDashboard(t *testing.T, mgr ContainerManager) (*Dashboard, tcell.SimulationScreen, chan struct{}) {
	t.Helper()
	d := newTestDashboard(t, Options{Manager: mgr})
	screen := tcell.NewSimulationScreen("")
	d.app.SetScreen(screen)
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
	return d, screen, uiDone
}

func waitUI(t *testing.T, ch <-chan struct{}, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for UI update %d/%d", i+1, n)
		}
	}
}

func TestImagesModalOpenCloseCtrlGAndEsc(t *testing.T) {
	mgr := newMockImagesUIManager()
	d, _, uiDone := newImagesTestDashboard(t, mgr)

	ctrlG := tcell.NewEventKey(tcell.KeyCtrlG, 0, tcell.ModNone)
	if got := d.handleInput(ctrlG); got != nil {
		t.Fatalf("Ctrl+G should be consumed, got %v", got)
	}
	waitUI(t, uiDone, 1)

	if !d.showingImagesModal {
		t.Fatal("expected showingImagesModal=true after Ctrl+G")
	}
	if d.app.GetFocus() != d.imagesTable {
		t.Fatal("expected focus on imagesTable")
	}
	front, _ := d.pages.GetFrontPage()
	if front != imagesModalPage {
		t.Fatalf("front page = %q, want %q", front, imagesModalPage)
	}

	esc := tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)
	if got := d.handleInput(esc); got != nil {
		t.Fatalf("Esc should be consumed, got %v", got)
	}
	if d.showingImagesModal {
		t.Fatal("expected showingImagesModal=false after Esc")
	}
	front, _ = d.pages.GetFrontPage()
	if front != "dashboard" {
		t.Fatalf("front page = %q, want %q", front, "dashboard")
	}
}

func TestImagesModalRenderAndLayerTrackingBars(t *testing.T) {
	mgr := newMockImagesUIManager()
	mgr.images = []docker.ImageInfo{
		{
			Host:       "local",
			ID:         "sha256:abcdef1234567890",
			ShortID:    "abcdef123456",
			RepoTags:   []string{"alpine:3.20"},
			Size:       8 << 20,
			Containers: 2,
			Dangling:   false,
		},
		{
			Host:       "prod-1",
			ID:         "sha256:9999998888887777",
			ShortID:    "999999888888",
			RepoTags:   nil,
			Size:       4 << 20,
			Containers: 0,
			Dangling:   true,
		},
	}
	mgr.layersByID["sha256:abcdef1234567890"] = []docker.ImageLayer{
		{ID: "sha256:1111111111111111", Size: 6 << 20, CreatedBy: "ADD rootfs.tar.gz /"},
		{ID: "sha256:2222222222222222", Size: 2 << 20, CreatedBy: "CMD [\"/bin/sh\"]"},
	}

	d, _, uiDone := newImagesTestDashboard(t, mgr)
	d.handleInput(tcell.NewEventKey(tcell.KeyCtrlG, 0, tcell.ModNone))
	// 1 for ListImages, 1 for ImageLayers
	waitUI(t, uiDone, 2)

	if got := d.imagesTable.GetRowCount(); got != 3 {
		t.Fatalf("imagesTable rows = %d, want 3 (1 header + 2 images)", got)
	}
	if got := d.imagesTable.GetCell(1, 1).Text; got != "alpine:3.20" {
		t.Errorf("row 1 Repo:Tag = %q, want alpine:3.20", got)
	}
	if got := d.imagesTable.GetCell(2, 1).Text; got != "<none>:<none>" {
		t.Errorf("row 2 Repo:Tag = %q, want <none>:<none>", got)
	}
	if got := d.imagesTable.GetCell(2, 5).Text; got != "yes" {
		t.Errorf("row 2 Dangling = %q, want yes", got)
	}

	layersText := d.imagesLayers.GetText(false)
	if !strings.Contains(layersText, "111111111111") {
		t.Errorf("layers text missing short ID: %s", layersText)
	}
	if !strings.Contains(layersText, "█") || !strings.Contains(layersText, "░") {
		t.Errorf("layers text missing proportional bar: %s", layersText)
	}
	if !strings.Contains(layersText, "ADD rootfs.tar.gz /") {
		t.Errorf("layers text missing CreatedBy: %s", layersText)
	}
}

func TestImagesModalPullFormAndQuitGuard(t *testing.T) {
	mgr := newMockImagesUIManager()
	d, screen, uiDone := newImagesTestDashboard(t, mgr)

	d.handleInput(tcell.NewEventKey(tcell.KeyCtrlG, 0, tcell.ModNone))
	waitUI(t, uiDone, 1)

	if got := d.handleInput(runeEvent('p')); got != nil {
		t.Fatalf("p should open Pull dialog, got %v", got)
	}
	if !d.showingDialog {
		t.Fatal("expected showingDialog=true")
	}

	// Typing 'q' while dialog is open must NOT quit GoWatch.
	qEvent := runeEvent('q')
	if got := d.handleInput(qEvent); got != qEvent {
		t.Fatalf("q inside dialog should pass through, got %v", got)
	}
	if quitRequested(screen) {
		t.Fatal("q inside pull dialog quit GoWatch")
	}

	form := d.dialogContainer.GetItem(0).(*tview.Form)
	refField := form.GetFormItemByLabel("Image Ref").(*tview.InputField)
	hostField := form.GetFormItemByLabel("Host").(*tview.InputField)
	refField.SetText("redis:7-alpine")
	hostField.SetText("remote-1")

	pullBtn := form.GetButton(0)
	pullBtn.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)

	select {
	case <-mgr.pullCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for PullImage call")
	}
	// Wait for progress + completion + refreshImagesModal UI updates.
	waitUI(t, uiDone, 3)

	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	if len(mgr.pullCalls) != 1 {
		t.Fatalf("pullCalls = %d, want 1", len(mgr.pullCalls))
	}
	if mgr.pullCalls[0].host != "remote-1" || mgr.pullCalls[0].ref != "redis:7-alpine" {
		t.Errorf("pullCalls[0] = %+v, want host=remote-1 ref=redis:7-alpine", mgr.pullCalls[0])
	}
}

func TestImagesModalBuildForm(t *testing.T) {
	mgr := newMockImagesUIManager()
	d, _, uiDone := newImagesTestDashboard(t, mgr)

	d.handleInput(tcell.NewEventKey(tcell.KeyCtrlG, 0, tcell.ModNone))
	waitUI(t, uiDone, 1)

	if got := d.handleInput(runeEvent('b')); got != nil {
		t.Fatalf("b should open Build dialog, got %v", got)
	}
	if !d.showingDialog {
		t.Fatal("expected showingDialog=true")
	}

	form := d.dialogContainer.GetItem(0).(*tview.Form)
	form.GetFormItemByLabel("Context Dir").(*tview.InputField).SetText("/tmp/app")
	form.GetFormItemByLabel("Dockerfile").(*tview.InputField).SetText("Dockerfile.prod")
	form.GetFormItemByLabel("Tag").(*tview.InputField).SetText("myapp:v1")
	form.GetFormItemByLabel("Host").(*tview.InputField).SetText("local")
	form.GetFormItemByLabel("No Cache").(*tview.Checkbox).SetChecked(true)

	buildBtn := form.GetButton(0)
	buildBtn.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)

	select {
	case <-mgr.buildCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for BuildImage call")
	}
	// Wait for progress + completion + refreshImagesModal UI updates.
	waitUI(t, uiDone, 3)

	mgr.mu.Lock()
	defer mgr.mu.Unlock()
	if len(mgr.buildCalls) != 1 {
		t.Fatalf("buildCalls = %d, want 1", len(mgr.buildCalls))
	}
	got := mgr.buildCalls[0]
	if got.host != "local" || got.req.ContextDir != "/tmp/app" || got.req.Dockerfile != "Dockerfile.prod" || got.req.Tag != "myapp:v1" || !got.req.NoCache {
		t.Errorf("unexpected build call: %+v", got)
	}
}

func TestImagesModalRemoveForceRemoveAndReadOnly(t *testing.T) {
	mgr := newMockImagesUIManager()
	mgr.images = []docker.ImageInfo{
		{
			Host:     "local",
			ID:       "sha256:deadbeef1234",
			ShortID:  "deadbeef1234",
			RepoTags: []string{"nginx:latest"},
			Size:     10 << 20,
		},
	}

	d, _, uiDone := newImagesTestDashboard(t, mgr)
	d.handleInput(tcell.NewEventKey(tcell.KeyCtrlG, 0, tcell.ModNone))
	waitUI(t, uiDone, 2)

	// Normal remove with confirmation.
	d.handleInput(runeEvent('d'))
	if !d.showingDialog {
		t.Fatal("expected confirmation dialog for remove")
	}
	modal := d.dialogContainer.GetItem(0).(*tview.Modal)
	modal.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)

	select {
	case <-mgr.removeCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for RemoveImage call")
	}
	// Wait for remove completion + refreshImagesModal + ImageLayers UI updates.
	waitUI(t, uiDone, 3)

	// Force remove with confirmation.
	d.handleInput(runeEvent('D'))
	if !d.showingDialog {
		t.Fatal("expected confirmation dialog for force remove")
	}
	modal = d.dialogContainer.GetItem(0).(*tview.Modal)
	modal.InputHandler()(tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone), nil)

	select {
	case <-mgr.removeCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for force RemoveImage call")
	}
	// Wait for force remove completion + refreshImagesModal + ImageLayers UI updates.
	waitUI(t, uiDone, 3)

	mgr.mu.Lock()
	if len(mgr.removeCalls) != 2 {
		mgr.mu.Unlock()
		t.Fatalf("removeCalls = %d, want 2", len(mgr.removeCalls))
	}
	if mgr.removeCalls[0].force {
		t.Errorf("first remove call should have force=false")
	}
	if !mgr.removeCalls[1].force {
		t.Errorf("second remove call should have force=true")
	}
	mgr.mu.Unlock()

	// Read-only mode blocks remove, pull, and build.
	mgr.readOnly = true
	d.handleInput(runeEvent('d'))
	if d.showingDialog {
		t.Fatal("read-only mode must block remove dialog")
	}
	d.handleInput(runeEvent('p'))
	if d.showingDialog {
		t.Fatal("read-only mode must block pull dialog")
	}
	d.handleInput(runeEvent('b'))
	if d.showingDialog {
		t.Fatal("read-only mode must block build dialog")
	}
}
