package mcp

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/internal/trace"
	"github.com/b92c/gowatch/pkg/metrics"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultTraceLimit = 50
	maxTraceLimit     = 200
	defaultAuditLimit = 50
	maxAuditLimit     = 200
	// filteredLogWindow is how many of the newest log lines the level and
	// search filters look at when logs are fetched live.
	filteredLogWindow = 2000
)

type emptyInput struct{}

// HostSummary summarizes a configured Docker host and its latest status.
type HostSummary struct {
	Name           string `json:"name"`
	Error          string `json:"error,omitempty"`
	ContainerCount int    `json:"container_count"`
	Online         bool   `json:"online"`
}

type listHostsOutput struct {
	Hosts []HostSummary `json:"hosts"`
}

type listContainersInput struct {
	Host       string `json:"host,omitempty" jsonschema:"Filter by Docker host name"`
	Status     string `json:"status,omitempty" jsonschema:"Filter by container state or status substring"`
	Search     string `json:"search,omitempty" jsonschema:"Case-insensitive substring match against ID, service, or image"`
	LabelKey   string `json:"label_key,omitempty" jsonschema:"Filter by label key"`
	LabelValue string `json:"label_value,omitempty" jsonschema:"Optional label value to match when label_key is set"`
}

// ContainerSummary is a compact overview of a monitored container.
type ContainerSummary struct {
	Labels         map[string]string `json:"labels,omitempty"`
	ID             string            `json:"id"`
	Service        string            `json:"service"`
	Host           string            `json:"host"`
	Image          string            `json:"image"`
	State          string            `json:"state"`
	Status         string            `json:"status"`
	CPUPercent     float64           `json:"cpu_percent"`
	MemUsage       uint64            `json:"mem_usage"`
	NetRxBytes     uint64            `json:"net_rx_bytes"`
	NetTxBytes     uint64            `json:"net_tx_bytes"`
	DiskReadBytes  uint64            `json:"disk_read_bytes"`
	DiskWriteBytes uint64            `json:"disk_write_bytes"`
	PIDsCurrent    uint64            `json:"pids_current"`
	OOMEvents      uint64            `json:"oom_events"`
}

type listContainersOutput struct {
	Containers []ContainerSummary `json:"containers"`
	Count      int                `json:"count"`
}

type getContainerLogsInput struct {
	Host        string `json:"host,omitempty" jsonschema:"Docker host name (defaults to local)"`
	ContainerID string `json:"container_id" jsonschema:"Container ID or prefix"`
	Level       string `json:"level,omitempty" jsonschema:"Optional log level filter: debug, info, warn, error, fatal"`
	Search      string `json:"search,omitempty" jsonschema:"Optional case-insensitive substring filter"`
	Tail        int    `json:"tail,omitempty" jsonschema:"Maximum number of trailing log lines to return"`
}

type getContainerLogsOutput struct {
	ContainerID string   `json:"container_id"`
	Host        string   `json:"host"`
	Lines       []string `json:"lines"`
	Truncated   bool     `json:"truncated"`
}

type inspectContainerInput struct {
	Host        string `json:"host,omitempty" jsonschema:"Docker host name (defaults to local)"`
	ContainerID string `json:"container_id" jsonschema:"Container ID or name"`
}

type getAlertsInput struct {
	Status   string `json:"status,omitempty" jsonschema:"Filter by status: firing, resolved, acknowledged"`
	Severity string `json:"severity,omitempty" jsonschema:"Filter by severity: warn, crit"`
	Host     string `json:"host,omitempty" jsonschema:"Filter by Docker host name"`
}

type getAlertsOutput struct {
	Alerts []alert.Alert `json:"alerts"`
	Count  int           `json:"count"`
}

type systemResourcesOutput struct {
	Hosts             []HostSummary     `json:"hosts"`
	SelfMetrics       audit.SelfMetrics `json:"self_metrics"`
	Host              metrics.HostInfo  `json:"host"`
	TotalCPUPercent   float64           `json:"total_cpu_percent"`
	TotalMemUsage     uint64            `json:"total_mem_usage"`
	TotalContainers   int               `json:"total_containers"`
	RunningContainers int               `json:"running_containers"`
}

