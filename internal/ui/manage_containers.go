package ui

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const containersModalTitle = " Container Management (s Start | x Stop | r Restart | e Exec | i Shell | u Limits | R Refresh | Esc Close)"

func newContainersModal(t Theme) *tview.Table {
	table := tview.NewTable().
		SetBorders(true).
		SetSelectable(true, false).
		SetFixed(1, 0)
	table.SetBorder(true).
		SetTitle(containersModalTitle + " ").
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(t.Accent)
	return table
}

func (d *Dashboard) toggleContainersModal() {
	d.showingContainersModal = !d.showingContainersModal
	if d.showingContainersModal {
		d.showingAlertsModal = false
		d.showingTracesModal = false
		d.showingResourcesModal = false
		d.showingImagesModal = false
		d.showingDialog = false
		d.pages.HidePage(managementDialog)
		d.pages.SwitchToPage(containersModalPage)
		d.app.SetFocus(d.containersModal)
		d.refreshManagedContainers()
	} else {
		d.pages.SwitchToPage("dashboard")
		d.app.SetFocus(d.mainPanel())
	}
	audit.Global().RecordAction("toggle_containers_modal", fmt.Sprintf("open=%t", d.showingContainersModal))
}

func (d *Dashboard) refreshManagedContainers() {
	if d.manager == nil {
		d.managedContainers = nil
		d.renderContainersTable()
		return
	}
	go func() {
		containers, err := d.manager.ListManagedContainers(context.Background())
		d.queueUI(func() {
			if err != nil {
				if len(containers) > 0 {
					d.showStatusError("Partial host failure (showing available hosts): " + err.Error())
				} else {
					d.showStatusError(fmt.Sprintf("List containers failed: %v", err))
					return
				}
			}
			d.managedContainers = containers
			d.renderContainersTable()
		})
	}()
}

func (d *Dashboard) renderContainersTable() {
	t := d.theme
	d.containersModal.Clear()
	d.containersModal.SetTitle(containersModalTitle + d.readOnlySuffix() + " ")

	headers := []string{"Host", "Service", "State", "Image", "Status", "ID"}
	for i, h := range headers {
		cell := tview.NewTableCell(h).
			SetTextColor(t.Accent).
			SetAlign(tview.AlignCenter).
			SetSelectable(false)
		d.containersModal.SetCell(0, i, cell)
	}

	if d.manager == nil {
		cell := tview.NewTableCell("Container management unavailable (no Docker manager configured)").
			SetTextColor(t.Muted).
			SetAlign(tview.AlignLeft).
			SetSelectable(false)
		d.containersModal.SetCell(1, 0, cell)
		return
	}

	if len(d.managedContainers) == 0 {
		cell := tview.NewTableCell("No containers found").
			SetTextColor(t.Muted).
			SetAlign(tview.AlignLeft).
			SetSelectable(false)
		d.containersModal.SetCell(1, 0, cell)
		return
	}

	for row, c := range d.managedContainers {
		host := c.Host
		if host == "" {
			host = "local"
		}
		stateColor := containerStateColor(t, c.State)
		cells := []struct {
			text  string
			color tcell.Color
		}{
			{host, t.Muted},
			{c.Service, t.Text},
			{c.State, stateColor},
			{c.Image, t.Text},
			{c.Status, t.Muted},
			{shortContainerID(c.ID), t.Muted},
		}
		for col, cell := range cells {
			tableCell := tview.NewTableCell(cell.text).
				SetTextColor(cell.color).
				SetAlign(tview.AlignLeft)
			d.containersModal.SetCell(row+1, col, tableCell)
		}
	}

	row, _ := d.containersModal.GetSelection()
	if row < 1 || row > len(d.managedContainers) {
		d.containersModal.Select(1, 0)
	}
}

func containerStateColor(t Theme, state string) tcell.Color {
	switch strings.ToLower(state) {
	case "running":
		return t.StatusOK
	case "paused", "restarting", "created":
		return t.StatusWarn
	case "exited", "dead", "removing":
		return t.StatusError
	default:
		return t.Muted
	}
}

