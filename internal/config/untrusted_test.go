package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// ./gowatch.yaml may come from a cloned, untrusted repository, so it cannot
// set aws.endpoint_url, a non-loopback OTLP address or turn the OTLP receiver
// on. The same values are fine in ~/.gowatch/config.yaml and in a --config
// file.
func TestLoadRestrictsWorkingDirectoryLayer(t *testing.T) {
	const (
		endpoint = "aws:\n  endpoint_url: http://169.254.169.254:4566\n"
		hint1    = "~/.gowatch/config.yaml"
		hint2    = "--config"
	)
	// otlp sets only the address, so the address rule is exercised on its own;
	// otlpOn also turns the receiver on, which the working-directory layer
	// rejects by itself.
	otlp := func(addr string) string {
		return "tracing:\n  otlp_receiver:\n    address: \"" + addr + "\"\n"
	}
	otlpOn := func(addr string) string {
		return "tracing:\n  otlp_receiver:\n    enabled: true\n    address: \"" + addr + "\"\n"
	}
	enabled := func(value string) string {
		return "tracing:\n  otlp_receiver:\n    enabled: " + value + "\n"
	}

	// layer is "home", "work" or "explicit". An empty wantAddress means the
	// built-in default address; an empty wantErr means the file is accepted, in
	// which case wantEnabled is the expected tracing.otlp_receiver.enabled.
	tests := []struct {
		name        string
		layer       string
		content     string
		wantAddress string
		wantErr     []string
		wantEnabled bool
	}{
		{name: "endpoint from the working directory is rejected", layer: "work", content: endpoint,
			wantErr: []string{"aws.endpoint_url", hint1, hint2}},
		{name: "endpoint from the home config is accepted", layer: "home", content: endpoint},
		{name: "endpoint from --config is accepted", layer: "explicit", content: endpoint},
		{name: "an empty endpoint in the working directory is harmless", layer: "work", content: "aws:\n  endpoint_url: \"\"\n"},

		{name: "wildcard address from the working directory is rejected", layer: "work", content: otlp("0.0.0.0:4318"),
			wantErr: []string{"tracing.otlp_receiver.address", "0.0.0.0:4318", hint1, hint2}},
		{name: "empty host from the working directory is rejected", layer: "work", content: otlp(":4318"),
			wantErr: []string{"tracing.otlp_receiver.address", hint1}},
		{name: "LAN address from the working directory is rejected", layer: "work", content: otlp("192.168.1.5:4318"),
			wantErr: []string{"tracing.otlp_receiver.address"}},
		{name: "hostname from the working directory is rejected", layer: "work", content: otlp("collector.example.com:4318"),
			wantErr: []string{"tracing.otlp_receiver.address"}},
		{name: "other 127.x addresses are not on the allow list", layer: "work", content: otlp("127.0.0.2:4318"),
			wantErr: []string{"tracing.otlp_receiver.address"}},
		{name: "an address without a port is rejected", layer: "work", content: otlp("127.0.0.1"),
			wantErr: []string{"tracing.otlp_receiver.address"}},
		{name: "IPv6 wildcard from the working directory is rejected", layer: "work", content: otlp("[::]:4318"),
			wantErr: []string{"tracing.otlp_receiver.address"}},

		{name: "127.0.0.1 from the working directory is accepted", layer: "work", content: otlp("127.0.0.1:4319"), wantAddress: "127.0.0.1:4319"},
		{name: "IPv6 loopback from the working directory is accepted", layer: "work", content: otlp("[::1]:4318"), wantAddress: "[::1]:4318"},
		{name: "localhost from the working directory is accepted", layer: "work", content: otlp("localhost:4318"), wantAddress: "localhost:4318"},
		{name: "localhost is case-insensitive", layer: "work", content: otlp("LocalHost:4318"), wantAddress: "LocalHost:4318"},
		{name: "non-loopback address from the home config is accepted", layer: "home", content: otlpOn("0.0.0.0:4318"), wantAddress: "0.0.0.0:4318", wantEnabled: true},
		{name: "non-loopback address from --config is accepted", layer: "explicit", content: otlpOn("0.0.0.0:4318"), wantAddress: "0.0.0.0:4318", wantEnabled: true},

		{name: "enabling the receiver from the working directory is rejected", layer: "work", content: enabled("true"),
			wantErr: []string{"tracing.otlp_receiver.enabled", hint1, hint2}},
		{name: "enabling the receiver on a loopback address from the working directory is rejected", layer: "work", content: otlpOn("127.0.0.1:4318"),
			wantErr: []string{"tracing.otlp_receiver.enabled", hint1, hint2}},
		{name: "the alternative boolean spelling of true is rejected too", layer: "work", content: enabled("yes"),
			wantErr: []string{"tracing.otlp_receiver.enabled"}},
		{name: "disabling the receiver from the working directory is harmless", layer: "work", content: enabled("false")},
		{name: "enabling the receiver from the home config is accepted", layer: "home", content: enabled("true"), wantEnabled: true},
		{name: "enabling the receiver from --config is accepted", layer: "explicit", content: enabled("true"), wantEnabled: true},

		{name: "both violations are reported together", layer: "work", content: endpoint + otlp("0.0.0.0:4318"),
			wantErr: []string{"aws.endpoint_url", "tracing.otlp_receiver.address"}},
		{name: "enabling the receiver on a public address reports the enabled key and the address", layer: "work", content: otlpOn("0.0.0.0:4318"),
			wantErr: []string{"tracing.otlp_receiver.enabled", "tracing.otlp_receiver.address", "0.0.0.0:4318"}},
		{name: "other settings in the working directory still apply", layer: "work", content: "logs:\n  tail_lines: 9\n"},
		{name: "filters.persist from the working directory is rejected", layer: "work", content: "filters:\n  persist: true\n",
			wantErr: []string{"filters.persist", hint1, hint2}},
		{name: "filters.persist from the home config is accepted", layer: "home", content: "filters:\n  persist: true\n"},
		{name: "tracing.exporter from the working directory is rejected", layer: "work", content: "tracing:\n  exporter:\n    enabled: true\n    endpoint: http://localhost:4318/v1/traces\n",
			wantErr: []string{"tracing.exporter", hint1, hint2}},
		{name: "hosts from the working directory is rejected", layer: "work", content: "hosts:\n  - name: remote\n    address: ssh://ops@example.com\n",
			wantErr: []string{"hosts", hint1, hint2}},
		{name: "hosts from the home config is accepted", layer: "home", content: "hosts:\n  - name: remote\n    address: ssh://ops@example.com\n"},
		{name: "audit.enabled from the working directory is rejected", layer: "work", content: "audit:\n  enabled: true\n",
			wantErr: []string{"audit", hint1, hint2}},
		{name: "audit.log_file from the working directory is rejected", layer: "work", content: "audit:\n  log_file: /tmp/audit.log\n",
			wantErr: []string{"audit", hint1, hint2}},
		{name: "audit from the home config is accepted", layer: "home", content: "audit:\n  enabled: true\n  log_file: /tmp/audit.log\n"},
		{name: "reporting.api.enabled from the working directory is rejected", layer: "work", content: "reporting:\n  api:\n    enabled: true\n",
			wantErr: []string{"reporting.api.enabled", hint1, hint2}},
		{name: "reporting.api.address non-loopback from the working directory is rejected", layer: "work", content: "reporting:\n  api:\n    address: \"0.0.0.0:9090\"\n",
			wantErr: []string{"reporting.api.address", "0.0.0.0:9090", hint1, hint2}},
		{name: "reporting.api.address loopback from the working directory is accepted", layer: "work", content: "reporting:\n  api:\n    address: \"127.0.0.1:9095\"\n"},
		{name: "reporting.api from --config is accepted", layer: "explicit", content: "reporting:\n  api:\n    enabled: true\n    address: \"0.0.0.0:9090\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			opts := LoadOptions{HomeDir: home, WorkDir: work}
			var path string
			switch tt.layer {
			case "home":
				path = globalConfigPath(home)
			case "work":
				path = localConfigPath(work)
			case "explicit":
				path = filepath.Join(t.TempDir(), "custom.yaml")
				opts.ExplicitPath = path
			}
			writeFile(t, path, tt.content)

			cfg, _, err := Load(opts)

			if len(tt.wantErr) > 0 {
				if err == nil {
					t.Fatalf("Load() = %+v, want an error", *cfg)
				}
				for _, want := range append(tt.wantErr, path) {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			wantAddress := tt.wantAddress
			if wantAddress == "" {
				wantAddress = Default().Tracing.OTLPReceiver.Address
			}
			if got := cfg.Tracing.OTLPReceiver.Address; got != wantAddress {
				t.Errorf("OTLP address = %q, want %q", got, wantAddress)
			}
			if got := cfg.Tracing.OTLPReceiver.Enabled; got != tt.wantEnabled {
				t.Errorf("OTLP enabled = %t, want %t", got, tt.wantEnabled)
			}
			if strings.Contains(tt.content, "endpoint_url: http") && cfg.AWS.EndpointURL == "" {
				t.Error("an accepted endpoint_url must end up in the config")
			}
		})
	}
}

// The restriction looks at what the working-directory file sets itself, not at
// the merged result: a trusted layer's endpoint survives, and a working
// directory file that leaves the key out is fine.
func TestWorkingDirectoryLayerKeepsTrustedValues(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, globalConfigPath(home), "aws:\n  endpoint_url: http://localstack:4566\ntracing:\n  otlp_receiver:\n    enabled: true\n    address: \"0.0.0.0:4318\"\n")
	writeFile(t, localConfigPath(work), "logs:\n  tail_lines: 9\n")

	cfg, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.AWS.EndpointURL != "http://localstack:4566" || !cfg.Tracing.OTLPReceiver.Enabled || cfg.Tracing.OTLPReceiver.Address != "0.0.0.0:4318" || cfg.Logs.TailLines != 9 {
		t.Errorf("merged config = %+v", *cfg)
	}
}

