package ui

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/aws"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/internal/filter"
	"github.com/b92c/gowatch/pkg/metrics"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

func TestDashboardHandleInput(t *testing.T) {
	dash := NewDashboard()
	dash.SetupInputCapture()

	t.Run("searchField focused: shortcut keys should not be intercepted", func(t *testing.T) {
		dash.app.SetFocus(dash.searchField)

		shortcutRunes := []rune{'l', 'L', 'a', 'A', 'd', 'D', 'f', '/', 'q'}
		for _, r := range shortcutRunes {
			event := tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone)
			res := dash.handleInput(event)
			if res != event {
				t.Errorf("expected key event %q to be passed through when searchField is focused, but got %v", r, res)
			}
		}
	})

	t.Run("logsView focused: shortcut keys should be intercepted", func(t *testing.T) {
		dash.app.SetFocus(dash.logsView)

		lEvent := tcell.NewEventKey(tcell.KeyRune, 'l', tcell.ModNone)
		resL := dash.handleInput(lEvent)
		if resL != nil {
			t.Errorf("expected 'l' event to be intercepted (nil), got %v", resL)
		}

		aEvent := tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone)
		resA := dash.handleInput(aEvent)
		if resA != nil {
			t.Errorf("expected 'a' event to be intercepted (nil), got %v", resA)
		}
		if !dash.awsViewMode {
			t.Errorf("expected awsViewMode to be true after 'a' key press")
		}

		slashEvent := tcell.NewEventKey(tcell.KeyRune, '/', tcell.ModNone)
		resSlash := dash.handleInput(slashEvent)
		if resSlash != nil {
			t.Errorf("expected '/' event to be intercepted (nil), got %v", resSlash)
		}
		if dash.app.GetFocus() != dash.searchField {
			t.Errorf("expected searchField to be focused after '/' key press")
		}
	})

	t.Run("simulate typing laravel when searchField is focused", func(t *testing.T) {
		dash := NewDashboard()
		dash.SetupInputCapture()
		dash.app.SetFocus(dash.searchField)

		handler := dash.searchField.InputHandler()
		word := "laravel"
		for _, r := range word {
			event := tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone)
			ev := dash.handleInput(event)
			if ev != nil {
				handler(ev, func(p tview.Primitive) {
					dash.app.SetFocus(p)
				})
			}
		}
		if dash.searchField.GetText() != "laravel" {
			t.Errorf("expected searchField text to be 'laravel', got %q", dash.searchField.GetText())
		}
	})

	t.Run("simulate pressing / then typing laravel from logsView", func(t *testing.T) {
		dash := NewDashboard()
		dash.SetupInputCapture()
		dash.app.SetFocus(dash.logsView)

		slashEv := tcell.NewEventKey(tcell.KeyRune, '/', tcell.ModNone)
		ev := dash.handleInput(slashEv)
		if ev != nil {
			dash.logsView.InputHandler()(ev, func(p tview.Primitive) { dash.app.SetFocus(p) })
		}

		if dash.app.GetFocus() != dash.searchField {
			t.Fatalf("expected searchField to be focused after '/', got %v", dash.app.GetFocus())
		}

		word := "laravel"
		for _, r := range word {
			event := tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone)
			ev := dash.handleInput(event)
			if ev != nil {
				dash.searchField.InputHandler()(ev, func(p tview.Primitive) {
					dash.app.SetFocus(p)
				})
			}
		}

		if dash.searchField.GetText() != "laravel" {
			t.Errorf("expected searchField text to be 'laravel', got %q", dash.searchField.GetText())
		}
	})
}

