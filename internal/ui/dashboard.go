package ui

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/config"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/internal/filter"
	"github.com/b92c/gowatch/internal/trace"
	"github.com/b92c/gowatch/pkg/metrics"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type Dashboard struct {
	daemonError            error
	keymap                 Keymap
	manager                ContainerManager
	queueUpdate            func(func())
	app                    *tview.Application
	pages                  *tview.Pages
	daemonErrView          *tview.TextView
	servicesTable          *tview.Table
	alertsModal            *tview.Table
	tracesModal            *tview.TextView
	containersModal        *tview.Table
	resourcesModal         *tview.Flex
	resourcesTable         *tview.Table
	resourcesDetail        *tview.TextView
	imagesModal            *tview.Flex
	imagesTable            *tview.Table
	imagesLayers           *tview.TextView
	dialogContainer        *tview.Flex
	grid                   *tview.Grid
	searchField            *tview.InputField
	logsView               *tview.TextView
	resourcesView          *tview.TextView
	messageTimer           *time.Timer
	helpBar                *tview.TextView
	errorHelpBar           *tview.TextView
	helpTable              *tview.Table
	filterPersistPath      string
	pendingStatusError     string
	lastHostFailureKey     string
	serviceOrder           []string
	alertRowIDs            []string
	managedContainers      []docker.ManagedContainer
	managedNetworks        []docker.NetworkInfo
	managedVolumes         []docker.VolumeInfo
	managedImages          []docker.ImageInfo
	filterState            filter.FilterState
	shown                  shownSnapshot
	theme                  Theme
	resourcesTab           int
	messageSeq             uint64
	messageDelay           time.Duration
	messageMu              sync.Mutex
	shownMu                sync.Mutex
	started                atomic.Bool
	stopped                atomic.Bool
	visible                panelVisibility
	userScrolling          bool
	firstRender            bool
	awsViewMode            bool
	showingAlertsModal     bool
	showingTracesModal     bool
	showingContainersModal bool
	showingResourcesModal  bool
	showingImagesModal     bool
	showingDialog          bool
	showingHelp            bool
	showStatsSummary       bool
}

// Options customizes a Dashboard. The zero value gives the built-in look and
// keys: the nord theme, every panel visible with equal heights and the default
// keymap.
type Options struct {
	// Theme is the resolved color theme; nil means the nord theme.
	Theme *Theme
	// Keymap says which key runs which action, as built by BuildKeymap; nil
	// means the default keymap.
	Keymap *Keymap
	// Manager provides Phase 7 container, resource, and image management.
	Manager ContainerManager
	// FilterPersistPath, when non-empty, stores and restores active filters.
	FilterPersistPath string
	// Layout says which panels are shown and their relative heights. It is
	// expected to have passed config.Validate.
	Layout config.LayoutConfig
	// ShowStatsSummary appends min/max/avg to CPU and Memory cells.
	ShowStatsSummary bool
}

// NewDashboard creates a dashboard with the built-in look.
func NewDashboard() *Dashboard {
	return NewDashboardWithOptions(Options{})
}

