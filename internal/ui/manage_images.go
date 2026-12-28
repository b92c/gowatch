package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const layerBarWidth = 16

func newImagesModal(t Theme) (*tview.Flex, *tview.Table, *tview.TextView) {
	table := tview.NewTable().
		SetBorders(true).
		SetSelectable(true, false).
		SetFixed(1, 0)
	table.SetBorder(true).
		SetTitle(" Images & Layers ").
		SetTitleAlign(tview.AlignLeft).
		SetBorderColor(t.Border).
		SetTitleColor(t.Title)

	layers := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true)
	layers.SetBorder(true).
		SetTitle(" Image Layers ").
		SetTitleAlign(tview.AlignLeft).
		SetBorderColor(t.Border).
		SetTitleColor(t.Title)

	flex := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(table, 0, 3, true).
		AddItem(layers, 0, 2, false)

	return flex, table, layers
}

func (d *Dashboard) wireImagesModalEvents() {
	if d.imagesTable == nil {
		return
	}
	d.imagesTable.SetSelectionChangedFunc(func(row, _ int) {
		if !d.showingImagesModal || row < 1 {
			return
		}
		d.loadSelectedImageLayers()
	})
}

func (d *Dashboard) toggleImagesModal() {
	open := !d.showingImagesModal
	d.closeAllManagementModals()
	d.showingAlertsModal = false
	d.showingTracesModal = false
	d.showingImagesModal = open

	if open {
		d.pages.SwitchToPage(imagesModalPage)
		d.app.SetFocus(d.imagesTable)
		d.refreshImagesModal()
	} else {
		d.pages.SwitchToPage("dashboard")
		d.app.SetFocus(d.mainPanel())
	}

	audit.Global().RecordAction("toggle_images_modal", fmt.Sprintf("open=%t", d.showingImagesModal))
}

func (d *Dashboard) refreshImagesModal() {
	if d.manager == nil {
		d.managedImages = nil
		d.renderImagesTable()
		d.imagesLayers.SetText(d.theme.Tag(d.theme.Muted) + "Management unavailable (no Docker manager configured)" + "[-]")
		d.showStatusError("Management unavailable (no Docker manager configured)")
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		images, err := d.manager.ListImages(ctx)
		d.queueUI(func() {
			if err != nil {
				if len(images) > 0 {
					d.showStatusError("Partial host failure (showing available hosts): " + err.Error())
				} else {
					d.showStatusError(fmt.Sprintf("Failed to list images: %v", err))
					return
				}
			}
			d.managedImages = images
			d.renderImagesTable()
			if len(images) == 0 {
				d.imagesLayers.SetText(d.theme.Tag(d.theme.Muted) + "No images found" + "[-]")
			}
		})
	}()
}

func (d *Dashboard) renderImagesTable() {
	t := d.theme
	prevRow, _ := d.imagesTable.GetSelection()

	d.imagesTable.Clear()
	d.imagesTable.SetTitle(" Images & Layers" + d.readOnlySuffix() + " (p Pull | b Build | d Remove | D Force | l Layers | R Refresh | Esc Close) ")

	headers := []string{"Host", "Repository:Tag", "ID", "Size", "Containers", "Dangling"}
	for col, header := range headers {
		cell := tview.NewTableCell(header).
			SetTextColor(t.Accent).
			SetAlign(tview.AlignCenter).
			SetSelectable(false)
		d.imagesTable.SetCell(0, col, cell)
	}

	if len(d.managedImages) == 0 {
		cell := tview.NewTableCell("No images found").
			SetTextColor(t.Muted).
			SetAlign(tview.AlignCenter).
			SetSelectable(false)
		d.imagesTable.SetCell(1, 0, cell)
		return
	}

	for i, img := range d.managedImages {
		row := i + 1
		host := img.Host
		if host == "" {
			host = "local"
		}
		repoTag := imageLabel(img)
		id := shortImageID(img)
		size := formatSignedBytes(img.Size)
		containers := fmt.Sprintf("%d", img.Containers)
		dangling := "no"
		danglingColor := t.Muted
		if img.Dangling {
			dangling = "yes"
			danglingColor = t.StatusWarn
		}

		cells := []struct {
			text  string
			color tcell.Color
			align int
		}{
			{host, t.Text, tview.AlignLeft},
			{repoTag, t.Info, tview.AlignLeft},
			{id, t.Muted, tview.AlignLeft},
			{size, t.Text, tview.AlignRight},
			{containers, t.Text, tview.AlignRight},
			{dangling, danglingColor, tview.AlignCenter},
		}

		for col, c := range cells {
			d.imagesTable.SetCell(row, col, tview.NewTableCell(c.text).
				SetTextColor(c.color).
				SetAlign(c.align))
		}
	}

	if prevRow >= 1 && prevRow <= len(d.managedImages) {
		d.imagesTable.Select(prevRow, 0)
	} else {
		d.imagesTable.Select(1, 0)
	}
}

