

# GoWatch

GoWatch is a lightweight, real-time monitoring tool **written in Go** for Docker containers. It provides developers with instant visibility into container resource usage, logs, and system metrics directly in the terminal. Perfect for local development environments, GoWatch works with **any service running in Docker** regardless of the programming language, with planned AWS Serverless support for monitoring CloudWatch, XRay, Lambda, and CloudFormation resources.

## Features

- **Universal Container Monitoring**: Monitor CPU, memory, and resource usage for **any service in Docker** (Node.js, Python, Java, Go, PHP, etc.)
- **Real-time Log Aggregation**: Stream and view container logs from all services in one place
- **Live Resource Tracking**: Track CPU percentage, memory usage, and system metrics with automatic updates
- **Docker Integration**: Direct Docker daemon integration using the Moby client library
- **Terminal UI Dashboard**: Beautiful, interactive terminal interface built with tcell and tview
- **Zero Configuration**: Auto-detects running containers and requires no setup
- **Themes and Layout**: Optional YAML config with four built-in color themes (dark, light, solarized, nord), per-color overrides and a configurable panel layout
- **Keyboard Shortcuts**: Remappable keys, `vim` and `emacs` presets, and an interactive help page (press `?`)
- **Multi-Host & SSH Monitoring**: Monitor local and remote Docker daemons over `unix://`, `tcp://`, `http(s)://`, or `ssh://` from `~/.gowatch/config.yaml` with per-host online/offline status
- **Container & Resource Management**: Start, stop, restart, exec commands, attach an interactive shell, tune CPU/memory limits, inspect networks/volumes, and manage images & layers directly from dedicated modals (`Ctrl+K`, `Ctrl+V`, `Ctrl+G`)
- **Development Focused**: Perfect for docker-compose environments and local microservice development
- **Lightweight**: Minimal resource footprint, built in pure Go
- **Future AWS Integration**: Planned support for AWS services like CloudWatch, XRay, Lambda, and CloudFormation

## Development Environment

GoWatch includes a fully configured Docker development environment:

### Docker Development Container

The project includes a complete Docker setup for development:

- **Dockerfile**: Multi-stage build using the stable Go 1.26 Alpine image and an Alpine runtime
- **Docker Compose**: Pre-configured service with volume mounts and Docker socket access
- **Development Tools**: Includes security scanning and field alignment tools

### Quick Start with Docker

```bash
# Build the Docker development environment
make docker-build

# Run GoWatch in Docker to monitor your services
docker compose up
```

## User Interface

GoWatch provides a real-time terminal dashboard with three main sections:

**Docker Services Table** - View all running containers with:
- Container state (running, paused or restarting; stopped containers are not listed)
- Container image information
- CPU usage percentage
- Memory consumption (MB)
- Log line count

**System Resources Panel** - Monitor host system:
- Total CPU cores
- Total memory
- Available free memory
- Last update timestamp

