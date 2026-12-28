package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/b92c/gowatch/internal/alert"
	"github.com/b92c/gowatch/internal/aws"
	"github.com/b92c/gowatch/internal/trace"
	"github.com/b92c/gowatch/pkg/metrics"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

var idCounter atomic.Int64

// uniqueID returns a container ID that no other test (or repeated run, with
// -count) has used: the collector keeps per-container state in package globals.
func uniqueID(prefix string) string {
	return prefix + "-" + strconv.FormatInt(idCounter.Add(1), 10)
}

// saveSettings snapshots everything Configure can change and restores it when
// the test ends, so tests do not leak configuration into each other.
func saveSettings(t *testing.T) {
	t.Helper()
	settingsMutex.RLock()
	tail, history, conc, incAll, manager, mhMgr := logTailLines, historyMaxPoints, maxConcurrency, includeAllContainers, globalAWSManager, globalMultiHostManager
	settingsMutex.RUnlock()
	resetHostInfoCache()

	t.Cleanup(func() {
		settingsMutex.Lock()
		createdMH := globalMultiHostManager
		logTailLines, historyMaxPoints, maxConcurrency, includeAllContainers, globalAWSManager, globalMultiHostManager = tail, history, conc, incAll, manager, mhMgr
		settingsMutex.Unlock()
		if createdMH != nil && createdMH != mhMgr {
			_ = createdMH.Close()
		}
		resetHostInfoCache()
		globalAlertEngine.SetRules(alert.DefaultRules())
		// Alerts raised through the global engine would otherwise outlive the
		// test: with no containers left, Evaluate resolves them all.
		globalAlertEngine.Evaluate(nil, metrics.HostInfo{})
		globalAlertEngine.ClearResolvedAlerts()
	})
}

// forgetContainer drops the per-container state the collector keeps in
// package globals, once the test is done with it.
func forgetContainer(t *testing.T, id string) {
	t.Helper()
	t.Cleanup(func() {
		statsMutex.Lock()
		defer statsMutex.Unlock()
		delete(historyStore, id)
		delete(previousStats, id)
	})
}

// fakeDaemon serves just enough of the Docker API for the collector helpers.
// logTails receives the "tail" query parameter of every logs request.
func fakeDaemon(t *testing.T, logTails chan<- string) *client.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/stats"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{}`))
		case strings.HasSuffix(r.URL.Path, "/logs"):
			if logTails != nil {
				logTails <- r.URL.Query().Get("tail")
			}
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	apiClient, err := client.New(
		client.WithHost("tcp://"+strings.TrimPrefix(srv.URL, "http://")),
		client.WithAPIVersion("1.52"),
	)
	if err != nil {
		t.Fatalf("client.New() error = %v", err)
	}
	t.Cleanup(func() { _ = apiClient.Close() })
	return apiClient
}

func TestBuiltInSettingsMatchLegacyValues(t *testing.T) {
	if defaultLogTailLines != 50 {
		t.Errorf("defaultLogTailLines = %d, want 50 (the former hard-coded tail)", defaultLogTailLines)
	}
	if metrics.MaxHistoryPoints != 60 {
		t.Errorf("metrics.MaxHistoryPoints = %d, want 60", metrics.MaxHistoryPoints)
	}
}

func TestConfigureSettings(t *testing.T) {
	tests := []struct {
		name        string
		opts        Options
		wantTail    int
		wantHistory int
	}{
		{"zero options keep the defaults", Options{}, defaultLogTailLines, metrics.MaxHistoryPoints},
		{"both overridden", Options{LogTailLines: 10, HistoryMaxPoints: 20}, 10, 20},
		{"only the tail", Options{LogTailLines: 5}, 5, metrics.MaxHistoryPoints},
		{"only the history", Options{HistoryMaxPoints: 300}, defaultLogTailLines, 300},
		{"negative values are ignored", Options{LogTailLines: -1, HistoryMaxPoints: -1}, defaultLogTailLines, metrics.MaxHistoryPoints},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveSettings(t)
			Configure(Options{LogTailLines: defaultLogTailLines, HistoryMaxPoints: metrics.MaxHistoryPoints})

			Configure(tt.opts)

			if got := currentLogTailLines(); got != tt.wantTail {
				t.Errorf("log tail = %d, want %d", got, tt.wantTail)
			}
			if got := currentHistoryMaxPoints(); got != tt.wantHistory {
				t.Errorf("history limit = %d, want %d", got, tt.wantHistory)
			}
		})
	}
}