func shortContainerID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func (d *Dashboard) selectedManagedContainer() (docker.ManagedContainer, bool) {
	row, _ := d.containersModal.GetSelection()
	idx := row - 1
	if idx < 0 || idx >= len(d.managedContainers) {
		return docker.ManagedContainer{}, false
	}
	return d.managedContainers[idx], true
}

func (d *Dashboard) handleContainersModalInput(event *tcell.EventKey) *tcell.EventKey {
	if event.Key() == tcell.KeyEscape {
		d.toggleContainersModal()
		return nil
	}
	if _, native := scrollKeys[event.Key()]; native {
		return event
	}

	if action, ok := d.keymap.Lookup(event); ok {
		switch {
		case action == ActionHelp:
			d.openHelp()
			return nil
		case action == ActionManageContainers:
			d.toggleContainersModal()
			return nil
		case isScrollAction(action):
			scrollTable(d.containersModal, action)
			return nil
		}
	}

	if event.Key() != tcell.KeyRune {
		return event
	}

	switch event.Rune() {
	case '?':
		d.openHelp()
		return nil
	case 'R':
		d.showStatusInfo("Refreshing containers...")
		d.refreshManagedContainers()
		return nil
	case 's':
		c, ok := d.requireSelectedContainer()
		if !ok {
			return nil
		}
		d.runContainerLifecycle("Starting", "Started", c, d.manager.StartContainer)
		return nil
	case 'x':
		c, ok := d.requireSelectedContainer()
		if !ok {
			return nil
		}
		if d.manager.ConfirmActions() {
			target := d.formatHostTarget(c.Host, shortContainerID(c.ID))
			d.showConfirmDialog(
				"Stop Container",
				fmt.Sprintf("Stop container %s (%s)?", c.Service, target),
				d.containersModal,
				func() {
					d.runContainerLifecycle("Stopping", "Stopped", c, d.manager.StopContainer)
				},
			)
		} else {
			d.runContainerLifecycle("Stopping", "Stopped", c, d.manager.StopContainer)
		}
		return nil
	case 'r':
		c, ok := d.requireSelectedContainer()
		if !ok {
			return nil
		}
		if d.manager.ConfirmActions() {
			target := d.formatHostTarget(c.Host, shortContainerID(c.ID))
			d.showConfirmDialog(
				"Restart Container",
				fmt.Sprintf("Restart container %s (%s)?", c.Service, target),
				d.containersModal,
				func() {
					d.runContainerLifecycle("Restarting", "Restarted", c, d.manager.RestartContainer)
				},
			)
		} else {
			d.runContainerLifecycle("Restarting", "Restarted", c, d.manager.RestartContainer)
		}
		return nil
	case 'e':
		c, ok := d.requireSelectedContainer()
		if !ok {
			return nil
		}
		d.openExecForm(c)
		return nil
	case 'i':
		c, ok := d.requireSelectedContainer()
		if !ok {
			return nil
		}
		d.openInteractiveShell(c)
		return nil
	case 'u':
		c, ok := d.requireSelectedContainer()
		if !ok {
			return nil
		}
		d.openLimitsForm(c)
		return nil
	}

	return event
}

func (d *Dashboard) requireSelectedContainer() (docker.ManagedContainer, bool) {
	if !d.requireWritableManager() {
		return docker.ManagedContainer{}, false
	}
	c, ok := d.selectedManagedContainer()
	if !ok {
		d.showStatusError("No container selected")
		return docker.ManagedContainer{}, false
	}
	return c, true
}

func (d *Dashboard) runContainerLifecycle(
	verbIng, verbPast string,
	c docker.ManagedContainer,
	op func(context.Context, string, string) error,
) {
	d.showStatusInfo(fmt.Sprintf("%s %s...", verbIng, c.Service))
	go func() {
		err := op(context.Background(), c.Host, c.ID)
		d.queueUI(func() {
			if err != nil {
				d.showStatusError(fmt.Sprintf("%s %s failed: %v", verbIng, c.Service, err))
				return
			}
			d.showStatusOK(fmt.Sprintf("%s %s", verbPast, c.Service))
			d.refreshManagedContainers()
		})
	}()
}