// NewDashboardWithOptions creates a dashboard with the given theme, keymap and
// layout. It applies the theme to tview's global styles, so it must run before
// another dashboard with a different theme is created.
func NewDashboardWithOptions(opts Options) *Dashboard {
	theme := nordTheme()
	if opts.Theme != nil {
		theme = *opts.Theme
	}
	theme.Apply()

	keymap := DefaultKeymap()
	if opts.Keymap != nil {
		keymap = *opts.Keymap
	}

	app := tview.NewApplication()

	servicesTable := tview.NewTable().
		SetBorders(true).
		SetFixed(1, 0)
	servicesTable.SetBorder(true).SetTitle(" Docker Services ").SetTitleAlign(tview.AlignLeft)

	logsView := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true).
		SetChangedFunc(func() {
			app.Draw()
		})
	logsView.SetBorder(true).SetTitle(" Logs ").SetTitleAlign(tview.AlignLeft)

	resourcesView := tview.NewTextView().
		SetDynamicColors(true)
	resourcesView.SetBorder(true).SetTitle(" System Resources ").SetTitleAlign(tview.AlignLeft)

	helpBar := tview.NewTextView().
		SetDynamicColors(true).
		SetText(helpBarText(theme, keymap))
	helpBar.SetBorder(false)
	helpBar.SetBackgroundColor(theme.HelpBarBg) // the TextView version, which also colors the text cells

	alertsModal := tview.NewTable().
		SetBorders(true).
		SetSelectable(true, false).
		SetFixed(1, 0)
	alertsModal.SetBorder(true).
		SetTitle(alertsModalTitle(theme, keymap)).
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(theme.StatusError)

	tracesModal := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true)
	tracesModal.SetBorder(true).
		SetTitle(" Distributed Traces & Flamegraph (Esc/t Close) ").
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(theme.Accent)

	searchField := tview.NewInputField().
		SetLabel("Search: ").
		SetPlaceholder("name, id or image...").
		SetFieldWidth(0)
	searchField.SetBorder(true).SetTitle(" Filter ")

	daemonErrView := tview.NewTextView().
		SetDynamicColors(true).
		SetTextAlign(tview.AlignLeft)
	daemonErrView.SetBorder(true).
		SetTitle(" ⚠ Docker Daemon Offline ").
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(theme.StatusError)

	errorHelpBar := tview.NewTextView().
		SetDynamicColors(true).
		SetText(errorHelpBarText(theme, keymap))
	errorHelpBar.SetBorder(false)
	errorHelpBar.SetBackgroundColor(theme.HelpBarBg)

	grid := buildGrid(opts.Layout, [panelCount]tview.Primitive{
		panelServices:  servicesTable,
		panelResources: resourcesView,
		panelSearch:    searchField,
		panelLogs:      logsView,
		panelHelpBar:   helpBar,
	})

	errorGrid := tview.NewGrid().
		SetRows(0, 1).
		SetColumns(0).
		AddItem(daemonErrView, 0, 0, 1, 1, 0, 0, false).
		AddItem(errorHelpBar, 1, 0, 1, 1, 0, 0, false)

	helpTable := newHelpTable(theme, keymap)

	containersModal := newContainersModal(theme)
	resourcesModal, resourcesTable, resourcesDetail := newResourcesModal(theme)
	imagesModal, imagesTable, imagesLayers := newImagesModal(theme)
	dialogContainer := tview.NewFlex().SetDirection(tview.FlexRow)

	// The help page is added last, so it is drawn on top of the others.
	pages := tview.NewPages().
		AddPage("dashboard", grid, true, true).
		AddPage("alerts_modal", alertsModal, true, false).
		AddPage("traces_modal", tracesModal, true, false).
		AddPage(containersModalPage, containersModal, true, false).
		AddPage(resourcesModalPage, resourcesModal, true, false).
		AddPage(imagesModalPage, imagesModal, true, false).
		AddPage(managementDialog, dialogContainer, true, false).
		AddPage("error", errorGrid, true, false).
		AddPage(helpPage, helpTable, true, false)

	app.SetRoot(pages, true)
	app.EnableMouse(true)

	dash := &Dashboard{
		app:               app,
		theme:             theme,
		keymap:            keymap,
		manager:           opts.Manager,
		visible:           visibilityOf(opts.Layout),
		showStatsSummary:  opts.ShowStatsSummary,
		filterPersistPath: opts.FilterPersistPath,
		servicesTable:     servicesTable,
		alertsModal:       alertsModal,
		tracesModal:       tracesModal,
		containersModal:   containersModal,
		resourcesModal:    resourcesModal,
		resourcesTable:    resourcesTable,
		resourcesDetail:   resourcesDetail,
		imagesModal:       imagesModal,
		imagesTable:       imagesTable,
		imagesLayers:      imagesLayers,
		dialogContainer:   dialogContainer,
		helpTable:         helpTable,
		logsView:          logsView,
		resourcesView:     resourcesView,
		helpBar:           helpBar,
		errorHelpBar:      errorHelpBar,
		grid:              grid,
		pages:             pages,
		daemonErrView:     daemonErrView,
		searchField:       searchField,
		filterState:       filter.NewFilterState(),
		userScrolling:     false,
		firstRender:       true,
	}
	app.SetFocus(dash.mainPanel())

	logsView.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		dash.userScrolling = true
		return event
	})

	logsView.SetMouseCapture(func(action tview.MouseAction, event *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
		if action == tview.MouseScrollUp || action == tview.MouseScrollDown {
			dash.userScrolling = true
		}
		return action, event
	})

	dash.wireResourcesModalEvents()
	dash.wireImagesModalEvents()

	return dash
}

