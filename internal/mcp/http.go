package mcp

import (
	"context"
	"crypto/subtle"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// ErrBearerTokenRequired is returned when the MCP HTTP transport is configured
// to bind to a non-loopback address without a bearer token.
var ErrBearerTokenRequired = errors.New("non-loopback MCP HTTP address requires a bearer token (set GOWATCH_MCP_TOKEN)")

// Handler returns the Streamable HTTP handler wrapped with security headers,
// loopback DNS-rebinding/Origin protection, and optional constant-time bearer
// token authentication.
func (s *Server) Handler() http.Handler {
	base := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server {
		return s.mcpServer
	}, nil)
	loopback := isLoopbackAddress(s.opts.Address)
	token := s.opts.BearerToken

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")

		if loopback {
			if !isLoopbackHostHeader(r.Host) {
				http.Error(w, "forbidden: non-loopback Host header", http.StatusForbidden)
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" && !isLoopbackOrigin(origin) {
				http.Error(w, "forbidden: non-loopback Origin header", http.StatusForbidden)
				return
			}
		}

		if token != "" {
			authHeader := r.Header.Get("Authorization")
			const prefix = "Bearer "
			if !strings.HasPrefix(authHeader, prefix) || subtle.ConstantTimeCompare([]byte(authHeader[len(prefix):]), []byte(token)) != 1 {
				w.Header().Set("WWW-Authenticate", `Bearer realm="gowatch-mcp"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}

		base.ServeHTTP(w, r)
	})
}

// RunHTTP listens on s.opts.Address and serves Streamable HTTP MCP requests
// until ctx is cancelled, then shuts down gracefully.
func (s *Server) RunHTTP(ctx context.Context) error {
	if !isLoopbackAddress(s.opts.Address) && strings.TrimSpace(s.opts.BearerToken) == "" {
		return ErrBearerTokenRequired
	}

	lc := net.ListenConfig{}
	ln, err := lc.Listen(ctx, "tcp", s.opts.Address)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 2 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	s.lifeMu.Lock()
	s.ln = ln
	s.srv = srv
	s.lifeMu.Unlock()

	errCh := make(chan error, 1)
	go func() {
		errCh <- srv.Serve(ln)
	}()

	select {
	case serveErr := <-errCh:
		if errors.Is(serveErr, http.ErrServerClosed) {
			return nil
		}
		return serveErr
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		serveErr := <-errCh
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return serveErr
		}
		return nil
	}
}

// Addr returns the bound listener address when RunHTTP is active, or the
// configured address otherwise.
func (s *Server) Addr() string {
	s.lifeMu.Lock()
	ln := s.ln
	s.lifeMu.Unlock()
	if ln != nil {
		return ln.Addr().String()
	}
	return s.opts.Address
}

func isLoopbackAddress(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	return isLoopbackHost(host)
}

func isLoopbackHostHeader(hostHeader string) bool {
	host := strings.TrimSpace(hostHeader)
	if host == "" {
		return false
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return isLoopbackHost(host)
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return isLoopbackHostHeader(u.Host)
}

func isLoopbackHost(host string) bool {
	h := strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
