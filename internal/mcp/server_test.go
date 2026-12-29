package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/pkg/metrics"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectInMemory(t *testing.T, srv *Server) *sdkmcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	ct, st := sdkmcp.NewInMemoryTransports()

	serverSession, err := srv.MCPServer().Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("server Connect() error = %v", err)
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{
		Name:    "test-client",
		Version: "1.0.0",
	}, nil)
	clientSession, err := client.Connect(ctx, ct, nil)
	if err != nil {
		_ = serverSession.Close()
		t.Fatalf("client Connect() error = %v", err)
	}

	t.Cleanup(func() {
		_ = clientSession.Close()
		_ = serverSession.Close()
	})
	return clientSession
}

func sampleSnapshot() docker.Containers {
	return docker.Containers{
		Host: metrics.HostInfo{
			CPUCount: 4,
			MemTotal: 8 * 1024 * 1024 * 1024,
			MemFree:  4 * 1024 * 1024 * 1024,
		},
		HostStatuses: []docker.HostStatus{
			{Name: "local", Online: true},
			{Name: "vps", Online: false, Error: "ssh timeout"},
		},
		C: []docker.Container{
			{
				ID:         "c-api-123456",
				Service:    "api",
				Image:      "example/api:v1",
				State:      "running",
				Status:     "Up 10 minutes",
				CPUPercent: 12.5,
				MemUsage:   256 * 1024 * 1024,
				Labels:     map[string]string{hostLabelKey: "local"},
				Log: []string{
					"\x1b[32mINFO\x1b[0m server listening\x07",
					"\x1b[31mERROR\x1b[0m connection reset",
				},
			},
		},
		Alerts: []alert.Alert{
			{
				ID:          "a-firing",
				ContainerID: "c-api-123456",
				ServiceName: "api",
				RuleID:      "HIGH_CPU",
				Message:     "CPU above threshold",
				Severity:    alert.SeverityWarning,
				Status:      alert.StatusFiring,
				FiredAt:     time.Now().UTC(),
				Value:       92.1,
			},
			{
				ID:          "a-resolved",
				ContainerID: "c-api-123456",
				ServiceName: "api",
				RuleID:      "HIGH_MEM",
				Message:     "Memory normalized",
				Severity:    alert.SeverityCritical,
				Status:      alert.StatusResolved,
				FiredAt:     time.Now().UTC().Add(-5 * time.Minute),
				Value:       55.0,
			},
		},
	}
}

func TestSnapshotCachingTTLAndRace(t *testing.T) {
	var calls atomic.Int32
	provider := SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
		calls.Add(1)
		return sampleSnapshot(), nil
	})

	srv, err := NewServer(Options{
		Version:  "test",
		CacheTTL: 80 * time.Millisecond,
		ReadOnly: true,
	}, provider, nil)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	ctx := context.Background()
	if _, err := srv.getSnapshot(ctx, false); err != nil {
		t.Fatalf("first getSnapshot() error = %v", err)
	}
	if _, err := srv.getSnapshot(ctx, false); err != nil {
		t.Fatalf("second getSnapshot() error = %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 Watch call within TTL, got %d", got)
	}

	time.Sleep(100 * time.Millisecond)
	if _, err := srv.getSnapshot(ctx, false); err != nil {
		t.Fatalf("post-TTL getSnapshot() error = %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 Watch calls after TTL expiry, got %d", got)
	}

	// Concurrent access under -race.
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 5 {
				if _, callErr := srv.getSnapshot(ctx, false); callErr != nil {
					t.Errorf("concurrent getSnapshot() error = %v", callErr)
				}
			}
		}()
	}
	wg.Wait()
}

