package report

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/aws"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/b92c/gowatch/internal/trace"
	"github.com/b92c/gowatch/pkg/metrics"
	"go.yaml.in/yaml/v3"
)

func sampleSnapshot(now time.Time) Snapshot {
	c := docker.Containers{
		C: []docker.Container{
			{
				ID:             "cnt-1",
				Service:        "api",
				Image:          "ghcr.io/example/api:v1",
				State:          "running",
				Status:         "Up 5m",
				CPUPercent:     42.5,
				MemUsage:       128 * 1024 * 1024,
				NetRxBytes:     1024,
				NetTxBytes:     2048,
				DiskReadBytes:  4096,
				DiskWriteBytes: 8192,
				PIDsCurrent:    12,
				OOMEvents:      1,
				Labels:         map[string]string{"env": "prod"},
			},
		},
		Alerts: []alert.Alert{
			{
				ID:          "al-1",
				RuleID:      "HIGH_CPU",
				Severity:    alert.SeverityWarning,
				Status:      alert.StatusFiring,
				ServiceName: "api",
				ContainerID: "cnt-1",
				Value:       91.2,
				Message:     "CPU high",
				FiredAt:     now,
			},
		},
		Traces: []trace.Trace{
			{
				TraceID:   "tr-1",
				StartTime: now,
				Duration:  25 * time.Millisecond,
				HasError:  false,
				RootSpan: &trace.Span{
					TraceID:       "tr-1",
					SpanID:        "sp-1",
					ServiceName:   "api",
					OperationName: "GET /health",
					StatusCode:    "OK",
					StartTime:     now,
					Duration:      25 * time.Millisecond,
				},
				Spans: []*trace.Span{
					{
						TraceID:       "tr-1",
						SpanID:        "sp-1",
						ServiceName:   "api",
						OperationName: "GET /health",
						StatusCode:    "OK",
						StartTime:     now,
						Duration:      25 * time.Millisecond,
					},
				},
			},
		},
		AWS: aws.AWSState{
			Enabled:   true,
			Connected: true,
			Region:    "us-east-1",
		},
		Host: metrics.HostInfo{
			CPUCount: 8,
			MemTotal: 16 * 1024 * 1024 * 1024,
			MemFree:  4 * 1024 * 1024 * 1024,
		},
	}

	self := audit.SelfMetrics{
		UpdatedAt:              now,
		LastCollectionDuration: 15 * time.Millisecond,
		HeapAllocBytes:         32 * 1024 * 1024,
		HeapSysBytes:           64 * 1024 * 1024,
		TotalAllocBytes:        128 * 1024 * 1024,
		CollectionsTotal:       10,
		CollectionErrorsTotal:  1,
		AuditWriteErrorsTotal:  3,
		NumGC:                  3,
		Goroutines:             18,
	}

	entries := []audit.Entry{
		{
			Timestamp: now,
			Action:    "snapshot_export",
			Detail:    "exported snapshot",
			Level:     "INFO",
		},
	}

	return BuildSnapshot(now, c, self, entries)
}

func TestBuildSnapshotClonesSlices(t *testing.T) {
	now := time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC)
	src := docker.Containers{
		C: []docker.Container{
			{
				ID:      "c1",
				Service: "web",
				Labels:  map[string]string{"k": "v"},
			},
		},
	}
	entries := []audit.Entry{
		{Timestamp: now, Action: "start", Detail: "ok", Level: "INFO"},
	}

	snap := BuildSnapshot(now, src, audit.SelfMetrics{}, entries)

	src.C[0].Service = "mutated"
	src.C[0].Labels["k"] = "mutated"
	entries[0].Action = "mutated"

	if snap.Containers[0].Service != "web" {
		t.Fatalf("expected cloned container service 'web', got %q", snap.Containers[0].Service)
	}
	if snap.Containers[0].Labels["k"] != "v" {
		t.Fatalf("expected cloned label 'v', got %q", snap.Containers[0].Labels["k"])
	}
	if snap.AuditEntries[0].Action != "start" {
		t.Fatalf("expected cloned audit entry 'start', got %q", snap.AuditEntries[0].Action)
	}
}

