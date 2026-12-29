package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Server) registerPrompts() {
	s.mcpServer.AddPrompt(&sdkmcp.Prompt{
		Name:        "diagnose_unhealthy_containers",
		Description: "Investigate unhealthy, restarting, exited, or OOM-killed containers across all hosts.",
	}, handleDiagnoseUnhealthyPrompt)

	s.mcpServer.AddPrompt(&sdkmcp.Prompt{
		Name:        "vps_health_report",
		Description: "Generate a concise VPS and Docker fleet health report covering hosts, resources, alerts, and traces.",
	}, handleVPSHealthReportPrompt)

	s.mcpServer.AddPrompt(&sdkmcp.Prompt{
		Name:        "investigate_service",
		Description: "Deep-dive investigation into a specific Docker service's status, logs, alerts, and traces.",
		Arguments: []*sdkmcp.PromptArgument{
			{
				Name:        "service",
				Description: "Service or container name to investigate",
				Required:    true,
			},
			{
				Name:        "host",
				Description: "Optional Docker host name",
				Required:    false,
			},
		},
	}, handleInvestigateServicePrompt)
}

func handleDiagnoseUnhealthyPrompt(_ context.Context, _ *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
	return &sdkmcp.GetPromptResult{
		Description: "Diagnose unhealthy or degraded Docker containers",
		Messages: []*sdkmcp.PromptMessage{
			{
				Role: "user",
				Content: &sdkmcp.TextContent{
					Text: "Check GoWatch using list_hosts, list_containers, and get_alerts (status=firing). " +
						"Identify any unhealthy, restarting, exited, dead, or OOM-affected containers. " +
						"For each affected container, call get_container_logs (level=error, tail=100) and inspect_container, " +
						"then summarize root causes and recommended remediation steps.",
				},
			},
		},
	}, nil
}

func handleVPSHealthReportPrompt(_ context.Context, _ *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
	return &sdkmcp.GetPromptResult{
		Description: "Generate a concise VPS and Docker fleet health report",
		Messages: []*sdkmcp.PromptMessage{
			{
				Role: "user",
				Content: &sdkmcp.TextContent{
					Text: "Use get_system_resources, list_hosts, list_containers, get_alerts, and list_traces (has_error=true) " +
						"to produce a concise health report covering: (1) host availability and CPU/memory headroom, " +
						"(2) top resource-consuming containers, (3) active alerts, (4) recent error traces, and (5) action items.",
				},
			},
		},
	}, nil
}

func handleInvestigateServicePrompt(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
	var service, host string
	if req != nil && req.Params != nil {
		service = strings.TrimSpace(req.Params.Arguments["service"])
		host = strings.TrimSpace(req.Params.Arguments["host"])
	}
	if service == "" {
		return nil, errors.New("prompt argument \"service\" is required")
	}

	scope := fmt.Sprintf("service %q", service)
	if host != "" {
		scope = fmt.Sprintf("service %q on host %q", service, host)
	}

	return &sdkmcp.GetPromptResult{
		Description: "Investigate " + scope,
		Messages: []*sdkmcp.PromptMessage{
			{
				Role: "user",
				Content: &sdkmcp.TextContent{
					Text: fmt.Sprintf(
						"Investigate %s using GoWatch: find matching containers with list_containers, inspect configuration with inspect_container, "+
							"fetch recent logs with get_container_logs (tail=150), check related alerts with get_alerts, "+
							"and review traces with list_traces (service=%q). Summarize health, anomalies, and next steps.",
						scope,
						service,
					),
				},
			},
		},
	}, nil
}
