<div align="center">

# GoWatch

**Real-time Docker, Multi-Host SSH & Terminal Observability — built in pure Go.**

Monitor containers, stream color-coded logs, track CPU/memory sparklines, manage resources, and catch alerts directly from your terminal with zero setup.

[![Release](https://img.shields.io/github/v/release/b92c/gowatch?style=flat-square&color=00add8)](https://github.com/b92c/gowatch/releases/latest)
[![Go Version](https://img.shields.io/badge/Go-1.26+-00add8?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![CI](https://img.shields.io/github/actions/workflow/status/b92c/gowatch/ci.yml?branch=main&style=flat-square&label=CI)](https://github.com/b92c/gowatch/actions)
[![License](https://img.shields.io/badge/License-MIT-green?style=flat-square)](LICENSE)

[Quick Start](#-quick-start) · [Themes](#-themes) · [CLI & Help](#-cli--help) · [Multi-Host SSH](#-remote-monitoring-via-ssh-local-docker-off) · [Configuration](#-configuration) · [Keybindings](#-keybindings)

<br />

<img src=".assets/gowatch-dash.gif" alt="GoWatch Dashboard" width="900" />

</div>

---

## ✨ Why GoWatch?

Most Docker monitoring setups ask for a stack of agents, databases, and browser tabs. GoWatch gives you a single lightweight binary that opens straight into an interactive terminal dashboard.

| Capability | What you get |
| --- | --- |
| **Zero-Config Local Monitoring** | Run `gowatch` and immediately see CPU, memory, network, disk I/O, PIDs, sparklines, and live logs for any containerized stack. |
| **Multi-Host & SSH Monitoring** | Monitor local and remote Docker daemons (`unix://`, `tcp://`, `http(s)://`, `ssh://`) side-by-side with per-host `online`/`offline` status — even when local Docker is stopped. |
| **In-TUI Management** | Start, stop, restart, exec commands, attach an interactive shell, tune CPU/memory limits, inspect networks/volumes, and manage images & layers (`Ctrl+K`, `Ctrl+V`, `Ctrl+G`). |
| **Real-Time Alerting** | Built-in rules for high CPU, high memory, OOM kills, and down/restarting containers, with Slack, Discord, Teams, PagerDuty, Webhook, SMTP, and desktop notifications. |
| **Log Aggregation & Export** | Escaped, color-coded level badges (`[FATAL]`, `[ERROR]`, `[WARN]`, `[INFO]`, `[DEBUG]`, `[TRACE]`), live keyword search, and owner-only JSON export (`e`). |
| **Distributed Tracing** | Automatic W3C/log trace correlation plus an optional OTLP/HTTP JSON receiver on `/v1/traces` (`t`). |
| **Reporting & Prometheus** | Export HTML reports/snapshots (`Ctrl+R`) or serve `/metrics` for Prometheus scraping with bearer-token protection on non-loopback binds. |
| **Themes & Keybindings** | Four built-in themes (`dark`, `nord`, `solarized`, `light`), per-role color overrides, customizable panel layout, and `default`, `vim`, or `emacs` keybinding presets. |

---

## 🚀 Quick Start

Install GoWatch with a single command — no Go or Git required:

**Linux / macOS / Windows (Git Bash / MSYS2):**

```bash
curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/install.sh | bash
```

**Install a specific version or custom directory:**

```bash
# Pin to v0.5.0
curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/install.sh | bash -s -- v0.5.0

# Custom install directory
GOWATCH_INSTALL_DIR=$HOME/.local/bin curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/install.sh | bash
```

**Launch it:**

```bash
gowatch                         # Start with the default Nord theme
gowatch --theme dark            # Try the classic Dark theme
gowatch --config ~/.gowatch/config.yaml
gowatch --help                  # View styled CLI help & docs links
```

**Uninstall:**

```bash
curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/uninstall.sh | bash
```

---

## 🎨 Themes

Switch themes anytime with `--theme <name>` or `theme.name` in your YAML config — and override individual color roles with `theme.colors`.

<table>
  <tr>
    <td align="center" width="50%">
      <strong>Nord (default)</strong> — <code>gowatch --theme nord</code><br /><br />
      <img src=".assets/theme-nord.svg" alt="GoWatch Nord Theme" />
    </td>
    <td align="center" width="50%">
      <strong>Dark</strong> — <code>gowatch --theme dark</code><br /><br />
      <img src=".assets/theme-dark.svg" alt="GoWatch Dark Theme" />
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <strong>Solarized</strong> — <code>gowatch --theme solarized</code><br /><br />
      <img src=".assets/theme-solarized.svg" alt="GoWatch Solarized Theme" />
    </td>
    <td align="center" width="50%">
      <strong>Light</strong> — <code>gowatch --theme light</code><br /><br />
      <img src=".assets/theme-light.svg" alt="GoWatch Light Theme" />
    </td>
  </tr>
</table>

---

## 💻 CLI & Help

Running `gowatch --help` prints a styled ANSI banner, all available flags, quick usage examples, and direct links to the documentation and issue tracker. Colors automatically adapt to TTY detection and respect `NO_COLOR`, `TERM=dumb`, and `FORCE_COLOR`.

<div align="center">
  <img src=".assets/cli-help.svg" alt="GoWatch CLI Help Banner" width="820" />
</div>

| Flag | Description |
| --- | --- |
| `--config <file>` | Use this file instead of `~/.gowatch/config.yaml` and `./gowatch.yaml`. |
| `--theme <name>` | Use a built-in color theme (`dark`, `light`, `solarized` or `nord`). Replaces `theme.name` from the config file. |
| `--print-default-config` | Print a commented example configuration to stdout and exit. |

Generate a starter configuration file in one line:

```bash
gowatch --print-default-config > ~/.gowatch/config.yaml
```

---

## 🖥 User Interface

GoWatch renders a real-time dashboard with four main sections (refreshing every 2 seconds by default):

- **Docker Services Table** — Live state (`running`, `paused`, `restarting`), image, CPU % + sparkline, memory + sparkline, network Rx/Tx & packets, disk R/W & ops, and PIDs. In multi-host mode, the header shows per-host connectivity (`local: online | vps: online`).
- **System Resources Panel** — Total CPU cores, total/used/free memory, active alert summary, recent traces, last update timestamp, and per-host offline diagnostics.
- **Filter Bar** — Press `/` or `f` to filter containers and log text live (case-insensitive). Press `Esc` to clear filters.
- **Logs Panel** — Aggregated real-time logs with escaped, color-coded level badges (`[FATAL]`, `[ERROR]`, `[WARN]`, `[INFO]`, `[DEBUG]`, `[TRACE]`) and distinct service colors.

Press `?` anywhere in the dashboard to open the interactive keybindings help page.

---

## ⚙ Configuration

GoWatch works out of the box with no configuration file: it detects running containers, refreshes every 2 seconds, tails 50 log lines per container, keeps 60 sparkline history points, and enables the built-in alert rules.

### Config files and precedence

Settings are layered from lowest to highest priority:

1. Built-in defaults
2. `~/.gowatch/config.yaml`
3. `./gowatch.yaml` (in the directory where you start GoWatch)
4. Environment variables (AWS only, see below)

Each file only overrides the keys it sets; everything else keeps the value from the previous layer. Lists (such as `filters.status`) are replaced as a whole, while maps (such as `alerts.rules`) are merged by key. A file that does not exist is skipped. With `--config <file>`, only the built-in defaults and that file are used, and the file must exist.

Because `./gowatch.yaml` may come from a repository you merely cloned, GoWatch rejects settings there that could open network listeners, redirect traffic, persist or leak state, or relax alert rules:

- Disallowed in `./gowatch.yaml`: `aws.endpoint_url`, `aws.region`, `aws.enabled: true`, `tracing.otlp_receiver.enabled: true`, non-loopback `tracing.otlp_receiver.address`, `tracing.exporter`, `filters.persist: true`, `alerts.notifications` external destinations, `hosts`, `audit`, `reporting.api.enabled: true`, non-loopback `reporting.api.address`, and `management` options other than `read_only: true`. (`tracing.otlp_receiver.enabled: false` and `management.read_only: true` are accepted.)
- **Alert rules tightening-only policy**: `./gowatch.yaml` may tighten thresholds/hits or upgrade severity (`warn` to `crit`), but cannot disable rules (`enabled: false`), raise `threshold`, `hysteresis`, or `consecutive_hits` above the trusted layers, downgrade `crit` to `warn`, or set/clear `pattern`.

GoWatch refuses to start if `./gowatch.yaml` sets any disallowed option, and tells you to move it to `~/.gowatch/config.yaml` or pass `--config <file>`. Clearing a setting there (empty value, empty list, or `false`) also leaves what `~/.gowatch/config.yaml` set in place. `~/.gowatch/config.yaml` and `--config` files may set all options.

Unknown keys, malformed YAML (including a second `---` document) and out-of-range values stop GoWatch at startup with a message on stderr (including the file and line for YAML problems), so a typo never goes unnoticed.

### Remote Monitoring via SSH (Local Docker Off)

When your local Docker daemon is stopped (or not installed) and you want to monitor containers on a remote server over SSH, configure `hosts` in `~/.gowatch/config.yaml` (remember: `hosts` is rejected in `./gowatch.yaml`):

```yaml
hosts:
  - name: local
    address: unix:///var/run/docker.sock
  - name: vps
    address: ssh://ops@vps.example.com
```

If you only want to monitor the remote host, omit the `local` entry. GoWatch invokes `ssh` with `BatchMode=yes` and `ConnectTimeout=10`, so interactive password prompts are disabled:

1. Ensure key-based SSH authentication is loaded in `ssh-agent` (or configured without a passphrase prompt in `~/.ssh/config`).
2. Verify `ssh ops@vps.example.com docker info` succeeds non-interactively before starting GoWatch.

In multi-host mode:
- Container names in the services table and logs are prefixed with `<host>/` (for example, `vps/web`).
- The `Docker Services` header shows per-host reachability (for example, `local: offline | vps: online`), and the `System Resources` panel lists each host's status and any offline error.
- As long as at least one configured host is online, GoWatch stays in the dashboard instead of switching to the full-screen Daemon Offline view, and displays a status bar notice if individual hosts fail.

### Reporting HTTP API Authentication

When `reporting.api.enabled` is `true` in `~/.gowatch/config.yaml` or `--config`, loopback addresses (`127.0.0.1`, `[::1]`, `localhost`) work with or without a token. Listening on any non-loopback address (such as `0.0.0.0:9090` or `:9090`) **requires** a non-empty bearer token in `GOWATCH_REPORT_API_TOKEN`; otherwise GoWatch fails closed at startup before binding the socket:

```bash
export GOWATCH_REPORT_API_TOKEN="your-secret-token"
gowatch
```

### Options

```yaml
refresh_interval: 2s       # how often containers are polled (minimum 500ms)

logs:
  tail_lines: 50           # log lines fetched per container (1-5000)

history:
  max_points: 60           # samples kept for the CPU/memory sparklines (10-3600)

filters:                   # applied at startup; Esc in the dashboard clears all of them
  search: ""               # matches service name, container ID or image; also shows the log lines that contain it
  min_log_level: ""        # info | warn | error (empty shows every level)
  status: []               # container states to show, for example [running, exited]

alerts:
  enabled: true            # false turns the alerting engine off
  rules:                   # override built-in rules by ID; omitted fields keep their value
    high_cpu:
      threshold: 85
      # hysteresis: 75     # optional; must not exceed threshold
      consecutive_hits: 3
      severity: warn       # warn | crit
      enabled: true

tracing:
  otlp_receiver:
    enabled: false         # off by default
    address: "127.0.0.1:4318"

aws:
  region: ""
  endpoint_url: ""
  enabled: auto            # auto | true | false

theme:
  name: nord               # nord | dark | light | solarized (--theme replaces it)
  # colors:                # override single colors by role, see "Theme Roles" below
  #   accent: "#ff8800"

layout:                    # panels from top to bottom, see "Layout" below
  services:
    height: 1              # relative height, 1-100 (0 or omitted means 1)
  resources:
    visible: true
    height: 1
  logs:
    visible: true
    height: 1
  help_bar:
    visible: true

keybindings:               # keyboard shortcuts, see "Keybindings" below
  preset: default          # default | vim | emacs
  # bindings:              # replaces ALL the keys of an action
  #   quit: ["q", "x"]
  #   scroll_down: ["down", "j"]
```

**Alert rules.** The built-in rules are `high_cpu`, `high_mem`, `oom_killed` and `container_down`. Under `alerts.rules` you can change `threshold`, `hysteresis`, `consecutive_hits` and `severity` of a rule, or drop it with `enabled: false`. `threshold` and `hysteresis` must be finite numbers >= 0, and `hysteresis` must not exceed `threshold`; if you change `threshold` and leave `hysteresis` out, the built-in hysteresis is lowered to match when needed. Write each rule ID once per file (`high_cpu` and `HIGH_CPU` count as the same rule). If the same rule appears in both config files, the two entries are combined field by field.

**OTLP receiver.** When `tracing.otlp_receiver.enabled` is `true`, GoWatch listens on `address` and accepts OTLP/HTTP JSON traces on `/v1/traces`, which then show up in the dashboard. Traces are also built from Docker log lines that carry trace context (a W3C `traceparent`, a `trace_id`/`traceId` field, or a `request_id=` key), with or without the receiver. The receiver can only be turned on from `~/.gowatch/config.yaml` or a `--config` file, not from `./gowatch.yaml`. If the address cannot be bound, GoWatch exits with an error before the dashboard opens.

**AWS.** `aws.region` and `aws.endpoint_url` are used when the corresponding environment variables are not set (`AWS_REGION`, then `AWS_DEFAULT_REGION`, then the config file, then `us-east-1`; `AWS_ENDPOINT_URL` before the config file). With `enabled: auto` the AWS integration is marked as enabled when `AWS_ACCESS_KEY_ID`, `AWS_PROFILE`, `AWS_REGION` or `AWS_ENDPOINT_URL` is set, or when the config file sets `region` or `endpoint_url`. `enabled: true` or `enabled: false` always wins.

**Known limitation (AWS).** GoWatch does not call AWS yet: the AWS SDK is not part of it, and the CloudWatch, Lambda, X-Ray and CloudFormation code returns fixed sample data that nothing reads. The `aws` settings and the `AWS_*` variables are accepted and checked, so a config file that sets them stays valid, but they only change an internal state, and the only part of it the dashboard shows is the region. The AWS view (`a`) always shows an empty table, with that region in its title.

### Theme Roles

`theme.name` picks one of the built-in themes: `nord` (the default), `dark`, `light`, or `solarized` (Solarized Dark). The `--theme` flag replaces the name from the file. Names are case-insensitive, and an unknown name stops GoWatch at startup with the list of valid ones. The `light`, `solarized` and `nord` themes use true-color values, so they look best in a terminal with true-color support.

`theme.colors` overrides single colors on top of the chosen theme. The key is a role and the value is a color name known to tcell (such as `yellow`, `navy`, `aqua` or `silver`; `cyan` and `magenta` also work) or `#rrggbb`. Quote the `#rrggbb` form in YAML, because `#` starts a comment.

| Role | What it colors |
| --- | --- |
| `background` | Background of every panel |
| `text` | Regular text |
| `muted` | Secondary text, such as timestamps and counters |
| `accent` | Table headers, labels and service names in the logs |
| `border` | Panel borders and table grid lines |
| `title` | Panel titles |
| `info` | Informational columns, such as the image name |
| `subheading` | Sub-headings, such as "Recent Traces:" |
| `faint` | Least important text, such as the Docker retry notice |
| `status_ok`, `status_warn`, `status_error` | Container states, alert counts, alert status and severity |
| `help_bar_bg`, `help_key`, `help_text` | Help bar background, keys and descriptions |
| `log_fatal` | Background of the `[FATAL]` log badge |
| `log_fatal_text` | Foreground text of the `[FATAL]` log badge |
| `log_error`, `log_warn`, `log_info`, `log_debug` | Foreground text of the `[ERROR]`, `[WARN]`, `[INFO]`, `[DEBUG]`, and `[TRACE]` log badges |
| `field_bg`, `field_hint` | Search field background and placeholder text |

The colors that tell services apart in the logs come from the theme's palette and cannot be overridden one by one.

**Layout.** `layout` describes the panels from top to bottom: the services table, system resources, the search field, the logs and the help bar. `height` is the share of the free space a panel gets compared to the others, from 1 to 100: with every height at 1 the panels are equal, and `height: 2` gives a panel twice the space. `0` or no value counts as 1. The search field (3 rows) and the help bar (1 row) have a fixed height. `visible: false` removes the system resources, the logs or the help bar from the screen; the services table and the search field are always shown. With the logs hidden, the focus starts on the services table and goes back to it after `Esc`, `Enter` or closing the alerts modal. The layout is read at startup; panels cannot be toggled while GoWatch runs.

---

## ⌨ Keybindings

`keybindings.preset` picks the starting keys (`default`, `vim`, or `emacs`) and `keybindings.bindings` overrides individual actions:

```yaml
keybindings:
  preset: vim              # default | vim | emacs
  bindings:
    quit: ["q", "x"]       # replaces ALL the keys of the action
    search: ["/"]          # with no "f", the help bar no longer offers a filter key
```

| Action | What it does | `default` keys | `vim` keys | `emacs` keys |
| --- | --- | --- | --- | --- |
| `help` | Show or hide the help page | `?` | `?` | `?` |
| `quit` | Quit GoWatch | `q` | `q` | `q` |
| `docker_view` | Show the Docker services | `d`, `D` | `d`, `D` | `d`, `D` |
| `aws_view` | Show the AWS resources | `a`, `A` | `a`, `A` | `a`, `A` |
| `toggle_stats_summary` | Show or hide CPU/memory min/max/avg | `i`, `I` | `i`, `I` | `i`, `I` |
| `toggle_traces` | Show or hide the traces flamegraph | `t`, `T` | `t`, `T` | `t`, `T` |
| `search` | Focus the search field (searches services and log text) | `/`, `f` | `/`, `f` | `/`, `f`, `Ctrl+S` |
| `cycle_log_level` | Cycle the minimum log level | `l`, `L` | `l`, `L` | `l`, `L` |
| `cycle_status` | Cycle the container status filter | `o`, `O` | `o`, `O` | `o`, `O` |
| `export_logs` | Export the logs on screen to a JSON file in the current directory | `e`, `E` | `e`, `E` | `e`, `E` |
| `export_report` | Export HTML report and snapshot | `Ctrl+R` | `Ctrl+R` | `Ctrl+R` |
| `clear_filter` | Clear all filters (closes modals/alerts first when open) | `Esc` | `Esc` | `Esc` |
| `toggle_alerts` | Show or hide the alerts list | `w`, `W` | `w`, `W` | `w`, `W` |
| `acknowledge_alert` | Acknowledge the selected alert | `y`, `Y` | `y`, `Y` | `y`, `Y` |
| `clear_resolved_alerts` | Clear the resolved alerts (works on every screen) | `c`, `C` | `c`, `C` | `c`, `C` |
| `manage_containers` | Open container control, exec, shell and limits modal | `Ctrl+K` | `Ctrl+K` | `Ctrl+K` |
| `toggle_resources` | Open Docker networks and volumes inspector | `Ctrl+V` | `Ctrl+V` | `Ctrl+V` |
| `toggle_images` | Open Docker images and layer tracking modal | `Ctrl+G` | `Ctrl+G` | `Ctrl+G` |
| `scroll_up` | Scroll up a line | `↑` | `↑`, `k` | `↑`, `Ctrl+P` |
| `scroll_down` | Scroll down a line | `↓` | `↓`, `j` | `↓`, `Ctrl+N` |
| `page_up` | Scroll up a page | `PgUp` | `PgUp`, `Ctrl+U` | `PgUp`, `Ctrl+B` |
| `page_down` | Scroll down a page | `PgDn` | `PgDn`, `Ctrl+D` | `PgDn`, `Ctrl+F` |
| `scroll_top` | Jump to the top | `Home` | `Home`, `g` | `Home`, `Ctrl+A` |
| `scroll_bottom` | Jump to the bottom | `End` | `End`, `G` | `End`, `Ctrl+E` |

The `vim` preset adds `j`, `k`, `g`, `G`, `Ctrl+D` and `Ctrl+U`. The `emacs` preset adds `Ctrl+S` (focus search), `Ctrl+P` (scroll up), `Ctrl+N` (scroll down), `Ctrl+B` (page up), `Ctrl+F` (page down), `Ctrl+A` (scroll top), and `Ctrl+E` (scroll bottom).

**Keys & Rules.** A key is a single character (`q`, `/`, `?`, `G`; case-sensitive), `ctrl+<letter>` (`ctrl+d`), `space`, or one of `esc`, `enter`, `tab`, `up`, `down`, `pgup`, `pgdn`, `home`, `end`. Quote YAML special characters (`["?", "#"]`). Overrides replace all keys of an action; each action needs at least one unique key. `Ctrl+C` always quits and cannot be rebound. `ctrl+h`, `ctrl+i`, and `ctrl+m` are reserved for Backspace, Tab, and Enter.

**Search field & Help page.** While the search field has focus, every key is typed into it. Press `?` to open the interactive help page showing all active bindings (close with `?`, `q`, or `Esc`).

---

## 🛠 Container, Resource, and Image Management

- **Container Control (`Ctrl+K`)**: Lists running and stopped containers across local and configured remote hosts. Press `s` to start, `x` to stop, `r` to restart, `e` to execute a command (`SplitCommand` without a host shell), `i` to attach an interactive TTY shell (`tview.Application.Suspend` + `golang.org/x/term`), or `u` to adjust CPU/memory limits (`CPUs`, `Memory (MB)`, `Memory Swap (MB)`, `CPU Shares`).
- **Networks & Volumes (`Ctrl+V`)**: Switch between **Networks** and **Volumes** with `Tab`, `1`, or `2`, and inspect subnets, gateways, attached container endpoints, mountpoints, labels, and usage details.
- **Images & Layers (`Ctrl+G`)**: View images across hosts, inspect layer history with proportional size bars (`l` or `Enter`), pull images (`p`), build images from a local context directory with `.dockerignore` support (`b`), or remove/force-remove images (`d`/`D`).
- **Safety & Configuration (`management`)**: Configure `management.read_only`, `management.confirm_actions` (default `true`), `management.default_shell` (default `"/bin/sh"`), `management.exec_timeout` (default `30s`), and `management.stop_timeout` (default `10s`) in `~/.gowatch/config.yaml` or `--config`. Working-directory `./gowatch.yaml` files may only set `read_only: true`. All management actions are recorded in the audit trail.

---

## 🔍 Searching and Exporting Logs

**Search.** Press `/` or `f` and type. The search is case-insensitive and filters both the services table (matching service name, container ID, or image) and the logs panel (showing all lines of matching containers plus lines from other containers containing the query). `Esc` clears all filters.

**Export.** Press `e` (or `E`) to write the visible logs (after filters) to `gowatch-logs-YYYYMMDD-HHMMSS.json` in the current working directory (mode `0600`; never overwrites an existing file).

```json
{
  "exported_at": "2026-10-17T15:30:45-03:00",
  "filters": {
    "search": "api",
    "min_log_level": "WARN"
  },
  "count": 2,
  "logs": [
    {
      "service": "api",
      "level": "ERROR",
      "line": "connection refused"
    },
    {
      "service": "worker",
      "level": "WARN",
      "line": "retrying the call to the api"
    }
  ]
}
```

---

## MCP Server

GoWatch includes a built-in Model Context Protocol (MCP) server via `gowatch mcp`, exposing Docker observability data and optional container lifecycle controls over **stdio** (default) or **Streamable HTTP**.

### Usage

```bash
# Default stdio transport (read-only)
gowatch mcp

# Use an explicit configuration file (for example, with SSH remote hosts)
gowatch mcp --config ~/.gowatch/config.yaml

# Optional Streamable HTTP transport (loopback by default)
gowatch mcp --transport http --addr 127.0.0.1:8765

# Non-loopback HTTP requires a bearer token in GOWATCH_MCP_TOKEN
export GOWATCH_MCP_TOKEN="your-secret-token"
gowatch mcp --transport http --addr 0.0.0.0:8765

# Opt in to the 4 container mutation tools
gowatch mcp --allow-mutations
```

### CLI Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--config <file>` | _(none)_ | Path to a YAML configuration file (useful for multi-host/SSH setups). |
| `--transport <mode>` | `stdio` | Transport mode: `stdio` or `http` (Streamable HTTP). |
| `--addr <host:port>` | `127.0.0.1:8765` | Listen address when `--transport http` is used. |
| `--allow-mutations` | `false` | Explicitly enable the 4 container mutation tools (requires writable Docker manager). |
| `--read-only` | `true` | Force read-only mode, disabling all mutating tools. |
| `--cache-ttl <duration>` | `2s` | Snapshot cache TTL across repeated read requests. |

### Security Defaults

- **Read-only by default**: Only the 12 read-only tools are registered unless `--allow-mutations` is explicitly passed and read-only mode is disabled.
- **No arbitrary exec or image builds/deletes**: Tools such as `exec`, `image_build`, and `image_remove` are never exposed over MCP.
- **Secret redaction**: `inspect_container` returns only sorted, deduplicated environment variable key names (`env_keys`); values are never exposed.
- **Sanitized output**: Log lines and snapshot resources strip ANSI escape sequences and control characters (preserving `\n` and `\t`), and truncate on valid UTF-8 boundaries.
- **HTTP guardrails**: Loopback listeners enforce loopback `Host` and `Origin` checks to prevent DNS-rebinding attacks. Binding to any non-loopback address fails closed unless `GOWATCH_MCP_TOKEN` is set, and responses include `X-Content-Type-Options: nosniff` and `Cache-Control: no-store`.
- **Audit trail**: Tool calls and denied mutation attempts are recorded in GoWatch's audit log and visible via `get_audit_log`.

### Read-Only Tools (12)

| Tool | Description |
| --- | --- |
| `list_hosts` | List local and configured remote Docker hosts with reachability and container counts. |
| `list_containers` | List monitored containers with resource metrics, filterable by `host`, `status`, `search`, `label_key`, and `label_value`. |
| `get_container_logs` | Retrieve sanitized recent log lines of a running or stopped container, read live from Docker, with optional `tail`, `level`, and `search` filters (filters search the newest 2000 lines). |
| `inspect_container` | Inspect container state, image, ports, mounts, networks, limits, and `env_keys` (values redacted). |
| `get_alerts` | List current alerts, filterable by `status`, `severity`, and `host`. |
| `get_system_resources` | Return host CPU/memory info, aggregate container counts/usage, host statuses, and self-metrics. |
| `list_traces` | List correlated distributed traces, filterable by `service`, `has_error`, and `limit`. |
| `get_trace` | Fetch a single distributed trace and its spans by `trace_id`. |
| `list_networks` | List Docker networks across local and configured remote hosts. |
| `list_volumes` | List Docker volumes across local and configured remote hosts. |
| `list_images` | List Docker images across hosts, with optional `dangling_only` filter. |
| `get_audit_log` | Return the most recent GoWatch audit log entries. |

### Opt-In Mutation Tools (4)

Available only when `--allow-mutations` is enabled and read-only mode is off. Each successful mutation invalidates the snapshot cache and is recorded in the audit log.

| Tool | Description |
| --- | --- |
| `start_container` | Start a stopped container on the target Docker host. |
| `stop_container` | Gracefully stop a running container on the target Docker host. |
| `restart_container` | Restart a container on the target Docker host. |
| `update_container_resources` | Update CPU and memory limits (`cpus`, `memory_mb`, `memory_swap_mb`, `cpu_shares`). |

### Resources (3)

| URI | Description |
| --- | --- |
| `gowatch://snapshot` | Full GoWatch observability snapshot JSON with sanitized container logs. |
| `gowatch://alerts/active` | Currently active (non-resolved) alerts as JSON. |
| `gowatch://hosts` | Configured Docker hosts with reachability status and container counts. |

### Prompts (3)

| Prompt | Arguments | Description |
| --- | --- | --- |
| `diagnose_unhealthy_containers` | _(none)_ | Investigate unhealthy, restarting, exited, or OOM-affected containers across all hosts. |
| `vps_health_report` | _(none)_ | Generate a concise VPS and Docker fleet health report covering hosts, resources, alerts, and traces. |
| `investigate_service` | `service` (required), `host` (optional) | Deep-dive investigation into a specific service's status, logs, alerts, and traces. |

### Client Configuration Examples

#### Claude Desktop (`claude_desktop_config.json`)

```json
{
  "mcpServers": {
    "gowatch": {
      "command": "gowatch",
      "args": ["mcp"]
    }
  }
}
```

#### Claude Code (`.mcp.json`)

```json
{
  "mcpServers": {
    "gowatch": {
      "command": "gowatch",
      "args": ["mcp", "--config", "/path/to/config.yaml"]
    }
  }
}
```

#### Cursor (`.cursor/mcp.json`)

```json
{
  "mcpServers": {
    "gowatch": {
      "command": "gowatch",
      "args": ["mcp"]
    }
  }
}
```

#### Antigravity (`mcp_config.json`)

```json
{
  "mcpServers": {
    "gowatch": {
      "command": "gowatch",
      "args": ["mcp"]
    }
  }
}
```

---

## 🧑‍💻 Development & Build from Source

Requires Go 1.26 or later:

```bash
git clone https://github.com/b92c/gowatch.git
cd gowatch
make install
make run
```

Common commands:

```bash
make build         # Build the binary
make run           # Run GoWatch locally
make test          # Run tests with -race and coverage
make check         # Full suite: fmt, vet, mod tidy, field alignment, gosec, tests
make go-sec        # Security scan (gosec)
make field-fix     # Fix struct field alignment
make docker-build  # Build the Docker development image
docker compose up  # Run GoWatch in Docker to monitor local services
```

### Project Structure

```text
gowatch/
├── cmd/gowatch/          # Application entry point & CLI help banner
├── internal/
│   ├── alert/            # Alerting engine and rule evaluation
│   ├── audit/            # Audit trail and self-metrics
│   ├── aws/              # AWS integration scaffolding (CloudWatch, Lambda, X-Ray, CFN)
│   ├── config/           # Layered YAML configuration and validation
│   ├── docker/           # Docker & multi-host SSH collector, management, parser
│   ├── filter/           # Live search, status, and log-level filtering
│   ├── notify/           # Outbound alert notification dispatchers
│   ├── report/           # JSON/YAML snapshots, HTML reports, HTTP API & Prometheus /metrics
│   ├── trace/            # Log trace correlator and OTLP/HTTP receiver
│   └── ui/               # Terminal UI dashboard, modals, themes, and keymaps
├── pkg/metrics/          # Shared metric types
├── .assets/              # README screenshots and demo GIF
└── makefile              # Build, test, and security targets
```

---

## 🤝 Contributing

1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Run `make check`
5. Submit a pull request

Found a bug or have a feature idea? Open an issue at [github.com/b92c/gowatch/issues](https://github.com/b92c/gowatch/issues).

## License

MIT