type listTracesInput struct {
	HasError *bool  `json:"has_error,omitempty" jsonschema:"Filter traces by error status"`
	Service  string `json:"service,omitempty" jsonschema:"Filter traces containing a span from this service"`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum number of traces to return (default 50, max 200)"`
}

type listTracesOutput struct {
	Traces []trace.Trace `json:"traces"`
	Count  int           `json:"count"`
}

type getTraceInput struct {
	TraceID string `json:"trace_id" jsonschema:"Trace identifier to look up"`
}

type listNetworksInput struct {
	Host string `json:"host,omitempty" jsonschema:"Optional Docker host name filter"`
}

type listNetworksOutput struct {
	Networks []docker.NetworkInfo `json:"networks"`
	Count    int                  `json:"count"`
}

type listVolumesInput struct {
	Host string `json:"host,omitempty" jsonschema:"Optional Docker host name filter"`
}

type listVolumesOutput struct {
	Volumes []docker.VolumeInfo `json:"volumes"`
	Count   int                 `json:"count"`
}

type listImagesInput struct {
	Host         string `json:"host,omitempty" jsonschema:"Optional Docker host name filter"`
	DanglingOnly bool   `json:"dangling_only,omitempty" jsonschema:"When true, return only dangling images"`
}

type listImagesOutput struct {
	Images []docker.ImageInfo `json:"images"`
	Count  int                `json:"count"`
}

type getAuditLogInput struct {
	Limit int `json:"limit,omitempty" jsonschema:"Maximum number of most recent audit entries (default 50, max 200)"`
}

type getAuditLogOutput struct {
	Entries []audit.Entry `json:"entries"`
	Count   int           `json:"count"`
}

func (s *Server) registerReadTools() {
	ro := &sdkmcp.ToolAnnotations{ReadOnlyHint: true}

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "list_hosts",
		Description: "List local and configured remote Docker hosts with reachability and container counts.",
		Annotations: ro,
	}, s.handleListHosts)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "list_containers",
		Description: "List monitored containers with resource metrics, optionally filtered by host, status, search text, or labels.",
		Annotations: ro,
	}, s.handleListContainers)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "get_container_logs",
		Description: "Retrieve sanitized recent log lines for a running or stopped container, with optional tail, level, and search filters. Filters search the newest 2000 lines.",
		Annotations: ro,
	}, s.handleGetContainerLogs)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "inspect_container",
		Description: "Inspect container configuration, state, mounts, ports, networks, resource limits, and environment variable key names (values are never exposed).",
		Annotations: ro,
	}, s.handleInspectContainer)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "get_alerts",
		Description: "List current alerts, optionally filtered by status, severity, or host.",
		Annotations: ro,
	}, s.handleGetAlerts)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "get_system_resources",
		Description: "Return host CPU/memory info, aggregate container counts and utilization, host statuses, and GoWatch runtime self-metrics.",
		Annotations: ro,
	}, s.handleGetSystemResources)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "list_traces",
		Description: "List correlated distributed traces, optionally filtered by service name or error status.",
		Annotations: ro,
	}, s.handleListTraces)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "get_trace",
		Description: "Fetch a single distributed trace and its spans by trace ID.",
		Annotations: ro,
	}, s.handleGetTrace)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "list_networks",
		Description: "List Docker networks across local and configured remote hosts.",
		Annotations: ro,
	}, s.handleListNetworks)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "list_volumes",
		Description: "List Docker volumes across local and configured remote hosts.",
		Annotations: ro,
	}, s.handleListVolumes)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "list_images",
		Description: "List Docker images across local and configured remote hosts.",
		Annotations: ro,
	}, s.handleListImages)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "get_audit_log",
		Description: "Return the most recent GoWatch audit log entries.",
		Annotations: ro,
	}, s.handleGetAuditLog)
}

func (s *Server) handleListHosts(ctx context.Context, _ *sdkmcp.CallToolRequest, _ emptyInput) (*sdkmcp.CallToolResult, listHostsOutput, error) {
	snap, err := s.getSnapshot(ctx, false)
	auditCall("list_hosts", "", err)
	if err != nil {
		return nil, listHostsOutput{}, err
	}
	return nil, listHostsOutput{Hosts: buildHostSummaries(snap)}, nil
}

