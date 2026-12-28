package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/aws"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/internal/trace"
	"github.com/b92c/gowatch/pkg/metrics"
	"go.yaml.in/yaml/v3"
)

// Snapshot captures a point-in-time view of host, container, alert, trace, AWS, and self-telemetry state.
type Snapshot struct {
	GeneratedAt  time.Time          `json:"generated_at" yaml:"generated_at"`
	Containers   []docker.Container `json:"containers" yaml:"containers"`
	Alerts       []alert.Alert      `json:"alerts" yaml:"alerts"`
	Traces       []trace.Trace      `json:"traces" yaml:"traces"`
	AuditEntries []audit.Entry      `json:"audit_entries,omitempty" yaml:"audit_entries,omitempty"`
	AWS          aws.AWSState       `json:"aws" yaml:"aws"`
	SelfMetrics  audit.SelfMetrics  `json:"self_metrics" yaml:"self_metrics"`
	Host         metrics.HostInfo   `json:"host" yaml:"host"`
}

// BuildSnapshot constructs a Snapshot by deep-cloning slices and maps from the source state.
func BuildSnapshot(now time.Time, c docker.Containers, self audit.SelfMetrics, entries []audit.Entry) Snapshot {
	containers := make([]docker.Container, len(c.C))
	for i, cnt := range c.C {
		cloned := cnt
		if cnt.Labels != nil {
			labels := make(map[string]string, len(cnt.Labels))
			for k, v := range cnt.Labels {
				labels[k] = v
			}
			cloned.Labels = labels
		}
		if cnt.CPUHistory != nil {
			cloned.CPUHistory = append([]metrics.MetricPoint(nil), cnt.CPUHistory...)
		}
		if cnt.MemHistory != nil {
			cloned.MemHistory = append([]metrics.MetricPoint(nil), cnt.MemHistory...)
		}
		if cnt.Log != nil {
			cloned.Log = append([]string(nil), cnt.Log...)
		}
		containers[i] = cloned
	}

	alerts := make([]alert.Alert, len(c.Alerts))
	for i, a := range c.Alerts {
		cloned := a
		if a.ResolvedAt != nil {
			resolved := *a.ResolvedAt
			cloned.ResolvedAt = &resolved
		}
		alerts[i] = cloned
	}

	traces := make([]trace.Trace, len(c.Traces))
	for i, tr := range c.Traces {
		cloned := tr
		if tr.RootSpan != nil {
			rootCopy := cloneSpan(tr.RootSpan)
			cloned.RootSpan = rootCopy
		}
		if tr.Spans != nil {
			spans := make([]*trace.Span, len(tr.Spans))
			for j, sp := range tr.Spans {
				spans[j] = cloneSpan(sp)
			}
			cloned.Spans = spans
		}
		traces[i] = cloned
	}

	awsState := c.AWS
	if c.AWS.Resources != nil {
		res := make([]aws.AWSResource, len(c.AWS.Resources))
		for i, r := range c.AWS.Resources {
			clonedR := r
			if r.Metrics != nil {
				m := make(map[string]float64, len(r.Metrics))
				for k, v := range r.Metrics {
					m[k] = v
				}
				clonedR.Metrics = m
			}
			res[i] = clonedR
		}
		awsState.Resources = res
	}

	var auditEntries []audit.Entry
	if entries != nil {
		auditEntries = append([]audit.Entry(nil), entries...)
	}

	return Snapshot{
		GeneratedAt:  now,
		Containers:   containers,
		Alerts:       alerts,
		Traces:       traces,
		AuditEntries: auditEntries,
		AWS:          awsState,
		SelfMetrics:  self,
		Host:         c.Host,
	}
}

func cloneSpan(sp *trace.Span) *trace.Span {
	if sp == nil {
		return nil
	}
	cp := *sp
	if sp.Attributes != nil {
		attrs := make(map[string]string, len(sp.Attributes))
		for k, v := range sp.Attributes {
			attrs[k] = v
		}
		cp.Attributes = attrs
	}
	return &cp
}