// ApplyInitialFilters sets the filters the dashboard starts with, for example
// the ones from the config file, and shows the search text in the search field.
// Empty values leave that filter off. Esc still clears all of them.
func (d *Dashboard) ApplyInitialFilters(search string, status []string, minLogLevel metrics.LogLevel) {
	d.filterState.SetSearch(search)
	d.filterState.SetStatusFilter(append([]string(nil), status...))
	d.filterState.SetMinLogLevel(minLogLevel)
	d.searchField.SetText(d.filterState.SearchText)
}

// ApplyLabelFilters sets initial Docker label filters on the dashboard.
func (d *Dashboard) ApplyLabelFilters(labels map[string]string) {
	d.filterState.SetLabelFilters(labels)
}

// RestorePersistedFilters loads previously saved filters when persistence is enabled.
func (d *Dashboard) RestorePersistedFilters() {
	if d.filterPersistPath == "" {
		return
	}
	loaded, err := filter.LoadFilterState(d.filterPersistPath)
	if err != nil || !loaded.Active {
		return
	}
	d.filterState = loaded
	d.searchField.SetText(d.filterState.SearchText)
}

func (d *Dashboard) savePersistedFilters() {
	if d.filterPersistPath == "" {
		return
	}
	_ = filter.SaveFilterState(d.filterPersistPath, d.filterState)
}

func (d *Dashboard) Update(containers docker.Containers) {
	fs := d.filterState // one copy for the filtering and for what the export records
	filtered := filter.FilterContainers(containers, fs)
	d.rememberShown(fs, filtered)
	d.serviceOrder = d.serviceOrder[:0]
	for _, c := range containers.C {
		d.serviceOrder = append(d.serviceOrder, serviceLabel(c))
	}
	d.updateServicesTable(filtered)
	if d.visible.resources {
		d.updateResourcesViewWithHosts(filtered.Host, filtered.C, filtered.Traces, containers.Alerts, filtered.HostStatuses)
	}
	if d.visible.logs {
		d.updateLogsView(filtered)
	}
	d.updateAlertsModal(containers.Alerts)
	d.tracesModal.SetText(renderTracesText(d.theme, containers.Traces, containers.FlatLogs))
	d.maybeNotifyHostFailures(filtered.HostStatuses)
}

func (d *Dashboard) SetupInputCapture() {
	d.searchField.SetChangedFunc(func(text string) {
		d.filterState.SetSearch(text)
	})

	d.searchField.SetInputCapture(func(event *tcell.EventKey) *tcell.EventKey {
		if event.Key() == tcell.KeyEscape {
			d.filterState.Clear()
			d.savePersistedFilters()
			d.searchField.SetText("")
			d.app.SetFocus(d.mainPanel())
			return nil
		}
		if event.Key() == tcell.KeyEnter {
			d.filterState.SetSearch(d.searchField.GetText())
			d.savePersistedFilters()
			d.app.SetFocus(d.mainPanel())
			return nil
		}
		return event
	})
}

