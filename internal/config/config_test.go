package config

import (
	"reflect"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/pkg/metrics"
)

func TestDefaultMatchesLegacyValues(t *testing.T) {
	cfg := Default()

	if cfg.RefreshInterval != 2*time.Second {
		t.Errorf("RefreshInterval = %s, want 2s (the former hard-coded ticker)", cfg.RefreshInterval)
	}
	if cfg.Logs.TailLines != 50 {
		t.Errorf("TailLines = %d, want 50 (the former hard-coded tail)", cfg.Logs.TailLines)
	}
	if cfg.History.MaxPoints != 60 {
		t.Errorf("MaxPoints = %d, want 60 (the former metrics.MaxHistoryPoints)", cfg.History.MaxPoints)
	}
	if !cfg.Alerts.Enabled {
		t.Error("alerts must be enabled by default")
	}
	if got, want := cfg.Alerts.Rules(), alert.DefaultRules(); !reflect.DeepEqual(got, want) {
		t.Errorf("default rules = %+v, want alert.DefaultRules() %+v", got, want)
	}
	if cfg.Tracing.OTLPReceiver.Enabled {
		t.Error("the OTLP receiver must be off by default")
	}
	if cfg.Tracing.OTLPReceiver.Address != "127.0.0.1:4318" {
		t.Errorf("OTLP address = %q, want 127.0.0.1:4318", cfg.Tracing.OTLPReceiver.Address)
	}
	if cfg.AWS.EnabledOverride() != nil {
		t.Error("aws.enabled must default to auto (nil override), so environment detection stays in charge")
	}
	if cfg.AWS.Region != "" || cfg.AWS.EndpointURL != "" {
		t.Errorf("AWS region/endpoint must default to empty, got %q / %q", cfg.AWS.Region, cfg.AWS.EndpointURL)
	}
	if cfg.Filters.Search != "" || len(cfg.Filters.Status) != 0 || cfg.Filters.MinLogLevel() != metrics.LogLevelUnknown {
		t.Errorf("filters must default to none, got %+v", cfg.Filters)
	}
	if cfg.Performance.MaxConcurrency != 16 || cfg.Performance.MaxRefreshInterval != 10*time.Second || cfg.Performance.AdaptivePolling {
		t.Errorf("Performance = %+v, want MaxConcurrency=16, MaxRefreshInterval=10s, AdaptivePolling=false", cfg.Performance)
	}
	if cfg.Reporting.API.Enabled || cfg.Reporting.API.Address != "127.0.0.1:9090" {
		t.Errorf("Reporting.API = %+v, want Enabled=false, Address=127.0.0.1:9090", cfg.Reporting.API)
	}
	if len(cfg.Hosts) != 0 {
		t.Errorf("Hosts = %+v, want empty", cfg.Hosts)
	}
	if cfg.Audit != (AuditConfig{}) {
		t.Errorf("Audit = %+v, want zero value", cfg.Audit)
	}
	if err := cfg.Validate(); err != nil {
		t.Errorf("Default() must be valid: %v", err)
	}
}

func TestHostsAuditAndReportingAreLoaded(t *testing.T) {
	cfg, err := loadYAML(t, `
hosts:
  - name: local
    address: unix:///var/run/docker.sock
  - name: prod
    address: ssh://ops@prod.example.com:2222
audit:
  enabled: true
  log_file: /var/log/gowatch-audit.log
  debug: true
reporting:
  api:
    enabled: true
    address: 127.0.0.1:9191
`)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	wantHosts := []HostConfig{
		{Name: "local", Address: "unix:///var/run/docker.sock"},
		{Name: "prod", Address: "ssh://ops@prod.example.com:2222"},
	}
	if !reflect.DeepEqual(cfg.Hosts, wantHosts) {
		t.Errorf("Hosts = %+v, want %+v", cfg.Hosts, wantHosts)
	}
	wantAudit := AuditConfig{
		Enabled: true,
		LogFile: "/var/log/gowatch-audit.log",
		Debug:   true,
	}
	if cfg.Audit != wantAudit {
		t.Errorf("Audit = %+v, want %+v", cfg.Audit, wantAudit)
	}
	wantReporting := ReportingConfig{
		API: ReportingAPIConfig{
			Enabled: true,
			Address: "127.0.0.1:9191",
		},
	}
	if cfg.Reporting != wantReporting {
		t.Errorf("Reporting = %+v, want %+v", cfg.Reporting, wantReporting)
	}
}

func TestPerformanceIsLoaded(t *testing.T) {
	cfg, err := loadYAML(t, `
performance:
  max_concurrency: 32
  adaptive_polling: true
  max_refresh_interval: 15s
`)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want := PerformanceConfig{
		MaxConcurrency:     32,
		AdaptivePolling:    true,
		MaxRefreshInterval: 15 * time.Second,
	}
	if !reflect.DeepEqual(cfg.Performance, want) {
		t.Errorf("Performance = %+v, want %+v", cfg.Performance, want)
	}
}

func TestAWSRegionAndEndpointAreLoaded(t *testing.T) {
	cfg, err := loadYAML(t, "aws:\n  region: eu-west-1\n  endpoint_url: http://localhost:4566\n")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AWS.Region != "eu-west-1" || cfg.AWS.EndpointURL != "http://localhost:4566" {
		t.Errorf("AWS = %+v", cfg.AWS)
	}
}