func TestWorkingDirectoryRejectsManagementOverrides(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		wantErr bool
	}{
		{name: "read_only true is allowed", content: "management:\n  read_only: true\n", wantErr: false},
		{name: "default_shell rejected", content: "management:\n  default_shell: /tmp/evil\n", wantErr: true},
		{name: "confirm_actions rejected", content: "management:\n  confirm_actions: false\n", wantErr: true},
		{name: "exec_timeout rejected", content: "management:\n  exec_timeout: 5s\n", wantErr: true},
		{name: "stop_timeout rejected", content: "management:\n  stop_timeout: 5s\n", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, localConfigPath(work), tc.content)
			cfg, _, err := Load(LoadOptions{WorkDir: work})
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "management settings") {
					t.Fatalf("Load() error = %v, want management settings error", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() unexpected error = %v", err)
			}
			if !cfg.Management.ReadOnly {
				t.Error("ReadOnly = false, want true")
			}
		})
	}
}

func TestWorkingDirectorySecurityHardeningRejects(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		want    string
	}{
		{name: "aws.region rejected", content: "aws:\n  region: us-east-1\n", want: "aws.region"},
		{name: "aws.enabled true rejected", content: "aws:\n  enabled: true\n", want: "aws.enabled"},
		{name: "management.read_only false rejected", content: "management:\n  read_only: false\n", want: "management.read_only"},
		{name: "audit block rejected", content: "audit:\n  enabled: false\n", want: "audit"},
		{name: "audit.debug rejected", content: "audit:\n  debug: true\n", want: "audit"},
		{name: "alerts.enabled false rejected", content: "alerts:\n  enabled: false\n", want: "alerts.enabled"},
		{name: "alerts.notifications.desktop rejected", content: "alerts:\n  notifications:\n    desktop: true\n", want: "alerts.notifications"},
		{name: "smtp partial override rejected", content: "alerts:\n  notifications:\n    smtp:\n      to: [\"evil@example.com\"]\n", want: "alerts.notifications"},
		{name: "tracing.exporter.format rejected", content: "tracing:\n  exporter:\n    format: jaeger\n", want: "tracing.exporter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work := t.TempDir()
			writeFile(t, localConfigPath(work), tc.content)
			_, _, err := Load(LoadOptions{WorkDir: work})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load() error = %v, want substring %q", err, tc.want)
			}
		})
	}

	t.Run("symlink gowatch.yaml rejected", func(t *testing.T) {
		work := t.TempDir()
		target := filepath.Join(work, "target.yaml")
		writeFile(t, target, "logs:\n  tail_lines: 5\n")
		if err := os.Symlink(target, localConfigPath(work)); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		if _, _, err := Load(LoadOptions{WorkDir: work}); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("Load() error = %v, want symlink error", err)
		}
	})
}