func TestResources(t *testing.T) {
	srv, err := NewServer(Options{
		Version:  "test",
		ReadOnly: true,
	}, SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
		return sampleSnapshot(), nil
	}), nil)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	session := connectInMemory(t, srv)
	ctx := context.Background()

	listRes, err := session.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("ListResources() error = %v", err)
	}
	if len(listRes.Resources) != 3 {
		t.Fatalf("expected 3 resources, got %d", len(listRes.Resources))
	}

	t.Run("snapshot sanitizes logs and returns valid JSON", func(t *testing.T) {
		res, readErr := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: resourceSnapshotURI})
		if readErr != nil {
			t.Fatalf("ReadResource(%s) error = %v", resourceSnapshotURI, readErr)
		}
		if len(res.Contents) != 1 || res.Contents[0].MIMEType != "application/json" {
			t.Fatalf("unexpected contents: %+v", res.Contents)
		}
		text := res.Contents[0].Text
		if strings.Contains(text, "\x1b[") || strings.Contains(text, "\u001b[") || strings.Contains(text, "\u0007") {
			t.Fatalf("snapshot resource contains unsanitized ANSI/control sequence: %s", text)
		}
		var parsed map[string]any
		if jErr := json.Unmarshal([]byte(text), &parsed); jErr != nil {
			t.Fatalf("snapshot resource is not valid JSON: %v", jErr)
		}
		if _, ok := parsed["containers"]; !ok {
			t.Fatalf("expected containers field in snapshot JSON: %s", text)
		}
	})

	t.Run("active alerts excludes resolved", func(t *testing.T) {
		res, readErr := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: resourceAlertsURI})
		if readErr != nil {
			t.Fatalf("ReadResource(%s) error = %v", resourceAlertsURI, readErr)
		}
		var alerts []alert.Alert
		if jErr := json.Unmarshal([]byte(res.Contents[0].Text), &alerts); jErr != nil {
			t.Fatalf("active alerts JSON invalid: %v", jErr)
		}
		if len(alerts) != 1 || alerts[0].ID != "a-firing" {
			t.Fatalf("expected only firing alert, got %+v", alerts)
		}
	})

	t.Run("hosts returns summaries", func(t *testing.T) {
		res, readErr := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: resourceHostsURI})
		if readErr != nil {
			t.Fatalf("ReadResource(%s) error = %v", resourceHostsURI, readErr)
		}
		var hosts []HostSummary
		if jErr := json.Unmarshal([]byte(res.Contents[0].Text), &hosts); jErr != nil {
			t.Fatalf("hosts JSON invalid: %v", jErr)
		}
		if len(hosts) != 2 || hosts[0].Name != "local" || !hosts[0].Online || hosts[0].ContainerCount != 1 {
			t.Fatalf("unexpected hosts summary: %+v", hosts)
		}
		if hosts[1].Name != "vps" || hosts[1].Online || hosts[1].Error != "ssh timeout" {
			t.Fatalf("unexpected vps host summary: %+v", hosts[1])
		}
	})
}

func TestPrompts(t *testing.T) {
	srv, err := NewServer(Options{
		Version:  "test",
		ReadOnly: true,
	}, SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
		return sampleSnapshot(), nil
	}), nil)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}

	session := connectInMemory(t, srv)
	ctx := context.Background()

	listRes, err := session.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatalf("ListPrompts() error = %v", err)
	}
	if len(listRes.Prompts) != 3 {
		t.Fatalf("expected 3 prompts, got %d", len(listRes.Prompts))
	}

	t.Run("diagnose_unhealthy_containers", func(t *testing.T) {
		res, getErr := session.GetPrompt(ctx, &sdkmcp.GetPromptParams{Name: "diagnose_unhealthy_containers"})
		if getErr != nil {
			t.Fatalf("GetPrompt() error = %v", getErr)
		}
		if len(res.Messages) != 1 {
			t.Fatalf("expected 1 message, got %d", len(res.Messages))
		}
		tc, ok := res.Messages[0].Content.(*sdkmcp.TextContent)
		if !ok || !strings.Contains(tc.Text, "list_containers") {
			t.Fatalf("unexpected prompt content: %#v", res.Messages[0].Content)
		}
	})

	t.Run("vps_health_report", func(t *testing.T) {
		res, getErr := session.GetPrompt(ctx, &sdkmcp.GetPromptParams{Name: "vps_health_report"})
		if getErr != nil {
			t.Fatalf("GetPrompt() error = %v", getErr)
		}
		if len(res.Messages) != 1 {
			t.Fatalf("expected 1 message, got %d", len(res.Messages))
		}
		tc, ok := res.Messages[0].Content.(*sdkmcp.TextContent)
		if !ok || !strings.Contains(tc.Text, "get_system_resources") {
			t.Fatalf("unexpected prompt content: %#v", res.Messages[0].Content)
		}
	})

	t.Run("investigate_service requires service and supports optional host", func(t *testing.T) {
		if _, getErr := session.GetPrompt(ctx, &sdkmcp.GetPromptParams{Name: "investigate_service"}); getErr == nil {
			t.Fatalf("expected error when service argument is missing")
		}

		res, getErr := session.GetPrompt(ctx, &sdkmcp.GetPromptParams{
			Name: "investigate_service",
			Arguments: map[string]string{
				"service": "api",
				"host":    "vps",
			},
		})
		if getErr != nil {
			t.Fatalf("GetPrompt() error = %v", getErr)
		}
		tc, ok := res.Messages[0].Content.(*sdkmcp.TextContent)
		if !ok || !strings.Contains(tc.Text, `service "api" on host "vps"`) {
			t.Fatalf("unexpected prompt content: %#v", res.Messages[0].Content)
		}
	})
}