func (d *Dashboard) openExecForm(c docker.ManagedContainer) {
	form := tview.NewForm()
	form.AddInputField("Command", "", 50, nil, nil)
	form.AddButton("Run", func() {
		cmdField := form.GetFormItemByLabel("Command").(*tview.InputField)
		rawCmd := cmdField.GetText()
		argv, err := docker.SplitCommand(rawCmd)
		if err != nil {
			d.showStatusError(fmt.Sprintf("Invalid command: %v", err))
			return
		}
		d.closeManagementDialog(d.containersModal)
		d.showStatusInfo(fmt.Sprintf("Executing in %s...", c.Service))
		go func() {
			res, execErr := d.manager.ExecCommand(context.Background(), c.Host, c.ID, argv)
			d.queueUI(func() {
				if execErr != nil {
					d.showStatusError(fmt.Sprintf("Exec failed: %v", execErr))
					return
				}
				d.showExecOutputDialog(c, rawCmd, res)
			})
		}()
	})
	form.AddButton("Cancel", func() {
		d.closeManagementDialog(d.containersModal)
	})
	form.SetBorder(true).
		SetTitle(fmt.Sprintf(" Exec in %s ", c.Service)).
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(d.theme.Accent)
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			d.closeManagementDialog(d.containersModal)
			return nil
		}
		return event
	})
	d.openManagementDialog(form, form)
}

func (d *Dashboard) showExecOutputDialog(c docker.ManagedContainer, cmd string, res docker.ExecResult) {
	t := d.theme
	var b strings.Builder
	b.WriteString(fmt.Sprintf("%sCommand:[-] %s\n", t.Tag(t.Accent), tview.Escape(cmd)))
	exitTag := t.Tag(t.StatusOK)
	if res.ExitCode != 0 {
		exitTag = t.Tag(t.StatusError)
	}
	b.WriteString(fmt.Sprintf("%sExit Code: %d[-]\n", exitTag, res.ExitCode))
	if res.Truncated {
		b.WriteString(t.Tag(t.StatusWarn) + "Notice: output was truncated[-]\n")
	}
	b.WriteString("\n" + t.Tag(t.Accent) + "--- STDOUT ---[-]\n")
	if res.Stdout == "" {
		b.WriteString(t.Tag(t.Muted) + "(empty)[-]\n")
	} else {
		b.WriteString(tview.Escape(res.Stdout))
		if !strings.HasSuffix(res.Stdout, "\n") {
			b.WriteByte('\n')
		}
	}
	b.WriteString("\n" + t.Tag(t.Accent) + "--- STDERR ---[-]\n")
	if res.Stderr == "" {
		b.WriteString(t.Tag(t.Muted) + "(empty)[-]\n")
	} else {
		b.WriteString(tview.Escape(res.Stderr))
		if !strings.HasSuffix(res.Stderr, "\n") {
			b.WriteByte('\n')
		}
	}

	tv := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true).
		SetText(b.String())
	tv.SetBorder(true).
		SetTitle(fmt.Sprintf(" Exec Output: %s (Esc/Enter/q Close) ", c.Service)).
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(t.Accent)
	tv.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape || event.Key() == tcell.KeyEnter || (event.Key() == tcell.KeyRune && event.Rune() == 'q') {
			d.closeManagementDialog(d.containersModal)
			return nil
		}
		return event
	})
	d.openManagementDialog(tv, tv)
}

func (d *Dashboard) openInteractiveShell(c docker.ManagedContainer) {
	if !d.requireWritableManager() {
		return
	}
	var shellErr error
	suspended := d.app.Suspend(func() {
		shellErr = d.manager.OpenInteractiveShell(
			context.Background(),
			c.Host,
			c.ID,
			d.manager.DefaultShell(),
			os.Stdin,
			os.Stdout,
		)
	})
	if !suspended {
		d.showStatusError("Failed to suspend UI for interactive shell")
		return
	}
	if shellErr != nil {
		d.showStatusError(fmt.Sprintf("Shell error: %v", shellErr))
		return
	}
	d.showStatusOK(fmt.Sprintf("Shell session closed (%s)", c.Service))
}

