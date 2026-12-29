package config

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/b92c/gowatch/internal/alert"
)

// DefaultYAML returns the commented example configuration printed by
// --print-default-config. Every value is the built-in default, so using it as
// a config file changes nothing. It only documents the sections that are
// currently supported.
func DefaultYAML() []byte {
	def := Default()
	var b strings.Builder

	b.WriteString(`# GoWatch configuration.
#
# GoWatch works without any configuration file. When files exist they are
# applied in this order, each one overriding only the keys it sets:
#   1. built-in defaults
#   2. ~/.gowatch/config.yaml
#   3. ./gowatch.yaml
# AWS_* environment variables take priority over the aws section.
# With --config <file>, only the built-in defaults and that file are used.
#
# ./gowatch.yaml may come from a repository you merely cloned, so it cannot set
# aws.endpoint_url, turn tracing.otlp_receiver.enabled on, or set a
# tracing.otlp_receiver.address other than 127.0.0.1, [::1] or localhost
# (GoWatch refuses to start if it does). Put those in ~/.gowatch/config.yaml or
# pass the file with --config.
#
# Unknown keys and invalid values stop GoWatch at startup with a message.

# How often containers are polled. Go duration syntax (500ms, 2s, 1m); minimum 500ms.
`)
	fmt.Fprintf(&b, "refresh_interval: %s\n", def.RefreshInterval)

	b.WriteString("\nlogs:\n  # Log lines fetched per container on every refresh (1-5000).\n")
	fmt.Fprintf(&b, "  tail_lines: %d\n", def.Logs.TailLines)

	b.WriteString("\nperformance:\n  # Maximum concurrent Docker API requests (1-128).\n")
	fmt.Fprintf(&b, "  max_concurrency: %d\n", def.Performance.MaxConcurrency)
	fmt.Fprintf(&b, "  adaptive_polling: %t     # true scales polling interval up when containers are idle\n", def.Performance.AdaptivePolling)
	fmt.Fprintf(&b, "  max_refresh_interval: %s  # upper bound for adaptive polling (>= refresh_interval)\n", def.Performance.MaxRefreshInterval)

	b.WriteString("\nhistory:\n  # Samples kept per container for the CPU and memory sparklines (10-3600).\n")
	fmt.Fprintf(&b, "  max_points: %d\n", def.History.MaxPoints)
	fmt.Fprintf(&b, "  show_summary: %t   # true appends min/max/avg to the CPU and Memory columns\n", def.History.ShowSummary)

	b.WriteString(`
# Filters applied when GoWatch starts. Esc in the dashboard clears all of them.
filters:
  search: ""          # matches service name, container ID or image; also shows the log lines that contain it
  min_log_level: ""   # info | warn | error (empty shows every level)
  status: []          # container states to show, for example [running, exited]
  # labels: {}        # docker label key/value filters, for example {env: prod}
  persist: false      # true saves and restores active filters in ~/.gowatch/filter_state.json

alerts:
`)
	fmt.Fprintf(&b, "  enabled: %-5t # false turns the alerting engine off\n", def.Alerts.Enabled)
	b.WriteString(`  # Override the built-in rules by ID. Fields you leave out keep the built-in
  # value; set enabled: false to drop a rule. severity is warn or crit.
  # ./gowatch.yaml is tightening-only: it cannot disable rules, raise
  # thresholds/hysteresis/consecutive_hits, downgrade crit to warn, or set/clear
  # pattern. hysteresis must not exceed threshold: if you change threshold and
  # leave hysteresis commented out, it is lowered to match when needed.
  rules:
`)
	for _, rule := range alert.DefaultRules() {
		fmt.Fprintf(&b, "    %s:\n", ruleKey(rule.ID))
		fmt.Fprintf(&b, "      threshold: %s\n", strconv.FormatFloat(rule.Threshold, 'f', -1, 64))
		fmt.Fprintf(&b, "      # hysteresis: %s\n", strconv.FormatFloat(rule.HysteresisThreshold, 'f', -1, 64))
		fmt.Fprintf(&b, "      consecutive_hits: %d\n", rule.ConsecutiveHits)
		fmt.Fprintf(&b, "      severity: %s\n", severityName(rule.Severity))
		if rule.Metric == "log_pattern" {
			b.WriteString("      # pattern: \"\"\n")
		}
		b.WriteString("      enabled: true\n")
	}
	b.WriteString(`  notifications:
    desktop: false
    # webhook_url: ""
    # slack_webhook_url: ""
    # discord_webhook_url: ""
    # teams_webhook_url: ""
    # pagerduty_routing_key: ""
    # pagerduty_endpoint: ""
    # sns_endpoint_url: ""
    # smtp:
    #   host: ""
    #   port: 587
    #   username: ""
    #   password: ""
    #   from: ""
    #   to: []
`)

	b.WriteString("\ntracing:\n  # sampling_rate: 1.0  # deterministic trace sampling ratio (0.0 to 1.0)\n  otlp_receiver:\n")
	fmt.Fprintf(&b, "    enabled: %t\n", def.Tracing.OTLPReceiver.Enabled)
	fmt.Fprintf(&b, "    address: %q   # accepts OTLP/HTTP JSON on /v1/traces\n", def.Tracing.OTLPReceiver.Address)
	b.WriteString(`  # exporter:
  #   enabled: false
  #   format: otlp        # otlp | jaeger | gowatch
  #   endpoint: ""
`)

	b.WriteString(`
aws:
  region: ""          # AWS_REGION / AWS_DEFAULT_REGION take priority; falls back to us-east-1
  endpoint_url: ""    # AWS_ENDPOINT_URL takes priority (LocalStack, for example)
`)
	fmt.Fprintf(&b, "  enabled: %s       # auto | true | false; auto detects the AWS_* environment\n", def.AWS.Enabled)

	b.WriteString(`
# Color theme: nord (the default), dark, light or solarized.
# --theme <name> on the command line overrides the name.
theme:
`)
	fmt.Fprintf(&b, "  name: %s\n", DefaultThemeName)
	b.WriteString(`  # Override single colors by role. A color is a name (yellow, navy, aqua...) or
  # #rrggbb; quote the #rrggbb form. The roles are:
  #   background, text, muted, accent, border, title, info, subheading, faint
  #   status_ok, status_warn, status_error
  #   help_bar_bg, help_key, help_text
  #   log_fatal, log_fatal_text, log_error, log_warn, log_info, log_debug
  #     The log level badges are not drawn (the UI library reads [INFO] and the
  #     like as color tags), so for now log_fatal only colors the background of
  #     the rest of a FATAL line and the other five have no visible effect.
  #   field_bg, field_hint (the search field and its placeholder)
  # colors:
  #   accent: "#ff8800"
  #   status_error: red

# Panel layout, from top to bottom: services, resources, the search field,
# logs and the help bar. height is the share of the free space a panel gets
# relative to the others, from 1 to 100 (1 = equal, 2 = twice as much; 0 or
# omitted means 1).
# visible: false removes a panel from the screen. The services table and the
# search field are always shown; without the logs the focus starts in the
# services table.
layout:
  services:
    height: 1
  resources:
    visible: true
    height: 1
  logs:
    visible: true
    height: 1
  help_bar:
    visible: true

# Keyboard shortcuts. preset picks the starting keys: default (the keys GoWatch
# has always had, plus ? for the help page), vim (default plus j/k to scroll,
# g/G for the top and the bottom, ctrl+d/ctrl+u to page), or emacs (default plus
# ctrl+p/ctrl+n to scroll, ctrl+a/ctrl+e for the top and the bottom,
# ctrl+b/ctrl+f to page, ctrl+s to search). bindings replaces ALL the keys of
# an action; an action you leave out keeps the keys of the preset.
# Press ? in the dashboard to see the keys in use.
#
# A key is a single character (q, /, ?, G; upper and lower case are different
# keys), ctrl+<letter>, or one of: esc, enter, tab, up, down, pgup, pgdn, home,
# end, space. Quote the keys in YAML: "?", "/", "#"...
#   - ctrl+c always quits GoWatch and cannot be bound. ctrl+h, ctrl+i and ctrl+m
#     are the Backspace, Tab and Enter keys in a terminal and are not accepted.
#   - up, down, pgup, pgdn, home, end (and ctrl+f, ctrl+b) always scroll the
#     panel with focus, so they can only be bound to the scroll action that
#     matches what they do.
#   - Scrolling with up, down, pgup, pgdn, home or end stops the logs from
#     following new lines, end included. A scroll_bottom key that is not one of
#     them (G in vim, ctrl+e in emacs) makes the logs follow the newest line again.
#   - A key can run only one action. To swap the keys of two actions, set both.
#
# Actions, with their keys in the default preset:
#   help                   ?         show or hide the help page
#   quit                   q         quit GoWatch
#   docker_view            d, D      show the Docker services
#   aws_view               a, A      show the AWS resources
#   toggle_stats_summary   i, I      show or hide CPU/memory min/max/avg
#   toggle_traces          t, T      show or hide the traces flamegraph
#   search                 /, f      focus the search field (matches services and log text)
#   cycle_log_level        l, L      cycle the minimum log level
#   cycle_status           o, O      cycle the container status filter
#   export_logs            e, E      export the shown logs to JSON
#   export_report          ctrl+r    export HTML report and snapshot
#   clear_filter           esc       clear all filters (closes the alerts list first)
#   toggle_alerts          w, W      show or hide the alerts list
#   acknowledge_alert      y, Y      acknowledge the selected alert
#   clear_resolved_alerts  c, C      clear the resolved alerts
#   manage_containers      ctrl+k    open container control, exec, shell and limits
#   toggle_resources       ctrl+v    view Docker networks and volumes
#   toggle_images          ctrl+g    manage Docker images and layers
#   scroll_up              up        scroll up a line
#   scroll_down            down      scroll down a line
#   page_up                pgup      scroll up a page
#   page_down              pgdn      scroll down a page
#   scroll_top             home      jump to the top
#   scroll_bottom          end       jump to the bottom
keybindings:
  preset: default
  # bindings:
  #   quit: ["q", "x"]
  #   scroll_down: ["down", "j"]
  #   scroll_up: ["up", "k"]

# Multi-host Docker endpoints (allowed in ~/.gowatch/config.yaml or --config).
# hosts:
#   - name: local
#     address: unix:///var/run/docker.sock
#   - name: prod-1
#     address: ssh://ops@prod-1.example.com

# Audit logging (allowed in ~/.gowatch/config.yaml or --config).
# audit:
#   enabled: false
#   log_file: ""
#   debug: false

# Reporting HTTP API (allowed in ~/.gowatch/config.yaml or --config).
# Non-loopback addresses require GOWATCH_REPORT_API_TOKEN to be set.
# reporting:
#   api:
#     enabled: false
#     address: "127.0.0.1:9090"

# Container, resource, and image management (overrides allowed in ~/.gowatch/config.yaml or --config).
# management:
#   read_only: false
#   confirm_actions: true
#   default_shell: "/bin/sh"
#   exec_timeout: 30s
#   stop_timeout: 10s

# Embedded MCP server (http transport, allow_mutations, read_only: false and
# non-loopback addresses require ~/.gowatch/config.yaml or --config).
# mcp:
#   transport: stdio
#   address: "127.0.0.1:8765"
#   cache_ttl: 2s
#   max_log_lines: 200
#   max_response_bytes: 262144
#   read_only: true
#   allow_mutations: false
`)

	return []byte(b.String())
}
