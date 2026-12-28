package docker

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/b92c/gowatch/pkg/metrics"
	"github.com/moby/moby/api/types/container"
)

type fakeHostSpec struct {
	containers []container.Summary
	ncpu       int
	memTotal   int64
}

func startFakeDockerServer(t *testing.T, spec fakeHostSpec) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/json"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(spec.containers)
		case strings.HasSuffix(r.URL.Path, "/info"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"NCPU":     spec.ncpu,
				"MemTotal": spec.memTotal,
			})
		case strings.HasSuffix(r.URL.Path, "/stats"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"memory_stats":{"usage":1048576}}`))
		case strings.HasSuffix(r.URL.Path, "/logs"):
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestMultiHostCollectFromHosts(t *testing.T) {
	saveSettings(t)

	c1ID := uniqueID("mh-c1")
	c2ID := uniqueID("mh-c2-1234567890")
	forgetContainer(t, c1ID)
	forgetContainer(t, c2ID)

	srv1 := startFakeDockerServer(t, fakeHostSpec{
		ncpu:     4,
		memTotal: 8 << 30,
		containers: []container.Summary{
			{
				ID:     c1ID,
				Image:  "nginx:latest",
				State:  "running",
				Status: "Up",
				Labels: map[string]string{
					"com.docker.compose.service": "web",
				},
			},
		},
	})

	srv2 := startFakeDockerServer(t, fakeHostSpec{
		ncpu:     8,
		memTotal: 16 << 30,
		containers: []container.Summary{
			{
				ID:     c2ID,
				Image:  "redis:7",
				State:  "running",
				Status: "Up",
			},
		},
	})

	endpoints := []HostEndpoint{
		{Name: "alpha", Address: srv1.URL},
		{Name: "beta", Address: "tcp://" + strings.TrimPrefix(srv2.URL, "http://")},
	}

	mgr, err := NewMultiHostManager(endpoints, 4)
	if err != nil {
		t.Fatalf("NewMultiHostManager() error = %v", err)
	}
	t.Cleanup(func() {
		if closeErr := mgr.Close(); closeErr != nil {
			t.Errorf("mgr.Close() error = %v", closeErr)
		}
	})

	containers, evalData, hostInfo, err := mgr.CollectFromHosts(context.Background())
	if err != nil {
		t.Fatalf("CollectFromHosts() error = %v", err)
	}
	if len(containers) != 2 {
		t.Fatalf("len(containers) = %d, want 2", len(containers))
	}
	if len(evalData) != 2 {
		t.Fatalf("len(evalData) = %d, want 2", len(evalData))
	}

	byID := make(map[string]Container, len(containers))
	for _, c := range containers {
		byID[c.ID] = c
	}

	got1 := byID[c1ID]
	if got1.Service != "alpha/web" {
		t.Errorf("c1.Service = %q, want %q", got1.Service, "alpha/web")
	}
	if got1.Labels["gowatch.host"] != "alpha" {
		t.Errorf("c1.Labels[gowatch.host] = %q, want %q", got1.Labels["gowatch.host"], "alpha")
	}

	got2 := byID[c2ID]
	wantSvc2 := "beta/" + c2ID[:12]
	if got2.Service != wantSvc2 {
		t.Errorf("c2.Service = %q, want %q", got2.Service, wantSvc2)
	}
	if got2.Labels["gowatch.host"] != "beta" {
		t.Errorf("c2.Labels[gowatch.host] = %q, want %q", got2.Labels["gowatch.host"], "beta")
	}

	if hostInfo.CPUCount != 12 {
		t.Errorf("hostInfo.CPUCount = %d, want 12", hostInfo.CPUCount)
	}
	wantMemTotal := uint64(24 << 30)
	if hostInfo.MemTotal != wantMemTotal {
		t.Errorf("hostInfo.MemTotal = %d, want %d", hostInfo.MemTotal, wantMemTotal)
	}
	wantMemFree := wantMemTotal - 2*1048576
	if hostInfo.MemFree != wantMemFree {
		t.Errorf("hostInfo.MemFree = %d, want %d", hostInfo.MemFree, wantMemFree)
	}
}

func TestMultiHostNewManagerValidation(t *testing.T) {
	tests := []struct {
		name      string
		endpoints []HostEndpoint
	}{
		{
			name:      "empty host name",
			endpoints: []HostEndpoint{{Name: "", Address: "unix:///var/run/docker.sock"}},
		},
		{
			name:      "empty address",
			endpoints: []HostEndpoint{{Name: "prod", Address: ""}},
		},
		{
			name:      "unsupported scheme",
			endpoints: []HostEndpoint{{Name: "prod", Address: "ftp://example.com"}},
		},
		{
			name:      "ssh host starting with dash",
			endpoints: []HostEndpoint{{Name: "prod", Address: "ssh://-oProxyCommand=evil"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr, err := NewMultiHostManager(tt.endpoints, 4)
			if err == nil {
				_ = mgr.Close()
				t.Fatal("NewMultiHostManager() = nil error, want non-nil")
			}
		})
	}
}

func TestParseSSHArgs(t *testing.T) {
	sshHardening := []string{"-o", "BatchMode=yes", "-o", "ClearAllForwardings=yes", "-o", "ConnectTimeout=10", "-T", "-e", "none"}
	tests := []struct {
		name    string
		address string
		want    []string
		wantErr bool
	}{
		{
			name:    "host only",
			address: "ssh://docker.example.com",
			want:    append(append([]string(nil), sshHardening...), "--", "docker.example.com", "docker", "system", "dial-stdio"),
		},
		{
			name:    "user host and port",
			address: "ssh://ops@docker.example.com:2222",
			want:    append(append([]string(nil), sshHardening...), "-p", "2222", "--", "ops@docker.example.com", "docker", "system", "dial-stdio"),
		},
		{
			name:    "user host port and socket path",
			address: "ssh://ops@docker.example.com:2222/run/docker.sock",
			want:    append(append([]string(nil), sshHardening...), "-p", "2222", "--", "ops@docker.example.com", "docker", "-H", "'unix:///run/docker.sock'", "system", "dial-stdio"),
		},
		{
			name:    "host starting with dash is rejected",
			address: "ssh://-oProxyCommand=id",
			wantErr: true,
		},
		{
			name:    "user starting with dash is rejected",
			address: "ssh://-baduser@docker.example.com",
			wantErr: true,
		},
		{
			name:    "missing host is rejected",
			address: "ssh:///var/run/docker.sock",
			wantErr: true,
		},
		{
			name:    "socket path with shell metacharacters is rejected",
			address: "ssh://ops@docker.example.com/var/run/docker.sock;id",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseSSHArgs(tt.address)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("parseSSHArgs(%q) = %v, want error", tt.address, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseSSHArgs(%q) error = %v", tt.address, err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("parseSSHArgs(%q) = %v, want %v", tt.address, got, tt.want)
			}
		})
	}
}

func TestMultiHostManagerClientForAndHostNames(t *testing.T) {
	var nilMgr *MultiHostManager
	if _, ok := nilMgr.ClientFor("prod"); ok {
		t.Error("nilMgr.ClientFor() = true, want false")
	}
	if names := nilMgr.HostNames(); names != nil {
		t.Errorf("nilMgr.HostNames() = %v, want nil", names)
	}

	mgr, err := NewMultiHostManager([]HostEndpoint{
		{Name: "alpha", Address: "http://127.0.0.1:2375"},
		{Name: "beta", Address: "tcp://127.0.0.1:2376"},
	}, 2)
	if err != nil {
		t.Fatalf("NewMultiHostManager() error = %v", err)
	}
	defer mgr.Close()

	if got, want := mgr.HostNames(), []string{"alpha", "beta"}; !reflect.DeepEqual(got, want) {
		t.Errorf("HostNames() = %v, want %v", got, want)
	}
	if c, ok := mgr.ClientFor("alpha"); !ok || c == nil {
		t.Errorf("ClientFor(alpha) = (%v, %v), want non-nil, true", c, ok)
	}
	if c, ok := mgr.ClientFor("missing"); ok || c != nil {
		t.Errorf("ClientFor(missing) = (%v, %v), want nil, false", c, ok)
	}
}

func TestMultiHostCollectFromHostsWithStatus(t *testing.T) {
	saveSettings(t)

	var nilMgr *MultiHostManager
	c, e, info, statuses, err := nilMgr.CollectFromHostsWithStatus(context.Background())
	if err != nil || len(c) != 0 || len(e) != 0 || info != (metrics.HostInfo{}) || statuses != nil {
		t.Fatalf("nilMgr.CollectFromHostsWithStatus() = (%v, %v, %+v, %v, %v), want empty/nil", c, e, info, statuses, err)
	}

	onlineEmptySrv := startFakeDockerServer(t, fakeHostSpec{
		ncpu:       2,
		memTotal:   4 << 30,
		containers: []container.Summary{},
	})

	endpoints := []HostEndpoint{
		{Name: "alpha", Address: "unix:///nonexistent-gowatch-alpha.sock"},
		{Name: "beta", Address: onlineEmptySrv.URL},
		{Name: "gamma", Address: "unix:///nonexistent-gowatch-gamma.sock"},
	}
	mgr, err := NewMultiHostManager(endpoints, 2)
	if err != nil {
		t.Fatalf("NewMultiHostManager() error = %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })

	containers, _, hostInfo, statuses, err := mgr.CollectFromHostsWithStatus(context.Background())
	if err == nil {
		t.Fatal("CollectFromHostsWithStatus() error = nil, want partial failure error")
	}
	if len(containers) != 0 {
		t.Fatalf("len(containers) = %d, want 0", len(containers))
	}
	if hostInfo.CPUCount != 2 || hostInfo.MemTotal != 4<<30 {
		t.Errorf("hostInfo = %+v, want CPUCount=2 MemTotal=%d", hostInfo, int64(4<<30))
	}
	if len(statuses) != 3 {
		t.Fatalf("len(statuses) = %d, want 3", len(statuses))
	}

	if statuses[0].Name != "alpha" || statuses[0].Online || statuses[0].Error == "" {
		t.Errorf("statuses[0] = %+v, want offline alpha with error", statuses[0])
	}
	if statuses[1].Name != "beta" || !statuses[1].Online || statuses[1].Error != "" {
		t.Errorf("statuses[1] = %+v, want online beta with empty error", statuses[1])
	}
	if statuses[2].Name != "gamma" || statuses[2].Online || statuses[2].Error == "" {
		t.Errorf("statuses[2] = %+v, want offline gamma with error", statuses[2])
	}
}