func (d *Dashboard) updateServicesTable(containers docker.Containers) {
	t := d.theme
	d.servicesTable.Clear()

	if d.awsViewMode {
		d.servicesTable.SetTitle(fmt.Sprintf(" AWS Cloud Resources (%s) ", plainText(containers.AWS.Region)))
		headers := []string{"Resource Name", "Type", "Region", "Status", "Metrics Summary", "Last Updated"}
		for i, header := range headers {
			cell := tview.NewTableCell(header).
				SetTextColor(t.Accent).
				SetAlign(tview.AlignCenter).
				SetSelectable(false)
			d.servicesTable.SetCell(0, i, cell)
		}

		if len(containers.AWS.Resources) == 0 {
			statusText := "No AWS resources found"
			statusColor := t.Muted
			if !containers.AWS.Enabled {
				statusText = "AWS integration disabled (set aws.enabled: true or AWS_* env vars)"
			} else if containers.AWS.LastError != "" {
				statusText = "AWS error: " + plainText(containers.AWS.LastError)
				statusColor = t.StatusError
			}
			d.servicesTable.SetCell(1, 0, tview.NewTableCell(statusText).SetTextColor(statusColor).SetAlign(tview.AlignLeft))
			return
		}

		for row, r := range containers.AWS.Resources {
			statusColor := t.StatusOK
			if r.Status != "Active" && r.Status != "CREATE_COMPLETE" && r.Status != "OK" {
				statusColor = t.StatusWarn
			}

			metricsStr := formatAWSMetrics(r.Metrics)

			cells := []struct {
				text  string
				color tcell.Color
			}{
				{plainText(r.Name), t.Text},
				{plainText(r.Type), t.Info},
				{plainText(r.Region), t.Muted},
				{plainText(r.Status), statusColor},
				{plainText(metricsStr), t.Text},
				{r.LastUpdated.Format("15:04:05"), t.Muted},
			}

			for col, cell := range cells {
				tableCell := tview.NewTableCell(cell.text).
					SetTextColor(cell.color).
					SetAlign(tview.AlignLeft)
				d.servicesTable.SetCell(row+1, col, tableCell)
			}
		}
		return
	}

	if len(containers.HostStatuses) > 0 {
		d.servicesTable.SetTitle(" Docker Services | " + formatHostStatusBar(t, containers.HostStatuses) + " ")
	} else {
		d.servicesTable.SetTitle(" Docker Services ")
	}

	headers := []string{"Service", "State", "Image", "CPU %", "Memory", "Net Rx/Tx", "Net Pkts", "Disk R/W", "Disk Ops", "PIDs", "OOM", "Logs"}
	for i, header := range headers {
		cell := tview.NewTableCell(header).
			SetTextColor(t.Accent).
			SetAlign(tview.AlignCenter).
			SetSelectable(false)
		if i == 2 {
			cell.SetMaxWidth(25)
		}
		d.servicesTable.SetCell(0, i, cell)
	}

	for row, c := range containers.C {
		serviceName := serviceLabel(c)

		stateColor := t.StatusOK
		if c.State != "running" {
			stateColor = t.StatusError
		}

		cpuSpark := tview.Escape(RenderSparkline(c.CPUHistory, 10))
		memSpark := tview.Escape(RenderSparkline(c.MemHistory, 10))

		memMB := fmt.Sprintf("%.2f MB", float64(c.MemUsage)/1024/1024)
		cpuStr := fmt.Sprintf("%s %.2f%%", cpuSpark, c.CPUPercent)
		memStr := fmt.Sprintf("%s %s", memSpark, memMB)
		if d.showStatsSummary {
			cpuStr += " (" + metrics.FormatStatsSummary(c.CPUHistory, "%") + ")"
			memStr += " (" + metrics.FormatByteStatsSummaryMB(c.MemHistory) + ")"
		}

		netBytes := fmt.Sprintf("%s/%s", formatBytes(c.NetRxBytes), formatBytes(c.NetTxBytes))
		netPackets := fmt.Sprintf("%d/%d", c.NetRxPackets, c.NetTxPackets)
		diskBytes := fmt.Sprintf("%s/%s", formatBytes(c.DiskReadBytes), formatBytes(c.DiskWriteBytes))
		diskOps := fmt.Sprintf("%d/%d", c.DiskReadOps, c.DiskWriteOps)
		pids := fmt.Sprintf("%d", c.PIDsCurrent)
		oomEvents := fmt.Sprintf("%d", c.OOMEvents)
		logCount := fmt.Sprintf("%d lines", len(c.Log))
		oomColor := t.StatusOK
		if c.OOMEvents > 0 {
			oomColor = t.StatusError
		}

		cells := []struct {
			text  string
			color tcell.Color
		}{
			{plainText(serviceName), t.Text},
			{plainText(c.State), stateColor},
			{plainText(c.Image), t.Info},
			{cpuStr, t.Text},
			{memStr, t.Text},
			{netBytes, t.Text},
			{netPackets, t.Text},
			{diskBytes, t.Text},
			{diskOps, t.Text},
			{pids, t.Text},
			{oomEvents, oomColor},
			{logCount, t.Muted},
		}

		for col, cell := range cells {
			tableCell := tview.NewTableCell(cell.text).
				SetTextColor(cell.color).
				SetAlign(tview.AlignLeft)
			if col == 2 {
				tableCell.SetMaxWidth(25)
			}
			d.servicesTable.SetCell(row+1, col, tableCell)
		}
	}
}

