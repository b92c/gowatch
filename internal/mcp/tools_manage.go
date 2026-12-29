package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/b92c/gowatch/internal/docker"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

type containerActionInput struct {
	Host        string `json:"host,omitempty" jsonschema:"Docker host name (defaults to local)"`
	ContainerID string `json:"container_id" jsonschema:"Container ID or name"`
}

type updateResourcesInput struct {
	Host         string  `json:"host,omitempty" jsonschema:"Docker host name (defaults to local)"`
	ContainerID  string  `json:"container_id" jsonschema:"Container ID or name"`
	CPUs         float64 `json:"cpus,omitempty" jsonschema:"CPU limit in cores (0 to keep unset)"`
	MemoryMB     int64   `json:"memory_mb,omitempty" jsonschema:"Memory limit in MiB (0 or >= 6)"`
	MemorySwapMB int64   `json:"memory_swap_mb,omitempty" jsonschema:"Memory+swap limit in MiB (-1 for unlimited)"`
	CPUShares    int64   `json:"cpu_shares,omitempty" jsonschema:"Relative CPU weight (0 or 2..262144)"`
}

type actionOutput struct {
	Action      string `json:"action"`
	Host        string `json:"host"`
	ContainerID string `json:"container_id"`
	Status      string `json:"status"`
}

func (s *Server) registerManageTools() {
	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "start_container",
		Description: "Start a stopped container on the target Docker host.",
		Annotations: &sdkmcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(false),
		},
	}, s.handleStartContainer)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "stop_container",
		Description: "Gracefully stop a running container on the target Docker host.",
		Annotations: &sdkmcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(true),
		},
	}, s.handleStopContainer)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "restart_container",
		Description: "Restart a container on the target Docker host.",
		Annotations: &sdkmcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(true),
		},
	}, s.handleRestartContainer)

	sdkmcp.AddTool(s.mcpServer, &sdkmcp.Tool{
		Name:        "update_container_resources",
		Description: "Update CPU and memory resource limits for a container on the target Docker host.",
		Annotations: &sdkmcp.ToolAnnotations{
			ReadOnlyHint:    false,
			DestructiveHint: boolPtr(true),
		},
	}, s.handleUpdateContainerResources)
}

func normalizeTargetHost(host string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return localHostName
	}
	return h
}

func (s *Server) handleStartContainer(ctx context.Context, _ *sdkmcp.CallToolRequest, in containerActionInput) (*sdkmcp.CallToolResult, actionOutput, error) {
	host := normalizeTargetHost(in.Host)
	id := strings.TrimSpace(in.ContainerID)
	target := host + "/" + id
	if !s.mutationsAllowed() {
		auditDenied("start_container", target, "read-only mode")
		return nil, actionOutput{}, errors.New("mutations are disabled in read-only mode")
	}
	if id == "" {
		err := errors.New("container_id is required")
		auditCall("start_container", target, err)
		return nil, actionOutput{}, err
	}
	err := s.mgr.StartContainer(ctx, host, id)
	auditCall("start_container", target, err)
	if err != nil {
		return nil, actionOutput{}, err
	}
	s.invalidateCache()
	return nil, actionOutput{
		Action:      "start_container",
		Host:        host,
		ContainerID: id,
		Status:      "started",
	}, nil
}

func (s *Server) handleStopContainer(ctx context.Context, _ *sdkmcp.CallToolRequest, in containerActionInput) (*sdkmcp.CallToolResult, actionOutput, error) {
	host := normalizeTargetHost(in.Host)
	id := strings.TrimSpace(in.ContainerID)
	target := host + "/" + id
	if !s.mutationsAllowed() {
		auditDenied("stop_container", target, "read-only mode")
		return nil, actionOutput{}, errors.New("mutations are disabled in read-only mode")
	}
	if id == "" {
		err := errors.New("container_id is required")
		auditCall("stop_container", target, err)
		return nil, actionOutput{}, err
	}
	err := s.mgr.StopContainer(ctx, host, id)
	auditCall("stop_container", target, err)
	if err != nil {
		return nil, actionOutput{}, err
	}
	s.invalidateCache()
	return nil, actionOutput{
		Action:      "stop_container",
		Host:        host,
		ContainerID: id,
		Status:      "stopped",
	}, nil
}

func (s *Server) handleRestartContainer(ctx context.Context, _ *sdkmcp.CallToolRequest, in containerActionInput) (*sdkmcp.CallToolResult, actionOutput, error) {
	host := normalizeTargetHost(in.Host)
	id := strings.TrimSpace(in.ContainerID)
	target := host + "/" + id
	if !s.mutationsAllowed() {
		auditDenied("restart_container", target, "read-only mode")
		return nil, actionOutput{}, errors.New("mutations are disabled in read-only mode")
	}
	if id == "" {
		err := errors.New("container_id is required")
		auditCall("restart_container", target, err)
		return nil, actionOutput{}, err
	}
	err := s.mgr.RestartContainer(ctx, host, id)
	auditCall("restart_container", target, err)
	if err != nil {
		return nil, actionOutput{}, err
	}
	s.invalidateCache()
	return nil, actionOutput{
		Action:      "restart_container",
		Host:        host,
		ContainerID: id,
		Status:      "restarted",
	}, nil
}

func (s *Server) handleUpdateContainerResources(ctx context.Context, _ *sdkmcp.CallToolRequest, in updateResourcesInput) (*sdkmcp.CallToolResult, actionOutput, error) {
	host := normalizeTargetHost(in.Host)
	id := strings.TrimSpace(in.ContainerID)
	target := host + "/" + id
	if !s.mutationsAllowed() {
		auditDenied("update_container_resources", target, "read-only mode")
		return nil, actionOutput{}, errors.New("mutations are disabled in read-only mode")
	}
	if id == "" {
		err := errors.New("container_id is required")
		auditCall("update_container_resources", target, err)
		return nil, actionOutput{}, err
	}
	limits := docker.ContainerLimits{
		CPUs:         in.CPUs,
		MemoryMB:     in.MemoryMB,
		MemorySwapMB: in.MemorySwapMB,
		CPUShares:    in.CPUShares,
	}
	err := s.mgr.UpdateContainerResources(ctx, host, id, limits)
	auditCall("update_container_resources", target, err)
	if err != nil {
		return nil, actionOutput{}, err
	}
	s.invalidateCache()
	return nil, actionOutput{
		Action:      "update_container_resources",
		Host:        host,
		ContainerID: id,
		Status:      "updated",
	}, nil
}