func buildHostSummaries(snap docker.Containers) []HostSummary {
	counts := make(map[string]int)
	for _, c := range snap.C {
		counts[containerHost(c)]++
	}

	if len(snap.HostStatuses) > 0 {
		out := make([]HostSummary, 0, len(snap.HostStatuses))
		seen := make(map[string]struct{}, len(snap.HostStatuses))
		for _, st := range snap.HostStatuses {
			seen[st.Name] = struct{}{}
			out = append(out, HostSummary{
				Name:           st.Name,
				Online:         st.Online,
				Error:          st.Error,
				ContainerCount: counts[st.Name],
			})
		}
		for name, n := range counts {
			if _, ok := seen[name]; !ok {
				out = append(out, HostSummary{
					Name:           name,
					Online:         true,
					ContainerCount: n,
				})
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out
	}

	if len(counts) == 0 {
		return []HostSummary{{Name: localHostName, Online: true, ContainerCount: 0}}
	}
	out := make([]HostSummary, 0, len(counts))
	for name, n := range counts {
		out = append(out, HostSummary{
			Name:           name,
			Online:         true,
			ContainerCount: n,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Server) handleListContainers(ctx context.Context, _ *sdkmcp.CallToolRequest, in listContainersInput) (*sdkmcp.CallToolResult, listContainersOutput, error) {
	snap, err := s.getSnapshot(ctx, false)
	auditCall("list_containers", in.Host, err)
	if err != nil {
		return nil, listContainersOutput{}, err
	}

	hostFilter := strings.TrimSpace(in.Host)
	statusFilter := strings.ToLower(strings.TrimSpace(in.Status))
	searchFilter := strings.ToLower(strings.TrimSpace(in.Search))
	labelKey := strings.TrimSpace(in.LabelKey)

	out := make([]ContainerSummary, 0, len(snap.C))
	for _, c := range snap.C {
		h := containerHost(c)
		if hostFilter != "" && !strings.EqualFold(h, hostFilter) {
			continue
		}
		if statusFilter != "" {
			if !strings.Contains(strings.ToLower(c.State), statusFilter) &&
				!strings.Contains(strings.ToLower(c.Status), statusFilter) {
				continue
			}
		}
		if searchFilter != "" {
			if !strings.Contains(strings.ToLower(c.ID), searchFilter) &&
				!strings.Contains(strings.ToLower(c.Service), searchFilter) &&
				!strings.Contains(strings.ToLower(c.Image), searchFilter) {
				continue
			}
		}
		if labelKey != "" {
			v, ok := c.Labels[labelKey]
			if !ok {
				continue
			}
			if in.LabelValue != "" && v != in.LabelValue {
				continue
			}
		}

		out = append(out, ContainerSummary{
			ID:             c.ID,
			Service:        c.Service,
			Host:           h,
			Image:          c.Image,
			State:          c.State,
			Status:         c.Status,
			CPUPercent:     c.CPUPercent,
			MemUsage:       c.MemUsage,
			NetRxBytes:     c.NetRxBytes,
			NetTxBytes:     c.NetTxBytes,
			DiskReadBytes:  c.DiskReadBytes,
			DiskWriteBytes: c.DiskWriteBytes,
			PIDsCurrent:    c.PIDsCurrent,
			OOMEvents:      c.OOMEvents,
			Labels:         c.Labels,
		})
	}
	return nil, listContainersOutput{Containers: out, Count: len(out)}, nil
}

func (s *Server) handleGetContainerLogs(ctx context.Context, _ *sdkmcp.CallToolRequest, in getContainerLogsInput) (*sdkmcp.CallToolResult, getContainerLogsOutput, error) {
	id := strings.TrimSpace(in.ContainerID)
	if id == "" {
		err := errors.New("container_id is required")
		auditCall("get_container_logs", "", err)
		return nil, getContainerLogsOutput{}, err
	}
	host := strings.TrimSpace(in.Host)
	if host == "" {
		host = localHostName
	}
	tail := in.Tail
	if tail <= 0 {
		tail = min(100, s.opts.MaxLogLines)
	} else if tail > s.opts.MaxLogLines {
		tail = s.opts.MaxLogLines
	}

	levelFilter := parseLevelFilter(in.Level)
	searchFilter := strings.ToLower(strings.TrimSpace(in.Search))

	var rawLines []string
	var err error
	if s.logsProvider != nil {
		fetch := tail
		if levelFilter != "" || searchFilter != "" {
			fetch = max(tail, filteredLogWindow)
		}
		rawLines, err = s.logsProvider.ContainerLogs(ctx, host, id, fetch)
	} else {
		var snap docker.Containers
		snap, err = s.getSnapshot(ctx, false)
		if err == nil {
			matched, ok := findContainer(snap.C, host, id)
			if !ok {
				err = fmt.Errorf("container %q not found on host %q", id, host)
			} else {
				rawLines = matched.Log
			}
		}
	}
	auditCall("get_container_logs", host+"/"+id, err)
	if err != nil {
		return nil, getContainerLogsOutput{}, err
	}

	filtered := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		clean := SanitizeText(line)
		if levelFilter != "" {
			if !strings.EqualFold(docker.ParseLogLevel(clean).String(), levelFilter) {
				continue
			}
		}
		if searchFilter != "" && !strings.Contains(strings.ToLower(clean), searchFilter) {
			continue
		}
		filtered = append(filtered, clean)
	}

	if len(filtered) > tail {
		filtered = filtered[len(filtered)-tail:]
	}

	capped, truncated := capLinesBytes(filtered, s.opts.MaxResponseBytes)
	if capped == nil {
		capped = []string{}
	}
	return nil, getContainerLogsOutput{
		ContainerID: id,
		Host:        host,
		Lines:       capped,
		Truncated:   truncated,
	}, nil
}

func findContainer(containers []docker.Container, host, id string) (docker.Container, bool) {
	for _, c := range containers {
		if host != "" && !strings.EqualFold(containerHost(c), host) {
			continue
		}
		if c.ID == id || strings.HasPrefix(c.ID, id) || (c.Service != "" && c.Service == id) {
			return c, true
		}
	}
	return docker.Container{}, false
}

func parseLevelFilter(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "":
		return ""
	case "debug":
		return metrics.LogLevelDebug.String()
	case "info":
		return metrics.LogLevelInfo.String()
	case "warn", "warning":
		return metrics.LogLevelWarn.String()
	case "error", "err":
		return metrics.LogLevelError.String()
	case "fatal":
		return metrics.LogLevelFatal.String()
	default:
		return strings.ToUpper(strings.TrimSpace(level))
	}
}

// capLinesBytes keeps the newest lines that fit in maxBytes. When not even the
// last line fits, it returns the beginning of that line.
func capLinesBytes(lines []string, maxBytes int) ([]string, bool) {
	if maxBytes <= 0 || len(lines) == 0 {
		return lines, false
	}
	total := 0
	for i := len(lines) - 1; i >= 0; i-- {
		total += len(lines[i]) + 1
		if total <= maxBytes {
			continue
		}
		if i < len(lines)-1 {
			return lines[i+1:], true
		}
		trunc, _ := TruncateBytes(lines[i], maxBytes)
		return []string{trunc}, true
	}
	return lines, false
}

func (s *Server) handleInspectContainer(ctx context.Context, _ *sdkmcp.CallToolRequest, in inspectContainerInput) (*sdkmcp.CallToolResult, SafeContainerInspect, error) {
	id := strings.TrimSpace(in.ContainerID)
	if id == "" {
		err := errors.New("container_id is required")
		auditCall("inspect_container", "", err)
		return nil, SafeContainerInspect{}, err
	}
	if s.mgr == nil {
		err := errors.New("docker manager is not configured")
		auditCall("inspect_container", id, err)
		return nil, SafeContainerInspect{}, err
	}
	host := strings.TrimSpace(in.Host)
	target := host + "/" + id
	if host == "" {
		target = localHostName + "/" + id
	}
	resp, err := s.mgr.InspectContainer(ctx, host, id)
	auditCall("inspect_container", target, err)
	if err != nil {
		return nil, SafeContainerInspect{}, err
	}
	return nil, toSafeContainerInspect(resp), nil
}

func (s *Server) handleGetAlerts(ctx context.Context, _ *sdkmcp.CallToolRequest, in getAlertsInput) (*sdkmcp.CallToolResult, getAlertsOutput, error) {
	snap, err := s.getSnapshot(ctx, false)
	auditCall("get_alerts", in.Host, err)
	if err != nil {
		return nil, getAlertsOutput{}, err
	}

	hostByContainer := make(map[string]string, len(snap.C))
	for _, c := range snap.C {
		hostByContainer[c.ID] = containerHost(c)
	}

	statusFilter := strings.ToUpper(strings.TrimSpace(in.Status))
	severityFilter := strings.ToUpper(strings.TrimSpace(in.Severity))
	hostFilter := strings.TrimSpace(in.Host)

	out := make([]alert.Alert, 0, len(snap.Alerts))
	for _, a := range snap.Alerts {
		if statusFilter != "" && !strings.EqualFold(string(a.Status), statusFilter) {
			continue
		}
		if severityFilter != "" && !strings.EqualFold(string(a.Severity), severityFilter) {
			continue
		}
		if hostFilter != "" {
			h := hostByContainer[a.ContainerID]
			if h == "" {
				h = localHostName
			}
			if !strings.EqualFold(h, hostFilter) {
				continue
			}
		}
		out = append(out, a)
	}
	return nil, getAlertsOutput{Alerts: out, Count: len(out)}, nil
}

func (s *Server) handleGetSystemResources(ctx context.Context, _ *sdkmcp.CallToolRequest, _ emptyInput) (*sdkmcp.CallToolResult, systemResourcesOutput, error) {
	snap, err := s.getSnapshot(ctx, false)
	auditCall("get_system_resources", "", err)
	if err != nil {
		return nil, systemResourcesOutput{}, err
	}

	var totalCPU float64
	var totalMem uint64
	running := 0
	for _, c := range snap.C {
		totalCPU += c.CPUPercent
		totalMem += c.MemUsage
		if strings.EqualFold(c.State, "running") {
			running++
		}
	}

	return nil, systemResourcesOutput{
		Host:              snap.Host,
		TotalContainers:   len(snap.C),
		RunningContainers: running,
		TotalCPUPercent:   totalCPU,
		TotalMemUsage:     totalMem,
		Hosts:             buildHostSummaries(snap),
		SelfMetrics:       audit.Global().CollectSelfMetrics(),
	}, nil
}

func (s *Server) handleListTraces(ctx context.Context, _ *sdkmcp.CallToolRequest, in listTracesInput) (*sdkmcp.CallToolResult, listTracesOutput, error) {
	snap, err := s.getSnapshot(ctx, false)
	auditCall("list_traces", in.Service, err)
	if err != nil {
		return nil, listTracesOutput{}, err
	}

	limit := in.Limit
	if limit <= 0 {
		limit = defaultTraceLimit
	} else if limit > maxTraceLimit {
		limit = maxTraceLimit
	}

	serviceFilter := strings.TrimSpace(in.Service)
	out := make([]trace.Trace, 0, min(len(snap.Traces), limit))
	for _, tr := range snap.Traces {
		if in.HasError != nil && tr.HasError != *in.HasError {
			continue
		}
		if serviceFilter != "" && !traceHasService(tr, serviceFilter) {
			continue
		}
		out = append(out, normalizeTrace(tr))
		if len(out) >= limit {
			break
		}
	}
	return nil, listTracesOutput{Traces: out, Count: len(out)}, nil
}

func normalizeTrace(tr trace.Trace) trace.Trace {
	if tr.Spans == nil {
		tr.Spans = []*trace.Span{}
	}
	return tr
}

func traceHasService(tr trace.Trace, service string) bool {
	for _, sp := range tr.Spans {
		if sp != nil && strings.EqualFold(sp.ServiceName, service) {
			return true
		}
	}
	return false
}

func (s *Server) handleGetTrace(ctx context.Context, _ *sdkmcp.CallToolRequest, in getTraceInput) (*sdkmcp.CallToolResult, trace.Trace, error) {
	id := strings.TrimSpace(in.TraceID)
	if id == "" {
		err := errors.New("trace_id is required")
		auditCall("get_trace", "", err)
		return nil, trace.Trace{}, err
	}
	snap, err := s.getSnapshot(ctx, false)
	if err != nil {
		auditCall("get_trace", id, err)
		return nil, trace.Trace{}, err
	}
	for _, tr := range snap.Traces {
		if tr.TraceID == id {
			auditCall("get_trace", id, nil)
			return nil, normalizeTrace(tr), nil
		}
	}
	notFound := fmt.Errorf("trace %q not found", id)
	auditCall("get_trace", id, notFound)
	return nil, trace.Trace{}, notFound
}

func (s *Server) handleListNetworks(ctx context.Context, _ *sdkmcp.CallToolRequest, in listNetworksInput) (*sdkmcp.CallToolResult, listNetworksOutput, error) {
	if s.mgr == nil {
		err := errors.New("docker manager is not configured")
		auditCall("list_networks", in.Host, err)
		return nil, listNetworksOutput{}, err
	}
	items, err := s.mgr.ListNetworks(ctx)
	auditCall("list_networks", in.Host, err)
	if err != nil && len(items) == 0 {
		return nil, listNetworksOutput{}, err
	}
	hostFilter := strings.TrimSpace(in.Host)
	out := make([]docker.NetworkInfo, 0, len(items))
	for _, n := range items {
		if hostFilter != "" && !strings.EqualFold(n.Host, hostFilter) {
			continue
		}
		if n.Subnets == nil {
			n.Subnets = []string{}
		}
		if n.Gateways == nil {
			n.Gateways = []string{}
		}
		if n.Containers == nil {
			n.Containers = []docker.NetworkContainerEndpoint{}
		}
		out = append(out, n)
	}
	return nil, listNetworksOutput{Networks: out, Count: len(out)}, nil
}

func (s *Server) handleListVolumes(ctx context.Context, _ *sdkmcp.CallToolRequest, in listVolumesInput) (*sdkmcp.CallToolResult, listVolumesOutput, error) {
	if s.mgr == nil {
		err := errors.New("docker manager is not configured")
		auditCall("list_volumes", in.Host, err)
		return nil, listVolumesOutput{}, err
	}
	items, err := s.mgr.ListVolumes(ctx)
	auditCall("list_volumes", in.Host, err)
	if err != nil && len(items) == 0 {
		return nil, listVolumesOutput{}, err
	}
	hostFilter := strings.TrimSpace(in.Host)
	out := make([]docker.VolumeInfo, 0, len(items))
	for _, v := range items {
		if hostFilter != "" && !strings.EqualFold(v.Host, hostFilter) {
			continue
		}
		if v.Labels == nil {
			v.Labels = map[string]string{}
		}
		if v.Options == nil {
			v.Options = map[string]string{}
		}
		out = append(out, v)
	}
	return nil, listVolumesOutput{Volumes: out, Count: len(out)}, nil
}

func (s *Server) handleListImages(ctx context.Context, _ *sdkmcp.CallToolRequest, in listImagesInput) (*sdkmcp.CallToolResult, listImagesOutput, error) {
	if s.mgr == nil {
		err := errors.New("docker manager is not configured")
		auditCall("list_images", in.Host, err)
		return nil, listImagesOutput{}, err
	}
	items, err := s.mgr.ListImages(ctx)
	auditCall("list_images", in.Host, err)
	if err != nil && len(items) == 0 {
		return nil, listImagesOutput{}, err
	}
	hostFilter := strings.TrimSpace(in.Host)
	out := make([]docker.ImageInfo, 0, len(items))
	for _, img := range items {
		if hostFilter != "" && !strings.EqualFold(img.Host, hostFilter) {
			continue
		}
		if in.DanglingOnly && !img.Dangling {
			continue
		}
		if img.RepoTags == nil {
			img.RepoTags = []string{}
		}
		out = append(out, img)
	}
	return nil, listImagesOutput{Images: out, Count: len(out)}, nil
}

func (s *Server) handleGetAuditLog(_ context.Context, _ *sdkmcp.CallToolRequest, in getAuditLogInput) (*sdkmcp.CallToolResult, getAuditLogOutput, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = defaultAuditLimit
	} else if limit > maxAuditLimit {
		limit = maxAuditLimit
	}
	entries := audit.Global().Entries()
	if entries == nil {
		entries = []audit.Entry{}
	} else if len(entries) > limit {
		entries = entries[len(entries)-limit:]
	}
	auditCall("get_audit_log", "", nil)
	return nil, getAuditLogOutput{Entries: entries, Count: len(entries)}, nil
}
