// Package config loads, layers and validates the GoWatch YAML configuration.
//
// It is a leaf package on purpose: it only depends on the standard library,
// the YAML decoder, internal/alert and pkg/metrics. It must never import
// internal/docker, internal/ui or internal/filter, which depend on the values
// it produces.
package config

import (
	"time"

	"github.com/b92c/gowatch/pkg/metrics"
)

// Built-in defaults. They reproduce the values that used to be hard-coded, so
// running without any config file behaves exactly as before.
const (
	defaultRefreshInterval     = 2 * time.Second
	defaultTailLines           = 50
	defaultOTLPAddress         = "127.0.0.1:4318"
	defaultReportingAddress    = "127.0.0.1:9090"
	defaultMaxConcurrency      = 16
	defaultMaxRefreshInterval  = 10 * time.Second
	defaultManagementShell     = "/bin/sh"
	defaultExecTimeout         = 30 * time.Second
	defaultStopTimeout         = 10 * time.Second
	defaultMCPTransport        = "stdio"
	defaultMCPAddress          = "127.0.0.1:8765"
	defaultMCPCacheTTL         = 2 * time.Second
	defaultMCPMaxLogLines      = 200
	defaultMCPMaxResponseBytes = 262144
)

// DefaultThemeName is the theme used when theme.name is empty. The UI package
// defines the built-in themes; the name lives here so the example configuration
// can mention it without importing the UI.
const DefaultThemeName = "nord"

// Config is the complete GoWatch configuration.
type Config struct {
	AWS             AWSConfig         `yaml:"aws"`
	Keybindings     KeybindingsConfig `yaml:"keybindings"`
	Theme           ThemeConfig       `yaml:"theme"`
	Tracing         TracingConfig     `yaml:"tracing"`
	Layout          LayoutConfig      `yaml:"layout"`
	Hosts           []HostConfig      `yaml:"hosts"`
	Reporting       ReportingConfig   `yaml:"reporting"`
	Audit           AuditConfig       `yaml:"audit"`
	Filters         FiltersConfig     `yaml:"filters"`
	Management      ManagementConfig  `yaml:"management"`
	MCP             MCPConfig         `yaml:"mcp"`
	Alerts          AlertsConfig      `yaml:"alerts"`
	Performance     PerformanceConfig `yaml:"performance"`
	History         HistoryConfig     `yaml:"history"`
	Logs            LogsConfig        `yaml:"logs"`
	RefreshInterval time.Duration     `yaml:"refresh_interval"`
}

// ManagementConfig controls container, resource, and image management actions.
type ManagementConfig struct {
	ConfirmActions *bool         `yaml:"confirm_actions"`
	DefaultShell   string        `yaml:"default_shell"`
	ExecTimeout    time.Duration `yaml:"exec_timeout"`
	StopTimeout    time.Duration `yaml:"stop_timeout"`
	ReadOnly       bool          `yaml:"read_only"`
}

// ConfirmActionsEnabled reports whether destructive management actions require
// confirmation. When unset, confirmations are enabled by default.
func (m ManagementConfig) ConfirmActionsEnabled() bool {
	return m.ConfirmActions == nil || *m.ConfirmActions
}

// MCPConfig controls the embedded Model Context Protocol (MCP) server.
type MCPConfig struct {
	ReadOnly         *bool         `yaml:"read_only"`
	Transport        string        `yaml:"transport"`
	Address          string        `yaml:"address"`
	CacheTTL         time.Duration `yaml:"cache_ttl"`
	MaxLogLines      int           `yaml:"max_log_lines"`
	MaxResponseBytes int           `yaml:"max_response_bytes"`
	AllowMutations   bool          `yaml:"allow_mutations"`
}

// ReadOnlyEnabled reports whether the MCP server runs in read-only mode.
// When unset, read-only mode is enabled by default.
func (m MCPConfig) ReadOnlyEnabled() bool {
	return m.ReadOnly == nil || *m.ReadOnly
}

// HostConfig defines a Docker daemon endpoint for multi-host monitoring.
type HostConfig struct {
	Name    string `yaml:"name"`
	Address string `yaml:"address"`
}

// AuditConfig controls audit logging.
type AuditConfig struct {
	LogFile string `yaml:"log_file"`
	Debug   bool   `yaml:"debug"`
	Enabled bool   `yaml:"enabled"`
}

// ReportingConfig groups reporting and API server settings.
type ReportingConfig struct {
	API ReportingAPIConfig `yaml:"api"`
}

// ReportingAPIConfig controls the embedded reporting HTTP API.
type ReportingAPIConfig struct {
	Address string `yaml:"address"`
	Enabled bool   `yaml:"enabled"`
}

// PerformanceConfig controls concurrency and adaptive polling behavior.
type PerformanceConfig struct {
	MaxRefreshInterval time.Duration `yaml:"max_refresh_interval"`
	MaxConcurrency     int           `yaml:"max_concurrency"`
	AdaptivePolling    bool          `yaml:"adaptive_polling"`
}

