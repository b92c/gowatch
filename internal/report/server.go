package report

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/b92c/gowatch/internal/audit"
)

// Server exposes Prometheus metrics, JSON snapshots, HTML reports, and audit logs over HTTP.
type Server struct {
	ln     net.Listener
	srv    *http.Server
	addr   string
	snap   Snapshot
	mu     sync.RWMutex
	lifeMu sync.Mutex
}

// NewServer creates a new reporting HTTP server bound to addr (e.g. "127.0.0.1:9090" or ":0").
func NewServer(addr string) *Server {
	return &Server{
		addr: addr,
	}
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
		Handler:      mux,
		ReadTimeout:  5 * time.Second,
		WriteTimeout: 5 * time.Second,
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
