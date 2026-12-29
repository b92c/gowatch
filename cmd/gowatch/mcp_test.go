package main

import (
	"bytes"
	"errors"
	"flag"
	"strings"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/config"
)

func TestParseMCPFlags(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		var stderr bytes.Buffer
		opts, err := parseMCPFlags(nil, &stderr)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if opts.configPath != "" || opts.transport != "" || opts.addr != "" {
			t.Fatalf("expected empty string defaults, got %+v", opts)
		}
		if opts.cacheTTLSet || opts.allowMutations || opts.readOnly {
			t.Fatalf("expected false bool defaults, got %+v", opts)
		}
	})

	t.Run("overrides", func(t *testing.T) {
		var stderr bytes.Buffer
		opts, err := parseMCPFlags([]string{
			"--config", "/tmp/gw.yaml",
			"--transport", " HTTP ",
			"--addr", "127.0.0.1:9999",
			"--allow-mutations",
			"--read-only",
			"--cache-ttl", "5s",
		}, &stderr)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if opts.configPath != "/tmp/gw.yaml" {
			t.Fatalf("got configPath=%q, want /tmp/gw.yaml", opts.configPath)
		}
		if opts.transport != "http" {
			t.Fatalf("got transport=%q, want http", opts.transport)
		}
		if opts.addr != "127.0.0.1:9999" {
			t.Fatalf("got addr=%q, want 127.0.0.1:9999", opts.addr)
		}
		if !opts.allowMutations || !opts.readOnly {
			t.Fatalf("expected both bool flags true, got %+v", opts)
		}
		if !opts.cacheTTLSet || opts.cacheTTL != 5*time.Second {
			t.Fatalf("expected cacheTTL=5s (set), got %v (set=%v)", opts.cacheTTL, opts.cacheTTLSet)
		}
	})

	t.Run("help", func(t *testing.T) {
		var stderr bytes.Buffer
		_, err := parseMCPFlags([]string{"--help"}, &stderr)
		if !errors.Is(err, flag.ErrHelp) {
			t.Fatalf("expected flag.ErrHelp, got %v", err)
		}
		if !strings.Contains(stderr.String(), "gowatch mcp") {
			t.Fatalf("expected help text to mention gowatch mcp, got %q", stderr.String())
		}
	})

	t.Run("unexpected arg", func(t *testing.T) {
		var stderr bytes.Buffer
		_, err := parseMCPFlags([]string{"extra"}, &stderr)
		if err == nil {
			t.Fatal("expected error for unexpected arg")
		}
	})

	t.Run("invalid transport", func(t *testing.T) {
		var stderr bytes.Buffer
		_, err := parseMCPFlags([]string{"--transport", "sse"}, &stderr)
		if err == nil {
			t.Fatal("expected error for invalid transport")
		}
	})
}

func TestResolveMCPOptions(t *testing.T) {
	baseCfg := config.Default().MCP

	t.Run("default is read only", func(t *testing.T) {
		got, err := resolveMCPOptions(baseCfg, mcpCLIOptions{}, "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !got.ReadOnly || got.AllowMutations {
			t.Fatalf("expected read-only defaults, got ReadOnly=%v AllowMutations=%v", got.ReadOnly, got.AllowMutations)
		}
		if got.Transport != "stdio" {
			t.Fatalf("expected stdio transport, got %q", got.Transport)
		}
		if got.CacheTTL != baseCfg.CacheTTL {
			t.Fatalf("expected cacheTTL=%v, got %v", baseCfg.CacheTTL, got.CacheTTL)
		}
	})

	t.Run("allow mutations opt in", func(t *testing.T) {
		got, err := resolveMCPOptions(baseCfg, mcpCLIOptions{allowMutations: true}, "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.ReadOnly || !got.AllowMutations {
			t.Fatalf("expected mutations enabled, got ReadOnly=%v AllowMutations=%v", got.ReadOnly, got.AllowMutations)
		}
	})

	t.Run("read only wins over allow mutations", func(t *testing.T) {
		readOnlyFalse := false
		cfg := baseCfg
		cfg.ReadOnly = &readOnlyFalse
		cfg.AllowMutations = true

		got, err := resolveMCPOptions(cfg, mcpCLIOptions{
			allowMutations: true,
			readOnly:       true,
		}, "")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !got.ReadOnly || got.AllowMutations {
			t.Fatalf("expected read-only to win, got ReadOnly=%v AllowMutations=%v", got.ReadOnly, got.AllowMutations)
		}
	})

	t.Run("cache ttl override and bounds", func(t *testing.T) {
		got, err := resolveMCPOptions(baseCfg, mcpCLIOptions{
			cacheTTL:    10 * time.Second,
			cacheTTLSet: true,
		}, "tok123")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.CacheTTL != 10*time.Second {
			t.Fatalf("expected cacheTTL=10s, got %v", got.CacheTTL)
		}
		if got.BearerToken != "tok123" {
			t.Fatalf("expected bearer token tok123, got %q", got.BearerToken)
		}

		if _, err := resolveMCPOptions(baseCfg, mcpCLIOptions{
			cacheTTL:    61 * time.Second,
			cacheTTLSet: true,
		}, ""); err == nil {
			t.Fatal("expected error for cache-ttl above 60s")
		}

		if _, err := resolveMCPOptions(baseCfg, mcpCLIOptions{
			cacheTTL:    -time.Second,
			cacheTTLSet: true,
		}, ""); err == nil {
			t.Fatal("expected error for negative cache-ttl")
		}
	})

	t.Run("invalid transport", func(t *testing.T) {
		cfg := baseCfg
		cfg.Transport = "grpc"
		if _, err := resolveMCPOptions(cfg, mcpCLIOptions{}, ""); err == nil {
			t.Fatal("expected error for invalid transport")
		}
	})
}

func TestHelpMentionsMCP(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--help"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit code 0, got %d", code)
	}
	if !strings.Contains(stderr.String(), "mcp") {
		t.Fatalf("expected help output to contain mcp, got %q", stderr.String())
	}
}