func (d *Dashboard) openLimitsForm(c docker.ManagedContainer) {
	d.showStatusInfo(fmt.Sprintf("Inspecting limits for %s...", c.Service))
	go func() {
		limits, err := d.manager.InspectContainerResources(context.Background(), c.Host, c.ID)
		d.queueUI(func() {
			if err != nil {
				d.showStatusError(fmt.Sprintf("Inspect limits failed: %v", err))
				return
			}
			d.showLimitsFormDialog(c, limits)
		})
	}()
}

func (d *Dashboard) showLimitsFormDialog(c docker.ManagedContainer, limits docker.ContainerLimits) {
	form := tview.NewForm()
	form.AddInputField("CPUs", strconv.FormatFloat(limits.CPUs, 'f', -1, 64), 20, nil, nil)
	form.AddInputField("Memory (MB)", strconv.FormatInt(limits.MemoryMB, 10), 20, nil, nil)
	form.AddInputField("Memory Swap (MB)", strconv.FormatInt(limits.MemorySwapMB, 10), 20, nil, nil)
	form.AddInputField("CPU Shares", strconv.FormatInt(limits.CPUShares, 10), 20, nil, nil)

	form.AddButton("Apply", func() {
		parsed, err := parseLimitsForm(form)
		if err != nil {
			d.showStatusError(err.Error())
			return
		}
		d.closeManagementDialog(d.containersModal)
		d.showStatusInfo(fmt.Sprintf("Updating limits for %s...", c.Service))
		go func() {
			updateErr := d.manager.UpdateContainerResources(context.Background(), c.Host, c.ID, parsed)
			d.queueUI(func() {
				if updateErr != nil {
					d.showStatusError(fmt.Sprintf("Update limits failed: %v", updateErr))
					return
				}
				d.showStatusOK(fmt.Sprintf("Updated limits for %s", c.Service))
				d.refreshManagedContainers()
			})
		}()
	})
	form.AddButton("Cancel", func() {
		d.closeManagementDialog(d.containersModal)
	})
	form.SetBorder(true).
		SetTitle(fmt.Sprintf(" Resource Limits: %s ", c.Service)).
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(d.theme.Accent)
	form.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			d.closeManagementDialog(d.containersModal)
			return nil
		}
		return event
	})
	d.openManagementDialog(form, form)
}

func parseLimitsForm(form *tview.Form) (docker.ContainerLimits, error) {
	cpusText := strings.TrimSpace(form.GetFormItemByLabel("CPUs").(*tview.InputField).GetText())
	memText := strings.TrimSpace(form.GetFormItemByLabel("Memory (MB)").(*tview.InputField).GetText())
	swapText := strings.TrimSpace(form.GetFormItemByLabel("Memory Swap (MB)").(*tview.InputField).GetText())
	sharesText := strings.TrimSpace(form.GetFormItemByLabel("CPU Shares").(*tview.InputField).GetText())

	var cpus float64
	if cpusText != "" {
		v, err := strconv.ParseFloat(cpusText, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return docker.ContainerLimits{}, fmt.Errorf("invalid CPUs %q", cpusText)
		}
		cpus = v
	}

	memMB, err := parseOptionalInt64(memText, "Memory (MB)")
	if err != nil {
		return docker.ContainerLimits{}, err
	}
	if memMB < 0 || (memMB > 0 && memMB < 6) {
		return docker.ContainerLimits{}, fmt.Errorf("memory must be 0 or >= 6 MB")
	}

	swapMB, err := parseOptionalInt64(swapText, "Memory Swap (MB)")
	if err != nil {
		return docker.ContainerLimits{}, err
	}
	if swapMB < -1 {
		return docker.ContainerLimits{}, fmt.Errorf("memory swap must be >= -1")
	}

	shares, err := parseOptionalInt64(sharesText, "CPU Shares")
	if err != nil {
		return docker.ContainerLimits{}, err
	}
	if shares < 0 || shares == 1 || shares > 262144 {
		return docker.ContainerLimits{}, fmt.Errorf("CPU shares must be 0 or between 2 and 262144")
	}

	return docker.ContainerLimits{
		CPUs:         cpus,
		MemoryMB:     memMB,
		MemorySwapMB: swapMB,
		CPUShares:    shares,
	}, nil
}

func parseOptionalInt64(raw, label string) (int64, error) {
	if raw == "" {
		return 0, nil
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q", label, raw)
	}
	return v, nil
}