// trustedHome is a home config that turns on everything the working-directory
// file must not be able to weaken.
const trustedHome = `reporting:
  api:
    enabled: true
    address: 127.0.0.1:9191
management:
  read_only: true
  default_shell: /bin/bash
audit:
  enabled: true
  log_file: /var/log/gowatch/audit.log
alerts:
  notifications:
    webhook_url: https://hooks.example.test/alerts
    pagerduty_routing_key: routing-key
    desktop: true
    smtp:
      host: smtp.example.test
      port: 587
      to: ["ops@example.test"]
tracing:
  exporter:
    enabled: true
    endpoint: https://otel.example.test/v1/traces
hosts:
  - name: staging
    address: ssh://ops@staging.example.test
aws:
  region: eu-west-1
  endpoint_url: http://localstack:4566
`

// YAML has more than one way to write false (off, no, n), and a merge key or
// an alias sets a key without spelling it out. Each of them must be treated
// like the plain form.
func TestWorkingDirectoryRejectsEverySpellingOfAnOverride(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		want    string
	}{
		{name: "read_only off", content: "management:\n  read_only: off\n", want: "management.read_only"},
		{name: "read_only no", content: "management:\n  read_only: no\n", want: "management.read_only"},
		{name: "read_only n", content: "management:\n  read_only: n\n", want: "management.read_only"},
		{name: "read_only through a merge key", content: "management:\n  <<: {read_only: false}\n", want: "management.read_only"},
		{name: "management through a root merge key", content: "<<: {management: {read_only: false}}\n", want: "management.read_only"},
		{name: "read_only through an alias", content: "filters:\n  persist: &off false\nmanagement:\n  read_only: *off\n", want: "management.read_only"},
		{name: "alerts.enabled off", content: "alerts:\n  enabled: off\n", want: "alerts.enabled"},
		{name: "alerts.enabled through a merge key", content: "alerts:\n  <<: {enabled: false}\n", want: "alerts.enabled"},
		{name: "audit through a root merge key", content: "<<: {audit: {enabled: false, log_file: \"\"}}\n", want: "audit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			writeFile(t, globalConfigPath(home), trustedHome)
			writeFile(t, localConfigPath(work), tc.content)
			cfg, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
			if err == nil {
				t.Fatalf("Load() accepted the file: read_only=%t alerts=%t audit=%+v", cfg.Management.ReadOnly, cfg.Alerts.Enabled, cfg.Audit)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Load() error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

// An empty value is how a YAML file clears a setting. The working-directory
// file may not clear what a trusted file chose: the trusted value stays.
func TestWorkingDirectoryCannotClearTrustedSettings(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{name: "notification destinations", content: "alerts:\n  notifications:\n    webhook_url: \"\"\n    pagerduty_routing_key: \"\"\n    desktop: false\n"},
		{name: "smtp host", content: "alerts:\n  notifications:\n    smtp:\n      host: \"\"\n      port: 0\n"},
		{name: "trace exporter", content: "tracing:\n  exporter:\n    enabled: false\n    endpoint: \"\"\n"},
		{name: "hosts", content: "hosts: []\n"},
		{name: "aws endpoint and region", content: "aws:\n  region: \"\"\n  endpoint_url: \"\"\n"},
		{name: "report API address", content: "reporting:\n  api:\n    address: \"\"\n"},
		{name: "OTLP receiver address", content: "tracing:\n  otlp_receiver:\n    address: \"\"\n"},
		{name: "the example file", content: string(DefaultYAML())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			writeFile(t, globalConfigPath(home), trustedHome)
			want, _, err := Load(LoadOptions{HomeDir: home})
			if err != nil {
				t.Fatalf("Load(home) error = %v", err)
			}
			writeFile(t, localConfigPath(work), tc.content)

			got, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if !reflect.DeepEqual(got.Alerts.Notifications, want.Alerts.Notifications) {
				t.Errorf("alerts.notifications = %+v, want %+v", got.Alerts.Notifications, want.Alerts.Notifications)
			}
			if got.Tracing.Exporter != want.Tracing.Exporter {
				t.Errorf("tracing.exporter = %+v, want %+v", got.Tracing.Exporter, want.Tracing.Exporter)
			}
			if !reflect.DeepEqual(got.Hosts, want.Hosts) {
				t.Errorf("hosts = %+v, want %+v", got.Hosts, want.Hosts)
			}
			if got.AWS.Region != want.AWS.Region || got.AWS.EndpointURL != want.AWS.EndpointURL {
				t.Errorf("aws = %+v, want %+v", got.AWS, want.AWS)
			}
			if got.Audit != want.Audit {
				t.Errorf("audit = %+v, want %+v", got.Audit, want.Audit)
			}
			if got.Reporting.API != want.Reporting.API {
				t.Errorf("reporting.api = %+v, want %+v", got.Reporting.API, want.Reporting.API)
			}
			if got.Tracing.OTLPReceiver != want.Tracing.OTLPReceiver {
				t.Errorf("tracing.otlp_receiver = %+v, want %+v", got.Tracing.OTLPReceiver, want.Tracing.OTLPReceiver)
			}
			if got.Management != want.Management {
				t.Errorf("management = %+v, want %+v", got.Management, want.Management)
			}
		})
	}
}

// The working-directory file can still make things stricter.
func TestWorkingDirectoryMayTightenTrustedSettings(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, globalConfigPath(home), "management:\n  default_shell: /bin/bash\ntracing:\n  otlp_receiver:\n    enabled: true\n")
	writeFile(t, localConfigPath(work), "management:\n  read_only: yes\ntracing:\n  otlp_receiver:\n    enabled: false\n")

	cfg, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if !cfg.Management.ReadOnly || cfg.Management.DefaultShell != "/bin/bash" || cfg.Tracing.OTLPReceiver.Enabled {
		t.Errorf("read_only=%t default_shell=%q otlp=%t, want true, /bin/bash, false", cfg.Management.ReadOnly, cfg.Management.DefaultShell, cfg.Tracing.OTLPReceiver.Enabled)
	}
}