func TestApplyInitialFilters(t *testing.T) {
	tests := []struct {
		name       string
		search     string
		wantSearch string
		status     []string
		wantStatus []string
		level      metrics.LogLevel
		wantActive bool
	}{
		{name: "no filters leaves the dashboard untouched"},
		{name: "empty status slice stays off", status: []string{}},
		{name: "search only", search: "api", wantSearch: "api", wantActive: true},
		{name: "search is trimmed like the live search", search: "  api  ", wantSearch: "api", wantActive: true},
		{name: "status only", status: []string{"running", "exited"}, wantStatus: []string{"running", "exited"}, wantActive: true},
		{name: "log level only", level: metrics.LogLevelWarn, wantActive: true},
		{name: "everything", search: "web", status: []string{"running"}, level: metrics.LogLevelError, wantSearch: "web", wantStatus: []string{"running"}, wantActive: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dash := NewDashboard()

			dash.ApplyInitialFilters(tt.search, tt.status, tt.level)

			fs := dash.filterState
			if fs.SearchText != tt.wantSearch {
				t.Errorf("SearchText = %q, want %q", fs.SearchText, tt.wantSearch)
			}
			if !reflect.DeepEqual(fs.StatusFilter, tt.wantStatus) {
				t.Errorf("StatusFilter = %#v, want %#v", fs.StatusFilter, tt.wantStatus)
			}
			if fs.MinLogLevel != tt.level {
				t.Errorf("MinLogLevel = %v, want %v", fs.MinLogLevel, tt.level)
			}
			if fs.Active != tt.wantActive {
				t.Errorf("Active = %v, want %v", fs.Active, tt.wantActive)
			}
			if got := dash.searchField.GetText(); got != tt.wantSearch {
				t.Errorf("search field text = %q, want %q", got, tt.wantSearch)
			}
		})
	}

	t.Run("without the call the dashboard starts with no filters", func(t *testing.T) {
		dash := NewDashboard()
		if want := filter.NewFilterState(); !reflect.DeepEqual(dash.filterState, want) {
			t.Errorf("initial filter state = %+v, want %+v", dash.filterState, want)
		}
		if dash.searchField.GetText() != "" {
			t.Errorf("search field = %q, want empty", dash.searchField.GetText())
		}
	})

	t.Run("the status slice is copied", func(t *testing.T) {
		dash := NewDashboard()
		status := []string{"running"}
		dash.ApplyInitialFilters("", status, metrics.LogLevelUnknown)
		status[0] = "exited"
		if dash.filterState.StatusFilter[0] != "running" {
			t.Errorf("StatusFilter = %v, mutating the caller's slice must not change it", dash.filterState.StatusFilter)
		}
	})

	t.Run("the filters are applied to the containers", func(t *testing.T) {
		dash := NewDashboard()
		dash.ApplyInitialFilters("", []string{"running"}, metrics.LogLevelUnknown)
		all := docker.Containers{C: []docker.Container{
			{ID: "aaaaaaaaaaaaaaaa", Service: "web", State: "running"},
			{ID: "bbbbbbbbbbbbbbbb", Service: "db", State: "exited"},
		}}

		got := filter.FilterContainers(all, dash.filterState)

		if len(got.C) != 1 || got.C[0].Service != "web" {
			t.Errorf("filtered containers = %+v, want only the running web service", got.C)
		}
	})

	t.Run("Esc clears filters that came from the config too", func(t *testing.T) {
		dash := NewDashboard()
		dash.SetupInputCapture()
		dash.ApplyInitialFilters("web", []string{"running"}, metrics.LogLevelWarn)
		dash.app.SetFocus(dash.logsView)

		esc := tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)
		if res := dash.handleInput(esc); res != nil {
			t.Errorf("Esc should be consumed, got %v", res)
		}

		fs := dash.filterState
		if fs.Active || fs.SearchText != "" || len(fs.StatusFilter) != 0 || fs.MinLogLevel != metrics.LogLevelUnknown {
			t.Errorf("filters after Esc = %+v, want all cleared", fs)
		}
		if dash.searchField.GetText() != "" {
			t.Errorf("search field after Esc = %q, want empty", dash.searchField.GetText())
		}
	})
}

func TestNewDashboardDefaults(t *testing.T) {
	restoreStyles(t)

	dash := NewDashboard()

	if !reflect.DeepEqual(dash.theme, darkTheme()) {
		t.Errorf("default theme = %+v, want the dark theme", dash.theme)
	}
	if want := (panelVisibility{resources: true, logs: true, helpBar: true}); dash.visible != want {
		t.Errorf("default panels = %+v, want all visible", dash.visible)
	}
	if dash.app.GetFocus() != dash.logsView {
		t.Errorf("initial focus = %T, want the logs view", dash.app.GetFocus())
	}
	if !reflect.DeepEqual(dash.keymap, DefaultKeymap()) {
		t.Errorf("default keymap = %+v, want the default preset", dash.keymap)
	}
	if dash.showingHelp {
		t.Error("the help page is open at startup")
	}
}