func formatBytes(value uint64) string {
	const unit = 1024.0
	bytes := float64(value)
	if bytes < unit {
		return fmt.Sprintf("%d B", value)
	}
	if bytes < unit*unit {
		return fmt.Sprintf("%.1f KB", bytes/unit)
	}
	if bytes < unit*unit*unit {
		return fmt.Sprintf("%.1f MB", bytes/(unit*unit))
	}
	return fmt.Sprintf("%.1f GB", bytes/(unit*unit*unit))
}

func (d *Dashboard) updateResourcesView(host metrics.HostInfo, containers []docker.Container, traces []trace.Trace, alerts []alert.Alert) {
	d.updateResourcesViewWithHosts(host, containers, traces, alerts, nil)
}

func (d *Dashboard) updateResourcesViewWithHosts(host metrics.HostInfo, containers []docker.Container, traces []trace.Trace, alerts []alert.Alert, hostStatuses []docker.HostStatus) {
	th := d.theme
	accent, key, muted := th.Tag(th.Accent), th.Tag(th.HelpKey), th.Tag(th.Muted)
	okTag, warnTag, errTag := th.Tag(th.StatusOK), th.Tag(th.StatusWarn), th.Tag(th.StatusError)
	d.resourcesView.Clear()

	var totalCPU float64
	var totalMem uint64
	for _, c := range containers {
		totalCPU += c.CPUPercent
		totalMem += c.MemUsage
	}

	cpuCoresUsed := totalCPU / 100.0

	critCount := 0
	warnCount := 0
	for _, a := range alerts {
		if a.Status == alert.StatusFiring || a.Status == alert.StatusAcknowledged {
			if a.Severity == alert.SeverityCritical {
				critCount++
			} else if a.Severity == alert.SeverityWarning {
				warnCount++
			}
		}
	}

	alertSummary := okTag + "OK[-]"
	if critCount > 0 || warnCount > 0 {
		alertSummary = fmt.Sprintf("%s%d CRIT[-], %s%d WARN[-] (%sw[-] for details)", errTag, critCount, warnTag, warnCount, key)
	}

	fmt.Fprintf(d.resourcesView, accent+"CPU Cores (Total):[-] %d  |  "+accent+"CPU Active:[-] %.2f cores (%.1f%%)  |  "+accent+"Alerts:[-] %s\n", host.CPUCount, cpuCoresUsed, totalCPU, alertSummary)
	fmt.Fprintf(d.resourcesView, accent+"Memory Total:[-] %.2f GB  |  "+accent+"Used:[-] %.2f MB  |  "+accent+"Free:[-] %.2f MB\n", float64(host.MemTotal)/1024/1024/1024, float64(totalMem)/1024/1024, float64(host.MemFree)/1024/1024)

	errTraces := 0
	for _, t := range traces {
		if t.HasError {
			errTraces++
		}
	}
	traceStatus := okTag + "OK[-]"
	if errTraces > 0 {
		traceStatus = fmt.Sprintf("%s%d Error(s)[-]", errTag, errTraces)
	}
	fmt.Fprintf(d.resourcesView, accent+"Traces Active:[-] %d (%s)  |  "+muted+"Updated: %s[-]", len(traces), traceStatus, time.Now().Format("15:04:05"))

	if len(traces) > 0 {
		fmt.Fprintf(d.resourcesView, "\n%sRecent Traces:[-]\n", th.Tag(th.Subheading))
		startIdx := len(traces) - 2
		if startIdx < 0 {
			startIdx = 0
		}
		for i := len(traces) - 1; i >= startIdx; i-- {
			tr := traces[i]
			rootOp := "unknown"
			rootSvc := "unknown"
			if tr.RootSpan != nil {
				rootOp = tr.RootSpan.OperationName
				rootSvc = tr.RootSpan.ServiceName
			}
			errFlag := ""
			if tr.HasError {
				errFlag = " " + errTag + "[ERR][-]"
			}
			tID := tr.TraceID
			if len(tID) > 12 {
				tID = tID[:12]
			}
			fmt.Fprintf(d.resourcesView, "  • "+accent+"%s[-] (%d spans, %v) [%s] %s%s", plainText(tID), len(tr.Spans), tr.Duration.Truncate(time.Millisecond), plainText(rootSvc), plainText(rootOp), errFlag)
		}
	}

	if len(hostStatuses) > 0 {
		fmt.Fprintf(d.resourcesView, "\n%sHosts:[-] %s", accent, formatHostStatusBar(th, hostStatuses))
		for _, h := range hostStatuses {
			if !h.Online && h.Error != "" {
				fmt.Fprintf(d.resourcesView, "\n  %s%s offline:[-] %s%s[-]", errTag, plainText(h.Name), muted, plainText(truncateString(h.Error, 160)))
			}
		}
	}
}