func TestWriteSnapshotJSONAndYAML(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 26, 15, 4, 5, 0, time.UTC)
	snap := sampleSnapshot(now)

	p1, err := WriteSnapshotJSON(dir, now, snap)
	if err != nil {
		t.Fatalf("WriteSnapshotJSON: %v", err)
	}
	if filepath.Base(p1) != "gowatch-snapshot-20261126-150405.json" {
		t.Fatalf("unexpected filename: %s", p1)
	}
	info1, err := os.Stat(p1)
	if err != nil {
		t.Fatalf("stat %s: %v", p1, err)
	}
	if info1.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", info1.Mode().Perm())
	}

	// Collision handling
	p2, err := WriteSnapshotJSON(dir, now, snap)
	if err != nil {
		t.Fatalf("WriteSnapshotJSON collision: %v", err)
	}
	if filepath.Base(p2) != "gowatch-snapshot-20261126-150405-1.json" {
		t.Fatalf("unexpected collision filename: %s", p2)
	}

	rawJSON, err := os.ReadFile(p1)
	if err != nil {
		t.Fatalf("read json: %v", err)
	}
	var decodedJSON Snapshot
	if err := json.Unmarshal(rawJSON, &decodedJSON); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(decodedJSON.Containers) != 1 || decodedJSON.Containers[0].ID != "cnt-1" {
		t.Fatalf("unexpected decoded json containers: %+v", decodedJSON.Containers)
	}

	py, err := WriteSnapshotYAML(dir, now, snap)
	if err != nil {
		t.Fatalf("WriteSnapshotYAML: %v", err)
	}
	if filepath.Base(py) != "gowatch-snapshot-20261126-150405.yaml" {
		t.Fatalf("unexpected yaml filename: %s", py)
	}
	infoY, err := os.Stat(py)
	if err != nil {
		t.Fatalf("stat %s: %v", py, err)
	}
	if infoY.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600 for yaml, got %o", infoY.Mode().Perm())
	}

	rawYAML, err := os.ReadFile(py)
	if err != nil {
		t.Fatalf("read yaml: %v", err)
	}
	var decodedYAML Snapshot
	if err := yaml.Unmarshal(rawYAML, &decodedYAML); err != nil {
		t.Fatalf("unmarshal yaml: %v", err)
	}
	if len(decodedYAML.Containers) != 1 || decodedYAML.Host.CPUCount != 8 {
		t.Fatalf("unexpected decoded yaml: %+v", decodedYAML)
	}
}

func TestRenderAndWriteHTMLReportXSSEscaping(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 26, 15, 4, 5, 0, time.UTC)
	snap := sampleSnapshot(now)
	snap.Containers[0].Service = `<script>alert("xss")</script>`
	snap.AuditEntries = append(snap.AuditEntries, audit.Entry{
		Timestamp: now,
		Action:    "test",
		Detail:    `<img src=x onerror=alert(1)>`,
		Level:     "WARN",
	})

	htmlBytes, err := RenderHTMLReport(snap)
	if err != nil {
		t.Fatalf("RenderHTMLReport: %v", err)
	}
	htmlStr := string(htmlBytes)
	if strings.Contains(htmlStr, `<script>alert("xss")</script>`) {
		t.Fatalf("expected script tag to be escaped in HTML report")
	}
	if strings.Contains(htmlStr, `<img src=x onerror=alert(1)>`) {
		t.Fatalf("expected img tag to be escaped in HTML report")
	}
	if !strings.Contains(htmlStr, `&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;`) {
		t.Fatalf("expected escaped script content in HTML report")
	}

	path, err := WriteHTMLReport(dir, now, snap)
	if err != nil {
		t.Fatalf("WriteHTMLReport: %v", err)
	}
	if filepath.Base(path) != "gowatch-report-20261126-150405.html" {
		t.Fatalf("unexpected html filename: %s", path)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat html: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600 for html, got %o", info.Mode().Perm())
	}
}

func TestRenderPrometheusMetrics(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 4, 5, 0, time.UTC)
	snap := sampleSnapshot(now)
	snap.Containers[0].Service = "api\"prod\nline\\slash"

	out := RenderPrometheusMetrics(snap)

	expectedSnippets := []string{
		"# TYPE gowatch_host_cpu_cores gauge",
		"gowatch_host_cpu_cores 8",
		"# TYPE gowatch_host_mem_total_bytes gauge",
		"# TYPE gowatch_host_mem_free_bytes gauge",
		"# TYPE gowatch_containers_total gauge",
		"gowatch_containers_total 1",
		"# TYPE gowatch_container_cpu_percent gauge",
		"# TYPE gowatch_container_mem_usage_bytes gauge",
		"# TYPE gowatch_container_net_rx_bytes counter",
		"# TYPE gowatch_container_net_tx_bytes counter",
		"# TYPE gowatch_container_disk_read_bytes counter",
		"# TYPE gowatch_container_disk_write_bytes counter",
		"# TYPE gowatch_container_pids gauge",
		"# TYPE gowatch_container_oom_events counter",
		`service="api\"prod\nline\\slash"`,
		"# TYPE gowatch_alerts_active gauge",
		"gowatch_alerts_active 1",
		"# TYPE gowatch_traces_active gauge",
		"gowatch_traces_active 1",
		"# TYPE gowatch_self_heap_alloc_bytes gauge",
		"# TYPE gowatch_self_goroutines gauge",
		"gowatch_self_goroutines 18",
		"# TYPE gowatch_self_collections_total counter",
		"gowatch_self_collections_total 10",
		"# TYPE gowatch_self_collection_errors_total counter",
		"gowatch_self_collection_errors_total 1",
		"# TYPE gowatch_self_audit_write_errors_total counter",
		"gowatch_self_audit_write_errors_total 3",
	}

	for _, s := range expectedSnippets {
		if !strings.Contains(out, s) {
			t.Errorf("expected prometheus output to contain %q\noutput:\n%s", s, out)
		}
	}
}