func (d *Dashboard) selectedImage() (docker.ImageInfo, bool) {
	if d.imagesTable == nil {
		return docker.ImageInfo{}, false
	}
	row, _ := d.imagesTable.GetSelection()
	idx := row - 1
	if idx < 0 || idx >= len(d.managedImages) {
		return docker.ImageInfo{}, false
	}
	return d.managedImages[idx], true
}

func (d *Dashboard) loadSelectedImageLayers() {
	img, ok := d.selectedImage()
	if !ok || d.manager == nil {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		layers, err := d.manager.ImageLayers(ctx, img.Host, img.ID)
		d.queueUI(func() {
			if err != nil {
				d.imagesLayers.SetText(d.theme.Tag(d.theme.StatusError) + tview.Escape(fmt.Sprintf("Failed to load layers: %v", err)) + "[-]")
				return
			}
			d.imagesLayers.SetText(d.renderImageLayersText(img, layers))
			d.imagesLayers.ScrollToBeginning()
		})
	}()
}

func (d *Dashboard) renderImageLayersText(img docker.ImageInfo, layers []docker.ImageLayer) string {
	t := d.theme
	if len(layers) == 0 {
		return t.Tag(t.Muted) + "No layer history available for " + tview.Escape(imageLabel(img)) + "[-]"
	}

	var maxSize int64
	for _, layer := range layers {
		if layer.Size > maxSize {
			maxSize = layer.Size
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("%sLayers for %s (%d):[-]\n", t.Tag(t.Accent), tview.Escape(imageLabel(img)), len(layers)))

	for i, layer := range layers {
		bar := renderLayerSizeBar(layer.Size, maxSize, layerBarWidth)
		createdBy := strings.TrimSpace(layer.CreatedBy)
		if createdBy == "" {
			createdBy = "<nop>"
		}
		sb.WriteString(fmt.Sprintf("%s#%02d[-] %s%-12s[-] %s%-8s[-] %s%s[-] %s\n",
			t.Tag(t.Muted), i+1,
			t.Tag(t.Info), tview.Escape(shortLayerID(layer.ID)),
			t.Tag(t.Text), formatSignedBytes(layer.Size),
			t.Tag(t.Accent), bar,
			tview.Escape(createdBy),
		))
	}

	return sb.String()
}

func renderLayerSizeBar(size, maxSize int64, width int) string {
	if width <= 0 {
		return ""
	}
	filled := 0
	if maxSize > 0 && size > 0 {
		filled = int((size * int64(width)) / maxSize)
		if filled == 0 {
			filled = 1
		}
		if filled > width {
			filled = width
		}
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func (d *Dashboard) handleImagesModalInput(event *tcell.EventKey) *tcell.EventKey {
	if event.Key() == tcell.KeyEscape {
		d.toggleImagesModal()
		return nil
	}
	if _, native := scrollKeys[event.Key()]; native {
		return event
	}
	if action, ok := d.keymap.Lookup(event); ok && action == ActionToggleImages {
		d.toggleImagesModal()
		return nil
	}

	if event.Key() == tcell.KeyEnter {
		d.loadSelectedImageLayers()
		return nil
	}

	switch event.Rune() {
	case '?':
		d.openHelp()
		return nil
	case 'p':
		d.openPullImageDialog()
		return nil
	case 'b':
		d.openBuildImageDialog()
		return nil
	case 'd':
		d.confirmRemoveSelectedImage(false)
		return nil
	case 'D':
		d.confirmRemoveSelectedImage(true)
		return nil
	case 'l':
		d.loadSelectedImageLayers()
		return nil
	case 'R':
		d.refreshImagesModal()
		return nil
	}

	return event
}

func (d *Dashboard) openPullImageDialog() {
	if !d.requireWritableManager() {
		return
	}

	defaultHost := "local"
	if img, ok := d.selectedImage(); ok && img.Host != "" {
		defaultHost = img.Host
	}

	form := tview.NewForm()
	form.SetBorder(true).
		SetTitle(" Pull Image ").
		SetTitleAlign(tview.AlignLeft).
		SetBorderColor(d.theme.Accent).
		SetTitleColor(d.theme.Title)

	form.AddInputField("Image Ref", "", 40, nil, nil)
	form.AddInputField("Host", defaultHost, 20, nil, nil)

	form.AddButton("Pull", func() {
		ref := strings.TrimSpace(form.GetFormItemByLabel("Image Ref").(*tview.InputField).GetText())
		if ref == "" {
			d.showStatusError("Image reference must not be empty")
			return
		}
		host := strings.TrimSpace(form.GetFormItemByLabel("Host").(*tview.InputField).GetText())
		if host == "" {
			host = "local"
		}

		d.closeManagementDialog(d.imagesTable)
		d.showStatusInfo(fmt.Sprintf("Pulling %s...", ref))

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()

			err := d.manager.PullImage(ctx, host, ref, func(progress string) {
				d.queueUI(func() {
					d.showStatusInfo(fmt.Sprintf("Pull %s: %s", ref, progress))
				})
			})
			d.queueUI(func() {
				if err != nil {
					d.showStatusError(fmt.Sprintf("Pull %s failed: %v", ref, err))
					return
				}
				d.showStatusOK(fmt.Sprintf("Pulled %s", ref))
				d.refreshImagesModal()
			})
		}()
	})

	form.AddButton("Cancel", func() {
		d.closeManagementDialog(d.imagesTable)
	})

	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			d.closeManagementDialog(d.imagesTable)
			return nil
		}
		return event
	})

	d.openManagementDialog(form, form)
}