func formatAWSMetrics(m map[string]float64) string {
	if len(m) == 0 {
		return "-"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s:%.1f", k, m[k]))
	}
	return strings.Join(parts, " ")
}

func formatHostStatusBar(t Theme, statuses []docker.HostStatus) string {
	sep := t.Tag(t.Muted) + " | [-]"
	textTag := t.Tag(t.Text)
	okTag := t.Tag(t.StatusOK)
	errTag := t.Tag(t.StatusError)

	parts := make([]string, len(statuses))
	for i, h := range statuses {
		statusTag := errTag
		word := "offline"
		if h.Online {
			statusTag = okTag
			word = "online"
		}
		parts[i] = textTag + plainText(h.Name) + ": " + statusTag + word + "[-]"
	}
	return strings.Join(parts, sep)
}

func truncateString(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-3]) + "..."
}

func (d *Dashboard) updateAlertsModal(alerts []alert.Alert) {
	t := d.theme
	d.alertsModal.Clear()
	d.alertRowIDs = d.alertRowIDs[:0]

	headers := []string{"Status", "Severity", "Service", "Message", "Value", "Fired At"}
	for i, header := range headers {
		cell := tview.NewTableCell(header).
			SetTextColor(t.Accent).
			SetAlign(tview.AlignCenter).
			SetSelectable(false)
		d.alertsModal.SetCell(0, i, cell)
	}

	if len(alerts) == 0 {
		cell := tview.NewTableCell("No active or recent alerts").
			SetTextColor(t.StatusOK).
			SetAlign(tview.AlignCenter)
		d.alertsModal.SetCell(1, 0, cell)
		return
	}

	for row, a := range alerts {
		d.alertRowIDs = append(d.alertRowIDs, a.ID)
		statusColor := t.StatusError
		if a.Status == alert.StatusAcknowledged {
			statusColor = t.StatusWarn
		} else if a.Status == alert.StatusResolved {
			statusColor = t.StatusOK
		}

		severityColor := t.StatusWarn
		if a.Severity == alert.SeverityCritical {
			severityColor = t.StatusError
		}

		firedStr := a.FiredAt.Format("15:04:05")
		valStr := fmt.Sprintf("%.1f", a.Value)

		cells := []struct {
			text  string
			color tcell.Color
		}{
			{string(a.Status), statusColor},
			{string(a.Severity), severityColor},
			{plainText(a.ServiceName), t.Text},
			{plainText(a.Message), t.Text},
			{valStr, t.Text},
			{firedStr, t.Muted},
		}

		for col, cell := range cells {
			tableCell := tview.NewTableCell(cell.text).
				SetTextColor(cell.color).
				SetAlign(tview.AlignLeft)
			d.alertsModal.SetCell(row+1, col, tableCell)
		}
	}
}