func TestServerEndpointsAndConcurrency(t *testing.T) {
	now := time.Date(2026, 11, 26, 15, 4, 5, 0, time.UTC)
	snap := sampleSnapshot(now)

	srv := NewServer("127.0.0.1:0")
	srv.UpdateSnapshot(snap)
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := srv.Stop(ctx); err != nil {
			t.Errorf("Stop: %v", err)
		}
	}()

	baseURL := "http://" + srv.Addr()
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()

	// 1. /metrics
	resp, err := client.Get(baseURL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/plain; version=0.0.4") {
		t.Fatalf("unexpected /metrics Content-Type: %q", ct)
	}
	if !strings.Contains(string(body), "gowatch_containers_total 1") {
		t.Fatalf("unexpected /metrics body: %s", string(body))
	}

	// 2. /api/v1/snapshot
	resp, err = client.Get(baseURL + "/api/v1/snapshot")
	if err != nil {
		t.Fatalf("GET /api/v1/snapshot: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/snapshot status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("unexpected /api/v1/snapshot Content-Type: %q", ct)
	}
	var gotSnap Snapshot
	if err := json.Unmarshal(body, &gotSnap); err != nil {
		t.Fatalf("unmarshal /api/v1/snapshot: %v", err)
	}
	if len(gotSnap.Containers) != 1 || gotSnap.Containers[0].ID != "cnt-1" {
		t.Fatalf("unexpected snapshot payload: %+v", gotSnap)
	}

	// 3. /api/v1/report.html
	resp, err = client.Get(baseURL + "/api/v1/report.html")
	if err != nil {
		t.Fatalf("GET /api/v1/report.html: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/report.html status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("unexpected /api/v1/report.html Content-Type: %q", ct)
	}
	if !strings.Contains(string(body), "GoWatch System Report") {
		t.Fatalf("unexpected html body")
	}

	// 4. /api/v1/audit
	resp, err = client.Get(baseURL + "/api/v1/audit")
	if err != nil {
		t.Fatalf("GET /api/v1/audit: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/audit status = %d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "application/json" {
		t.Fatalf("unexpected /api/v1/audit Content-Type: %q", ct)
	}
	var gotAudit []audit.Entry
	if err := json.Unmarshal(body, &gotAudit); err != nil {
		t.Fatalf("unmarshal /api/v1/audit: %v", err)
	}
	if len(gotAudit) != 1 || gotAudit[0].Action != "snapshot_export" {
		t.Fatalf("unexpected audit payload: %+v", gotAudit)
	}

	// Concurrent snapshot updates and reads under -race
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			srv.UpdateSnapshot(snap)
			r, err := client.Get(baseURL + "/metrics")
			if err == nil {
				_, _ = io.Copy(io.Discard, r.Body)
				_ = r.Body.Close()
			}
		}()
	}
	wg.Wait()
}

func TestServerSecurityMiddlewareAndAuth(t *testing.T) {
	srv := NewServer("127.0.0.1:0")
	srv.SetBearerToken("secret-token-123")
	srv.UpdateSnapshot(sampleSnapshot(time.Now()))
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
	}()

	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	baseURL := "http://" + srv.Addr()

	// Unauthenticated request returns 401
	resp, err := client.Get(baseURL + "/metrics")
	if err != nil {
		t.Fatalf("unauth GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	// Non-loopback Host header returns 403 (DNS rebinding protection)
	reqHost, _ := http.NewRequest(http.MethodGet, baseURL+"/metrics", nil)
	reqHost.Host = "attacker.example:9090"
	respHost, err := client.Do(reqHost)
	if err != nil {
		t.Fatalf("rebinding GET: %v", err)
	}
	_ = respHost.Body.Close()
	if respHost.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for rebinding host, got %d", respHost.StatusCode)
	}

	// Authenticated HTML report returns 200 with security headers
	reqOK, _ := http.NewRequest(http.MethodGet, baseURL+"/api/v1/report.html", nil)
	reqOK.Header.Set("Authorization", "Bearer secret-token-123")
	respOK, err := client.Do(reqOK)
	if err != nil {
		t.Fatalf("auth GET: %v", err)
	}
	_ = respOK.Body.Close()
	if respOK.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", respOK.StatusCode)
	}
	if respOK.Header.Get("X-Content-Type-Options") != "nosniff" || respOK.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing security headers: %+v", respOK.Header)
	}
}

