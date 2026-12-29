package mcp

import (
	"encoding/json"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/network"
)

func TestStripANSI(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "plain text untouched",
			input: "2026-01-01 INFO server started on :8080",
			want:  "2026-01-01 INFO server started on :8080",
		},
		{
			name:  "CSI color sequences",
			input: "\x1b[31mERROR\x1b[0m: \x1b[1;33mdisk almost full\x1b[m",
			want:  "ERROR: disk almost full",
		},
		{
			name:  "CSI cursor movement codes",
			input: "\x1b[2J\x1b[Hhello\x1b[10;20Hworld",
			want:  "helloworld",
		},
		{
			name:  "OSC sequence terminated by BEL",
			input: "\x1b]0;window title\x07ready",
			want:  "ready",
		},
		{
			name:  "OSC sequence terminated by ST",
			input: "\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\",
			want:  "link",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := StripANSI(tc.input)
			if got != tc.want {
				t.Fatalf("StripANSI(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestSanitizeText(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "strips ANSI and control chars while keeping newline and tab",
			input: "\x1b[32mOK\x1b[0m\tline1\x00\x07\x08\r\nline2\x1f!",
			want:  "OK\tline1\nline2!",
		},
		{
			name:  "plain multiline untouched",
			input: "a\nb\tc",
			want:  "a\nb\tc",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := SanitizeText(tc.input)
			if got != tc.want {
				t.Fatalf("SanitizeText(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestTruncateBytes(t *testing.T) {
	t.Run("fits without truncation", func(t *testing.T) {
		got, truncated := TruncateBytes("hello", 10)
		if truncated || got != "hello" {
			t.Fatalf("TruncateBytes() = (%q, %v), want (%q, false)", got, truncated, "hello")
		}
	})

	t.Run("maxBytes non-positive does not truncate", func(t *testing.T) {
		for _, limit := range []int{0, -1, -50} {
			got, truncated := TruncateBytes("hello", limit)
			if truncated || got != "hello" {
				t.Fatalf("TruncateBytes(limit=%d) = (%q, %v), want (%q, false)", limit, got, truncated, "hello")
			}
		}
	})

	t.Run("truncates on valid UTF-8 multibyte boundary", func(t *testing.T) {
		// "café" is 5 bytes (c=1, a=1, f=1, é=2). Cutting at 4 bytes must drop 'é'.
		got, truncated := TruncateBytes("café", 4)
		if !truncated {
			t.Fatalf("expected truncated=true")
		}
		if got != "caf" {
			t.Fatalf("TruncateBytes() = %q, want %q", got, "caf")
		}
		if !utf8.ValidString(got) {
			t.Fatalf("truncated string is not valid UTF-8: %q", got)
		}

		// Multi-byte CJK / emoji boundary.
		input := "ab😀cd"
		got, truncated = TruncateBytes(input, 4)
		if !truncated || got != "ab" || !utf8.ValidString(got) {
			t.Fatalf("TruncateBytes(%q, 4) = (%q, %v), want (%q, true)", input, got, truncated, "ab")
		}
	})
}

func TestExtractEnvKeys(t *testing.T) {
	if got := extractEnvKeys(nil); got != nil {
		t.Fatalf("extractEnvKeys(nil) = %v, want nil", got)
	}
	if got := extractEnvKeys([]string{"", "   ", "=empty"}); got != nil {
		t.Fatalf("extractEnvKeys(blank) = %v, want nil", got)
	}

	raw := []string{
		"DB_PASSWORD=super-secret-value",
		"  API_KEY =token-123",
		"DB_PASSWORD=duplicate-secret",
		"APP_ENV=production",
		"FLAG_ONLY",
		"=ignored",
	}
	got := extractEnvKeys(raw)
	want := []string{"API_KEY", "APP_ENV", "DB_PASSWORD", "FLAG_ONLY"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("extractEnvKeys() = %v, want %v", got, want)
	}
}

func TestToSafeContainerInspectRedactsEnvValues(t *testing.T) {
	secret := "example-redacted-value"
	resp := container.InspectResponse{
		ID:           "abc123def456",
		Name:         "/api",
		Created:      "2026-01-01T00:00:00Z",
		Platform:     "linux",
		RestartCount: 2,
		State: &container.State{
			Status: container.StateRunning,
			Health: &container.Health{
				Status: container.Healthy,
			},
		},
		Config: &container.Config{
			Image: "ghcr.io/example/api:v2",
			Env: []string{
				"SECRET_TOKEN=" + secret,
				"LOG_LEVEL=info",
				"SECRET_TOKEN=other-secret",
			},
		},
		HostConfig: &container.HostConfig{
			Resources: container.Resources{
				NanoCPUs:   1_500_000_000,
				Memory:     512 * 1024 * 1024,
				MemorySwap: -1,
				CPUShares:  1024,
			},
		},
		Mounts: []container.MountPoint{
			{
				Type:        mount.TypeBind,
				Source:      "/host/data",
				Destination: "/data",
				Mode:        "rw",
				RW:          true,
			},
		},
		NetworkSettings: &container.NetworkSettings{
			Ports: network.PortMap{
				network.MustParsePort("8080/tcp"): {
					{
						HostIP:   netip.MustParseAddr("127.0.0.1"),
						HostPort: "18080",
					},
				},
			},
			Networks: map[string]*network.EndpointSettings{
				"app-net": {
					NetworkID: "net-1",
					IPAddress: netip.MustParseAddr("172.18.0.2"),
					Gateway:   netip.MustParseAddr("172.18.0.1"),
				},
			},
		},
	}

	safe := toSafeContainerInspect(resp)
	if safe.Name != "api" || safe.Image != "ghcr.io/example/api:v2" || safe.HealthStatus != "healthy" {
		t.Fatalf("unexpected inspect summary: %+v", safe)
	}
	wantKeys := []string{"LOG_LEVEL", "SECRET_TOKEN"}
	if !reflect.DeepEqual(safe.EnvKeys, wantKeys) {
		t.Fatalf("EnvKeys = %v, want %v", safe.EnvKeys, wantKeys)
	}
	if safe.Limits.CPUs != 1.5 || safe.Limits.MemoryMB != 512 || safe.Limits.MemorySwapMB != -1 || safe.Limits.CPUShares != 1024 {
		t.Fatalf("unexpected Limits: %+v", safe.Limits)
	}
	if len(safe.Ports) != 1 || safe.Ports[0].HostPort != "18080" || safe.Ports[0].HostIP != "127.0.0.1" {
		t.Fatalf("unexpected Ports: %+v", safe.Ports)
	}
	if len(safe.Networks) != 1 || safe.Networks[0].Network != "app-net" || safe.Networks[0].IPAddress != "172.18.0.2" {
		t.Fatalf("unexpected Networks: %+v", safe.Networks)
	}

	data, err := json.Marshal(safe)
	if err != nil {
		t.Fatalf("json.Marshal() error = %v", err)
	}
	payload := string(data)
	if strings.Contains(payload, secret) || strings.Contains(payload, "other-secret") {
		t.Fatalf("redacted inspect JSON leaked secret value: %s", payload)
	}
}
