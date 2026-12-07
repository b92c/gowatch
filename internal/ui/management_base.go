package ui

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/b92c/gowatch/internal/docker"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const (
	containersModalPage = "containers_modal"
	resourcesModalPage  = "resources_modal"
	imagesModalPage     = "images_modal"
	managementDialog    = "management_dialog"
)

// ContainerManager defines the Phase 7 management operations consumed by the UI.
// *docker.Manager satisfies this interface.
type ContainerManager interface {
	ReadOnly() bool
	ConfirmActions() bool
	DefaultShell() string

	ListManagedContainers(ctx context.Context) ([]docker.ManagedContainer, error)
	StartContainer(ctx context.Context, host, containerID string) error
	StopContainer(ctx context.Context, host, containerID string) error
	RestartContainer(ctx context.Context, host, containerID string) error
	ExecCommand(ctx context.Context, host, containerID string, cmd []string) (docker.ExecResult, error)
	OpenInteractiveShell(ctx context.Context, host, containerID, shell string, stdin *os.File, stdout io.Writer) error

	InspectContainerResources(ctx context.Context, host, containerID string) (docker.ContainerLimits, error)
	UpdateContainerResources(ctx context.Context, host, containerID string, limits docker.ContainerLimits) error
	ListNetworks(ctx context.Context) ([]docker.NetworkInfo, error)
	InspectNetwork(ctx context.Context, host, networkID string) (docker.NetworkInfo, error)
	ListVolumes(ctx context.Context) ([]docker.VolumeInfo, error)
	InspectVolume(ctx context.Context, host, name string) (docker.VolumeInfo, error)

	ListImages(ctx context.Context) ([]docker.ImageInfo, error)
	ImageLayers(ctx context.Context, host, imageID string) ([]docker.ImageLayer, error)
	PullImage(ctx context.Context, host, ref string, onProgress func(string)) error
	BuildImage(ctx context.Context, host string, req docker.ImageBuildRequest, onProgress func(string)) error
	RemoveImage(ctx context.Context, host, imageID string, force bool) ([]string, error)
}

func (d *Dashboard) queueUI(fn func()) {
	if d.stopped.Load() {
		return
	}
	if d.queueUpdate != nil {
		d.queueUpdate(fn)
		return
	}
	d.app.QueueUpdateDraw(fn)
}

func (d *Dashboard) closeAllManagementModals() {
	d.showingContainersModal = false
	d.showingResourcesModal = false
	d.showingImagesModal = false
	d.showingDialog = false
	d.pages.HidePage(managementDialog)
}

func (d *Dashboard) showStatusOK(msg string) {
	d.showMessage(d.theme.Tag(d.theme.StatusOK) + tview.Escape(msg) + "[-]")
}

func (d *Dashboard) showStatusError(msg string) {
	d.showMessage(d.theme.Tag(d.theme.StatusError) + tview.Escape(msg) + "[-]")
}

func (d *Dashboard) showStatusInfo(msg string) {
	d.showMessage(d.theme.Tag(d.theme.Accent) + tview.Escape(msg) + "[-]")
}

func (d *Dashboard) openManagementDialog(p tview.Primitive, focus tview.Primitive) {
	d.showingDialog = true
	d.dialogContainer.Clear()
	d.dialogContainer.AddItem(p, 0, 1, true)
	d.pages.ShowPage(managementDialog)
	d.pages.SendToFront(managementDialog)
	if d.showingHelp {
		d.pages.SendToFront(helpPage)
	}
	if focus != nil {
		d.app.SetFocus(focus)
	} else {
		d.app.SetFocus(p)
	}
}

func (d *Dashboard) closeManagementDialog(restoreFocus tview.Primitive) {
	d.showingDialog = false
	d.dialogContainer.Clear()
	d.pages.HidePage(managementDialog)
	if restoreFocus != nil {
		d.app.SetFocus(restoreFocus)
		return
	}
	d.app.SetFocus(d.mainPanel())
}

func (d *Dashboard) showConfirmDialog(title, prompt string, restoreFocus tview.Primitive, onConfirm func()) {
	// The prompt names a container or an image, whose name is not ours.
	modal := tview.NewModal().
		SetText(plainText(prompt)).
		AddButtons([]string{"Confirm", "Cancel"}).
		SetDoneFunc(func(buttonIndex int, buttonLabel string) {
			d.closeManagementDialog(restoreFocus)
			if buttonIndex == 0 && onConfirm != nil {
				onConfirm()
			}
		})
	modal.SetTitle(" " + title + " ").SetBorder(true).SetBorderColor(d.theme.StatusWarn)
	modal.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			d.closeManagementDialog(restoreFocus)
			return nil
		}
		return event
	})
	d.openManagementDialog(modal, modal)
}

func formatSignedBytes(b int64) string {
	if b < 0 {
		return "-"
	}
	return formatBytes(uint64(b))
}

func (d *Dashboard) requireWritableManager() bool {
	if d.manager == nil {
		d.showStatusError("Management unavailable (no Docker manager configured)")
		return false
	}
	if d.manager.ReadOnly() {
		d.showStatusError(docker.ErrReadOnly.Error())
		return false
	}
	return true
}

func (d *Dashboard) readOnlySuffix() string {
	if d.manager != nil && d.manager.ReadOnly() {
		return " [READ-ONLY]"
	}
	return ""
}

func (d *Dashboard) activeModalFocus() tview.Primitive {
	switch {
	case d.showingContainersModal:
		return d.containersModal
	case d.showingResourcesModal && d.resourcesTable != nil:
		return d.resourcesTable
	case d.showingImagesModal && d.imagesTable != nil:
		return d.imagesTable
	case d.showingAlertsModal:
		return d.alertsModal
	case d.showingTracesModal:
		return d.tracesModal
	default:
		return d.mainPanel()
	}
}

func (d *Dashboard) formatHostTarget(host, id string) string {
	if host == "" {
		return id
	}
	return fmt.Sprintf("%s/%s", host, id)
}
