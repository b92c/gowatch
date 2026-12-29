package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/aws"
	"github.com/b92c/gowatch/internal/config"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/internal/notify"
	"github.com/b92c/gowatch/internal/report"
	"github.com/b92c/gowatch/internal/trace"
	"github.com/b92c/gowatch/internal/ui"
	"github.com/moby/moby/client"
)

// otlpShutdownTimeout bounds how long the OTLP receiver may take to stop.
const otlpShutdownTimeout = 2 * time.Second

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

type cliOptions struct {
	configPath         string
	theme              string
	printDefaultConfig bool
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// parseFlags reads the command line. The flag package reports problems and
// usage on stderr.
func parseFlags(args []string, stderr io.Writer) (cliOptions, error) {
	var opts cliOptions

	fs := flag.NewFlagSet("gowatch", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { writeUsage(stderr, fs) }
	fs.StringVar(&opts.configPath, "config", "", "path to a config file; replaces ~/.gowatch/config.yaml and ./gowatch.yaml")
	fs.StringVar(&opts.theme, "theme", "", "color theme ("+strings.Join(ui.ThemeNames(), ", ")+"); overrides theme.name from the config file")
	fs.BoolVar(&opts.printDefaultConfig, "print-default-config", false, "print a commented example configuration and exit")
	if err := fs.Parse(args); err != nil {
		return cliOptions{}, err
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gowatch: unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return cliOptions{}, errors.New("unexpected arguments")
	}
	return opts, nil
}

// themeFor resolves the theme to use. The --theme flag, when set, replaces
// theme.name from the config file; the colors under theme.colors still apply
// on top of whichever theme is chosen.
func themeFor(cfg config.ThemeConfig, flagName string) (ui.Theme, error) {
	if flagName != "" {
		cfg.Name = flagName
	}
	return ui.ResolveTheme(cfg)
}

// initRuntime configures audit logging, creates the Docker client, applies
// global docker collector options, and constructs the management Manager.
func initRuntime(cfg *config.Config) (*client.Client, *docker.Manager, error) {
	if cfg.Audit.Enabled || cfg.Audit.LogFile != "" || cfg.Audit.Debug {
		audit.Global().Configure(cfg.Audit.LogFile, cfg.Audit.Debug)
	}

	apiClient, err := client.New(client.FromEnv)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create Docker client: %w", err)
	}

	hosts := make([]docker.HostEndpoint, len(cfg.Hosts))
	for i, h := range cfg.Hosts {
		hosts[i] = docker.HostEndpoint{Name: h.Name, Address: h.Address}
	}

	docker.Configure(docker.Options{
		LogTailLines:         cfg.Logs.TailLines,
		HistoryMaxPoints:     cfg.History.MaxPoints,
		MaxConcurrency:       cfg.Performance.MaxConcurrency,
		IncludeAllContainers: len(cfg.Filters.Status) > 0,
		AlertRules:           cfg.Alerts.Rules(),
		Hosts:                hosts,
		AWS: aws.Options{
			Region:      cfg.AWS.Region,
			EndpointURL: cfg.AWS.EndpointURL,
			Enabled:     cfg.AWS.EnabledOverride(),
		},
	})

	mgr := docker.NewManager(apiClient, docker.ManagerOptions{
		DefaultShell:   cfg.Management.DefaultShell,
		ExecTimeout:    cfg.Management.ExecTimeout,
		StopTimeout:    cfg.Management.StopTimeout,
		ReadOnly:       cfg.Management.ReadOnly,
		ConfirmActions: cfg.Management.ConfirmActionsEnabled(),
	})

	return apiClient, mgr, nil
}

// run is main without the process exit, so deferred cleanup always happens. It
// returns the process exit code.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "mcp" {
		return runMCP(args[1:], stdout, stderr)
	}

	opts, err := parseFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if opts.printDefaultConfig {
		if _, err := stdout.Write(config.DefaultYAML()); err != nil {
			fmt.Fprintf(stderr, "gowatch: %v\n", err)
			return 1
		}
		return 0
	}

	// Without a home directory the ~/.gowatch/config.yaml layer is simply
	// skipped (an empty HomeDir), so the lookup error is not worth failing for.
	homeDir, _ := os.UserHomeDir()
	workDir, err := os.Getwd()
	if err != nil {
		workDir = "."
	}
	cfg, _, err := config.Load(config.LoadOptions{
		ExplicitPath: opts.configPath,
		HomeDir:      homeDir,
		WorkDir:      workDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "gowatch: %v\n", err)
		return 1
	}

	theme, err := themeFor(cfg.Theme, opts.theme)
	if err != nil {
		fmt.Fprintf(stderr, "gowatch: %v\n", err)
		return 1
	}

	keymap, err := ui.BuildKeymap(cfg.Keybindings)
	if err != nil {
		fmt.Fprintf(stderr, "gowatch: %v\n", err)
		return 1
	}

	ctx := context.Background()
	apiClient, mgr, err := initRuntime(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "gowatch: %v\n", err)
		return 1
	}
	defer apiClient.Close()

	dispatcher := notify.NewDispatcher(notify.Options{
		WebhookURL:        cfg.Alerts.Notifications.WebhookURL,
		SlackWebhookURL:   cfg.Alerts.Notifications.SlackWebhookURL,
		DiscordWebhookURL: cfg.Alerts.Notifications.DiscordWebhookURL,
		TeamsWebhookURL:   cfg.Alerts.Notifications.TeamsWebhookURL,
		PagerDutyKey:      cfg.Alerts.Notifications.PagerDutyKey,
		PagerDutyEndpoint: cfg.Alerts.Notifications.PagerDutyEndpoint,
		SNSEndpointURL:    cfg.Alerts.Notifications.SNSEndpointURL,
		Desktop:           cfg.Alerts.Notifications.Desktop,
		SMTP: notify.SMTPOptions{
			Host:     cfg.Alerts.Notifications.SMTP.Host,
			Port:     cfg.Alerts.Notifications.SMTP.Port,
			Username: cfg.Alerts.Notifications.SMTP.Username,
			Password: cfg.Alerts.Notifications.SMTP.Password,
			From:     cfg.Alerts.Notifications.SMTP.From,
			To:       cfg.Alerts.Notifications.SMTP.To,
		},
	})
	if dispatcher.Enabled() {
		docker.GetGlobalAlertEngine().SetNotifyFunc(dispatcher.Notify)
	} else {
		docker.GetGlobalAlertEngine().SetNotifyFunc(nil)
	}

	if cfg.Tracing.SamplingRate != nil {
		docker.GetGlobalTraceStore().SetSampleRate(*cfg.Tracing.SamplingRate)
	}
	if cfg.Tracing.Exporter.Enabled && cfg.Tracing.Exporter.Endpoint != "" {
		docker.GetGlobalTraceStore().SetExporter(trace.NewExporterWithFormat(cfg.Tracing.Exporter.Endpoint, cfg.Tracing.Exporter.Format))
	} else {
		docker.GetGlobalTraceStore().SetExporter(nil)
	}

	if cfg.Tracing.OTLPReceiver.Enabled {
		receiver := trace.NewOTLPReceiver(cfg.Tracing.OTLPReceiver.Address, docker.GetGlobalTraceStore())
		if err := receiver.Start(); err != nil {
			fmt.Fprintf(stderr, "gowatch: tracing.otlp_receiver: %v\n", err)
			return 1
		}
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), otlpShutdownTimeout)
			defer cancel()
			_ = receiver.Stop(stopCtx)
		}()
	}

	var reportSrv *report.Server
	if cfg.Reporting.API.Enabled {
		reportSrv = report.NewServer(cfg.Reporting.API.Address)
		if tok := strings.TrimSpace(os.Getenv("GOWATCH_REPORT_API_TOKEN")); tok != "" {
			reportSrv.SetBearerToken(tok)
		}
		if err := reportSrv.Start(); err != nil {
			fmt.Fprintf(stderr, "gowatch: reporting.api: %v\n", err)
			return 1
		}
		defer func() {
			stopCtx, cancel := context.WithTimeout(context.Background(), otlpShutdownTimeout)
			defer cancel()
			_ = reportSrv.Stop(stopCtx)
		}()
	}

	var filterPersistPath string
	if cfg.Filters.Persist && homeDir != "" {
		filterPersistPath = filepath.Join(homeDir, ".gowatch", "filter_state.json")
	}

	dashboard := ui.NewDashboardWithOptions(ui.Options{
		Theme:             &theme,
		Keymap:            &keymap,
		Layout:            cfg.Layout,
		Manager:           mgr,
		ShowStatsSummary:  cfg.History.ShowSummary,
		FilterPersistPath: filterPersistPath,
	})
	audit.Global().SetWriteErrorHandler(dashboard.ReportAuditError)
	defer audit.Global().SetWriteErrorHandler(nil)

	dashboard.ApplyInitialFilters(cfg.Filters.Search, cfg.Filters.Status, cfg.Filters.MinLogLevel())
	dashboard.ApplyLabelFilters(cfg.Filters.Labels)
	dashboard.RestorePersistedFilters()

	go func() {
		poller := docker.NewAdaptivePoller(cfg.RefreshInterval, cfg.Performance.MaxRefreshInterval, cfg.Performance.AdaptivePolling)

		start := time.Now()
		containers, err := docker.WatchContainers(ctx, apiClient)
		if err != nil {
			dashboard.ShowDaemonError(err)
		} else {
			dashboard.Update(containers)
			if reportSrv != nil {
				reportSrv.UpdateSnapshot(report.BuildSnapshot(time.Now(), containers, audit.Global().CollectSelfMetrics(), audit.Global().Entries()))
			}
		}

		timer := time.NewTimer(poller.NextInterval(time.Since(start), containers))
		defer timer.Stop()

		for {
			select {
			case <-timer.C:
				start = time.Now()
				containers, err := docker.WatchContainers(ctx, apiClient)
				if err != nil {
					dashboard.ShowDaemonError(err)
					timer.Reset(poller.NextInterval(time.Since(start), docker.Containers{}))
					continue
				}
				dashboard.ClearDaemonError()
				dashboard.Update(containers)
				if reportSrv != nil {
					reportSrv.UpdateSnapshot(report.BuildSnapshot(time.Now(), containers, audit.Global().CollectSelfMetrics(), audit.Global().Entries()))
				}
				timer.Reset(poller.NextInterval(time.Since(start), containers))
			case <-ctx.Done():
				return
			}
		}
	}()

	if err := dashboard.Run(); err != nil {
		fmt.Fprintf(stderr, "gowatch: error running dashboard: %v\n", err)
		return 1
	}
	return 0
}
