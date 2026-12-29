package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/b92c/gowatch/internal/config"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/internal/mcp"
)

const maxMCPCacheTTL = 60 * time.Second

type mcpCLIOptions struct {
	configPath     string
	transport      string
	addr           string
	cacheTTL       time.Duration
	cacheTTLSet    bool
	allowMutations bool
	readOnly       bool
}

func parseMCPFlags(args []string, stderr io.Writer) (mcpCLIOptions, error) {
	var opts mcpCLIOptions

	fs := flag.NewFlagSet("gowatch mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(stderr, "Usage: gowatch mcp [flags]")
		_, _ = fmt.Fprintln(stderr)
		_, _ = fmt.Fprintln(stderr, "Start the GoWatch Model Context Protocol (MCP) server.")
		_, _ = fmt.Fprintln(stderr)
		_, _ = fmt.Fprintln(stderr, "Flags:")
		fs.PrintDefaults()
	}

	fs.StringVar(&opts.configPath, "config", "", "path to a config file; replaces ~/.gowatch/config.yaml and ./gowatch.yaml")
	fs.StringVar(&opts.transport, "transport", "", "MCP transport (stdio or http); overrides mcp.transport")
	fs.StringVar(&opts.addr, "addr", "", "listen address for http transport; overrides mcp.address")
	fs.BoolVar(&opts.allowMutations, "allow-mutations", false, "allow container lifecycle mutation tools (start, stop, restart, update_container_resources)")
	fs.BoolVar(&opts.readOnly, "read-only", false, "force read-only mode even if --allow-mutations or config enables mutations")
	fs.DurationVar(&opts.cacheTTL, "cache-ttl", 0, "snapshot cache TTL (0 to 60s); overrides mcp.cache_ttl")

	if err := fs.Parse(args); err != nil {
		return mcpCLIOptions{}, err
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "gowatch mcp: unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return mcpCLIOptions{}, errors.New("unexpected arguments")
	}

	fs.Visit(func(f *flag.Flag) {
		if f.Name == "cache-ttl" {
			opts.cacheTTLSet = true
		}
	})

	if opts.transport != "" {
		t := strings.ToLower(strings.TrimSpace(opts.transport))
		if t != "stdio" && t != "http" {
			return mcpCLIOptions{}, fmt.Errorf("invalid --transport %q: must be stdio or http", opts.transport)
		}
		opts.transport = t
	}

	return opts, nil
}

func resolveMCPOptions(cfg config.MCPConfig, opts mcpCLIOptions, token string) (mcp.Options, error) {
	transport := strings.ToLower(strings.TrimSpace(cfg.Transport))
	if opts.transport != "" {
		transport = strings.ToLower(strings.TrimSpace(opts.transport))
	}
	if transport == "" {
		transport = "stdio"
	}
	if transport != "stdio" && transport != "http" {
		return mcp.Options{}, fmt.Errorf("invalid MCP transport %q: must be stdio or http", transport)
	}

	addr := strings.TrimSpace(cfg.Address)
	if opts.addr != "" {
		addr = strings.TrimSpace(opts.addr)
	}

	cacheTTL := cfg.CacheTTL
	if opts.cacheTTLSet {
		cacheTTL = opts.cacheTTL
	}
	if cacheTTL < 0 || cacheTTL > maxMCPCacheTTL {
		return mcp.Options{}, fmt.Errorf("invalid MCP cache-ttl %s: must be between 0 and %s", cacheTTL, maxMCPCacheTTL)
	}

	readOnly := cfg.ReadOnlyEnabled()
	allowMutations := cfg.AllowMutations
	if opts.readOnly {
		readOnly = true
		allowMutations = false
	} else if opts.allowMutations {
		readOnly = false
		allowMutations = true
	}

	return mcp.Options{
		Version:          version,
		Transport:        transport,
		Address:          addr,
		BearerToken:      strings.TrimSpace(token),
		CacheTTL:         cacheTTL,
		MaxLogLines:      cfg.MaxLogLines,
		MaxResponseBytes: cfg.MaxResponseBytes,
		ReadOnly:         readOnly,
		AllowMutations:   allowMutations,
	}, nil
}

func runMCP(args []string, stdout, stderr io.Writer) int {
	_ = stdout // Never write non-MCP output to stdout.

	opts, err := parseMCPFlags(args, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "gowatch mcp: %v\n", err)
		return 2
	}

	homeDir, _ := os.UserHomeDir()
	workDir, err := os.Getwd()
	if err != nil {
		workDir = "."
	}
	cfg, _, err := config.Load(config.LoadOptions{
		ExplicitPath: opts.configPath,
		HomeDir:      homeDir,
		WorkDir:      workDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "gowatch mcp: %v\n", err)
		return 1
	}

	mcpOpts, err := resolveMCPOptions(cfg.MCP, opts, strings.TrimSpace(os.Getenv("GOWATCH_MCP_TOKEN")))
	if err != nil {
		fmt.Fprintf(stderr, "gowatch mcp: %v\n", err)
		return 1
	}

	apiClient, mgr, err := initRuntime(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "gowatch mcp: %v\n", err)
		return 1
	}
	defer apiClient.Close()

	srv, err := mcp.NewServer(
		mcpOpts,
		mcp.SnapshotFunc(func(ctx context.Context) (docker.Containers, error) {
			return docker.WatchContainers(ctx, apiClient)
		}),
		mgr,
		mcp.WithLogsProvider(docker.NewLogsFetcher(apiClient)),
	)
	if err != nil {
		fmt.Fprintf(stderr, "gowatch mcp: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch mcpOpts.Transport {
	case "http":
		fmt.Fprintf(stderr, "gowatch mcp: listening on http://%s\n", mcpOpts.Address)
		if err := srv.RunHTTP(ctx); err != nil {
			fmt.Fprintf(stderr, "gowatch mcp: %v\n", err)
			return 1
		}
	default:
		if err := srv.RunStdio(ctx); err != nil {
			fmt.Fprintf(stderr, "gowatch mcp: %v\n", err)
			return 1
		}
	}
	return 0
}