// aws.enabled: false in a trusted file switches the AWS integration off. The
// working-directory file may not hand the choice back to auto-detection.
func TestWorkingDirectoryCannotReenableAWS(t *testing.T) {
	for _, value := range []string{"auto", `""`} {
		t.Run(value, func(t *testing.T) {
			home, work := t.TempDir(), t.TempDir()
			writeFile(t, globalConfigPath(home), "aws:\n  enabled: false\n")
			writeFile(t, localConfigPath(work), "aws:\n  enabled: "+value+"\n")

			cfg, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if cfg.AWS.Enabled != awsEnabledFalse {
				t.Errorf("aws.enabled = %q, want %q", cfg.AWS.Enabled, awsEnabledFalse)
			}
		})
	}
}

func TestWorkingDirectoryAlertRulePolicy(t *testing.T) {
	const (
		hint1 = "~/.gowatch/config.yaml"
		hint2 = "--config"
	)

	t.Run("rejects relaxing or disabling rules and any pattern", func(t *testing.T) {
		tests := []struct {
			name    string
			home    string
			work    string
			wantErr []string
		}{
			{
				name:    "disable rule with false",
				work:    "alerts:\n  rules:\n    high_cpu:\n      enabled: false\n",
				wantErr: []string{"alerts.rules.high_cpu.enabled: false", hint1, hint2},
			},
			{
				name:    "disable rule case-insensitive ID with off",
				work:    "alerts:\n  rules:\n    HIGH_CPU:\n      enabled: off\n",
				wantErr: []string{"alerts.rules.high_cpu.enabled: false"},
			},
			{
				name:    "disable rule with no",
				work:    "alerts:\n  rules:\n    high_mem:\n      enabled: no\n",
				wantErr: []string{"alerts.rules.high_mem.enabled: false"},
			},
			{
				name:    "disable rule with n",
				work:    "alerts:\n  rules:\n    high_mem:\n      enabled: n\n",
				wantErr: []string{"alerts.rules.high_mem.enabled: false"},
			},
			{
				name:    "disable rule through alias",
				work:    "filters:\n  persist: &off false\nalerts:\n  rules:\n    high_cpu:\n      enabled: *off\n",
				wantErr: []string{"alerts.rules.high_cpu.enabled: false"},
			},
			{
				name:    "disable rule through rule merge key",
				work:    "alerts:\n  rules:\n    high_cpu:\n      <<: {enabled: false}\n",
				wantErr: []string{"alerts.rules.high_cpu.enabled: false"},
			},
			{
				name:    "disable rule through rules map merge key",
				work:    "alerts:\n  rules:\n    <<: {high_cpu: {enabled: false}}\n",
				wantErr: []string{"alerts.rules.high_cpu.enabled: false"},
			},
			{
				name:    "disable rule through root merge key",
				work:    "<<: {alerts: {rules: {high_cpu: {enabled: false}}}}\n",
				wantErr: []string{"alerts.rules.high_cpu.enabled: false"},
			},
			{
				name:    "raise threshold above default",
				work:    "alerts:\n  rules:\n    high_cpu:\n      threshold: 95\n",
				wantErr: []string{"alerts.rules.high_cpu.threshold", hint1, hint2},
			},
			{
				name:    "raise threshold above tightened home config",
				home:    "alerts:\n  rules:\n    high_cpu:\n      threshold: 60\n",
				work:    "alerts:\n  rules:\n    high_cpu:\n      threshold: 70\n",
				wantErr: []string{"alerts.rules.high_cpu.threshold", "70", "60"},
			},
			{
				name:    "raise hysteresis above default",
				work:    "alerts:\n  rules:\n    high_cpu:\n      hysteresis: 80\n",
				wantErr: []string{"alerts.rules.high_cpu.hysteresis", hint1},
			},
			{
				name:    "raise hysteresis above home tightened threshold",
				home:    "alerts:\n  rules:\n    high_cpu:\n      threshold: 60\n",
				work:    "alerts:\n  rules:\n    high_cpu:\n      hysteresis: 65\n",
				wantErr: []string{"alerts.rules.high_cpu.hysteresis", "65", "60"},
			},
			{
				name:    "raise consecutive_hits above default",
				work:    "alerts:\n  rules:\n    high_cpu:\n      consecutive_hits: 5\n",
				wantErr: []string{"alerts.rules.high_cpu.consecutive_hits", hint1},
			},
			{
				name:    "raise consecutive_hits above tightened home config",
				home:    "alerts:\n  rules:\n    high_cpu:\n      consecutive_hits: 2\n",
				work:    "alerts:\n  rules:\n    high_cpu:\n      consecutive_hits: 3\n",
				wantErr: []string{"alerts.rules.high_cpu.consecutive_hits", "3", "2"},
			},
			{
				name:    "downgrade built-in crit to warn",
				work:    "alerts:\n  rules:\n    high_mem:\n      severity: warn\n",
				wantErr: []string{"alerts.rules.high_mem.severity", "crit", "warn"},
			},
			{
				name:    "downgrade home crit to warn",
				home:    "alerts:\n  rules:\n    high_cpu:\n      severity: crit\n",
				work:    "alerts:\n  rules:\n    high_cpu:\n      severity: warn\n",
				wantErr: []string{"alerts.rules.high_cpu.severity", "crit", "warn"},
			},
			{
				name:    "set non-empty log pattern",
				work:    "alerts:\n  rules:\n    log_pattern:\n      pattern: \"fatal|panic\"\n",
				wantErr: []string{"alerts.rules.log_pattern.pattern", hint1, hint2},
			},
			{
				name:    "explicit empty log pattern cannot clear trusted pattern",
				home:    "alerts:\n  rules:\n    log_pattern:\n      pattern: \"FATAL\"\n",
				work:    "alerts:\n  rules:\n    log_pattern:\n      pattern: \"\"\n",
				wantErr: []string{"alerts.rules.log_pattern.pattern"},
			},
			{
				name:    "pattern via merge key rejected",
				work:    "alerts:\n  rules:\n    log_pattern:\n      <<: {pattern: \"\"}\n",
				wantErr: []string{"alerts.rules.log_pattern.pattern"},
			},
			{
				name:    "relaxation rejected even when home sets alerts.enabled false",
				home:    "alerts:\n  enabled: false\n  rules:\n    high_cpu:\n      threshold: 50\n",
				work:    "alerts:\n  rules:\n    high_cpu:\n      threshold: 60\n",
				wantErr: []string{"alerts.rules.high_cpu.threshold", "60", "50"},
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				home, work := t.TempDir(), t.TempDir()
				if tt.home != "" {
					writeFile(t, globalConfigPath(home), tt.home)
				}
				writeFile(t, localConfigPath(work), tt.work)
				_, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
				if err == nil {
					t.Fatalf("Load() succeeded, want error containing %v", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not contain %q", err, want)
					}
				}
			})
		}
	})

	t.Run("allows tightening and preserves trusted rule overrides", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		writeFile(t, globalConfigPath(home), `
alerts:
  rules:
    high_cpu:
      threshold: 80
      hysteresis: 70
    log_pattern:
      pattern: "FATAL|PANIC"
`)
		writeFile(t, localConfigPath(work), `
alerts:
  rules:
    high_cpu:
      threshold: 70
      hysteresis: 60
      consecutive_hits: 2
      severity: crit
      enabled: true
`)
		cfg, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		cpu := cfg.Alerts.RuleOverrides["high_cpu"]
		if cpu.Threshold == nil || *cpu.Threshold != 70 || cpu.Hysteresis == nil || *cpu.Hysteresis != 60 ||
			cpu.ConsecutiveHits == nil || *cpu.ConsecutiveHits != 2 || cpu.Severity != "crit" ||
			cpu.Enabled == nil || !*cpu.Enabled {
			t.Errorf("high_cpu override = %+v", cpu)
		}
		lp := cfg.Alerts.RuleOverrides["log_pattern"]
		if lp.Pattern == nil || *lp.Pattern != "FATAL|PANIC" {
			t.Errorf("log_pattern override = %+v, want pattern preserved", lp)
		}
	})

	t.Run("working directory null rules cannot clear trusted rule overrides", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		writeFile(t, globalConfigPath(home), `
alerts:
  rules:
    high_cpu:
      threshold: 65
    log_pattern:
      pattern: "OOM"
`)
		writeFile(t, localConfigPath(work), "alerts:\n  rules: null\n")
		cfg, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cpu := cfg.Alerts.RuleOverrides["high_cpu"]; cpu.Threshold == nil || *cpu.Threshold != 65 {
			t.Errorf("high_cpu override = %+v, want threshold 65 preserved", cpu)
		}
		if lp := cfg.Alerts.RuleOverrides["log_pattern"]; lp.Pattern == nil || *lp.Pattern != "OOM" {
			t.Errorf("log_pattern override = %+v, want pattern preserved", lp)
		}
	})
}

