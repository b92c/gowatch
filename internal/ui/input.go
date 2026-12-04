package ui

import (
	"fmt"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// handleInput is the application-wide input capture. It looks the key up in the
// keymap and runs the action bound to it; what it does not consume goes on to
// the primitive with focus.
func (d *Dashboard) handleInput(event *tcell.EventKey) *tcell.EventKey {
	// While the search field has focus every key is typed into it.
	if d.searchField.HasFocus() || d.app.GetFocus() == d.searchField {
		return event
	}
	if d.showingDialog {
		return event
	}
	if d.showingHelp {
		return d.handleHelpInput(event)
	}
	if d.showingContainersModal {
		return d.handleContainersModalInput(event)
	}
	if d.showingResourcesModal {
		return d.handleResourcesModalInput(event)
	}
	if d.showingImagesModal {
		return d.handleImagesModalInput(event)
	}
	// The scroll keys belong to the panel with focus, whatever the keymap says.
	if _, native := scrollKeys[event.Key()]; native {
		return event
	}
	action, ok := d.keymap.Lookup(event)
	if !ok {
		return event
	}
	d.runAction(action)
	return nil
}

// handleHelpInput is handleInput while the help page is open. The keys of the
// help, quit and clear_filter (Esc) actions close it without quitting, the
// scroll actions move through the page, no other action runs, and keys without
// an action (the arrows, Ctrl+C, ...) go on as usual.
func (d *Dashboard) handleHelpInput(event *tcell.EventKey) *tcell.EventKey {
	if event.Key() == tcell.KeyEscape {
		d.closeHelp()
		return nil
	}
	if _, native := scrollKeys[event.Key()]; native {
		return event
	}
	action, ok := d.keymap.Lookup(event)
	if !ok {
		return event
	}
	switch {
	case action == ActionHelp || action == ActionQuit:
		d.closeHelp()
	case isScrollAction(action):
		scrollTable(d.helpTable, action)
	}
	return nil
}

// runAction does what an action says.
func (d *Dashboard) runAction(action Action) {
	switch action {
	case ActionQuit:
		d.Stop()
	case ActionSearch:
		d.app.SetFocus(d.searchField)
	case ActionCycleLogLevel:
		d.filterState.CycleMinLogLevel()
		d.savePersistedFilters()
		audit.Global().RecordAction("cycle_log_level", d.filterState.MinLogLevel.String())
	case ActionCycleStatus:
		d.filterState.CycleStatusFilter()
		if len(d.filterState.StatusFilter) > 0 && d.filterState.StatusFilter[0] != "running" {
			docker.Configure(docker.Options{IncludeAllContainers: true})
		}
		d.savePersistedFilters()
		audit.Global().RecordAction("cycle_status", fmt.Sprintf("%v", d.filterState.StatusFilter))
	case ActionToggleStatsSummary:
		d.showStatsSummary = !d.showStatsSummary
	case ActionToggleTraces:
		d.toggleTracesModal()
		audit.Global().RecordAction("toggle_traces", fmt.Sprintf("open=%t", d.showingTracesModal))
	case ActionExportLogs:
		d.exportLogs()
	case ActionExportReport:
		d.exportReport()
	case ActionDockerView:
		d.awsViewMode = false
	case ActionAWSView:
		d.awsViewMode = true
	case ActionToggleAlerts:
		d.toggleAlertsModal()
		audit.Global().RecordAction("toggle_alerts", fmt.Sprintf("open=%t", d.showingAlertsModal))
	case ActionAcknowledgeAlert:
		d.acknowledgeSelectedAlert()
	case ActionClearResolvedAlerts:
		docker.GetGlobalAlertEngine().ClearResolvedAlerts()
		audit.Global().RecordAction("clear_resolved_alerts", "")
	case ActionManageContainers:
		d.toggleContainersModal()
	case ActionToggleResources:
		d.toggleResourcesModal()
	case ActionToggleImages:
		d.toggleImagesModal()
	case ActionClearFilter:
		d.clearFilters()
	case ActionHelp:
		if d.showingHelp {
			d.closeHelp()
		} else {
			d.openHelp()
		}
	default:
		if isScrollAction(action) {
			d.scroll(action)
		}
	}
}

// toggleAlertsModal shows the alerts list, or goes back to the dashboard.
func (d *Dashboard) toggleAlertsModal() {
	d.showingAlertsModal = !d.showingAlertsModal
	if d.showingAlertsModal {
		d.showingTracesModal = false
		d.pages.SwitchToPage("alerts_modal")
		d.app.SetFocus(d.alertsModal)
	} else {
		d.pages.SwitchToPage("dashboard")
		d.app.SetFocus(d.mainPanel())
	}
}

func (d *Dashboard) toggleTracesModal() {
	d.showingTracesModal = !d.showingTracesModal
	if d.showingTracesModal {
		d.showingAlertsModal = false
		d.pages.SwitchToPage("traces_modal")
		d.app.SetFocus(d.tracesModal)
	} else {
		d.pages.SwitchToPage("dashboard")
		d.app.SetFocus(d.mainPanel())
	}
}

func (d *Dashboard) acknowledgeSelectedAlert() {
	engine := docker.GetGlobalAlertEngine()
	var acked bool
	var label string

	if d.showingAlertsModal {
		row, _ := d.alertsModal.GetSelection()
		idx := row - 1
		if idx >= 0 && idx < len(d.alertRowIDs) {
			alertID := d.alertRowIDs[idx]
			engine.AcknowledgeAlert(alertID)
			acked = true
			label = alertID
		}
	}
	if !acked {
		if a, ok := engine.AcknowledgeFirstFiring(); ok {
			acked = true
			label = a.RuleID
		}
	}

	stats := engine.GetStats()
	if acked {
		audit.Global().RecordAction("acknowledge_alert", label)
		d.showMessage(d.theme.Tag(d.theme.StatusOK) + tview.Escape(fmt.Sprintf("Alert acknowledged (%s) | Firing:%d Ack:%d Resolved:%d", label, stats.Firing, stats.Acknowledged, stats.Resolved)) + "[-]")
		return
	}
	d.showMessage(d.theme.Tag(d.theme.Muted) + tview.Escape(fmt.Sprintf("No firing alerts to acknowledge | Ack:%d Resolved:%d", stats.Acknowledged, stats.Resolved)) + "[-]")
}

// clearFilters closes the alerts list when it is open and otherwise clears every
// filter, including the ones that came from the config file, and gives the focus
// back to the main panel.
func (d *Dashboard) clearFilters() {
	if d.showingAlertsModal {
		d.showingAlertsModal = false
		d.pages.SwitchToPage("dashboard")
		d.app.SetFocus(d.mainPanel())
		return
	}
	if d.showingTracesModal {
		d.showingTracesModal = false
		d.pages.SwitchToPage("dashboard")
		d.app.SetFocus(d.mainPanel())
		return
	}
	if d.showingContainersModal || d.showingResourcesModal || d.showingImagesModal {
		d.closeAllManagementModals()
		d.pages.SwitchToPage("dashboard")
		d.app.SetFocus(d.mainPanel())
		return
	}
	d.filterState.Clear()
	d.savePersistedFilters()
	d.searchField.SetText("")
	d.app.SetFocus(d.mainPanel())
}

// scroll moves what the user is looking at. With the alerts list open that is
// the list; otherwise the logs, and with the logs hidden there is nothing to
// scroll. Only keys that are not scroll keys of the panels get here (j and k in
// the vim preset, for example).
func (d *Dashboard) scroll(action Action) {
	switch {
	case d.showingAlertsModal:
		scrollTable(d.alertsModal, action)
	case d.showingTracesModal:
		scrollTextView(d.tracesModal, action)
	case d.visible.logs:
		d.scrollLogs(action)
	}
}

// scrollLogs scrolls the logs view for a scroll key that the panel does not
// handle itself (j and k in the vim preset, for example). scroll_bottom goes back
// to following the newest line; every other action leaves the view where the user
// put it. The native keys, End included, do not follow: the logs panel marks the
// user as scrolling on any key it receives.
func (d *Dashboard) scrollLogs(action Action) {
	if scrollTextView(d.logsView, action) {
		d.userScrolling = false
		return
	}
	d.userScrolling = true
}

func scrollTextView(view *tview.TextView, action Action) bool {
	row, col := view.GetScrollOffset()
	row = max(row, 0) // negative until the view has been drawn
	_, _, _, height := view.GetInnerRect()
	page := max(height, 1)

	switch action {
	case ActionScrollUp:
		view.ScrollTo(max(row-1, 0), col)
	case ActionScrollDown:
		view.ScrollTo(row+1, col)
	case ActionPageUp:
		view.ScrollTo(max(row-page, 0), col)
	case ActionPageDown:
		view.ScrollTo(row+page, col)
	case ActionScrollTop:
		view.ScrollToBeginning()
	case ActionScrollBottom:
		view.ScrollToEnd()
		return true
	}
	return false
}

// scrollTable moves a table with the key it already understands for the action.
func scrollTable(table *tview.Table, action Action) {
	key, ok := scrollKeyOf[action]
	if !ok {
		return
	}
	table.InputHandler()(tcell.NewEventKey(key, 0, tcell.ModNone), func(tview.Primitive) {})
}