// WriteSnapshotJSON writes snap as indented JSON to dir with filename gowatch-snapshot-YYYYMMDD-HHMMSS.json.
func WriteSnapshotJSON(dir string, now time.Time, snap Snapshot) (string, error) {
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal snapshot json: %w", err)
	}
	data = append(data, '\n')
	return writeUniqueFile(dir, "gowatch-snapshot", ".json", now, data)
}

// WriteSnapshotYAML writes snap as YAML to dir with filename gowatch-snapshot-YYYYMMDD-HHMMSS.yaml.
func WriteSnapshotYAML(dir string, now time.Time, snap Snapshot) (string, error) {
	data, err := yaml.Marshal(snap)
	if err != nil {
		return "", fmt.Errorf("marshal snapshot yaml: %w", err)
	}
	return writeUniqueFile(dir, "gowatch-snapshot", ".yaml", now, data)
}

// WriteHTMLReport renders snap as HTML and writes it to dir with filename gowatch-report-YYYYMMDD-HHMMSS.html.
func WriteHTMLReport(dir string, now time.Time, snap Snapshot) (string, error) {
	data, err := RenderHTMLReport(snap)
	if err != nil {
		return "", err
	}
	return writeUniqueFile(dir, "gowatch-report", ".html", now, data)
}

func writeUniqueFile(dir, prefix, ext string, now time.Time, data []byte) (string, error) {
	if dir == "" {
		dir = "."
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("create report directory: %w", err)
	}

	ts := now.Format("20060102-150405")
	const maxAttempts = 10000
	for i := 0; i < maxAttempts; i++ {
		name := fmt.Sprintf("%s-%s%s", prefix, ts, ext)
		if i > 0 {
			name = fmt.Sprintf("%s-%s-%d%s", prefix, ts, i, ext)
		}
		path := filepath.Join(dir, name)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) // #nosec G304 -- dir is caller-provided and name is a timestamped filename
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("open report file: %w", err)
		}

		_, writeErr := f.Write(data)
		closeErr := f.Close()
		if writeErr != nil {
			_ = os.Remove(path)
			return "", fmt.Errorf("write report file: %w", writeErr)
		}
		if closeErr != nil {
			_ = os.Remove(path)
			return "", fmt.Errorf("close report file: %w", closeErr)
		}
		return path, nil
	}
	return "", fmt.Errorf("exhausted unique filename attempts for %s-%s%s", prefix, ts, ext)
}

