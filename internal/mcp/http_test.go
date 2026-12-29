package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/b92c/gowatch/internal/docker"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func newTestHTTPServer(t *testing.T, opts Options) *Server {
	t.Helper()
	srv, err := NewServer(opts, SnapshotFunc(func(_ context.Context) (docker.Containers, error) {
		return sampleSnapshot(), nil
	}), nil)
	if err != nil {
		t.Fatalf("NewServer() error = %v", err)
	}
	return srv
}

func TestRunHTTPRejectsNonLoopbackWithoutToken(t *testing.T) {
	srv := newTestHTTPServer(t, Options{
		Version:  "test",
		Address:  "0.0.0.0:8765",
		ReadOnly: true,
	})
	err := srv.RunHTTP(context.Background())
	if !errors.Is(err, ErrBearerTokenRequired) {
		t.Fatalf("RunHTTP() error = %v, want ErrBearerTokenRequired", err)
	}
}

func TestHTTPHandlerBearerAuthAndSecurityHeaders(t *testing.T) {
	srv := newTestHTTPServer(t, Options{
		Version:     "test",
		Address:     "0.0.0.0:8765",
		BearerToken: "secret-mcp-token",
		ReadOnly:    true,
	})
	h := srv.Handler()

	tests := []struct {
		name           string
		authHeader     string
		wantStatus     int
		wantWWWAuth    bool
		wantSecHeaders bool
	}{
		{
			name:           "missing bearer token",
			authHeader:     "",
			wantStatus:     http.StatusUnauthorized,
			wantWWWAuth:    true,
			wantSecHeaders: true,
		},
		{
			name:           "wrong bearer token",
			authHeader:     "Bearer wrong-token",
			wantStatus:     http.StatusUnauthorized,
			wantWWWAuth:    true,
			wantSecHeaders: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", nil)
			if tc.authHeader != "" {
				req.Header.Set("Authorization", tc.authHeader)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			if tc.wantWWWAuth && rec.Header().Get("WWW-Authenticate") == "" {
				t.Fatalf("expected WWW-Authenticate header on 401")
			}
			if tc.wantSecHeaders {
				if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
					t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
				}
				if got := rec.Header().Get("Cache-Control"); got != "no-store" {
					t.Fatalf("Cache-Control = %q, want no-store", got)
				}
			}
		})
	}
}

func TestHTTPHandlerLoopbackProtection(t *testing.T) {
	srv := newTestHTTPServer(t, Options{
		Version:  "test",
		Address:  "127.0.0.1:8765",
		ReadOnly: true,
	})
	h := srv.Handler()

	t.Run("rejects non-loopback Host header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Host = "evil.example.com:8765"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("Cache-Control = %q, want no-store", got)
		}
	})

	t.Run("rejects non-loopback Origin header", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/", nil)
		req.Host = "127.0.0.1:8765"
		req.Header.Set("Origin", "https://evil.example.com")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", rec.Code)
		}
	})
}

func TestStreamableHTTPClientHandshakeAndListTools(t *testing.T) {
	srv := newTestHTTPServer(t, Options{
		Version:  "test",
		Address:  "127.0.0.1:0",
		ReadOnly: true,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	client := sdkmcp.NewClient(&sdkmcp.Implementation{
		Name:    "http-test-client",
		Version: "1.0.0",
	}, nil)
	session, err := client.Connect(context.Background(), &sdkmcp.StreamableClientTransport{
		Endpoint: ts.URL,
	}, nil)
	if err != nil {
		t.Fatalf("client Connect() over Streamable HTTP error = %v", err)
	}
	defer func() { _ = session.Close() }()

	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools() error = %v", err)
	}
	if len(res.Tools) != 12 {
		t.Fatalf("expected 12 read-only tools over HTTP, got %d", len(res.Tools))
	}
}