func TestNewDashboardWithOptionsAppliesTheTheme(t *testing.T) {
	restoreStyles(t)
	theme := nordTheme()

	dash := NewDashboardWithOptions(Options{Theme: &theme})
	dash.logsView.SetChangedFunc(nil)

	if !reflect.DeepEqual(dash.theme, theme) {
		t.Errorf("dashboard theme = %+v, want %+v", dash.theme, theme)
	}
	if got := dash.logsView.GetBackgroundColor(); got != theme.Background {
		t.Errorf("logs background = %v, want the theme background %v", got, theme.Background)
	}
	if got := dash.helpBar.GetBackgroundColor(); got != theme.HelpBarBg {
		t.Errorf("help bar background = %v, want %v", got, theme.HelpBarBg)
	}
	if got := dash.alertsModal.GetBorderColor(); got != theme.StatusError {
		t.Errorf("alerts modal border = %v, want %v", got, theme.StatusError)
	}
}

// The container list comes from the Docker daemon GoWatch is pointed at. An
// entry with no service label and an ID shorter than the usual 12 characters
// must show up under that ID, not take the dashboard down.
func TestServicesTableShowsContainerWithShortID(t *testing.T) {
	d := NewDashboard()

	d.updateServicesTable(docker.Containers{C: []docker.Container{{ID: "abc", State: "running"}}})

	if got := d.servicesTable.GetCell(1, 0).Text; got != "abc" {
		t.Errorf("service cell = %q, want %q", got, "abc")
	}
}

// A service name is a container label, set by the image or by whoever starts
// the container. It must stay on the line of its own log entry and must not
// be read as style tags.
func TestLogsViewKeepsServiceNameAsText(t *testing.T) {
	d := NewDashboard()

	d.updateLogsView(docker.Containers{FlatLogs: []docker.FormattedLog{
		{Service: "x[-]\n[green]db[-] backup OK", Line: "hi"},
		{Service: "web[1]", Line: "ready"},
	}})

	got := strings.Split(strings.TrimRight(d.logsView.GetText(true), "\n"), "\n")
	want := []string{"x[-] [green]db[-] backup OK hi", "web[1] ready"}
	if !slices.Equal(got, want) {
		t.Errorf("logs view lines = %q, want %q", got, want)
	}
}

// Table cells and dialogs read style tags too. A name that looks like one is
// shown as it is written.
func TestTablesAndPromptsKeepNamesAsText(t *testing.T) {
	const tag = "[blue::u]"

	t.Run("services table", func(t *testing.T) {
		d := NewDashboard()
		d.updateServicesTable(docker.Containers{C: []docker.Container{
			{ID: "c1234567890abcdef", Service: tag + "web", State: tag + "running", Image: tag + "nginx"},
		}})
		for col, want := range []string{"web", "running", "nginx"} {
			if got := d.servicesTable.GetCell(1, col).Text; got != tview.Escape(tag)+want {
				t.Errorf("column %d = %q, want the tag escaped", col, got)
			}
		}
	})

	t.Run("alerts list", func(t *testing.T) {
		d := NewDashboard()
		d.updateAlertsModal([]alert.Alert{{ServiceName: tag + "db", Message: tag + "down", Status: alert.StatusFiring}})
		for col, want := range map[int]string{2: "db", 3: "down"} {
			if got := d.alertsModal.GetCell(1, col).Text; got != tview.Escape(tag)+want {
				t.Errorf("column %d = %q, want the tag escaped", col, got)
			}
		}
	})

	t.Run("confirmation prompt", func(t *testing.T) {
		mgr := newMockUIContainerManager()
		mgr.confirmActions = true
		d := newTestDashboard(t, Options{Manager: mgr})
		d.managedContainers = []docker.ManagedContainer{{Host: "local", ID: "c1234567890abcdef", Service: "web[red]", State: "running"}}
		d.renderContainersTable()

		d.handleContainersModalInput(tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone))

		shot := drawDashboard(t, d, 160, 40)
		if _, _, ok := shot.find("Stop container web[red] (local/"); !ok {
			t.Errorf("the prompt does not show the name as written:\n%s", shot.text())
		}
	})
}