// getServiceColor returns the name of the palette color of a service, to be
// used as a tview tag, [name]. It follows the position of the service in the
// container list; services that are not listed get the regular text color.
func (d *Dashboard) getServiceColor(serviceName string, containers docker.Containers) string {
	palette := d.theme.ServicePalette
	if len(palette) > 0 {
		for i, c := range containers.C {
			if serviceLabel(c) == serviceName {
				return colorName(palette[i%len(palette)])
			}
		}
		// A service listed only because its log lines matched the search is not
		// in the filtered list: it gets the color it has among all the services.
		for i, name := range d.serviceOrder {
			if name == serviceName {
				return colorName(palette[i%len(palette)])
			}
		}
	}
	return colorName(d.theme.Text)
}

// serviceLabel is the name a container goes by in the table and the logs: its
// service, or the first 12 characters of its ID.
func serviceLabel(c docker.Container) string {
	if c.Service != "" {
		return c.Service
	}
	if len(c.ID) >= 12 {
		return c.ID[:12]
	}
	return c.ID
}

// plainText makes a value GoWatch does not control (a container label, a
// span field) safe to hand to tview as text, in a view, a table cell or a
// dialog: tview would read "[...]" in it as a style tag, and a line break
// would start a line of its own.
func plainText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return tview.Escape(s)
}

// formatLogBadge returns the tag text of a level badge. The bracketed label is
// escaped so tview renders it literally, and closed with [-:-:-] so
// foreground, background, and attributes (such as bold) never leak into the
// log message or subsequent lines.
func (d *Dashboard) formatLogBadge(level metrics.LogLevel) string {
	t := d.theme
	switch level {
	case metrics.LogLevelFatal:
		return "[" + colorName(t.LogFatalText) + ":" + colorName(t.LogFatal) + ":b]" + tview.Escape("[FATAL]") + "[-:-:-]"
	case metrics.LogLevelError:
		return "[" + colorName(t.LogError) + "::b]" + tview.Escape("[ERROR]") + "[-:-:-]"
	case metrics.LogLevelWarn:
		return "[" + colorName(t.LogWarn) + "::b]" + tview.Escape("[WARN]") + "[-:-:-]"
	case metrics.LogLevelInfo:
		return t.Tag(t.LogInfo) + tview.Escape("[INFO]") + "[-:-:-]"
	case metrics.LogLevelDebug:
		return t.Tag(t.LogDebug) + tview.Escape("[DEBUG]") + "[-:-:-]"
	case metrics.LogLevelTrace:
		return t.Tag(t.LogDebug) + tview.Escape("[TRACE]") + "[-:-:-]"
	default:
		return ""
	}
}

func (d *Dashboard) updateLogsView(containers docker.Containers) {
	row, col := d.logsView.GetScrollOffset()

	title := " Logs "
	if d.filterState.MinLogLevel > metrics.LogLevelUnknown {
		title = fmt.Sprintf(" Logs [%s+] ", d.filterState.MinLogLevel.String())
	}
	d.logsView.SetTitle(title)

	d.logsView.Clear()
	accent := d.theme.Tag(d.theme.Accent)
	for _, fl := range containers.FlatLogs {
		color := d.getServiceColor(fl.Service, containers)
		badge := d.formatLogBadge(fl.Level)
		if badge != "" {
			badge = badge + " "
		}
		fmt.Fprintf(d.logsView, "%s%s[-] %s[%s]%s[-:-:-]\n", accent, plainText(fl.Service), badge, color, tview.Escape(fl.Line))
	}

	if d.firstRender {
		d.logsView.ScrollToEnd()
		d.firstRender = false
	} else if !d.userScrolling {
		d.logsView.ScrollToEnd()
	} else {
		d.logsView.ScrollTo(row, col)
	}
}

