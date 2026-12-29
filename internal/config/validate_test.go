package config

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/b92c/gowatch/pkg/metrics"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr []string // substrings; empty means the config must be valid
	}{
		{"defaults", func(*Config) {}, nil},

		{"refresh at the minimum", func(c *Config) { c.RefreshInterval = 500 * time.Millisecond }, nil},
		{"refresh below the minimum", func(c *Config) { c.RefreshInterval = 499 * time.Millisecond }, []string{"refresh_interval"}},
		{"refresh zero", func(c *Config) { c.RefreshInterval = 0 }, []string{"refresh_interval"}},

		{"tail at the minimum", func(c *Config) { c.Logs.TailLines = 1 }, nil},
		{"tail at the maximum", func(c *Config) { c.Logs.TailLines = 5000 }, nil},
		{"tail zero", func(c *Config) { c.Logs.TailLines = 0 }, []string{"logs.tail_lines"}},
		{"tail above the maximum", func(c *Config) { c.Logs.TailLines = 5001 }, []string{"logs.tail_lines"}},

		{"history at the minimum", func(c *Config) { c.History.MaxPoints = 10 }, nil},
		{"history at the maximum", func(c *Config) { c.History.MaxPoints = 3600 }, nil},
		{"history below the minimum", func(c *Config) { c.History.MaxPoints = 9 }, []string{"history.max_points"}},
		{"history above the maximum", func(c *Config) { c.History.MaxPoints = 3601 }, []string{"history.max_points"}},

		{"log level empty", func(c *Config) { c.Filters.MinLogLevelName = "" }, nil},
		{"log level info", func(c *Config) { c.Filters.MinLogLevelName = "info" }, nil},
		{"log level is case-insensitive", func(c *Config) { c.Filters.MinLogLevelName = "WARN" }, nil},
		{"log level error", func(c *Config) { c.Filters.MinLogLevelName = "error" }, nil},
		{"log level unknown name", func(c *Config) { c.Filters.MinLogLevelName = "verbose" }, []string{"filters.min_log_level", "verbose"}},

		{"aws enabled auto", func(c *Config) { c.AWS.Enabled = "auto" }, nil},
		{"aws enabled empty", func(c *Config) { c.AWS.Enabled = "" }, nil},
		{"aws enabled true", func(c *Config) { c.AWS.Enabled = "true" }, nil},
		{"aws enabled false", func(c *Config) { c.AWS.Enabled = "false" }, nil},
		{"aws enabled garbage", func(c *Config) { c.AWS.Enabled = "maybe" }, []string{"aws.enabled", "maybe"}},

		{"known rule id", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {}}
		}, nil},
		{"unknown rule id", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"hihg_cpu": {}}
		}, []string{"alerts.rules.hihg_cpu", "unknown rule ID", "high_cpu"}},

		{"hysteresis equal to threshold", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Threshold: floatPtr(70), Hysteresis: floatPtr(70)}}
		}, nil},
		{"hysteresis above explicit threshold", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Threshold: floatPtr(70), Hysteresis: floatPtr(80)}}
		}, []string{"alerts.rules.high_cpu.hysteresis", "must not exceed threshold"}},
		{"hysteresis above the built-in threshold", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Hysteresis: floatPtr(86)}}
		}, []string{"alerts.rules.high_cpu.hysteresis"}},
		{"threshold below the built-in hysteresis is fine", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Threshold: floatPtr(1)}}
		}, nil},

		{"negative threshold", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"oom_killed": {Threshold: floatPtr(-1)}}
		}, []string{"alerts.rules.oom_killed.threshold", "finite number >= 0"}},
		{"negative hysteresis", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Hysteresis: floatPtr(-5)}}
		}, []string{"alerts.rules.high_cpu.hysteresis", "finite number >= 0"}},
		{"NaN threshold", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Threshold: floatPtr(math.NaN())}}
		}, []string{"alerts.rules.high_cpu.threshold", "finite number >= 0"}},
		{"infinite threshold", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Threshold: floatPtr(math.Inf(1))}}
		}, []string{"alerts.rules.high_cpu.threshold", "finite number >= 0"}},
		{"zero threshold is fine", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"oom_killed": {Threshold: floatPtr(0), Hysteresis: floatPtr(0)}}
		}, nil},

		{"consecutive hits of one", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {ConsecutiveHits: intPtr(1)}}
		}, nil},
		{"consecutive hits of zero", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {ConsecutiveHits: intPtr(0)}}
		}, []string{"alerts.rules.high_cpu.consecutive_hits"}},

		{"severity warn", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Severity: "warn"}}
		}, nil},
		{"severity crit", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Severity: "crit"}}
		}, nil},
		{"severity unknown", func(c *Config) {
			c.Alerts.RuleOverrides = RuleOverrides{"high_cpu": {Severity: "info"}}
		}, []string{"alerts.rules.high_cpu.severity", "info"}},

		{"layout heights unset", func(c *Config) {
			c.Layout = LayoutConfig{Services: ServicesLayout{Height: 0}, Resources: PanelLayout{Height: 0}, Logs: PanelLayout{Height: 0}}
		}, nil},
		{"layout heights at the minimum", func(c *Config) {
			c.Layout = LayoutConfig{Services: ServicesLayout{Height: 1}, Resources: PanelLayout{Height: 1}, Logs: PanelLayout{Height: 1}}
		}, nil},
		{"layout heights at the maximum", func(c *Config) {
			c.Layout = LayoutConfig{Services: ServicesLayout{Height: 100}, Resources: PanelLayout{Height: 100}, Logs: PanelLayout{Height: 100}}
		}, nil},
		{"layout hidden panels are fine", func(c *Config) {
			c.Layout = LayoutConfig{Resources: PanelLayout{Visible: boolPtr(false)}, Logs: PanelLayout{Visible: boolPtr(false)}, HelpBar: HelpBarLayout{Visible: boolPtr(false)}}
		}, nil},
		{"negative services height", func(c *Config) { c.Layout.Services.Height = -1 }, []string{"layout.services.height", "got -1"}},
		{"negative resources height", func(c *Config) { c.Layout.Resources.Height = -2 }, []string{"layout.resources.height", "got -2"}},
		{"negative logs height", func(c *Config) { c.Layout.Logs.Height = -3 }, []string{"layout.logs.height", "got -3"}},
		{"layout height above the maximum", func(c *Config) { c.Layout.Logs.Height = 101 }, []string{"layout.logs.height", "between 1 and 100", "got 101"}},
		{"every layout problem is reported at once", func(c *Config) {
			c.Layout = LayoutConfig{Services: ServicesLayout{Height: -1}, Resources: PanelLayout{Height: -1}, Logs: PanelLayout{Height: 1000}}
		}, []string{"layout.services.height", "layout.resources.height", "layout.logs.height"}},

		{"every problem is reported at once", func(c *Config) {
			c.RefreshInterval = time.Millisecond
			c.Logs.TailLines = 0
			c.History.MaxPoints = 1
		}, []string{"refresh_interval", "logs.tail_lines", "history.max_points"}},

		{"performance max_concurrency at minimum", func(c *Config) { c.Performance.MaxConcurrency = 1 }, nil},
		{"performance max_concurrency at maximum", func(c *Config) { c.Performance.MaxConcurrency = 128 }, nil},
		{"performance max_concurrency below minimum", func(c *Config) { c.Performance.MaxConcurrency = 0 }, []string{"performance.max_concurrency"}},
		{"performance max_concurrency above maximum", func(c *Config) { c.Performance.MaxConcurrency = 129 }, []string{"performance.max_concurrency"}},
		{"performance max_refresh_interval equal to refresh_interval", func(c *Config) {
			c.RefreshInterval = 2 * time.Second
			c.Performance.MaxRefreshInterval = 2 * time.Second
		}, nil},
		{"performance max_refresh_interval below refresh_interval", func(c *Config) {
			c.RefreshInterval = 2 * time.Second
			c.Performance.MaxRefreshInterval = time.Second
		}, []string{"performance.max_refresh_interval"}},

		{"valid hosts", func(c *Config) {
			c.Hosts = []HostConfig{
				{Name: "local", Address: "unix:///var/run/docker.sock"},
				{Name: "remote", Address: "ssh://ops@remote.example.com"},
			}
		}, nil},
		{"host with empty name", func(c *Config) {
			c.Hosts = []HostConfig{{Name: "", Address: "unix:///var/run/docker.sock"}}
		}, []string{"hosts[0].name"}},
		{"host with empty address", func(c *Config) {
			c.Hosts = []HostConfig{{Name: "local", Address: ""}}
		}, []string{"hosts[0].address"}},
		{"duplicate host names", func(c *Config) {
			c.Hosts = []HostConfig{
				{Name: "prod", Address: "unix:///var/run/docker.sock"},
				{Name: "prod", Address: "tcp://10.0.0.2:2375"},
			}
		}, []string{"hosts[1].name", "unique"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Default()
			tt.mutate(&cfg)
			err := cfg.Validate()
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() = nil, want an error mentioning %v", tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}

func TestFiltersMinLogLevel(t *testing.T) {
	tests := []struct {
		in   string
		want metrics.LogLevel
	}{
		{"", metrics.LogLevelUnknown},
		{"info", metrics.LogLevelInfo},
		{"INFO", metrics.LogLevelInfo},
		{" warn ", metrics.LogLevelWarn},
		{"error", metrics.LogLevelError},
		{"verbose", metrics.LogLevelUnknown}, // invalid values are rejected by Validate, never filtered on
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := (FiltersConfig{MinLogLevelName: tt.in}).MinLogLevel(); got != tt.want {
				t.Errorf("MinLogLevel(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestAWSEnabledOverride(t *testing.T) {
	// A nil want means "auto".
	tests := []struct {
		want *bool
		name string
		yaml string
		fail bool
	}{
		{name: "omitted is auto", yaml: "refresh_interval: 2s\n"},
		{name: "auto unquoted", yaml: "aws:\n  enabled: auto\n"},
		{name: "auto quoted", yaml: "aws:\n  enabled: \"auto\"\n"},
		{name: "true unquoted", yaml: "aws:\n  enabled: true\n", want: boolPtr(true)},
		{name: "true quoted", yaml: "aws:\n  enabled: \"true\"\n", want: boolPtr(true)},
		{name: "false unquoted", yaml: "aws:\n  enabled: false\n", want: boolPtr(false)},
		{name: "false quoted", yaml: "aws:\n  enabled: \"false\"\n", want: boolPtr(false)},
		{name: "mixed case", yaml: "aws:\n  enabled: TRUE\n", want: boolPtr(true)},
		{name: "garbage", yaml: "aws:\n  enabled: maybe\n", fail: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadYAML(t, tt.yaml)
			if tt.fail {
				if err == nil || !strings.Contains(err.Error(), "aws.enabled") {
					t.Fatalf("Load() error = %v, want an aws.enabled error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			got := cfg.AWS.EnabledOverride()
			switch {
			case tt.want == nil && got != nil:
				t.Errorf("EnabledOverride() = %v, want nil (auto)", *got)
			case tt.want != nil && (got == nil || *got != *tt.want):
				t.Errorf("EnabledOverride() = %v, want %v", got, *tt.want)
			}
		})
	}
}

func TestValidateManagementConfig(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{name: "relative shell", yaml: "management:\n  default_shell: sh\n", want: "management.default_shell"},
		{name: "shell with space", yaml: "management:\n  default_shell: \"/bin/sh -i\"\n", want: "management.default_shell"},
		{name: "exec timeout too short", yaml: "management:\n  exec_timeout: 500ms\n", want: "management.exec_timeout"},
		{name: "exec timeout too long", yaml: "management:\n  exec_timeout: 11m\n", want: "management.exec_timeout"},
		{name: "stop timeout too short", yaml: "management:\n  stop_timeout: 100ms\n", want: "management.stop_timeout"},
		{name: "stop timeout too long", yaml: "management:\n  stop_timeout: 6m\n", want: "management.stop_timeout"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadYAML(t, tt.yaml)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load() error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestValidateSecurityHardening(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{name: "invalid aws region", yaml: "aws:\n  region: \"us-east-1@evil.com\"\n", want: "aws.region"},
		{name: "invalid webhook scheme", yaml: "alerts:\n  notifications:\n    webhook_url: \"ftp://example.com/hook\"\n", want: "webhook_url"},
		{name: "invalid smtp from", yaml: "alerts:\n  notifications:\n    smtp:\n      host: smtp.example.com\n      port: 587\n      from: \"not-an-email\"\n      to: [\"ops@example.com\"]\n", want: "smtp.from"},
		{name: "oversized log pattern", yaml: "alerts:\n  rules:\n    log_pattern:\n      pattern: \"" + strings.Repeat("a", 600) + "\"\n", want: "pattern must be at most"},
		{name: "nested bounded repeat regex rejected", yaml: "alerts:\n  rules:\n    log_pattern:\n      pattern: \"(a{30}b{30}){20}\"\n", want: "complexity"},
		{name: "triple nested repeat regex rejected", yaml: "alerts:\n  rules:\n    log_pattern:\n      pattern: \"((a{10}){10}){10}\"\n", want: "complexity"},
		{name: "nested unbounded repeat regex with high min rejected", yaml: "alerts:\n  rules:\n    log_pattern:\n      pattern: \"((a{10,}){10,}){10,}\"\n", want: "complexity"},
		{name: "excessive repeat count rejected", yaml: "alerts:\n  rules:\n    log_pattern:\n      pattern: \"(a{50}){50}\"\n", want: "invalid repeat count"},
		{name: "deeply nested regex groups rejected", yaml: "alerts:\n  rules:\n    log_pattern:\n      pattern: \"" + strings.Repeat("(", 40) + "a" + strings.Repeat(")", 40) + "\"\n", want: "nesting depth"},
		{name: "oversized compiled program rejected", yaml: "alerts:\n  rules:\n    log_pattern:\n      pattern: \"(ab|cd|ef|gh){120}\"\n", want: "too complex"},
		{name: "invalid regex syntax rejected", yaml: "alerts:\n  rules:\n    log_pattern:\n      pattern: \"(unclosed\"\n", want: "not a valid regular expression"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := loadYAML(t, tt.yaml)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Load() error = %v, want substring %q", err, tt.want)
			}
		})
	}

	t.Run("valid log patterns pass complexity validation", func(t *testing.T) {
		for _, pat := range []string{
			`panic|fatal error`,
			`http [45]\d{2}`,
			`^([a-z0-9-]+\.)+[a-z]{2,}$`,
			`a{20,}`,
			`(?:error|warn)\s+\d{1,4}ms`,
		} {
			cfg := Default()
			p := pat
			cfg.Alerts.RuleOverrides = RuleOverrides{"log_pattern": {Pattern: &p}}
			if err := cfg.Validate(); err != nil {
				t.Errorf("Validate(%q) error = %v, want nil", pat, err)
			}
		}
	})
}

func TestValidateMCPConfig(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*Config)
		wantErr []string
	}{
		{name: "stdio transport valid", mutate: func(c *Config) { c.MCP.Transport = "stdio" }},
		{name: "http transport valid case-insensitive", mutate: func(c *Config) { c.MCP.Transport = " HTTP " }},
		{name: "invalid transport", mutate: func(c *Config) { c.MCP.Transport = "sse" }, wantErr: []string{"mcp.transport", "sse"}},
		{name: "empty transport", mutate: func(c *Config) { c.MCP.Transport = "" }, wantErr: []string{"mcp.transport"}},

		{name: "ipv4 address valid", mutate: func(c *Config) { c.MCP.Address = "127.0.0.1:8765" }},
		{name: "ipv6 address valid", mutate: func(c *Config) { c.MCP.Address = "[::1]:8765" }},
		{name: "address missing port", mutate: func(c *Config) { c.MCP.Address = "127.0.0.1" }, wantErr: []string{"mcp.address"}},
		{name: "empty address", mutate: func(c *Config) { c.MCP.Address = "" }, wantErr: []string{"mcp.address"}},

		{name: "max_log_lines at minimum", mutate: func(c *Config) { c.MCP.MaxLogLines = 1 }},
		{name: "max_log_lines at maximum", mutate: func(c *Config) { c.MCP.MaxLogLines = 500 }},
		{name: "max_log_lines below minimum", mutate: func(c *Config) { c.MCP.MaxLogLines = 0 }, wantErr: []string{"mcp.max_log_lines"}},
		{name: "max_log_lines above maximum", mutate: func(c *Config) { c.MCP.MaxLogLines = 501 }, wantErr: []string{"mcp.max_log_lines"}},

		{name: "max_response_bytes at minimum", mutate: func(c *Config) { c.MCP.MaxResponseBytes = 4096 }},
		{name: "max_response_bytes at maximum", mutate: func(c *Config) { c.MCP.MaxResponseBytes = 1048576 }},
		{name: "max_response_bytes below minimum", mutate: func(c *Config) { c.MCP.MaxResponseBytes = 4095 }, wantErr: []string{"mcp.max_response_bytes"}},
		{name: "max_response_bytes above maximum", mutate: func(c *Config) { c.MCP.MaxResponseBytes = 1048577 }, wantErr: []string{"mcp.max_response_bytes"}},

		{name: "cache_ttl at zero", mutate: func(c *Config) { c.MCP.CacheTTL = 0 }},
		{name: "cache_ttl at maximum", mutate: func(c *Config) { c.MCP.CacheTTL = 60 * time.Second }},
		{name: "cache_ttl negative", mutate: func(c *Config) { c.MCP.CacheTTL = -time.Second }, wantErr: []string{"mcp.cache_ttl"}},
		{name: "cache_ttl above maximum", mutate: func(c *Config) { c.MCP.CacheTTL = 61 * time.Second }, wantErr: []string{"mcp.cache_ttl"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Default()
			tt.mutate(&cfg)
			err := cfg.Validate()
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("Validate() error = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("Validate() = nil, want error containing %v", tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
		})
	}
}