func TestGetContainerStatsHonorsHistoryLimit(t *testing.T) {
	tests := []struct {
		name  string
		limit int // 0 keeps the built-in default
		calls int
		want  int
	}{
		{"default limit is 60", 0, 65, 60},
		{"below the default limit nothing is trimmed", 0, 12, 12},
		{"configured limit trims history", 10, 15, 10},
		{"configured limit above the default", 80, 85, 80},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveSettings(t)
			Configure(Options{HistoryMaxPoints: metrics.MaxHistoryPoints})
			if tt.limit > 0 {
				Configure(Options{HistoryMaxPoints: tt.limit})
			}
			apiClient := fakeDaemon(t, nil)
			id := uniqueID("history-limit")
			forgetContainer(t, id)

			var got metrics.ContainerStats
			for range tt.calls {
				got = getContainerStats(context.Background(), apiClient, id)
			}

			if len(got.CPUHistory) != tt.want || len(got.MemHistory) != tt.want {
				t.Errorf("history lengths = cpu %d / mem %d, want %d", len(got.CPUHistory), len(got.MemHistory), tt.want)
			}
		})
	}
}

func TestGetContainerLogsTail(t *testing.T) {
	// A tail of 0 means "keep the built-in default".
	tests := []struct {
		name string
		want string
		tail int
	}{
		{name: "default tail is 50", want: "50"},
		{name: "configured tail", tail: 7, want: "7"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveSettings(t)
			Configure(Options{LogTailLines: defaultLogTailLines})
			if tt.tail > 0 {
				Configure(Options{LogTailLines: tt.tail})
			}
			tails := make(chan string, 1)
			apiClient := fakeDaemon(t, tails)

			getContainerLogs(context.Background(), apiClient, uniqueID("tail-test"))

			select {
			case got := <-tails:
				if got != tt.want {
					t.Errorf("tail query = %q, want %q", got, tt.want)
				}
			default:
				t.Fatal("the daemon never received a logs request")
			}
		})
	}
}

func TestConfigureAlertRules(t *testing.T) {
	host := metrics.HostInfo{CPUCount: 1, MemTotal: 1 << 30}
	dead := func(id string) []alert.ContainerEvaluatorData {
		return []alert.ContainerEvaluatorData{{ID: id, Service: id, State: "dead"}}
	}
	firedFor := func(alerts []alert.Alert, id string) bool {
		for _, a := range alerts {
			if a.ContainerID == id {
				return true
			}
		}
		return false
	}
	engine := GetGlobalAlertEngine()

	t.Run("rules", func(t *testing.T) {
		saveSettings(t)
		Configure(Options{AlertRules: alert.DefaultRules()}) // do not depend on what ran before

		id := uniqueID("rules-default")
		if !firedFor(engine.Evaluate(dead(id), host), id) {
			t.Fatal("the built-in CONTAINER_DOWN rule should fire with the default rules")
		}

		Configure(Options{AlertRules: []alert.AlertRule{{
			ID: "ONLY_OOM", Metric: "oom_events", Severity: alert.SeverityCritical, ConsecutiveHits: 1,
		}}})
		id = uniqueID("rules-custom")
		if firedFor(engine.Evaluate(dead(id), host), id) {
			t.Error("after Configure with custom rules the built-in CONTAINER_DOWN rule must not fire")
		}

		Configure(Options{AlertRules: []alert.AlertRule{}})
		id = uniqueID("rules-empty")
		if firedFor(engine.Evaluate(dead(id), host), id) {
			t.Error("an empty, non-nil rule list must switch alerting off, not fall back to the defaults")
		}

		Configure(Options{})
		id = uniqueID("rules-kept")
		if firedFor(engine.Evaluate(dead(id), host), id) {
			t.Error("nil AlertRules must keep the current rules (still none here)")
		}

		Configure(Options{AlertRules: alert.DefaultRules()})
		id = uniqueID("rules-restored")
		if !firedFor(engine.Evaluate(dead(id), host), id) {
			t.Error("restoring the built-in rules should make CONTAINER_DOWN fire again")
		}
	})

	// The subtest's cleanup has run: the alerts it raised must be gone.
	if left := engine.GetActiveAlertsSnapshot(); len(left) != 0 {
		t.Errorf("alerts leaked into the global engine: %+v", left)
	}
}