var htmlReportTmpl = template.Must(template.New("report").Funcs(template.FuncMap{
	"formatTime": func(t time.Time) string {
		if t.IsZero() {
			return "-"
		}
		return t.UTC().Format(time.RFC3339)
	},
	"formatBytes": formatBytesHuman,
	"formatFloat": func(v float64) string {
		return fmt.Sprintf("%.2f", v)
	},
}).Parse(`<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>GoWatch Report - {{formatTime .GeneratedAt}}</title>
<style>
  body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; margin: 24px; color: #1f2937; background: #f9fafb; }
  h1, h2 { color: #111827; }
  .meta { color: #6b7280; margin-bottom: 24px; }
  .grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; margin-bottom: 24px; }
  .card { background: #ffffff; border: 1px solid #e5e7eb; border-radius: 6px; padding: 12px 16px; }
  .card-label { font-size: 12px; color: #6b7280; text-transform: uppercase; }
  .card-value { font-size: 20px; font-weight: 600; margin-top: 4px; }
  table { width: 100%; border-collapse: collapse; background: #ffffff; border: 1px solid #e5e7eb; margin-bottom: 24px; font-size: 13px; }
  th, td { text-align: left; padding: 8px 10px; border-bottom: 1px solid #e5e7eb; }
  th { background: #f3f4f6; font-weight: 600; }
  .empty { color: #6b7280; font-style: italic; margin-bottom: 24px; }
</style>
</head>
<body>
  <h1>GoWatch System Report</h1>
  <div class="meta">Generated at: {{formatTime .GeneratedAt}}</div>

  <h2>Host Summary</h2>
  <div class="grid">
    <div class="card"><div class="card-label">CPU Cores</div><div class="card-value">{{.Host.CPUCount}}</div></div>
    <div class="card"><div class="card-label">Memory Total</div><div class="card-value">{{formatBytes .Host.MemTotal}}</div></div>
    <div class="card"><div class="card-label">Memory Free</div><div class="card-value">{{formatBytes .Host.MemFree}}</div></div>
    <div class="card"><div class="card-label">Containers</div><div class="card-value">{{len .Containers}}</div></div>
  </div>

  <h2>Self-Metrics</h2>
  <div class="grid">
    <div class="card"><div class="card-label">Heap Alloc</div><div class="card-value">{{formatBytes .SelfMetrics.HeapAllocBytes}}</div></div>
    <div class="card"><div class="card-label">Heap Sys</div><div class="card-value">{{formatBytes .SelfMetrics.HeapSysBytes}}</div></div>
    <div class="card"><div class="card-label">Goroutines</div><div class="card-value">{{.SelfMetrics.Goroutines}}</div></div>
    <div class="card"><div class="card-label">Collections</div><div class="card-value">{{.SelfMetrics.CollectionsTotal}} (err: {{.SelfMetrics.CollectionErrorsTotal}})</div></div>
    <div class="card"><div class="card-label">Last Collection</div><div class="card-value">{{.SelfMetrics.LastCollectionDuration}}</div></div>
    <div class="card"><div class="card-label">GC Runs</div><div class="card-value">{{.SelfMetrics.NumGC}}</div></div>
  </div>

  <h2>Containers</h2>
  {{if .Containers}}
  <table>
    <thead>
      <tr>
        <th>ID</th><th>Service</th><th>Image</th><th>State</th><th>Status</th><th>CPU %</th><th>Memory</th><th>Net RX / TX</th><th>Disk R / W</th><th>PIDs</th><th>OOM</th>
      </tr>
    </thead>
    <tbody>
      {{range .Containers}}
      <tr>
        <td>{{.ID}}</td>
        <td>{{.Service}}</td>
        <td>{{.Image}}</td>
        <td>{{.State}}</td>
        <td>{{.Status}}</td>
        <td>{{formatFloat .CPUPercent}}%</td>
        <td>{{formatBytes .MemUsage}}</td>
        <td>{{formatBytes .NetRxBytes}} / {{formatBytes .NetTxBytes}}</td>
        <td>{{formatBytes .DiskReadBytes}} / {{formatBytes .DiskWriteBytes}}</td>
        <td>{{.PIDsCurrent}}</td>
        <td>{{.OOMEvents}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <p class="empty">No containers recorded.</p>
  {{end}}

  <h2>Active Alerts</h2>
  {{if .Alerts}}
  <table>
    <thead>
      <tr>
        <th>ID</th><th>Rule</th><th>Severity</th><th>Status</th><th>Service</th><th>Container</th><th>Value</th><th>Message</th><th>Fired At</th>
      </tr>
    </thead>
    <tbody>
      {{range .Alerts}}
      <tr>
        <td>{{.ID}}</td>
        <td>{{.RuleID}}</td>
        <td>{{.Severity}}</td>
        <td>{{.Status}}</td>
        <td>{{.ServiceName}}</td>
        <td>{{.ContainerID}}</td>
        <td>{{formatFloat .Value}}</td>
        <td>{{.Message}}</td>
        <td>{{formatTime .FiredAt}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <p class="empty">No active alerts.</p>
  {{end}}

  <h2>Traces</h2>
  {{if .Traces}}
  <table>
    <thead>
      <tr>
        <th>Trace ID</th><th>Root Service</th><th>Root Operation</th><th>Spans</th><th>Duration</th><th>Error</th><th>Start Time</th>
      </tr>
    </thead>
    <tbody>
      {{range .Traces}}
      <tr>
        <td>{{.TraceID}}</td>
        <td>{{if .RootSpan}}{{.RootSpan.ServiceName}}{{else}}-{{end}}</td>
        <td>{{if .RootSpan}}{{.RootSpan.OperationName}}{{else}}-{{end}}</td>
        <td>{{len .Spans}}</td>
        <td>{{.Duration}}</td>
        <td>{{.HasError}}</td>
        <td>{{formatTime .StartTime}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <p class="empty">No traces recorded.</p>
  {{end}}

  <h2>Audit Trail</h2>
  {{if .AuditEntries}}
  <table>
    <thead>
      <tr>
        <th>Timestamp</th><th>Level</th><th>Action</th><th>Detail</th>
      </tr>
    </thead>
    <tbody>
      {{range .AuditEntries}}
      <tr>
        <td>{{formatTime .Timestamp}}</td>
        <td>{{.Level}}</td>
        <td>{{.Action}}</td>
        <td>{{.Detail}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{else}}
  <p class="empty">No audit entries recorded.</p>
  {{end}}
</body>
</html>
`))

