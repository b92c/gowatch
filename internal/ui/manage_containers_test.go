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

type containerOpCall struct {
	op     string
	host   string
	target string
	cmd    []string
	limits docker.ContainerLimits
}

type mockUIContainerManager struct {
	listVolumesErr   error
	shellErr         error
	removeImageErr   error
	buildImageErr    error
	pullImageErr     error
	imageLayersErr   error
	listImagesErr    error
	restartErr       error
	execErr          error
	listNetworksErr  error
	updateResErr     error
	listErr          error
	startErr         error
	stopErr          error
	inspectResErr    error
	inspectNetErr    error
	inspectVolErr    error
	defaultShell     string
	volumes          []docker.VolumeInfo
	images           []docker.ImageInfo
	networks         []docker.NetworkInfo
	removeImageItems []string
	containers       []docker.ManagedContainer
	layers           []docker.ImageLayer
	calls            []containerOpCall
	execResult       docker.ExecResult
	limits           docker.ContainerLimits
	mu               sync.Mutex
	readOnly         bool
	confirmActions   bool
}

func newMockUIContainerManager() *mockUIContainerManager {
	return &mockUIContainerManager{
		defaultShell: "/bin/sh",
		containers: []docker.ManagedContainer{
			{
				Host:    "local",
				ID:      "c1234567890abcdef",
				Service: "api",
				Image:   "ghcr.io/example/api:1.0",
				State:   "running",
				Status:  "Up 2 hours",
			},
			{
				Host:    "remote-1",
				ID:      "d9876543210fedcba",
				Service: "worker",
				Image:   "ghcr.io/example/worker:1.0",
				State:   "exited",
				Status:  "Exited (0) 5 minutes ago",
			},
		},
		limits: docker.ContainerLimits{
			CPUs:         1.5,
			MemoryMB:     512,
			MemorySwapMB: 1024,
			CPUShares:    1024,
		},
		execResult: docker.ExecResult{
			Stdout:   "hello from container\n",
			Stderr:   "warn: sample stderr\n",
			ExitCode: 0,
		},
	}
}

func (m *mockUIContainerManager) recordCall(c containerOpCall) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, c)
}

func (m *mockUIContainerManager) recordedCalls() []containerOpCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]containerOpCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func (m *mockUIContainerManager) hasCall(op string) bool {
	for _, c := range m.recordedCalls() {
		if c.op == op {
			return true
		}
	}
	return false
}

func (m *mockUIContainerManager) ReadOnly() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.readOnly
}

func (m *mockUIContainerManager) ConfirmActions() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.confirmActions
}

func (m *mockUIContainerManager) DefaultShell() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.defaultShell == "" {
		return "/bin/sh"
	}
	return m.defaultShell
}

func (m *mockUIContainerManager) ListManagedContainers(_ context.Context) ([]docker.ManagedContainer, error) {
	m.recordCall(containerOpCall{op: "list_containers"})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listErr != nil {
		return nil, m.listErr
	}
	out := make([]docker.ManagedContainer, len(m.containers))
	copy(out, m.containers)
	return out, nil
}

func (m *mockUIContainerManager) StartContainer(_ context.Context, host, containerID string) error {
	m.recordCall(containerOpCall{op: "start", host: host, target: containerID})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return docker.ErrReadOnly
	}
	return m.startErr
}

func (m *mockUIContainerManager) StopContainer(_ context.Context, host, containerID string) error {
	m.recordCall(containerOpCall{op: "stop", host: host, target: containerID})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return docker.ErrReadOnly
	}
	return m.stopErr
}

func (m *mockUIContainerManager) RestartContainer(_ context.Context, host, containerID string) error {
	m.recordCall(containerOpCall{op: "restart", host: host, target: containerID})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return docker.ErrReadOnly
	}
	return m.restartErr
}

func (m *mockUIContainerManager) ExecCommand(_ context.Context, host, containerID string, cmd []string) (docker.ExecResult, error) {
	cp := append([]string(nil), cmd...)
	m.recordCall(containerOpCall{op: "exec", host: host, target: containerID, cmd: cp})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return docker.ExecResult{}, docker.ErrReadOnly
	}
	if m.execErr != nil {
		return docker.ExecResult{}, m.execErr
	}
	return m.execResult, nil
}