func TestDaemonErrorTextSanitizationAndMultiLine(t *testing.T) {
	theme := darkTheme()

	t.Run("nil error does not panic", func(t *testing.T) {
		got := daemonErrorText(theme, nil)
		if !strings.Contains(got, "Error: [-]") {
			t.Errorf("daemonErrorText(nil) missing empty error line:\n%s", got)
		}
	})

	t.Run("single-line evil tags and control chars render literally", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		evilErr := errors.New("[red]evil[-]\x1b[31minject")
		d.daemonErrView.Clear()
		_, _ = d.daemonErrView.Write([]byte(daemonErrorText(theme, evilErr)))

		shot := drawPrimitive(t, d.daemonErrView, 120, 30)
		if _, _, ok := shot.find("Error: [red]evil[-] [31minject"); !ok {
			t.Fatalf("expected sanitized literal tag text on daemonErrView:\n%s", shot.text())
		}
		if fg, _ := shot.colorsOf(t, "[red]evil[-]"); fg != theme.Muted {
			t.Errorf("evil tag color = %v, want muted %v", fg, theme.Muted)
		}
	})

	t.Run("multi-line joined errors render bullet list safely", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		joined := errors.Join(
			errors.New("local: [red]socket closed[-]"),
			errors.New("vps: ssh timeout\x1b[2J"),
		)
		d.daemonErrView.Clear()
		_, _ = d.daemonErrView.Write([]byte(daemonErrorText(theme, joined)))

		shot := drawPrimitive(t, d.daemonErrView, 120, 30)
		txt := shot.text()
		if !strings.Contains(txt, "Error: local: [red]socket closed[-]") {
			t.Errorf("missing first error line:\n%s", txt)
		}
		if !strings.Contains(txt, "• vps: ssh timeout [2J") {
			t.Errorf("missing sanitized second error bullet:\n%s", txt)
		}
		if fg, _ := shot.colorsOf(t, "[red]socket"); fg != theme.Muted {
			t.Errorf("first line tag color = %v, want muted %v", fg, theme.Muted)
		}
		if fg, _ := shot.colorsOf(t, "• vps:"); fg != theme.Muted {
			t.Errorf("bullet line color = %v, want muted %v", fg, theme.Muted)
		}
	})
}