func TestConfigureAWS(t *testing.T) {
	for _, key := range []string{"AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ENDPOINT_URL", "AWS_ACCESS_KEY_ID", "AWS_PROFILE"} {
		t.Setenv(key, "")
	}
	saveSettings(t)

	before := GetGlobalAWSManager()
	Configure(Options{})
	if GetGlobalAWSManager() != before {
		t.Error("zero aws.Options must keep the existing AWS manager")
	}

	Configure(Options{AWS: aws.Options{Region: "ap-south-1", EndpointURL: "http://localhost:4566"}})
	mgr := GetGlobalAWSManager()
	if mgr == before {
		t.Fatal("non-zero aws.Options must replace the AWS manager")
	}
	if mgr.Region() != "ap-south-1" || mgr.EndpointURL() != "http://localhost:4566" || !mgr.GetState().Enabled {
		t.Errorf("manager = region %q endpoint %q state %+v", mgr.Region(), mgr.EndpointURL(), mgr.GetState())
	}
}

// Configure is meant to run once before collection starts, but the settings it
// touches are read from the collector goroutine; run with -race to catch any
// unsynchronized access.
func TestConfigureIsSafeAlongsideCollection(t *testing.T) {
	saveSettings(t)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			Configure(Options{LogTailLines: 10 + i%5, HistoryMaxPoints: 20 + i%5, AWS: aws.Options{Region: "eu-west-1"}})
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			_ = currentLogTailLines()
			_ = currentHistoryMaxPoints()
			_ = GetGlobalAWSManager().GetState()
		}
	}()
	wg.Wait()
}

func TestTrimHistory(t *testing.T) {
	points := func(n int) []metrics.MetricPoint {
		out := make([]metrics.MetricPoint, n)
		for i := range out {
			out[i].Value = float64(i)
		}
		return out
	}
	tests := []struct {
		name      string
		in        int
		limit     int
		wantLen   int
		wantFirst float64
	}{
		{"under the limit", 5, 10, 5, 0},
		{"at the limit", 10, 10, 10, 0},
		{"one over drops the oldest", 11, 10, 10, 1},
		{"far over keeps the newest", 25, 10, 10, 15},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := trimHistory(points(tt.in), tt.limit)
			if len(got) != tt.wantLen {
				t.Fatalf("len = %d, want %d", len(got), tt.wantLen)
			}
			if got[0].Value != tt.wantFirst {
				t.Errorf("first value = %v, want %v", got[0].Value, tt.wantFirst)
			}
		})
	}
}

// main feeds the OTLP receiver with the global trace store, which is also the
// store WatchContainers reads the dashboard traces from.
func TestOTLPReceiverFeedsTheGlobalTraceStore(t *testing.T) {
	// The receiver does not report the port it bound, so pick a free one and
	// retry if someone else grabs it before Start does.
	var (
		receiver *trace.OTLPReceiver
		addr     string
	)
	for attempt := 0; attempt < 5; attempt++ {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen: %v", err)
		}
		addr = l.Addr().String()
		_ = l.Close() // free the port for the receiver

		receiver = trace.NewOTLPReceiver(addr, GetGlobalTraceStore())
		if err = receiver.Start(); err == nil {
			break
		}
		receiver = nil
	}
	if receiver == nil {
		t.Fatal("could not start the OTLP receiver on a free port")
	}
	t.Cleanup(func() { _ = receiver.Stop(context.Background()) })

	// The trace store has no delete, so use an ID no other run can have used.
	traceID := uniqueID("otlpwiringtrace")
	payload := `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"otlp-wiring"}}]},` +
		`"scopeSpans":[{"spans":[{"traceId":"` + traceID + `","spanId":"span1","name":"GET /ping",` +
		`"startTimeUnixNano":"1000000","endTimeUnixNano":"3000000","status":{"code":"OK"}}]}]}]}`
	resp, err := http.Post("http://"+addr+"/v1/traces", "application/json", strings.NewReader(payload))
	if err != nil {
		t.Fatalf("POST /v1/traces: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	for _, tr := range GetGlobalTraceStore().GetTraces() {
		if tr.TraceID == traceID {
			return
		}
	}
	t.Error("the posted trace never reached the global trace store")
}

