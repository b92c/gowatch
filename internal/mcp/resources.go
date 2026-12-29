package mcp

import (
	"context"
	"encoding/json"
	"time"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/report"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	resourceSnapshotURI = "gowatch://snapshot"
	resourceAlertsURI   = "gowatch://alerts/active"
	resourceHostsURI    = "gowatch://hosts"
)

func (s *Server) registerResources() {
	s.mcpServer.AddResource(&sdkmcp.Resource{
		URI:         resourceSnapshotURI,
		Name:        "snapshot",
		Description: "Full GoWatch observability snapshot with sanitized container logs.",
		MIMEType:    "application/json",
	}, s.handleSnapshotResource)

	s.mcpServer.AddResource(&sdkmcp.Resource{
		URI:         resourceAlertsURI,
		Name:        "active_alerts",
		Description: "Currently active (non-resolved) alerts.",
		MIMEType:    "application/json",
	}, s.handleActiveAlertsResource)

	s.mcpServer.AddResource(&sdkmcp.Resource{
		URI:         resourceHostsURI,
		Name:        "hosts",
		Description: "Configured Docker hosts with reachability status and container counts.",
		MIMEType:    "application/json",
	}, s.handleHostsResource)
}

func (s *Server) handleSnapshotResource(ctx context.Context, _ *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	snap, err := s.getSnapshot(ctx, false)
	auditCall("resource_snapshot", resourceSnapshotURI, err)
	if err != nil {
		return nil, err
	}

	built := report.BuildSnapshot(time.Now().UTC(), snap, audit.Global().CollectSelfMetrics(), audit.Global().Entries())
	for i := range built.Containers {
		for j, line := range built.Containers[i].Log {
			built.Containers[i].Log[j] = SanitizeText(line)
		}
	}

	data, err := json.Marshal(built)
	if err != nil {
		return nil, err
	}
	text, truncated := TruncateBytes(string(data), s.opts.MaxResponseBytes)
	if truncated {
		// Trim container logs so the returned payload stays valid JSON.
		for i := range built.Containers {
			built.Containers[i].Log = nil
		}
		if compact, mErr := json.Marshal(built); mErr == nil {
			text, _ = TruncateBytes(string(compact), s.opts.MaxResponseBytes)
		}
	}

	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{{
			URI:      resourceSnapshotURI,
			MIMEType: "application/json",
			Text:     text,
		}},
	}, nil
}

func (s *Server) handleActiveAlertsResource(ctx context.Context, _ *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	snap, err := s.getSnapshot(ctx, false)
	auditCall("resource_active_alerts", resourceAlertsURI, err)
	if err != nil {
		return nil, err
	}

	active := make([]alert.Alert, 0, len(snap.Alerts))
	for _, a := range snap.Alerts {
		if a.Status != alert.StatusResolved {
			active = append(active, a)
		}
	}

	data, err := json.Marshal(active)
	if err != nil {
		return nil, err
	}
	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{{
			URI:      resourceAlertsURI,
			MIMEType: "application/json",
			Text:     string(data),
		}},
	}, nil
}

func (s *Server) handleHostsResource(ctx context.Context, _ *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	snap, err := s.getSnapshot(ctx, false)
	auditCall("resource_hosts", resourceHostsURI, err)
	if err != nil {
		return nil, err
	}

	hosts := buildHostSummaries(snap)
	data, err := json.Marshal(hosts)
	if err != nil {
		return nil, err
	}
	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{{
			URI:      resourceHostsURI,
			MIMEType: "application/json",
			Text:     string(data),
		}},
	}, nil
}