// net.Listen takes an empty address as every interface on a random port, so
// the server must never be left with one.
func TestNewServerDefaultsToLoopback(t *testing.T) {
	if got := NewServer("").Addr(); got != "127.0.0.1:9090" {
		t.Errorf("NewServer(\"\").Addr() = %q, want 127.0.0.1:9090", got)
	}
	if got := NewServer("127.0.0.1:0").Addr(); got != "127.0.0.1:0" {
		t.Errorf("NewServer(\"127.0.0.1:0\").Addr() = %q, want it unchanged", got)
	}
}

func TestIsLoopbackBind(t *testing.T) {
	t.Parallel()

	cases := []struct {
		addr string
		want bool
	}{
		{addr: "127.0.0.1:9090", want: true},
		{addr: "[::1]:9090", want: true},
		{addr: "localhost:9090", want: true},
		{addr: "LOCALHOST:9090", want: true},
		{addr: "", want: false},
		{addr: ":9090", want: false},
		{addr: "0.0.0.0:9090", want: false},
		{addr: "[::]:9090", want: false},
		{addr: "127.0.0.2:9090", want: false},
		{addr: "192.168.1.10:9090", want: false},
		{addr: "example.com:9090", want: false},
		{addr: " 127.0.0.1:9090", want: false},
	}

	for _, tc := range cases {
		if got := isLoopbackBind(tc.addr); got != tc.want {
			t.Errorf("isLoopbackBind(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
}

func TestServerStartNonLoopbackBearerTokenRequirement(t *testing.T) {
	t.Parallel()

	nonLoopbackAddrs := []string{
		":0",
		"0.0.0.0:0",
		"[::]:0",
		"127.0.0.2:0",
		"192.168.1.10:0",
		"example.com:0",
	}

	for _, addr := range nonLoopbackAddrs {
		for _, tok := range []string{"", "   \t\n"} {
			srv := NewServer(addr)
			srv.SetBearerToken(tok)
			err := srv.Start()
			if !errors.Is(err, ErrBearerTokenRequired) {
				t.Fatalf("Start(%q, token=%q) error = %v, want ErrBearerTokenRequired", addr, tok, err)
			}
			if got := srv.Addr(); got != addr {
				t.Fatalf("Start(%q) mutated Addr to %q on failure", addr, got)
			}
		}
	}

	loopbackAddrs := []string{
		"127.0.0.1:0",
		"[::1]:0",
		"localhost:0",
		"LOCALHOST:0",
	}
	for _, addr := range loopbackAddrs {
		srv := NewServer(addr)
		err := srv.Start()
		if err != nil {
			if errors.Is(err, ErrBearerTokenRequired) {
				t.Fatalf("loopback Start(%q) unexpectedly failed with ErrBearerTokenRequired", addr)
			}
			// Skip only if IPv6 loopback is unavailable on this host.
			if strings.Contains(addr, "::1") {
				continue
			}
			t.Fatalf("loopback Start(%q) failed: %v", addr, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if stopErr := srv.Stop(ctx); stopErr != nil {
			cancel()
			t.Fatalf("Stop(%q): %v", addr, stopErr)
		}
		cancel()
	}

	// Non-loopback bind succeeds when a trimmed non-empty bearer token is configured.
	srv := NewServer("0.0.0.0:0")
	srv.SetBearerToken("  token-non-loopback  ")
	if err := srv.Start(); err != nil {
		t.Fatalf("non-loopback Start with token failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Stop(ctx)
	}()

	_, port, err := net.SplitHostPort(srv.Addr())
	if err != nil {
		t.Fatalf("SplitHostPort(%q): %v", srv.Addr(), err)
	}
	baseURL := "http://" + net.JoinHostPort("127.0.0.1", port)
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()

	resp, err := client.Get(baseURL + "/metrics")
	if err != nil {
		t.Fatalf("unauth GET: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodGet, baseURL+"/metrics", nil)
	req.Header.Set("Authorization", "Bearer token-non-loopback")
	respAuth, err := client.Do(req)
	if err != nil {
		t.Fatalf("auth GET: %v", err)
	}
	_ = respAuth.Body.Close()
	if respAuth.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with trimmed token, got %d", respAuth.StatusCode)
	}
}