func (d *Dashboard) Run() error {
	d.SetupInputCapture()
	d.app.SetInputCapture(d.handleInput)
	d.messageMu.Lock()
	d.started.Store(true)
	pending := d.pendingStatusError
	d.pendingStatusError = ""
	d.messageMu.Unlock()
	if pending != "" {
		d.showMessage(pending)
	}
	defer func() {
		d.stopped.Store(true)
		d.started.Store(false)
	}()
	return d.app.Run()
}

func (d *Dashboard) Stop() {
	d.stopped.Store(true)
	d.started.Store(false)
	d.messageMu.Lock()
	if d.messageTimer != nil {
		d.messageTimer.Stop()
	}
	d.messageMu.Unlock()
	d.app.Stop()
}

// ReportAuditError surfaces an audit log write failure on the status bar.
func (d *Dashboard) ReportAuditError(err error) {
	if d == nil || err == nil {
		return
	}
	msg := d.theme.Tag(d.theme.StatusError) + plainText("Audit log write failed: "+err.Error()) + "[-]"
	d.messageMu.Lock()
	if d.stopped.Load() {
		d.messageMu.Unlock()
		return
	}
	canDispatch := d.started.Load() || d.queueUpdate != nil
	if !canDispatch {
		d.pendingStatusError = msg
		d.messageMu.Unlock()
		return
	}
	d.messageMu.Unlock()
	go d.queueUI(func() { d.showMessage(msg) })
}

func (d *Dashboard) maybeNotifyHostFailures(statuses []docker.HostStatus) {
	if len(statuses) == 0 {
		d.messageMu.Lock()
		d.lastHostFailureKey = ""
		d.messageMu.Unlock()
		return
	}

	var onlineCount int
	var offline []docker.HostStatus
	for _, h := range statuses {
		if h.Online {
			onlineCount++
		} else {
			offline = append(offline, h)
		}
	}

	if len(offline) == 0 || onlineCount == 0 {
		d.messageMu.Lock()
		d.lastHostFailureKey = ""
		d.messageMu.Unlock()
		return
	}

	sigParts := make([]string, len(offline))
	for i, h := range offline {
		sigParts[i] = h.Name + "=" + h.Error
	}
	sig := strings.Join(sigParts, "\n")

	var rawMsg string
	if len(offline) == 1 {
		h := offline[0]
		if h.Error != "" {
			rawMsg = fmt.Sprintf("Host offline (%s): %s", h.Name, truncateString(h.Error, 120))
		} else {
			rawMsg = fmt.Sprintf("Host offline (%s)", h.Name)
		}
	} else {
		names := make([]string, len(offline))
		for i, h := range offline {
			names[i] = h.Name
		}
		rawMsg = fmt.Sprintf("Partial host failure (%d offline: %s)", len(offline), strings.Join(names, ", "))
	}

	formattedMsg := d.theme.Tag(d.theme.StatusError) + plainText(rawMsg) + "[-]"

	d.messageMu.Lock()
	if d.stopped.Load() {
		d.messageMu.Unlock()
		return
	}
	canDispatch := d.started.Load() || d.queueUpdate != nil
	if !canDispatch {
		d.pendingStatusError = formattedMsg
		d.messageMu.Unlock()
		return
	}
	if d.lastHostFailureKey == sig {
		d.messageMu.Unlock()
		return
	}
	d.lastHostFailureKey = sig
	d.messageMu.Unlock()

	go d.queueUI(func() {
		d.showMessage(formattedMsg)
	})
}

func (d *Dashboard) ShowDaemonError(err error) {
	d.app.QueueUpdateDraw(func() {
		d.daemonError = err
		d.daemonErrView.Clear()
		fmt.Fprint(d.daemonErrView, daemonErrorText(d.theme, err))
		d.pages.SwitchToPage("error") // hides the help page too
		d.showingHelp = false
		d.showingTracesModal = false
		d.closeAllManagementModals()
	})
}

func (d *Dashboard) ClearDaemonError() {
	d.app.QueueUpdateDraw(func() {
		if d.daemonError == nil {
			return
		}
		d.daemonError = nil
		d.pages.SwitchToPage("dashboard") // hides the help page too
		d.showingHelp = false
		d.showingTracesModal = false
		d.closeAllManagementModals()
	})
}