**Logs Section** - Aggregate logs from all containers:
- Color-coded output
- Real-time log streaming
- Service name identification
- Keyword search and JSON export (see [Searching and exporting logs](#searching-and-exporting-logs))

### Dashboard Example

![GoWatch Dashboard](.assets/gowatch-dash.gif)

The interactive dashboard updates every 2 seconds by default (configurable, see [Configuration](#configuration)), providing live visibility into your containerized services.

Press `?` in the dashboard to see every keyboard shortcut (`?`, `Esc` or `q` closes the page). The keys can be changed, see [Keybindings](#keybindings).

## Installation

### Quick Install (Recommended)

Install GoWatch with a single command — no Go or Git required:

**Linux / macOS:**

```bash
curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/install.sh | bash
```

**Install a specific version:**

```bash
curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/install.sh | bash -s -- v1.0.0
```

**Custom install directory:**

```bash
GOWATCH_INSTALL_DIR=$HOME/.local/bin curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/install.sh | bash
```

**Windows (Git Bash / MSYS2):**

```bash
curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/install.sh | bash
```

### Uninstall

```bash
curl -sSL https://raw.githubusercontent.com/b92c/gowatch/main/.installer/uninstall.sh | bash
```

### Manual Installation

To install GoWatch from source, ensure you have Go 1.26 or later installed:

```bash
git clone https://github.com/b92c/gowatch.git
cd gowatch
make install
make run
```

## Build Commands

```bash
# Install dependencies and hooks
make install

# Build the binary
make build

# Run the application
make run

# Build Docker image
make docker-build

# Run tests
make test

# Security scan
make go-sec

# Fix struct field alignment
make field-fix
```

## Project Structure

```
gowatch/
├── cmd/gowatch/          # Application entry point
├── internal/
│   ├── aws/              # Future AWS integrations (XRay, CloudWatch, Lambda, CloudFormation)
│   ├── docker/           # Docker monitoring and collection
│   ├── trace/            # Distributed tracing functionality
│   ├── ui/               # Terminal UI components and dashboard
│   └── config/           # YAML configuration loading and validation
├── pkg/metrics/          # Metrics types and definitions
├── docker-compose.yaml   # Docker development environment
├── Dockerfile           # Multi-stage build configuration
└── makefile            # Build and development commands
```

## Configuration

GoWatch works out of the box: with no configuration file it detects your running containers, refreshes every 2 seconds, tails the last 50 log lines per container, keeps 60 history points and runs the built-in alert rules. A configuration file is only needed to change those defaults.

### Config files and precedence

Settings are layered, from lowest to highest priority:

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

### Command-line flags

| Flag | Description |
| --- | --- |
| `--config <file>` | Use this file instead of `~/.gowatch/config.yaml` and `./gowatch.yaml`. |
| `--theme <name>` | Use a built-in color theme (`dark`, `light`, `solarized` or `nord`). Replaces `theme.name` from the config file. |
| `--print-default-config` | Print a commented example configuration to stdout and exit. |

The easiest way to start is:

```bash
gowatch --print-default-config > gowatch.yaml
```

The generated file contains every default value, so using it unchanged behaves exactly like having no file at all.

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
  name: dark               # dark | light | solarized | nord (--theme replaces it)
  # colors:                # override single colors by role, see "Themes" below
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

**Themes.** `theme.name` picks one of the built-in themes: `dark` (the default, and the look GoWatch has always had), `light`, `solarized` (Solarized Dark) or `nord`. The `--theme` flag replaces the name from the file. Names are case-insensitive, and an unknown name stops GoWatch at startup with the list of valid ones. The light, solarized and nord themes use true-color values, so they look best in a terminal with true-color support.

`theme.colors` overrides single colors on top of the chosen theme. The key is a role and the value is a color name known to tcell (such as `yellow`, `navy`, `aqua` or `silver`; `cyan` and `magenta` also work) or `#rrggbb`. Quote the `#rrggbb` form in YAML, because `#` starts a comment. Roles are written exactly as listed; an unknown role or an unreadable color stops GoWatch at startup. The colors apply on top of the theme even when it comes from `--theme`.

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
| `help_bar_bg`, `help_key`, `help_text` | Help bar background, keys and descriptions (the key hints in the alerts modal use the same colors) |
| `log_fatal` | Currently colors only the background of the rest of a FATAL log line (see the known limitation below) |
| `log_fatal_text`, `log_error`, `log_warn`, `log_info`, `log_debug` | Reserved for the log level badges (DEBUG and TRACE share `log_debug`). No visible effect yet (see the known limitation below) |
| `field_bg`, `field_hint` | Search field background and placeholder text |

The colors that tell services apart in the logs come from the theme and cannot be overridden one by one.

**Known limitations.** The log level badges (`[INFO]`, `[WARN]`, `[ERROR]`, `[FATAL]`...) are not drawn: the terminal UI library reads text between square brackets as a color tag, so the badge text never appears in the log lines. That is how GoWatch has always drawn them, and showing them would change the default look, so it has not been changed. As a result, `log_error`, `log_warn`, `log_info`, `log_debug` and `log_fatal_text` have no visible effect yet, and `log_fatal` only colors the background of the rest of a FATAL log line. The roles are kept so that a config file that sets them keeps working if the badges become visible. A related case: the root operation of the recent traces (shown whenever there are traces, from the OTLP receiver or from log lines) is drawn in the terminal's default text color in every theme, so it can be hard to read with the `light` theme in a dark terminal, or with `solarized` or `nord` in a light one.

**Layout.** `layout` describes the panels from top to bottom: the services table, system resources, the search field, the logs and the help bar. `height` is the share of the free space a panel gets compared to the others, from 1 to 100: with every height at 1 the panels are equal, and `height: 2` gives a panel twice the space. `0` or no value counts as 1. The search field (3 rows) and the help bar (1 row) have a fixed height. `visible: false` removes the system resources, the logs or the help bar from the screen; the services table and the search field are always shown. With the logs hidden, the focus starts on the services table and goes back to it after `Esc`, `Enter` or closing the alerts modal. The layout is read at startup; panels cannot be toggled while GoWatch runs.

### Keybindings

The keys are the ones GoWatch has always had, plus `?` for the help page. `keybindings.preset` picks the starting keys and `keybindings.bindings` changes single actions:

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
| `export_logs` | Export the logs on screen to a JSON file in the current directory (not while the search field has the focus) | `e`, `E` | `e`, `E` | `e`, `E` |
| `export_report` | Export HTML report and snapshot | `Ctrl+R` | `Ctrl+R` | `Ctrl+R` |
| `clear_filter` | Clear all filters, including the ones from the config file (closes the alerts list first when it is open) | `Esc` | `Esc` | `Esc` |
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

The `vim` preset is the `default` preset plus `j`, `k`, `g`, `G`, `Ctrl+D` and `Ctrl+U`. `Ctrl+D` and `Ctrl+U` move a whole page, the height of the logs panel, not half a page as in vim. The `emacs` preset is the `default` preset plus `Ctrl+S` (focus search), `Ctrl+P` (scroll up), `Ctrl+N` (scroll down), `Ctrl+B` (page up), `Ctrl+F` (page down), `Ctrl+A` (scroll top), and `Ctrl+E` (scroll bottom). In `emacs`, `Ctrl+B` and `Ctrl+F` use the focused panel's page scroll, and `Ctrl+E` is a non-native `scroll_bottom` key that makes the logs follow the newest line again (like `G` in `vim`). The AWS view (`aws_view`) has no data yet: see the AWS limitation under Options.

**Keys.** A key is a single character (`q`, `/`, `?`, `G`; upper and lower case are different keys, so `l` and `L` are listed separately), `ctrl+<letter>` (`ctrl+d`), `space`, or one of `esc` (or `escape`), `enter`, `tab`, `up`, `down`, `pgup`, `pgdn`, `home` and `end`. The names are case-insensitive. Quote the keys in YAML, because characters such as `?`, `#`, `,` and `[` mean something to it: `["?", "#"]`. Action names are written in lower case with underscores (`Quit` also works).

**Rules.** An override replaces all the keys of its action, so listing `quit: ["x"]` makes `q` stop quitting; actions you leave out keep the keys of the preset. Each action needs at least one key, a key can run only one action and a key cannot be repeated within an action. To swap the keys of two actions, override both of them. Any problem (an unknown preset, action or key, a clash, `ctrl+c`...) stops GoWatch at startup with a message that lists the valid choices. The rules are checked together, so the message shows every problem at once.

**Keys that cannot be rebound.** `Ctrl+C` always quits GoWatch, wherever you are, and cannot be bound to an action. `ctrl+h`, `ctrl+i` and `ctrl+m` are not accepted either: a terminal sends the same bytes as for Backspace, Tab and Enter, so GoWatch could not tell them apart (use `tab` and `enter`). The arrow keys, `PgUp`, `PgDn`, `Home` and `End` (and `Ctrl+F` and `Ctrl+B`) are handled by the panel with focus, which scrolls with them in every keymap. They are listed in the scroll actions for the help page and the help bar, and can only be bound to the scroll action that matches what they do (`up` to `scroll_up`, and so on). The native keys scroll whichever panel has the focus (the logs, unless the alerts list or the help page is open). The other keys of the scroll actions, such as `j` and `k` in the `vim` preset or `Ctrl+P` and `Ctrl+N` in the `emacs` preset, scroll the logs, or the alerts list when it is open, or the help page when that is open. Scrolling the logs with the arrow keys, `PgUp`, `PgDn`, `Home` or `End` (`End` included) stops them from following new lines; only a `scroll_bottom` key that is not one of those (`G` in `vim`, `Ctrl+E` in `emacs`) makes them follow the newest line again.

**Search field.** While the search field has the focus, every key is typed into it, `?` and the bound letters included.

**Help page.** `?` (the `help` action) opens a page that lists every action by section with the keys in use, so remapped keys show up as you set them, followed by the keys that always work. It opens over the alerts list too, and goes back to it when it closes. The page closes with the keys of the `help` and `quit` actions and with `Esc`, and quitting does not happen while it is open. No other action runs while it is open (the view cannot change behind it, and the search does not open).

**Help bar.** The bar at the bottom and the title of the alerts list show the first key of each action, so they follow your bindings. With the default keys the bar is the original one with one more entry, `? Help`, between `↑↓ Scroll` and `q Quit`.

### Container, Resource, and Image Management

- **Container Control (`Ctrl+K`)**: Lists running and stopped containers across local and configured remote hosts. Press `s` to start, `x` to stop, `r` to restart, `e` to execute a command (`SplitCommand` without a host shell), `i` to attach an interactive TTY shell (`tview.Application.Suspend` + `golang.org/x/term`), or `u` to adjust CPU/memory limits (`CPUs`, `Memory (MB)`, `Memory Swap (MB)`, `CPU Shares`).
- **Networks & Volumes (`Ctrl+V`)**: Switch between **Networks** and **Volumes** with `Tab`, `1`, or `2`, and inspect subnets, gateways, attached container endpoints, mountpoints, labels, and usage details.
- **Images & Layers (`Ctrl+G`)**: View images across hosts, inspect layer history with proportional size bars (`l` or `Enter`), pull images (`p`), build images from a local context directory with `.dockerignore` support (`b`), or remove/force-remove images (`d`/`D`).
- **Safety & Configuration (`management`)**: Configure `management.read_only`, `management.confirm_actions` (default `true`), `management.default_shell` (default `"/bin/sh"`), `management.exec_timeout` (default `30s`), and `management.stop_timeout` (default `10s`) in `~/.gowatch/config.yaml` or `--config`. Working-directory `./gowatch.yaml` files may only set `read_only: true`. All management actions are recorded in the audit trail.

### Searching and exporting logs

**Search.** Press `/` or `f` and type. The search is case-insensitive and looks at two things:

- The services table lists the containers whose service name, container ID or image contains the text (and that pass the status filter).
- The logs panel shows every log line of those containers, plus the lines of any other container whose text contains the search text. The minimum log level (`l`) applies to every line. With an empty search nothing changes. `Esc` clears the search and every other filter.

**Export.** Press `e` (or `E`) to write the log lines that are on screen, after the search and the minimum log level, to a JSON file in the directory GoWatch was started from (its current working directory). The file is named `gowatch-logs-YYYYMMDD-HHMMSS.json` (local time); if that name is taken, `-1`, `-2` and so on are added before `.json`, and an existing file is never overwritten. The file can be read by its owner only (mode `0600`). It works whether or not the logs panel is hidden, and from the AWS view too. For about 5 seconds the help bar shows `Logs exported to <file name> (<n> lines)`, or `Log export failed: <reason>`, and then goes back to normal. The key is typed into the search field while that field has the focus, so press `Enter` first (`Esc` also leaves the field, but it clears the filters).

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

Docker monitoring requires zero configuration. For AWS integrations, GoWatch utilizes standard AWS environment variables (e.g., `AWS_REGION`, `AWS_ENDPOINT_URL`, `AWS_PROFILE`) for cloud credential and endpoint setup.

## Use Cases

GoWatch is ideal for:

- **Local Microservices Development**: Monitor multiple services in docker-compose environments
- **Performance Debugging**: Quickly identify which containers are consuming excessive CPU or memory
- **Log Troubleshooting**: Aggregate logs from all services to debug issues across your stack
- **Development Environment Monitoring**: Keep an eye on resource usage while coding and testing
- **Container Health Checks**: Keep an eye on whether your services are running (stopped containers drop out of the list)

## Supported Technologies

Since GoWatch monitors any Docker container, you can use it with services written in:

- **Go** (Go applications)
- **Python** (Django, FastAPI, Flask, etc.)
- **Node.js** (Express, NestJS, etc.)
- **Java** (Spring Boot, Quarkus, etc.)
- **PHP** (Laravel, Symfony, etc.)
- **Ruby** (Rails, Sinatra, etc.)
- **C#** (.NET, ASP.NET Core)
- **Rust** (Actix, Rocket, etc.)
- Any other language/framework running in Docker containers

## Contributing

1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Run tests and security checks
5. Submit a pull request

## License

MIT