func TestPruneStaleContainersRemovesStoppedIDs(t *testing.T) {
	saveSettings(t)
	idActive := uniqueID("prune-active")
	idStale := uniqueID("prune-stale")
	forgetContainer(t, idActive)
	forgetContainer(t, idStale)

	statsMutex.Lock()
	previousStats[idActive] = container.StatsResponse{}
	previousStats[idStale] = container.StatsResponse{}
	historyStore[idActive] = metrics.ContainerStats{CPUPercent: 10}
	historyStore[idStale] = metrics.ContainerStats{CPUPercent: 20}
	statsMutex.Unlock()

	pruneStaleContainers([]container.Summary{{ID: idActive}})

	statsMutex.RLock()
	_, activePrev := previousStats[idActive]
	_, stalePrev := previousStats[idStale]
	_, activeHist := historyStore[idActive]
	_, staleHist := historyStore[idStale]
	statsMutex.RUnlock()

	if !activePrev || !activeHist {
		t.Error("active container was unexpectedly pruned")
	}
	if stalePrev || staleHist {
		t.Error("stale container was not pruned from previousStats/historyStore")
	}
}

func TestWatchContainersParallel100Containers(t *testing.T) {
	saveSettings(t)
	Configure(Options{MaxConcurrency: 16})

	const count = 100
	summaries := make([]container.Summary, count)
	for i := range count {
		id := fmt.Sprintf("parallel-cnt-%03d", i)
		forgetContainer(t, id)
		summaries[i] = container.Summary{
			ID:     id,
			Image:  "alpine:latest",
			State:  "running",
			Status: "Up",
			Labels: map[string]string{
				"com.docker.compose.service": fmt.Sprintf("svc-%03d", i),
			},
		}
	}

	var infoCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(summaries)
		case strings.HasSuffix(r.URL.Path, "/info"):
			infoCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"NCPU": 8, "MemTotal": 16 << 30})
		case strings.HasSuffix(r.URL.Path, "/stats"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"memory_stats":{"usage":1048576}}`))
		case strings.HasSuffix(r.URL.Path, "/logs"):
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	apiClient, err := client.New(
		client.WithHost("tcp://"+strings.TrimPrefix(srv.URL, "http://")),
		client.WithScheme("http"),
		client.WithAPIVersion("1.52"),
		client.WithHTTPClient(NewPooledHTTPClient(16)),
	)
	if err != nil {
		t.Fatalf("client.New() error = %v", err)
	}
	defer func() { _ = apiClient.Close() }()

	got, err := WatchContainers(context.Background(), apiClient)
	if err != nil {
		t.Fatalf("WatchContainers() error = %v", err)
	}
	if len(got.C) != count {
		t.Fatalf("len(got.C) = %d, want %d", len(got.C), count)
	}
	for i := range count {
		wantSvc := fmt.Sprintf("svc-%03d", i)
		if got.C[i].Service != wantSvc {
			t.Fatalf("container[%d].Service = %q, want %q (order not preserved)", i, got.C[i].Service, wantSvc)
		}
	}

	// Second call within 30s must hit the host info cache (infoCalls stays 1).
	if _, err := WatchContainers(context.Background(), apiClient); err != nil {
		t.Fatalf("second WatchContainers() error = %v", err)
	}
	if calls := infoCalls.Load(); calls != 1 {
		t.Errorf("apiClient.Info called %d times within cache TTL, want 1", calls)
	}
}

func TestWatchContainersMultiHostPreservesRemoteHistory(t *testing.T) {
	saveSettings(t)

	localID := uniqueID("local-mh")
	remoteID := uniqueID("remote-mh")
	forgetContainer(t, localID)
	forgetContainer(t, remoteID)

	newTestDaemon := func(id, service string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/containers/json"):
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode([]container.Summary{{
					ID:     id,
					Image:  "alpine:latest",
					State:  "running",
					Status: "Up",
					Labels: map[string]string{"com.docker.compose.service": service},
				}})
			case strings.HasSuffix(r.URL.Path, "/info"):
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"NCPU": 4, "MemTotal": 8 << 30})
			case strings.HasSuffix(r.URL.Path, "/stats"):
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"memory_stats":{"usage":1048576}}`))
			case strings.HasSuffix(r.URL.Path, "/logs"):
				w.WriteHeader(http.StatusOK)
			default:
				http.NotFound(w, r)
			}
		}))
	}

	localSrv := newTestDaemon(localID, "local-svc")
	defer localSrv.Close()
	remoteSrv := newTestDaemon(remoteID, "remote-svc")
	defer remoteSrv.Close()

	localClient, err := client.New(
		client.WithHost("tcp://"+strings.TrimPrefix(localSrv.URL, "http://")),
		client.WithScheme("http"),
		client.WithAPIVersion("1.52"),
	)
	if err != nil {
		t.Fatalf("client.New() error = %v", err)
	}
	defer func() { _ = localClient.Close() }()

	Configure(Options{
		MaxConcurrency: 4,
		Hosts:          []HostEndpoint{{Name: "edge", Address: remoteSrv.URL}},
	})

	if _, err := WatchContainers(context.Background(), localClient); err != nil {
		t.Fatalf("first WatchContainers() error = %v", err)
	}
	got, err := WatchContainers(context.Background(), localClient)
	if err != nil {
		t.Fatalf("second WatchContainers() error = %v", err)
	}

	var remote *Container
	for i := range got.C {
		if got.C[i].ID == remoteID {
			remote = &got.C[i]
			break
		}
	}
	if remote == nil {
		t.Fatalf("remote container %q missing from WatchContainers output", remoteID)
	}
	if len(remote.CPUHistory) != 2 {
		t.Errorf("len(remote.CPUHistory) = %d, want 2 (remote history must not be pruned by local list)", len(remote.CPUHistory))
	}
}