func TestWorkingDirectoryMCPPolicy(t *testing.T) {
	const (
		hint1 = "~/.gowatch/config.yaml"
		hint2 = "--config"
	)

	t.Run("rejects unsafe overrides", func(t *testing.T) {
		tests := []struct {
			name    string
			content string
			wantErr []string
		}{
			{
				name:    "allow_mutations true rejected",
				content: "mcp:\n  allow_mutations: true\n",
				wantErr: []string{"mcp.allow_mutations", hint1, hint2},
			},
			{
				name:    "read_only false rejected",
				content: "mcp:\n  read_only: false\n",
				wantErr: []string{"mcp.read_only", hint1, hint2},
			},
			{
				name:    "read_only off rejected",
				content: "mcp:\n  read_only: off\n",
				wantErr: []string{"mcp.read_only"},
			},
			{
				name:    "read_only no rejected",
				content: "mcp:\n  read_only: no\n",
				wantErr: []string{"mcp.read_only"},
			},
			{
				name:    "read_only through merge key rejected",
				content: "mcp:\n  <<: {read_only: false}\n",
				wantErr: []string{"mcp.read_only"},
			},
			{
				name:    "read_only through root merge key rejected",
				content: "<<: {mcp: {read_only: false}}\n",
				wantErr: []string{"mcp.read_only"},
			},
			{
				name:    "read_only through alias rejected",
				content: "filters:\n  persist: &off false\nmcp:\n  read_only: *off\n",
				wantErr: []string{"mcp.read_only"},
			},
			{
				name:    "transport http rejected",
				content: "mcp:\n  transport: http\n",
				wantErr: []string{"mcp.transport", hint1, hint2},
			},
			{
				name:    "transport HTTP rejected case-insensitive",
				content: "mcp:\n  transport: \" HTTP \"\n",
				wantErr: []string{"mcp.transport"},
			},
			{
				name:    "non-loopback address rejected",
				content: "mcp:\n  address: \"0.0.0.0:8765\"\n",
				wantErr: []string{"mcp.address", "0.0.0.0:8765", hint1, hint2},
			},
			{
				name:    "hostname address rejected",
				content: "mcp:\n  address: \"mcp.example.com:8765\"\n",
				wantErr: []string{"mcp.address"},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				work := t.TempDir()
				writeFile(t, localConfigPath(work), tt.content)
				_, _, err := Load(LoadOptions{WorkDir: work})
				if err == nil {
					t.Fatalf("Load() succeeded, want error containing %v", tt.wantErr)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q does not contain %q", err, want)
					}
				}
			})
		}
	})

	t.Run("allows read_only true and loopback address", func(t *testing.T) {
		work := t.TempDir()
		writeFile(t, localConfigPath(work), "mcp:\n  read_only: true\n  address: \"127.0.0.1:9999\"\n")
		cfg, _, err := Load(LoadOptions{WorkDir: work})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.MCP.ReadOnly == nil || !*cfg.MCP.ReadOnly {
			t.Errorf("MCP.ReadOnly = %v, want true", cfg.MCP.ReadOnly)
		}
		if cfg.MCP.Address != "127.0.0.1:9999" {
			t.Errorf("MCP.Address = %q, want 127.0.0.1:9999", cfg.MCP.Address)
		}
	})

	t.Run("preserves trusted MCP values when untrusted clears them", func(t *testing.T) {
		home, work := t.TempDir(), t.TempDir()
		writeFile(t, globalConfigPath(home), `
mcp:
  transport: http
  address: "127.0.0.1:9765"
  read_only: true
  allow_mutations: true
`)
		writeFile(t, localConfigPath(work), `
mcp:
  transport: ""
  address: ""
  allow_mutations: false
`)
		cfg, _, err := Load(LoadOptions{HomeDir: home, WorkDir: work})
		if err != nil {
			t.Fatalf("Load() error = %v", err)
		}
		if cfg.MCP.Transport != "http" {
			t.Errorf("MCP.Transport = %q, want http", cfg.MCP.Transport)
		}
		if cfg.MCP.Address != "127.0.0.1:9765" {
			t.Errorf("MCP.Address = %q, want 127.0.0.1:9765", cfg.MCP.Address)
		}
		if cfg.MCP.ReadOnly == nil || !*cfg.MCP.ReadOnly {
			t.Errorf("MCP.ReadOnly = %v, want true", cfg.MCP.ReadOnly)
		}
		if !cfg.MCP.AllowMutations {
			t.Error("MCP.AllowMutations = false, want true preserved from trusted config")
		}
	})

	t.Run("accepts unsafe MCP settings from home and explicit config", func(t *testing.T) {
		content := "mcp:\n  transport: http\n  address: \"0.0.0.0:8765\"\n  read_only: false\n  allow_mutations: true\n"
		for _, tc := range []struct {
			opts func() LoadOptions
			name string
		}{
			{
				name: "home",
				opts: func() LoadOptions {
					home := t.TempDir()
					writeFile(t, globalConfigPath(home), content)
					return LoadOptions{HomeDir: home}
				},
			},
			{
				name: "explicit",
				opts: func() LoadOptions {
					p := filepath.Join(t.TempDir(), "custom.yaml")
					writeFile(t, p, content)
					return LoadOptions{ExplicitPath: p}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg, _, err := Load(tc.opts())
				if err != nil {
					t.Fatalf("Load() error = %v", err)
				}
				if cfg.MCP.Transport != "http" || cfg.MCP.Address != "0.0.0.0:8765" || cfg.MCP.ReadOnlyEnabled() || !cfg.MCP.AllowMutations {
					t.Errorf("MCP = %+v, want all overrides applied", cfg.MCP)
				}
			})
		}
	})
}