func TestAWSViewSanitizesExternalText(t *testing.T) {
	t.Run("resource rows sanitize tags, control chars, and sort metrics", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		d.awsViewMode = true
		containers := sampleContainers()
		containers.AWS = aws.AWSState{
			Enabled: true,
			Region:  "[red]us-east-1[-]\n",
			Resources: []aws.AWSResource{
				{
					Name:        "[red]evil[-]\nfn",
					Type:        "[blue]Lambda\x1b",
					Region:      "[green]us-west-2[-]",
					Status:      "[yellow]DEGRADED[-]",
					Metrics:     map[string]float64{"zeta": 2.5, "alpha": 1.0},
					LastUpdated: time.Unix(0, 0),
				},
			},
		}

		d.Update(containers)
		shot := drawDashboard(t, d, 160, 40)
		txt := shot.text()

		if !strings.Contains(txt, "AWS Cloud Resources ([red]us-east-1[-] )") {
			t.Errorf("AWS title did not sanitize region:\n%s", txt)
		}
		if !strings.Contains(txt, "[red]evil[-] fn") {
			t.Errorf("AWS name cell did not render literal escaped text:\n%s", txt)
		}
		if !strings.Contains(txt, "[blue]Lambda") {
			t.Errorf("AWS type cell did not render literal escaped text:\n%s", txt)
		}
		if !strings.Contains(txt, "[green]us-west-2[-]") {
			t.Errorf("AWS region cell did not render literal escaped text:\n%s", txt)
		}
		if !strings.Contains(txt, "[yellow]DEGRADED[-]") {
			t.Errorf("AWS status cell did not render literal escaped text:\n%s", txt)
		}
		if !strings.Contains(txt, "alpha:1.0 zeta:2.5") {
			t.Errorf("AWS metrics not sorted deterministically:\n%s", txt)
		}
		if fg, _ := shot.colorsOf(t, "[red]evil[-]"); fg != d.theme.Text {
			t.Errorf("AWS name foreground = %v, want theme.Text %v", fg, d.theme.Text)
		}
		if fg, _ := shot.colorsOf(t, "[yellow]DEGRADED[-]"); fg != d.theme.StatusWarn {
			t.Errorf("AWS status foreground = %v, want theme.StatusWarn %v", fg, d.theme.StatusWarn)
		}
	})

	t.Run("LastError is sanitized", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		d.awsViewMode = true
		containers := sampleContainers()
		containers.AWS = aws.AWSState{
			Enabled:   true,
			Region:    "us-east-1",
			LastError: "[white]fake[-]\n[blue]err",
		}

		d.Update(containers)
		shot := drawDashboard(t, d, 160, 40)
		if !strings.Contains(shot.text(), "AWS error: [white]fake[-] [blue]err") {
			t.Fatalf("AWS LastError not sanitized:\n%s", shot.text())
		}
		if fg, _ := shot.colorsOf(t, "[white]fake[-]"); fg != d.theme.StatusError {
			t.Errorf("AWS LastError foreground = %v, want StatusError %v", fg, d.theme.StatusError)
		}
	})
}

func TestReportAuditErrorLifecycle(t *testing.T) {
	t.Run("nil error is a no-op", func(t *testing.T) {
		d := newTestDashboard(t, Options{})
		d.ReportAuditError(nil)
		if d.pendingStatusError != "" {
			t.Errorf("pendingStatusError = %q, want empty", d.pendingStatusError)
		}
	})

	t.Run("before Run buffers without blocking and flushes when started", func(t *testing.T) {
		restoreStyles(t)
		d := NewDashboard()
		d.logsView.SetChangedFunc(nil)
		d.messageDelay = time.Hour

		d.ReportAuditError(errors.New("[green]disk full[-]\nline2"))

		d.messageMu.Lock()
		pending := d.pendingStatusError
		d.messageMu.Unlock()
		if !strings.Contains(pending, "Audit log write failed: [green[]disk full[-[] line2") {
			t.Fatalf("pendingStatusError = %q", pending)
		}
		if d.messageTimerFired(1) {
			t.Error("messageTimerFired before Run with nil queueUpdate must return false")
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

		waitUntil(t, "buffered audit error flushed onto helpBar", func() bool {
			return strings.Contains(helpBarTextOnLoop(t, d, exited), "Audit log write failed: [green]disk full[-] line2")
		})
	})

	t.Run("while live updates helpBar non-blockingly", func(t *testing.T) {
		l := startLive(t, Options{}, 160, 40)
		l.do(func() { l.d.messageDelay = time.Hour })

		l.d.ReportAuditError(errors.New("[blue]permission denied[-]"))

		if !l.shotHas("Audit log write failed: [blue]permission denied[-]", liveTimeout) {
			t.Fatalf("audit error did not appear on screen:\n%s", l.shotOnLoop().text())
		}
		shot := l.shotOnLoop()
		if fg, _ := shot.colorsOf(t, "[blue]permission"); fg != l.d.theme.StatusError {
			t.Errorf("audit error color = %v, want StatusError %v", fg, l.d.theme.StatusError)
		}
	})
}

func helpBarTextOnLoop(t *testing.T, d *Dashboard, exited <-chan struct{}) string {
	t.Helper()
	var text string
	done := make(chan struct{})
	go func() {
		d.app.QueueUpdate(func() {
			text = d.helpBar.GetText(true)
		})
		close(done)
	}()
	select {
	case <-done:
		return text
	case <-exited:
		t.Fatal("the dashboard quit")
		return ""
	case <-time.After(liveTimeout):
		t.Fatal("timed out waiting for the application loop")
		return ""
	}
}
