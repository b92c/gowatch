package report

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/b92c/gowatch/internal/audit"
)

// ErrBearerTokenRequired is returned by Start when configured to listen on a
// non-loopback address without a bearer token.
var ErrBearerTokenRequired = errors.New("non-loopback reporting API address requires a bearer token (set GOWATCH_REPORT_API_TOKEN)")

// Server exposes Prometheus metrics, JSON snapshots, HTML reports, and audit logs over HTTP.
type Server struct {
	ln          net.Listener
	srv         *http.Server
	addr        string
	bearerToken string // #nosec G117 -- runtime bearer token for API auth
	snap        Snapshot
	mu          sync.RWMutex
	lifeMu      sync.Mutex
}

// defaultAddr is used when no address is given. net.Listen would take an empty
// address as every interface on a random port.
const defaultAddr = "127.0.0.1:9090"

// NewServer creates a new reporting HTTP server bound to addr (e.g. "127.0.0.1:9090" or ":0").
// An empty addr means defaultAddr.
func NewServer(addr string) *Server {
	if addr == "" {
		addr = defaultAddr
	}
	return &Server{
		addr: addr,
	}
}

// SetBearerToken configures an optional bearer token required on all API endpoints.
func (s *Server) SetBearerToken(token string) {
	s.lifeMu.Lock()
	s.bearerToken = strings.TrimSpace(token)
	s.lifeMu.Unlock()
}

// UpdateSnapshot replaces the current snapshot served by all endpoints.
func (s *Server) UpdateSnapshot(snap Snapshot) {
	s.mu.Lock()
	s.snap = snap
	s.mu.Unlock()
}

func (s *Server) currentSnapshot() Snapshot {
	s.mu.RLock()
	snap := s.snap
	s.mu.RUnlock()
	return snap
}

// Addr returns the bound listener address, or the configured address if Start has not been called.
func (s *Server) Addr() string {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()
	if s.ln != nil {
		return s.ln.Addr().String()
	}
	return s.addr
}

// Start binds the TCP listener and begins serving HTTP requests in a background goroutine.
func (s *Server) Start() error {
	s.lifeMu.Lock()
	defer s.lifeMu.Unlock()

	if s.ln != nil {
		return errors.New("report server already started")
	}

	if !isLoopbackBind(s.addr) && s.bearerToken == "" {
		return fmt.Errorf("non-loopback address %q: %w", s.addr, ErrBearerTokenRequired)
	}

	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", s.handleMetrics)
	mux.HandleFunc("/api/v1/snapshot", s.handleSnapshot)
	mux.HandleFunc("/api/v1/report.html", s.handleHTMLReport)
	mux.HandleFunc("/api/v1/audit", s.handleAudit)

	srv := &http.Server{
		Handler:           s.withSecurityMiddleware(mux),
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	s.ln = ln
	s.srv = srv

	go func() {
		err := srv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			_ = err
		}
	}()

	return nil
}

// Stop gracefully shuts down the HTTP server using ctx.
func (s *Server) Stop(ctx context.Context) error {
	s.lifeMu.Lock()
	srv := s.srv
	s.srv = nil
	s.ln = nil
	s.lifeMu.Unlock()

	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.currentSnapshot()
	body := RenderPrometheusMetrics(snap)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.currentSnapshot()
	data, err := json.Marshal(snap)
	if err != nil {
		http.Error(w, "failed to encode snapshot", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) withSecurityMiddleware(next http.Handler) http.Handler {
	loopbackOnly := isLoopbackBind(s.addr)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if loopbackOnly && !isLoopbackHost(r.Host) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		s.lifeMu.Lock()
		tok := s.bearerToken
		s.lifeMu.Unlock()
		if tok != "" {
			auth := r.Header.Get("Authorization")
			const prefix = "Bearer "
			if !strings.HasPrefix(auth, prefix) || subtle.ConstantTimeCompare([]byte(auth[len(prefix):]), []byte(tok)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="gowatch"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isLoopbackBind(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	switch strings.ToLower(host) {
	case "127.0.0.1", "::1", "localhost":
		return true
	}
	return false
}

func isLoopbackHost(hostHeader string) bool {
	host := hostHeader
	if h, _, err := net.SplitHostPort(hostHeader); err == nil {
		host = h
	}
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "127.0.0.1", "::1", "localhost":
		return true
	}
	return false
}

func (s *Server) handleHTMLReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.currentSnapshot()
	data, err := RenderHTMLReport(snap)
	if err != nil {
		http.Error(w, "failed to render report", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snap := s.currentSnapshot()
	entries := snap.AuditEntries
	if entries == nil {
		entries = []audit.Entry{}
	}
	data, err := json.Marshal(entries)
	if err != nil {
		http.Error(w, "failed to encode audit entries", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