func TestWatchContainersOfflineLocalWithRemoteHost(t *testing.T) {
	saveSettings(t)

	remoteID := uniqueID("remote-only")
	forgetContainer(t, remoteID)

	remoteSrv := startFakeDockerServer(t, fakeHostSpec{
		ncpu:     4,
		memTotal: 8 << 30,
		containers: []container.Summary{{
			ID:     remoteID,
			Image:  "nginx:latest",
			State:  "running",
			Status: "Up",
			Labels: map[string]string{"com.docker.compose.service": "web"},
		}},
	})

	offlineLocal, err := client.New(client.WithHost("unix:///nonexistent-gowatch-local.sock"))
	if err != nil {
		t.Fatalf("client.New() error = %v", err)
	}
	defer func() { _ = offlineLocal.Close() }()

	Configure(Options{
		MaxConcurrency: 4,
		Hosts:          []HostEndpoint{{Name: "vps", Address: remoteSrv.URL}},
	})

	got, err := WatchContainers(context.Background(), offlineLocal)
	if err != nil {
		t.Fatalf("WatchContainers() with offline local and healthy remote error = %v", err)
	}
	if len(got.C) != 1 || got.C[0].ID != remoteID || got.C[0].Service != "vps/web" {
		t.Fatalf("WatchContainers() containers = %+v, want 1 remote container %q (vps/web)", got.C, remoteID)
	}
	if got.Host.CPUCount != 4 || got.Host.MemTotal != 8<<30 {
		t.Errorf("WatchContainers() host = %+v, want CPUCount=4 MemTotal=%d", got.Host, int64(8<<30))
	}

	Configure(Options{
		MaxConcurrency: 4,
		Hosts:          []HostEndpoint{{Name: "vps", Address: "unix:///nonexistent-gowatch-remote.sock"}},
	})
	if _, err := WatchContainers(context.Background(), offlineLocal); err == nil {
		t.Fatal("WatchContainers() with both local and remote unreachable = nil, want error")
	}
}