func (d *Dashboard) openBuildImageDialog() {
	if !d.requireWritableManager() {
		return
	}

	defaultHost := "local"
	if img, ok := d.selectedImage(); ok && img.Host != "" {
		defaultHost = img.Host
	}

	form := tview.NewForm()
	form.SetBorder(true).
		SetTitle(" Build Image ").
		SetTitleAlign(tview.AlignLeft).
		SetBorderColor(d.theme.Accent).
		SetTitleColor(d.theme.Title)

	form.AddInputField("Context Dir", ".", 40, nil, nil)
	form.AddInputField("Dockerfile", "Dockerfile", 30, nil, nil)
	form.AddInputField("Tag", "", 30, nil, nil)
	form.AddInputField("Host", defaultHost, 20, nil, nil)
	form.AddCheckbox("No Cache", false, nil)

	form.AddButton("Build", func() {
		ctxDir := strings.TrimSpace(form.GetFormItemByLabel("Context Dir").(*tview.InputField).GetText())
		if ctxDir == "" {
			d.showStatusError("Context directory must not be empty")
			return
		}
		dockerfile := strings.TrimSpace(form.GetFormItemByLabel("Dockerfile").(*tview.InputField).GetText())
		if dockerfile == "" {
			dockerfile = "Dockerfile"
		}
		tag := strings.TrimSpace(form.GetFormItemByLabel("Tag").(*tview.InputField).GetText())
		host := strings.TrimSpace(form.GetFormItemByLabel("Host").(*tview.InputField).GetText())
		if host == "" {
			host = "local"
		}
		noCache := form.GetFormItemByLabel("No Cache").(*tview.Checkbox).IsChecked()

		label := tag
		if label == "" {
			label = ctxDir
		}

		d.closeManagementDialog(d.imagesTable)
		d.showStatusInfo(fmt.Sprintf("Building %s...", label))

		req := docker.ImageBuildRequest{
			ContextDir: ctxDir,
			Dockerfile: dockerfile,
			Tag:        tag,
			NoCache:    noCache,
		}

		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()

			err := d.manager.BuildImage(ctx, host, req, func(progress string) {
				d.queueUI(func() {
					d.showStatusInfo(fmt.Sprintf("Build %s: %s", label, progress))
				})
			})
			d.queueUI(func() {
				if err != nil {
					d.showStatusError(fmt.Sprintf("Build %s failed: %v", label, err))
					return
				}
				d.showStatusOK(fmt.Sprintf("Built %s", label))
				d.refreshImagesModal()
			})
		}()
	})

	form.AddButton("Cancel", func() {
		d.closeManagementDialog(d.imagesTable)
	})

	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			d.closeManagementDialog(d.imagesTable)
			return nil
		}
		return event
	})

	d.openManagementDialog(form, form)
}

func (d *Dashboard) confirmRemoveSelectedImage(force bool) {
	if !d.requireWritableManager() {
		return
	}
	img, ok := d.selectedImage()
	if !ok {
		d.showStatusError("No image selected")
		return
	}

	label := imageLabel(img)
	execRemove := func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			_, err := d.manager.RemoveImage(ctx, img.Host, img.ID, force)
			d.queueUI(func() {
				if err != nil {
					d.showStatusError(fmt.Sprintf("Remove %s failed: %v", label, err))
					return
				}
				d.showStatusOK(fmt.Sprintf("Removed %s", label))
				d.refreshImagesModal()
			})
		}()
	}

	if d.manager.ConfirmActions() {
		title := "Remove Image"
		prompt := fmt.Sprintf("Remove image %s on %s?", label, d.formatHostTarget(img.Host, img.ShortID))
		if force {
			title = "Force Remove Image"
			prompt = fmt.Sprintf("Force remove image %s on %s?", label, d.formatHostTarget(img.Host, img.ShortID))
		}
		d.showConfirmDialog(title, prompt, d.imagesTable, execRemove)
		return
	}

	execRemove()
}

func imageLabel(img docker.ImageInfo) string {
	if len(img.RepoTags) > 0 {
		return strings.Join(img.RepoTags, ", ")
	}
	return "<none>:<none>"
}

func shortImageID(img docker.ImageInfo) string {
	if img.ShortID != "" {
		return img.ShortID
	}
	return shortLayerID(img.ID)
}

func shortLayerID(id string) string {
	clean := strings.TrimPrefix(strings.TrimSpace(id), "sha256:")
	if clean == "" {
		return "<missing>"
	}
	if len(clean) > 12 {
		return clean[:12]
	}
	return clean
}