func TestTracingAndFiltersAreLoaded(t *testing.T) {
	cfg, err := loadYAML(t, `
tracing:
  otlp_receiver:
    enabled: true
    address: "0.0.0.0:4319"
filters:
  search: api
  min_log_level: warn
  status: [running]
`)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !cfg.Tracing.OTLPReceiver.Enabled || cfg.Tracing.OTLPReceiver.Address != "0.0.0.0:4319" {
		t.Errorf("Tracing = %+v", cfg.Tracing)
	}
	if cfg.Filters.Search != "api" || cfg.Filters.MinLogLevel() != metrics.LogLevelWarn || !reflect.DeepEqual(cfg.Filters.Status, []string{"running"}) {
		t.Errorf("Filters = %+v", cfg.Filters)
	}
}

// The theme, layout and keybindings sections are decoded as raw data and
// interpreted by the UI layer (ui.ResolveTheme, ui.BuildKeymap), which is where
// a reserved key such as ctrl+c is refused: this package does not know the keys
// or the actions.
func TestFutureSectionsAreKeptAsRawData(t *testing.T) {
	cfg, err := loadYAML(t, `
theme:
  name: solarized
  colors:
    accent: "#ff8800"
layout:
  resources: { visible: false, height: 2 }
  logs:      { height: 3 }
  services:  { height: 4 }
  help_bar:  { visible: false }
keybindings:
  preset: vim
  bindings:
    quit: ["q", "ctrl+c"]
`)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Theme.Name != "solarized" || cfg.Theme.Colors["accent"] != "#ff8800" {
		t.Errorf("Theme = %+v", cfg.Theme)
	}
	wantLayout := LayoutConfig{
		Resources: PanelLayout{Visible: boolPtr(false), Height: 2},
		Logs:      PanelLayout{Height: 3},
		Services:  ServicesLayout{Height: 4},
		HelpBar:   HelpBarLayout{Visible: boolPtr(false)},
	}
	if !reflect.DeepEqual(cfg.Layout, wantLayout) {
		t.Errorf("Layout = %+v, want %+v", cfg.Layout, wantLayout)
	}
	if cfg.Layout.Logs.Visible != nil {
		t.Error("an absent visible must stay nil to differ from an explicit false")
	}
	if cfg.Keybindings.Preset != "vim" || !reflect.DeepEqual(cfg.Keybindings.Bindings["quit"], []string{"q", "ctrl+c"}) {
		t.Errorf("Keybindings = %+v", cfg.Keybindings)
	}
}

func TestManagementConfigDefaultsAndConfirmActions(t *testing.T) {
	def := Default()
	if def.Management.ReadOnly {
		t.Error("Management.ReadOnly default = true, want false")
	}
	if !def.Management.ConfirmActionsEnabled() {
		t.Error("Management.ConfirmActionsEnabled() default = false, want true")
	}
	if def.Management.DefaultShell != "/bin/sh" {
		t.Errorf("Management.DefaultShell = %q, want /bin/sh", def.Management.DefaultShell)
	}

	cfg, err := loadYAML(t, "management:\n  read_only: true\n  confirm_actions: false\n  default_shell: /bin/bash\n")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !cfg.Management.ReadOnly {
		t.Error("ReadOnly = false, want true")
	}
	if cfg.Management.ConfirmActionsEnabled() {
		t.Error("ConfirmActionsEnabled() = true, want false")
	}
	if cfg.Management.DefaultShell != "/bin/bash" {
		t.Errorf("DefaultShell = %q, want /bin/bash", cfg.Management.DefaultShell)
	}
}

func TestMCPConfigDefaultsAndLoading(t *testing.T) {
	def := Default()
	if !def.MCP.ReadOnlyEnabled() {
		t.Error("MCP.ReadOnlyEnabled() default = false, want true")
	}
	if def.MCP.ReadOnly != nil {
		t.Errorf("MCP.ReadOnly default = %v, want nil", *def.MCP.ReadOnly)
	}
	if def.MCP.Transport != "stdio" {
		t.Errorf("MCP.Transport = %q, want stdio", def.MCP.Transport)
	}
	if def.MCP.Address != "127.0.0.1:8765" {
		t.Errorf("MCP.Address = %q, want 127.0.0.1:8765", def.MCP.Address)
	}
	if def.MCP.CacheTTL != 2*time.Second {
		t.Errorf("MCP.CacheTTL = %s, want 2s", def.MCP.CacheTTL)
	}
	if def.MCP.MaxLogLines != 200 {
		t.Errorf("MCP.MaxLogLines = %d, want 200", def.MCP.MaxLogLines)
	}
	if def.MCP.MaxResponseBytes != 262144 {
		t.Errorf("MCP.MaxResponseBytes = %d, want 262144", def.MCP.MaxResponseBytes)
	}
	if def.MCP.AllowMutations {
		t.Error("MCP.AllowMutations default = true, want false")
	}

	cfg, err := loadYAML(t, `
mcp:
  transport: http
  address: 127.0.0.1:9765
  cache_ttl: 5s
  max_log_lines: 100
  max_response_bytes: 65536
  read_only: false
  allow_mutations: true
`)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	want := MCPConfig{
		ReadOnly:         boolPtr(false),
		Transport:        "http",
		Address:          "127.0.0.1:9765",
		CacheTTL:         5 * time.Second,
		MaxLogLines:      100,
		MaxResponseBytes: 65536,
		AllowMutations:   true,
	}
	if !reflect.DeepEqual(cfg.MCP, want) {
		t.Errorf("MCP = %+v, want %+v", cfg.MCP, want)
	}
	if cfg.MCP.ReadOnlyEnabled() {
		t.Error("ReadOnlyEnabled() = true, want false")
	}
}