func TestWatchContainersHostStatusesSingleAndMultiHost(t *testing.T) {
	t.Run("single-host leaves HostStatuses nil", func(t *testing.T) {
		saveSettings(t)
		srv := startFakeDockerServer(t, fakeHostSpec{
			ncpu:     2,
			memTotal: 4 << 30,
		})
		localClient, err := client.New(
			client.WithHost("tcp://"+strings.TrimPrefix(srv.URL, "http://")),
			client.WithScheme("http"),
			client.WithAPIVersion("1.52"),
		)
		if err != nil {
			t.Fatalf("client.New() error = %v", err)
		}
		defer func() { _ = localClient.Close() }()

		got, err := WatchContainers(context.Background(), localClient)
		if err != nil {
			t.Fatalf("WatchContainers() error = %v", err)
		}
		if got.HostStatuses != nil {
			t.Errorf("single-host HostStatuses = %+v, want nil", got.HostStatuses)
		}
	})

	t.Run("multi-host prepends local and preserves remote host order", func(t *testing.T) {
		saveSettings(t)
		localSrv := startFakeDockerServer(t, fakeHostSpec{ncpu: 2, memTotal: 4 << 30})
		vps1Srv := startFakeDockerServer(t, fakeHostSpec{ncpu: 4, memTotal: 8 << 30})

		localClient, err := client.New(
			client.WithHost("tcp://"+strings.TrimPrefix(localSrv.URL, "http://")),
			client.WithScheme("http"),
			client.WithAPIVersion("1.52"),
		)
		if err != nil {
			t.Fatalf("client.New() error = %v", err)
		}
		defer func() { _ = localClient.Close() }()

		Configure(Options{
			MaxConcurrency: 4,
			Hosts: []HostEndpoint{
				{Name: "vps1", Address: vps1Srv.URL},
				{Name: "vps2", Address: "unix:///nonexistent-gowatch-vps2.sock"},
			},
		})

		got, err := WatchContainers(context.Background(), localClient)
		if err != nil {
			t.Fatalf("WatchContainers() error = %v", err)
		}
		if len(got.HostStatuses) != 3 {
			t.Fatalf("len(HostStatuses) = %d, want 3", len(got.HostStatuses))
		}
		if got.HostStatuses[0].Name != localHostDisplayName || !got.HostStatuses[0].Online || got.HostStatuses[0].Error != "" {
			t.Errorf("HostStatuses[0] = %+v, want online local", got.HostStatuses[0])
		}
		if got.HostStatuses[1].Name != "vps1" || !got.HostStatuses[1].Online || got.HostStatuses[1].Error != "" {
			t.Errorf("HostStatuses[1] = %+v, want online vps1", got.HostStatuses[1])
		}
		if got.HostStatuses[2].Name != "vps2" || got.HostStatuses[2].Online || got.HostStatuses[2].Error == "" {
			t.Errorf("HostStatuses[2] = %+v, want offline vps2 with error", got.HostStatuses[2])
		}
	})

	t.Run("multi-host does not duplicate local when configured explicitly", func(t *testing.T) {
		saveSettings(t)
		localSrv := startFakeDockerServer(t, fakeHostSpec{ncpu: 2, memTotal: 4 << 30})
		remoteSrv := startFakeDockerServer(t, fakeHostSpec{ncpu: 4, memTotal: 8 << 30})

		localClient, err := client.New(
			client.WithHost("tcp://"+strings.TrimPrefix(localSrv.URL, "http://")),
			client.WithScheme("http"),
			client.WithAPIVersion("1.52"),
		)
		if err != nil {
			t.Fatalf("client.New() error = %v", err)
		}
		defer func() { _ = localClient.Close() }()

		Configure(Options{
			MaxConcurrency: 4,
			Hosts: []HostEndpoint{
				{Name: localHostDisplayName, Address: remoteSrv.URL},
			},
		})

		got, err := WatchContainers(context.Background(), localClient)
		if err != nil {
			t.Fatalf("WatchContainers() error = %v", err)
		}
		if len(got.HostStatuses) != 1 || got.HostStatuses[0].Name != localHostDisplayName {
			t.Errorf("HostStatuses = %+v, want single %q entry", got.HostStatuses, localHostDisplayName)
		}
	})

	t.Run("local offline with online empty remote and offline remote succeeds", func(t *testing.T) {
		saveSettings(t)
		emptyRemoteSrv := startFakeDockerServer(t, fakeHostSpec{
			ncpu:       6,
			memTotal:   12 << 30,
			containers: []container.Summary{},
		})

		offlineLocal, err := client.New(client.WithHost("unix:///nonexistent-gowatch-local.sock"))
		if err != nil {
			t.Fatalf("client.New() error = %v", err)
		}
		defer func() { _ = offlineLocal.Close() }()

		Configure(Options{
			MaxConcurrency: 4,
			Hosts: []HostEndpoint{
				{Name: "vps-empty", Address: emptyRemoteSrv.URL},
				{Name: "vps-down", Address: "unix:///nonexistent-gowatch-down.sock"},
			},
		})

		got, err := WatchContainers(context.Background(), offlineLocal)
		if err != nil {
			t.Fatalf("WatchContainers() error = %v, want nil when a remote host is online with 0 containers", err)
		}
		if len(got.C) != 0 {
			t.Errorf("len(got.C) = %d, want 0", len(got.C))
		}
		if got.Host.CPUCount != 6 || got.Host.MemTotal != 12<<30 {
			t.Errorf("got.Host = %+v, want CPUCount=6 MemTotal=%d", got.Host, int64(12<<30))
		}
		if len(got.HostStatuses) != 3 {
			t.Fatalf("len(got.HostStatuses) = %d, want 3", len(got.HostStatuses))
		}
		if got.HostStatuses[0].Name != localHostDisplayName || got.HostStatuses[0].Online || got.HostStatuses[0].Error == "" {
			t.Errorf("HostStatuses[0] = %+v, want offline local", got.HostStatuses[0])
		}
		if got.HostStatuses[1].Name != "vps-empty" || !got.HostStatuses[1].Online || got.HostStatuses[1].Error != "" {
			t.Errorf("HostStatuses[1] = %+v, want online vps-empty", got.HostStatuses[1])
		}
		if got.HostStatuses[2].Name != "vps-down" || got.HostStatuses[2].Online || got.HostStatuses[2].Error == "" {
			t.Errorf("HostStatuses[2] = %+v, want offline vps-down", got.HostStatuses[2])
		}
	})

	t.Run("all hosts offline returns combined error", func(t *testing.T) {
		saveSettings(t)
		offlineLocal, err := client.New(client.WithHost("unix:///nonexistent-gowatch-local.sock"))
		if err != nil {
			t.Fatalf("client.New() error = %v", err)
		}
		defer func() { _ = offlineLocal.Close() }()

		Configure(Options{
			MaxConcurrency: 4,
			Hosts: []HostEndpoint{
				{Name: "vps1", Address: "unix:///nonexistent-gowatch-vps1.sock"},
				{Name: "vps2", Address: "unix:///nonexistent-gowatch-vps2.sock"},
			},
		})

		_, err = WatchContainers(context.Background(), offlineLocal)
		if err == nil {
			t.Fatal("WatchContainers() = nil, want combined error")
		}
		errMsg := err.Error()
		if !strings.Contains(errMsg, "vps1") || !strings.Contains(errMsg, "vps2") {
			t.Errorf("combined error %q missing remote host names", errMsg)
		}
	})
}