func (m *mockUIContainerManager) OpenInteractiveShell(_ context.Context, host, containerID, _ string, _ *os.File, _ io.Writer) error {
	m.recordCall(containerOpCall{op: "shell", host: host, target: containerID})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return docker.ErrReadOnly
	}
	return m.shellErr
}

func (m *mockUIContainerManager) InspectContainerResources(_ context.Context, host, containerID string) (docker.ContainerLimits, error) {
	m.recordCall(containerOpCall{op: "inspect_resources", host: host, target: containerID})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inspectResErr != nil {
		return docker.ContainerLimits{}, m.inspectResErr
	}
	return m.limits, nil
}

func (m *mockUIContainerManager) UpdateContainerResources(_ context.Context, host, containerID string, limits docker.ContainerLimits) error {
	m.recordCall(containerOpCall{op: "update_resources", host: host, target: containerID, limits: limits})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return docker.ErrReadOnly
	}
	if m.updateResErr != nil {
		return m.updateResErr
	}
	m.limits = limits
	return nil
}

func (m *mockUIContainerManager) ListNetworks(_ context.Context) ([]docker.NetworkInfo, error) {
	m.recordCall(containerOpCall{op: "list_networks"})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listNetworksErr != nil {
		return nil, m.listNetworksErr
	}
	out := make([]docker.NetworkInfo, len(m.networks))
	copy(out, m.networks)
	return out, nil
}

func (m *mockUIContainerManager) InspectNetwork(_ context.Context, host, networkID string) (docker.NetworkInfo, error) {
	m.recordCall(containerOpCall{op: "inspect_network", host: host, target: networkID})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inspectNetErr != nil {
		return docker.NetworkInfo{}, m.inspectNetErr
	}
	for _, n := range m.networks {
		if n.ID == networkID || n.Name == networkID {
			return n, nil
		}
	}
	return docker.NetworkInfo{}, nil
}

func (m *mockUIContainerManager) ListVolumes(_ context.Context) ([]docker.VolumeInfo, error) {
	m.recordCall(containerOpCall{op: "list_volumes"})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listVolumesErr != nil {
		return nil, m.listVolumesErr
	}
	out := make([]docker.VolumeInfo, len(m.volumes))
	copy(out, m.volumes)
	return out, nil
}

func (m *mockUIContainerManager) InspectVolume(_ context.Context, host, name string) (docker.VolumeInfo, error) {
	m.recordCall(containerOpCall{op: "inspect_volume", host: host, target: name})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inspectVolErr != nil {
		return docker.VolumeInfo{}, m.inspectVolErr
	}
	for _, v := range m.volumes {
		if v.Name == name {
			return v, nil
		}
	}
	return docker.VolumeInfo{}, nil
}

func (m *mockUIContainerManager) ListImages(_ context.Context) ([]docker.ImageInfo, error) {
	m.recordCall(containerOpCall{op: "list_images"})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listImagesErr != nil {
		return nil, m.listImagesErr
	}
	out := make([]docker.ImageInfo, len(m.images))
	copy(out, m.images)
	return out, nil
}

func (m *mockUIContainerManager) ImageLayers(_ context.Context, host, imageID string) ([]docker.ImageLayer, error) {
	m.recordCall(containerOpCall{op: "image_layers", host: host, target: imageID})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.imageLayersErr != nil {
		return nil, m.imageLayersErr
	}
	out := make([]docker.ImageLayer, len(m.layers))
	copy(out, m.layers)
	return out, nil
}

func (m *mockUIContainerManager) PullImage(_ context.Context, host, ref string, _ func(string)) error {
	m.recordCall(containerOpCall{op: "pull_image", host: host, target: ref})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return docker.ErrReadOnly
	}
	return m.pullImageErr
}

func (m *mockUIContainerManager) BuildImage(_ context.Context, host string, req docker.ImageBuildRequest, _ func(string)) error {
	m.recordCall(containerOpCall{op: "build_image", host: host, target: req.Tag})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return docker.ErrReadOnly
	}
	return m.buildImageErr
}