// LogsConfig controls log collection.
type LogsConfig struct {
	TailLines int `yaml:"tail_lines"`
}

// HistoryConfig controls how many samples are kept for the sparklines.
type HistoryConfig struct {
	MaxPoints   int  `yaml:"max_points"`
	ShowSummary bool `yaml:"show_summary"`
}

// FiltersConfig holds the filters applied when the dashboard starts.
type FiltersConfig struct {
	Labels          map[string]string `yaml:"labels"`
	Search          string            `yaml:"search"`
	MinLogLevelName string            `yaml:"min_log_level"`
	Status          []string          `yaml:"status"`
	Persist         bool              `yaml:"persist"`
}

// TracingConfig groups the tracing settings.
type TracingConfig struct {
	SamplingRate *float64            `yaml:"sampling_rate"`
	Exporter     TraceExporterConfig `yaml:"exporter"`
	OTLPReceiver OTLPReceiverConfig  `yaml:"otlp_receiver"`
}

// TraceExporterConfig controls outbound trace export.
type TraceExporterConfig struct {
	Format   string `yaml:"format"`
	Endpoint string `yaml:"endpoint"`
	Enabled  bool   `yaml:"enabled"`
}

// OTLPReceiverConfig controls the embedded OTLP/HTTP trace receiver.
type OTLPReceiverConfig struct {
	Address string `yaml:"address"`
	Enabled bool   `yaml:"enabled"`
}

// AWSConfig holds the AWS integration settings. Enabled is one of "auto",
// "true" or "false"; AWS_* environment variables take priority over the other
// fields.
type AWSConfig struct {
	Region      string `yaml:"region"`
	EndpointURL string `yaml:"endpoint_url"`
	Enabled     string `yaml:"enabled"`
}

// ThemeConfig is the raw theme section. It is decoded here but interpreted by
// the UI layer, which checks the theme name and the color roles and values.
type ThemeConfig struct {
	Colors map[string]string `yaml:"colors"`
	Name   string            `yaml:"name"`
}

// LayoutConfig is the raw layout section. It is decoded here but interpreted
// by the UI layer. A nil Visible means "not configured", which shows the panel.
// A Height is a relative weight; 0 means "not configured", which counts as 1.
// Validate checks the heights.
type LayoutConfig struct {
	HelpBar   HelpBarLayout  `yaml:"help_bar"`
	Resources PanelLayout    `yaml:"resources"`
	Logs      PanelLayout    `yaml:"logs"`
	Services  ServicesLayout `yaml:"services"`
}

// PanelLayout is the layout of a panel that can be hidden and resized.
type PanelLayout struct {
	Visible *bool `yaml:"visible"`
	Height  int   `yaml:"height"`
}

// ServicesLayout is the layout of the services table, which is always shown.
type ServicesLayout struct {
	Height int `yaml:"height"`
}

// HelpBarLayout is the layout of the help bar.
type HelpBarLayout struct {
	Visible *bool `yaml:"visible"`
}

// KeybindingsConfig is the raw keybindings section. It is decoded here but
// interpreted by the UI layer.
type KeybindingsConfig struct {
	Bindings map[string][]string `yaml:"bindings"`
	Preset   string              `yaml:"preset"`
}

// Default returns the built-in configuration, equal to the behavior GoWatch had
// before configuration files existed. The theme, layout and keybindings
// sections are left empty: empty means "built-in".
func Default() Config {
	return Config{
		RefreshInterval: defaultRefreshInterval,
		Logs:            LogsConfig{TailLines: defaultTailLines},
		History:         HistoryConfig{MaxPoints: metrics.MaxHistoryPoints},
		Alerts:          AlertsConfig{Enabled: true},
		Tracing:         TracingConfig{OTLPReceiver: OTLPReceiverConfig{Address: defaultOTLPAddress}},
		AWS:             AWSConfig{Enabled: awsEnabledAuto},
		Performance: PerformanceConfig{
			MaxConcurrency:     defaultMaxConcurrency,
			MaxRefreshInterval: defaultMaxRefreshInterval,
			AdaptivePolling:    false,
		},
		Reporting: ReportingConfig{
			API: ReportingAPIConfig{
				Address: defaultReportingAddress,
			},
		},
		Management: ManagementConfig{
			DefaultShell: defaultManagementShell,
			ExecTimeout:  defaultExecTimeout,
			StopTimeout:  defaultStopTimeout,
			ReadOnly:     false,
		},
		MCP: MCPConfig{
			Transport:        defaultMCPTransport,
			Address:          defaultMCPAddress,
			CacheTTL:         defaultMCPCacheTTL,
			MaxLogLines:      defaultMCPMaxLogLines,
			MaxResponseBytes: defaultMCPMaxResponseBytes,
			AllowMutations:   false,
		},
	}
}
