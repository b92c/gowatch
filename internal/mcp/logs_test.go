package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/b92c/gowatch/internal/docker"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// logsProviderFunc adapts a function to ContainerLogsProvider.
type logsProviderFunc func(ctx context.Context, host, containerID string, tail int) ([]string, error)

func (f logsProviderFunc) ContainerLogs(ctx context.Context, host, containerID string, tail int) ([]string, error) {
	return f(ctx, host, containerID, tail)
}

func connectWithLogs(t *testing.T, opts Options, p ContainerLogsProvider) *sdkmcp.ClientSession {
	t.Helper()
	opts.ReadOnly = true
	srv, err := NewServer(opts, SnapshotFunc(func(context.Context) (docker.Containers, error) {
		return docker.Containers{}, errors.New("the snapshot must not be used for live logs")
	}), nil, WithLogsProvider(p))
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	return connectInMemory(t, srv)
}

func TestGetContainerLogsLive(t *testing.T) {
	// 300 lines with a single error, far from the newest ones.
	lines := make([]string, 300)
	for i := range lines {
		lines[i] = fmt.Sprintf("INFO line %d", i+1)
	}
	lines[9] = "\x1b[31mERROR\x1b[0m line 10"
	provider := logsProviderFunc(func(_ context.Context, _, _ string, tail int) ([]string, error) {
		return slices.Clone(lines[max(len(lines)-tail, 0):]), nil
	})

	for _, tt := range []struct {
		args        map[string]any
		name        string
		first, last string
		opts        Options
		count       int
		truncated   bool
	}{
		{name: "more than the snapshot tail", args: map[string]any{"tail": 120}, count: 120, first: "INFO line 181", last: "INFO line 300"},
		{name: "limited to max_log_lines", args: map[string]any{"tail": 1000}, count: 200, first: "INFO line 101", last: "INFO line 300"},
		{name: "level filter finds an old error", args: map[string]any{"level": "error", "tail": 5}, count: 1, first: "ERROR line 10", last: "ERROR line 10"},
		{name: "search filter finds an old line", args: map[string]any{"search": "error line", "tail": 5}, count: 1, first: "ERROR line 10", last: "ERROR line 10"},
		{name: "tail applies after the filter", args: map[string]any{"level": "info", "tail": 5}, count: 5, first: "INFO line 296", last: "INFO line 300"},
		{name: "byte limit keeps the newest", opts: Options{MaxResponseBytes: 30}, args: map[string]any{"tail": 5}, count: 2, first: "INFO line 299", last: "INFO line 300", truncated: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.args["container_id"] = "c1"
			out := callToolJSON[getContainerLogsOutput](t, connectWithLogs(t, tt.opts, provider), "get_container_logs", tt.args)
			if len(out.Lines) != tt.count || out.Truncated != tt.truncated {
				t.Fatalf("got %d lines (truncated=%v), want %d (truncated=%v)", len(out.Lines), out.Truncated, tt.count, tt.truncated)
			}
			if first, last := out.Lines[0], out.Lines[len(out.Lines)-1]; first != tt.first || last != tt.last {
				t.Errorf("got lines %q to %q, want %q to %q", first, last, tt.first, tt.last)
			}
		})
	}
}

func TestGetContainerLogsReportsProviderError(t *testing.T) {
	session := connectWithLogs(t, Options{}, logsProviderFunc(func(context.Context, string, string, int) ([]string, error) {
		return nil, errors.New("daemon unreachable")
	}))
	res, err := session.CallTool(context.Background(), &sdkmcp.CallToolParams{
		Name:      "get_container_logs",
		Arguments: map[string]any{"container_id": "c1"},
	})
	if err != nil {
		t.Fatalf("CallTool() error = %v", err)
	}
	text, ok := res.Content[0].(*sdkmcp.TextContent)
	if !res.IsError || !ok || !strings.Contains(text.Text, "daemon unreachable") {
		t.Fatalf("want a tool error with the cause, got %+v", res)
	}
	// The server goes on answering.
	if _, err := session.ListTools(context.Background(), nil); err != nil {
		t.Fatalf("ListTools() after the failure: %v", err)
	}
}
