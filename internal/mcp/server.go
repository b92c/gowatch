// Package mcp exposes GoWatch observability and optional container lifecycle
// controls over the Model Context Protocol (stdio and Streamable HTTP).
package mcp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/docker"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultCacheTTL         = 2 * time.Second
	defaultMaxLogLines      = 200
	defaultMaxResponseBytes = 262144
	defaultAddress          = "127.0.0.1:8765"
	defaultTransport        = "stdio"
	localHostName           = "local"
	hostLabelKey            = "gowatch.host"
)

// Options configures the MCP server transport, limits, and safety guardrails.
type Options struct {
	Version          string
	Transport        string
	Address          string
	BearerToken      string // #nosec G117 -- runtime bearer token for HTTP transport auth
	CacheTTL         time.Duration
	MaxLogLines      int
	MaxResponseBytes int
	ReadOnly         bool
	AllowMutations   bool
}

// SnapshotProvider supplies container, host, alert, and trace snapshots.
type SnapshotProvider interface {
	Watch(ctx context.Context) (docker.Containers, error)
}

// SnapshotFunc adapts a function to SnapshotProvider.
type SnapshotFunc func(ctx context.Context) (docker.Containers, error)

// Watch invokes f.
func (f SnapshotFunc) Watch(ctx context.Context) (docker.Containers, error) {
	return f(ctx)
}

// ContainerLogsProvider optionally fetches fresh log lines for a container.
// When unset, get_container_logs falls back to the logs captured in the snapshot.
type ContainerLogsProvider interface {
	ContainerLogs(ctx context.Context, host, containerID string, tail int) ([]string, error)
}

// ServerOption configures optional dependencies on Server.
type ServerOption func(*Server)

// WithLogsProvider configures a live log fetcher for get_container_logs.
func WithLogsProvider(p ContainerLogsProvider) ServerOption {
	return func(s *Server) {
		s.logsProvider = p
	}
}

// Server wraps the MCP SDK server, snapshot caching, audit logging, and
// optional HTTP lifecycle state.
type Server struct {
	cachedAt     time.Time
	provider     SnapshotProvider
	logsProvider ContainerLogsProvider
	ln           net.Listener
	mcpServer    *sdkmcp.Server
	mgr          *docker.Manager
	srv          *http.Server
	opts         Options
	cached       docker.Containers
	mu           sync.Mutex
	lifeMu       sync.Mutex
	hasCache     bool
}

// NewServer constructs a configured MCP Server with read-only tools, resources,
// prompts, and (only when explicitly permitted) the 4 container mutation tools.
func NewServer(opts Options, provider SnapshotProvider, mgr *docker.Manager, extraOpts ...ServerOption) (*Server, error) {
	if provider == nil {
		return nil, errors.New("snapshot provider is required")
	}
	if opts.Version == "" {
		opts.Version = "dev"
	}
	if opts.Transport == "" {
		opts.Transport = defaultTransport
	}
	if opts.Address == "" {
		opts.Address = defaultAddress
	}
	if opts.CacheTTL < 0 {
		opts.CacheTTL = defaultCacheTTL
	}
	if opts.MaxLogLines <= 0 {
		opts.MaxLogLines = defaultMaxLogLines
	}
	if opts.MaxResponseBytes <= 0 {
		opts.MaxResponseBytes = defaultMaxResponseBytes
	}

	mcpSrv := sdkmcp.NewServer(&sdkmcp.Implementation{
		Name:    "gowatch",
		Version: opts.Version,
	}, nil)

	s := &Server{
		mcpServer: mcpSrv,
		provider:  provider,
		mgr:       mgr,
		opts:      opts,
	}
	for _, opt := range extraOpts {
		if opt != nil {
			opt(s)
		}
	}

	s.registerReadTools()
	s.registerResources()
	s.registerPrompts()
	if s.mutationsAllowed() {
		s.registerManageTools()
	}

	return s, nil
}

// MCPServer returns the underlying MCP SDK server.
func (s *Server) MCPServer() *sdkmcp.Server {
	return s.mcpServer
}

// RunStdio serves the MCP protocol over standard input and output until ctx is
// cancelled or the client disconnects.
func (s *Server) RunStdio(ctx context.Context) error {
	return s.mcpServer.Run(ctx, &sdkmcp.StdioTransport{})
}

func (s *Server) mutationsAllowed() bool {
	return !s.opts.ReadOnly && s.opts.AllowMutations && s.mgr != nil && !s.mgr.ReadOnly()
}

func (s *Server) getSnapshot(ctx context.Context, forceRefresh bool) (docker.Containers, error) {
	if !forceRefresh && s.opts.CacheTTL > 0 {
		s.mu.Lock()
		fresh := s.hasCache && time.Since(s.cachedAt) < s.opts.CacheTTL
		cached := s.cached
		s.mu.Unlock()
		if fresh {
			return cached, nil
		}
	}

	snap, err := s.provider.Watch(ctx)
	if err != nil {
		return docker.Containers{}, err
	}

	s.mu.Lock()
	s.cached = snap
	s.cachedAt = time.Now()
	s.hasCache = true
	s.mu.Unlock()
	return snap, nil
}

func (s *Server) invalidateCache() {
	s.mu.Lock()
	s.hasCache = false
	s.cachedAt = time.Time{}
	s.mu.Unlock()
}

func auditCall(tool, target string, err error) {
	if err != nil {
		audit.Global().RecordAction("mcp_tool_error", fmt.Sprintf("%s %s: %v", tool, target, err))
		return
	}
	if target != "" {
		audit.Global().RecordAction("mcp_tool_call", tool+" "+target)
		return
	}
	audit.Global().RecordAction("mcp_tool_call", tool)
}

func auditDenied(tool, target, reason string) {
	audit.Global().RecordAction("mcp_tool_denied", fmt.Sprintf("%s %s (%s)", tool, target, reason))
}

func containerHost(c docker.Container) string {
	if c.Labels != nil {
		if h := c.Labels[hostLabelKey]; h != "" {
			return h
		}
	}
	return localHostName
}

func boolPtr(b bool) *bool {
	return &b
}