func formatBytesHuman(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// RenderHTMLReport renders snap as a self-contained HTML report with all dynamic values auto-escaped.
func RenderHTMLReport(snap Snapshot) ([]byte, error) {
	var buf bytes.Buffer
	if err := htmlReportTmpl.Execute(&buf, snap); err != nil {
		return nil, fmt.Errorf("render html report: %w", err)
	}
	return buf.Bytes(), nil
}

// RenderPrometheusMetrics formats snap in Prometheus text exposition format.
func RenderPrometheusMetrics(snap Snapshot) string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "localhost"
	}

	var b strings.Builder

	writePromHeader(&b, "gowatch_host_cpu_cores", "Number of host CPU cores.", "gauge")
	fmt.Fprintf(&b, "gowatch_host_cpu_cores %d\n", snap.Host.CPUCount)

	writePromHeader(&b, "gowatch_host_mem_total_bytes", "Total host memory in bytes.", "gauge")
	fmt.Fprintf(&b, "gowatch_host_mem_total_bytes %d\n", snap.Host.MemTotal)

	writePromHeader(&b, "gowatch_host_mem_free_bytes", "Free host memory in bytes.", "gauge")
	fmt.Fprintf(&b, "gowatch_host_mem_free_bytes %d\n", snap.Host.MemFree)

	writePromHeader(&b, "gowatch_containers_total", "Total number of monitored containers.", "gauge")
	fmt.Fprintf(&b, "gowatch_containers_total %d\n", len(snap.Containers))

	containers := append([]docker.Container(nil), snap.Containers...)
	sort.Slice(containers, func(i, j int) bool {
		return containers[i].ID < containers[j].ID
	})

	type containerMetric struct {
		value func(docker.Container) string
		name  string
		help  string
		mtype string
	}
	containerMetrics := []containerMetric{
		{
			name:  "gowatch_container_cpu_percent",
			help:  "Container CPU usage percentage.",
			mtype: "gauge",
			value: func(c docker.Container) string { return strconv.FormatFloat(c.CPUPercent, 'f', -1, 64) },
		},
		{
			name:  "gowatch_container_mem_usage_bytes",
			help:  "Container memory usage in bytes.",
			mtype: "gauge",
			value: func(c docker.Container) string { return strconv.FormatUint(c.MemUsage, 10) },
		},
		{
			name:  "gowatch_container_net_rx_bytes",
			help:  "Container network bytes received.",
			mtype: "counter",
			value: func(c docker.Container) string { return strconv.FormatUint(c.NetRxBytes, 10) },
		},
		{
			name:  "gowatch_container_net_tx_bytes",
			help:  "Container network bytes transmitted.",
			mtype: "counter",
			value: func(c docker.Container) string { return strconv.FormatUint(c.NetTxBytes, 10) },
		},
		{
			name:  "gowatch_container_disk_read_bytes",
			help:  "Container disk bytes read.",
			mtype: "counter",
			value: func(c docker.Container) string { return strconv.FormatUint(c.DiskReadBytes, 10) },
		},
		{
			name:  "gowatch_container_disk_write_bytes",
			help:  "Container disk bytes written.",
			mtype: "counter",
			value: func(c docker.Container) string { return strconv.FormatUint(c.DiskWriteBytes, 10) },
		},
		{
			name:  "gowatch_container_pids",
			help:  "Current number of PIDs in the container.",
			mtype: "gauge",
			value: func(c docker.Container) string { return strconv.FormatUint(c.PIDsCurrent, 10) },
		},
		{
			name:  "gowatch_container_oom_events",
			help:  "Total OOM events observed for the container.",
			mtype: "counter",
			value: func(c docker.Container) string { return strconv.FormatUint(c.OOMEvents, 10) },
		},
	}

	for _, cm := range containerMetrics {
		writePromHeader(&b, cm.name, cm.help, cm.mtype)
		for _, c := range containers {
			labels := formatContainerLabels(c, host)
			fmt.Fprintf(&b, "%s{%s} %s\n", cm.name, labels, cm.value(c))
		}
	}

	activeAlerts := 0
	for _, a := range snap.Alerts {
		if a.Status != alert.StatusResolved {
			activeAlerts++
		}
	}
	writePromHeader(&b, "gowatch_alerts_active", "Number of active (non-resolved) alerts.", "gauge")
	fmt.Fprintf(&b, "gowatch_alerts_active %d\n", activeAlerts)

	writePromHeader(&b, "gowatch_traces_active", "Number of active traces in store.", "gauge")
	fmt.Fprintf(&b, "gowatch_traces_active %d\n", len(snap.Traces))

	writePromHeader(&b, "gowatch_self_heap_alloc_bytes", "GoWatch process heap bytes allocated.", "gauge")
	fmt.Fprintf(&b, "gowatch_self_heap_alloc_bytes %d\n", snap.SelfMetrics.HeapAllocBytes)

	writePromHeader(&b, "gowatch_self_goroutines", "GoWatch process goroutine count.", "gauge")
	fmt.Fprintf(&b, "gowatch_self_goroutines %d\n", snap.SelfMetrics.Goroutines)

	writePromHeader(&b, "gowatch_self_collections_total", "Total number of metric collection cycles.", "counter")
	fmt.Fprintf(&b, "gowatch_self_collections_total %d\n", snap.SelfMetrics.CollectionsTotal)

	writePromHeader(&b, "gowatch_self_collection_errors_total", "Total number of failed metric collection cycles.", "counter")
	fmt.Fprintf(&b, "gowatch_self_collection_errors_total %d\n", snap.SelfMetrics.CollectionErrorsTotal)

	writePromHeader(&b, "gowatch_self_audit_write_errors_total", "Total number of audit log file write errors.", "counter")
	fmt.Fprintf(&b, "gowatch_self_audit_write_errors_total %d\n", snap.SelfMetrics.AuditWriteErrorsTotal)

	return b.String()
}

func writePromHeader(b *strings.Builder, name, help, mtype string) {
	fmt.Fprintf(b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, mtype)
}

func formatContainerLabels(c docker.Container, host string) string {
	return fmt.Sprintf(
		`container_id="%s",service="%s",image="%s",state="%s",host="%s"`,
		escapePromLabel(c.ID),
		escapePromLabel(c.Service),
		escapePromLabel(c.Image),
		escapePromLabel(c.State),
		escapePromLabel(host),
	)
}

func escapePromLabel(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, "\n", `\n`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return v
}