func (m *mockUIContainerManager) RemoveImage(_ context.Context, host, imageID string, _ bool) ([]string, error) {
	m.recordCall(containerOpCall{op: "remove_image", host: host, target: imageID})
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readOnly {
		return nil, docker.ErrReadOnly
	}
	if m.removeImageErr != nil {
		return nil, m.removeImageErr
	}
	return m.removeImageItems, nil
}

func waitUntil(t *testing.T, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(liveTimeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestContainersModalOpenAndClose(t *testing.T) {
	mgr := newMockUIContainerManager()
	l := startLive(t, Options{Manager: mgr}, 160, 40)

	l.pressKey(tcell.KeyCtrlK)
	waitUntil(t, "containers modal populated", func() bool {
		return strings.Contains(l.shotOnLoop().text(), "Container Management") &&
			strings.Contains(l.shotOnLoop().text(), "api")
	})

	l.do(func() {
		if !l.d.showingContainersModal {
			t.Fatal("expected showingContainersModal to be true")
		}
		if l.d.app.GetFocus() != l.d.containersModal {
			t.Fatalf("focus = %T, want containersModal", l.d.app.GetFocus())
		}
	})

	l.pressKey(tcell.KeyEscape)
	l.do(func() {
		if l.d.showingContainersModal {
			t.Fatal("expected showingContainersModal to be false after Esc")
		}
	})
	if !strings.Contains(l.shotOnLoop().text(), "Docker Services") {
		t.Fatalf("expected dashboard to be visible after Esc:\n%s", l.shotOnLoop().text())
	}
}

func TestContainersModalStartStopRestart(t *testing.T) {
	t.Run("without confirmation", func(t *testing.T) {
		mgr := newMockUIContainerManager()
		mgr.confirmActions = false
		l := startLive(t, Options{Manager: mgr}, 160, 40)

		l.pressKey(tcell.KeyCtrlK)
		waitUntil(t, "containers loaded", func() bool {
			return strings.Contains(l.shotOnLoop().text(), "c1234567890a")
		})

		l.pressRune('s')
		waitUntil(t, "start called", func() bool { return mgr.hasCall("start") })

		l.pressRune('x')
		waitUntil(t, "stop called", func() bool { return mgr.hasCall("stop") })

		l.pressRune('r')
		waitUntil(t, "restart called", func() bool { return mgr.hasCall("restart") })
	})

	t.Run("stop with confirmation dialog", func(t *testing.T) {
		mgr := newMockUIContainerManager()
		mgr.confirmActions = true
		l := startLive(t, Options{Manager: mgr}, 160, 40)

		l.pressKey(tcell.KeyCtrlK)
		waitUntil(t, "containers loaded", func() bool {
			return strings.Contains(l.shotOnLoop().text(), "c1234567890a")
		})

		l.pressRune('x')
		waitUntil(t, "confirm dialog shown", func() bool {
			return strings.Contains(l.shotOnLoop().text(), "Stop Container")
		})
		if mgr.hasCall("stop") {
			t.Fatal("stop should not run before confirmation")
		}

		// Confirm is the first button and focused by default.
		l.pressKey(tcell.KeyEnter)
		waitUntil(t, "stop called after confirm", func() bool { return mgr.hasCall("stop") })
	})
}

func TestContainersModalReadOnlyBlocksMutations(t *testing.T) {
	mgr := newMockUIContainerManager()
	mgr.readOnly = true
	l := startLive(t, Options{Manager: mgr}, 160, 40)

	l.pressKey(tcell.KeyCtrlK)
	waitUntil(t, "read-only title rendered", func() bool {
		return strings.Contains(l.shotOnLoop().text(), "[READ-ONLY]") &&
			strings.Contains(l.shotOnLoop().text(), "api")
	})

	for _, key := range []rune{'s', 'x', 'r', 'e', 'i', 'u'} {
		l.do(func() {
			l.d.helpBar.SetText("")
		})
		l.pressRune(key)
		waitUntil(t, "read-only error shown", func() bool {
			var msg string
			l.do(func() {
				msg = l.d.helpBar.GetText(true)
			})
			return strings.Contains(msg, docker.ErrReadOnly.Error())
		})
	}

	for _, c := range mgr.recordedCalls() {
		if c.op != "list_containers" {
			t.Fatalf("unexpected mutating call %q in read-only mode", c.op)
		}
	}
}

func TestContainersModalExecForm(t *testing.T) {
	mgr := newMockUIContainerManager()
	mgr.execResult = docker.ExecResult{
		Stdout:    "q-output-ok\n",
		Stderr:    "sample-err\n",
		ExitCode:  2,
		Truncated: true,
	}
	l := startLive(t, Options{Manager: mgr}, 160, 40)

	l.pressKey(tcell.KeyCtrlK)
	waitUntil(t, "containers loaded", func() bool {
		return strings.Contains(l.shotOnLoop().text(), "api")
	})

	l.pressRune('e')
	waitUntil(t, "exec form shown", func() bool {
		return strings.Contains(l.shotOnLoop().text(), "Exec in api")
	})

	// Typing 'q' inside the command input must NOT quit GoWatch.
	l.typeText("echo q")
	if !l.running() {
		t.Fatal("dashboard quit when typing 'q' inside exec command input")
	}

	// Tab to Run button and press Enter.
	l.pressKey(tcell.KeyTab)
	l.pressKey(tcell.KeyEnter)

	waitUntil(t, "exec command invoked", func() bool { return mgr.hasCall("exec") })
	waitUntil(t, "exec output dialog shown", func() bool {
		txt := l.shotOnLoop().text()
		return strings.Contains(txt, "Exit Code: 2") &&
			strings.Contains(txt, "q-output-ok") &&
			strings.Contains(txt, "sample-err") &&
			strings.Contains(txt, "truncated")
	})

	// Verify split command arguments.
	var gotCmd []string
	for _, c := range mgr.recordedCalls() {
		if c.op == "exec" {
			gotCmd = c.cmd
		}
	}
	if len(gotCmd) != 2 || gotCmd[0] != "echo" || gotCmd[1] != "q" {
		t.Fatalf("exec cmd = %#v, want []string{\"echo\", \"q\"}", gotCmd)
	}

	// Close exec output dialog with 'q' without quitting GoWatch.
	l.pressRune('q')
	waitUntil(t, "exec output dialog closed", func() bool {
		var open bool
		l.do(func() { open = l.d.showingDialog })
		return !open
	})
	if !l.running() {
		t.Fatal("dashboard quit when closing exec output dialog with 'q'")
	}
}

func TestContainersModalLimitsForm(t *testing.T) {
	mgr := newMockUIContainerManager()
	l := startLive(t, Options{Manager: mgr}, 160, 40)

	l.pressKey(tcell.KeyCtrlK)
	waitUntil(t, "containers loaded", func() bool {
		return strings.Contains(l.shotOnLoop().text(), "api")
	})

	l.pressRune('u')
	waitUntil(t, "limits form shown", func() bool {
		return strings.Contains(l.shotOnLoop().text(), "Resource Limits: api")
	})

	// Update CPUs and Memory (MB) directly on the form fields, then submit via Apply.
	l.do(func() {
		form, ok := l.d.dialogContainer.GetItem(0).(*tview.Form)
		if !ok {
			t.Fatalf("expected *tview.Form in dialogContainer, got %T", l.d.dialogContainer.GetItem(0))
		}
		form.GetFormItemByLabel("CPUs").(*tview.InputField).SetText("2.5")
		form.GetFormItemByLabel("Memory (MB)").(*tview.InputField).SetText("1024")
		form.GetFormItemByLabel("Memory Swap (MB)").(*tview.InputField).SetText("2048")
		form.GetFormItemByLabel("CPU Shares").(*tview.InputField).SetText("512")
	})

	// Tab across the 4 input fields to reach the "Apply" button and press Enter.
	for range 4 {
		l.pressKey(tcell.KeyTab)
	}
	l.pressKey(tcell.KeyEnter)

	waitUntil(t, "update_resources called", func() bool { return mgr.hasCall("update_resources") })

	var got docker.ContainerLimits
	for _, c := range mgr.recordedCalls() {
		if c.op == "update_resources" {
			got = c.limits
		}
	}
	want := docker.ContainerLimits{
		CPUs:         2.5,
		MemoryMB:     1024,
		MemorySwapMB: 2048,
		CPUShares:    512,
	}
	if got != want {
		t.Fatalf("UpdateContainerResources() limits = %+v, want %+v", got, want)
	}
}
