package mcp

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/moby/moby/api/types/container"
)

var (
	ansiCSIPattern = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
	ansiOSCPattern = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
)

// StripANSI removes ANSI CSI and OSC escape sequences from s.
func StripANSI(s string) string {
	if s == "" || !strings.ContainsRune(s, '\x1b') {
		return s
	}
	out := ansiOSCPattern.ReplaceAllString(s, "")
	return ansiCSIPattern.ReplaceAllString(out, "")
}

// SanitizeText strips ANSI escape sequences and control characters (preserving
// newline and tab) from s.
func SanitizeText(s string) string {
	if s == "" {
		return s
	}
	clean := StripANSI(s)
	var b strings.Builder
	b.Grow(len(clean))
	for _, r := range clean {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// TruncateBytes truncates s to at most maxBytes on a valid UTF-8 rune boundary.
// When maxBytes <= 0 or len(s) <= maxBytes, it returns s unchanged and false.
func TruncateBytes(s string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// SafePortBinding describes a published container port without sensitive metadata.
type SafePortBinding struct {
	ContainerPort string `json:"container_port"`
	HostIP        string `json:"host_ip,omitempty"`
	HostPort      string `json:"host_port,omitempty"`
}

// SafeMount describes a container mount point.
type SafeMount struct {
	Type        string `json:"type,omitempty"`
	Name        string `json:"name,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination"`
	Mode        string `json:"mode,omitempty"`
	RW          bool   `json:"rw"`
}

// SafeNetworkAttachment describes a container's attachment to a Docker network.
type SafeNetworkAttachment struct {
	Network    string `json:"network"`
	NetworkID  string `json:"network_id,omitempty"`
	IPAddress  string `json:"ip_address,omitempty"`
	Gateway    string `json:"gateway,omitempty"`
	MacAddress string `json:"mac_address,omitempty"`
}

// SafeResourceLimits describes configured CPU and memory limits.
type SafeResourceLimits struct {
	CPUs         float64 `json:"cpus"`
	MemoryMB     int64   `json:"memory_mb"`
	MemorySwapMB int64   `json:"memory_swap_mb"`
	CPUShares    int64   `json:"cpu_shares"`
}

// SafeContainerInspect is a redacted view of a container inspect response.
// Environment variable values are never exposed; only sorted key names appear in EnvKeys.
type SafeContainerInspect struct {
	ID           string                  `json:"id"`
	Name         string                  `json:"name"`
	Image        string                  `json:"image"`
	State        string                  `json:"state"`
	Status       string                  `json:"status"`
	HealthStatus string                  `json:"health_status,omitempty"`
	Created      string                  `json:"created"`
	Platform     string                  `json:"platform,omitempty"`
	Ports        []SafePortBinding       `json:"ports,omitempty"`
	Mounts       []SafeMount             `json:"mounts,omitempty"`
	Networks     []SafeNetworkAttachment `json:"networks,omitempty"`
	EnvKeys      []string                `json:"env_keys,omitempty"`
	Limits       SafeResourceLimits      `json:"limits"`
	RestartCount int                     `json:"restart_count"`
}

func extractEnvKeys(env []string) []string {
	if len(env) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(env))
	keys := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		keys = append(keys, key)
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	return keys
}

func toSafeContainerInspect(resp container.InspectResponse) SafeContainerInspect {
	out := SafeContainerInspect{
		ID:           resp.ID,
		Name:         strings.TrimPrefix(resp.Name, "/"),
		Image:        resp.Image,
		Created:      resp.Created,
		Platform:     resp.Platform,
		RestartCount: resp.RestartCount,
	}

	if resp.State != nil {
		out.State = string(resp.State.Status)
		out.Status = string(resp.State.Status)
		if resp.State.Health != nil {
			out.HealthStatus = string(resp.State.Health.Status)
		}
	}

	if resp.Config != nil {
		if resp.Config.Image != "" {
			out.Image = resp.Config.Image
		}
		out.EnvKeys = extractEnvKeys(resp.Config.Env)
	}

	if resp.HostConfig != nil {
		const bytesPerMiB = 1024 * 1024
		swapMB := int64(0)
		if resp.HostConfig.MemorySwap == -1 {
			swapMB = -1
		} else if resp.HostConfig.MemorySwap > 0 {
			swapMB = resp.HostConfig.MemorySwap / bytesPerMiB
		}
		out.Limits = SafeResourceLimits{
			CPUs:         float64(resp.HostConfig.NanoCPUs) / 1e9,
			MemoryMB:     resp.HostConfig.Memory / bytesPerMiB,
			MemorySwapMB: swapMB,
			CPUShares:    resp.HostConfig.CPUShares,
		}
	}

	if len(resp.Mounts) > 0 {
		out.Mounts = make([]SafeMount, 0, len(resp.Mounts))
		for _, m := range resp.Mounts {
			out.Mounts = append(out.Mounts, SafeMount{
				Type:        string(m.Type),
				Name:        m.Name,
				Source:      m.Source,
				Destination: m.Destination,
				Mode:        m.Mode,
				RW:          m.RW,
			})
		}
	}

	if resp.NetworkSettings != nil {
		if len(resp.NetworkSettings.Ports) > 0 {
			portKeys := make([]string, 0, len(resp.NetworkSettings.Ports))
			portMap := make(map[string][]SafePortBinding, len(resp.NetworkSettings.Ports))
			for p, bindings := range resp.NetworkSettings.Ports {
				key := p.String()
				portKeys = append(portKeys, key)
				if len(bindings) == 0 {
					portMap[key] = []SafePortBinding{{ContainerPort: key}}
					continue
				}
				items := make([]SafePortBinding, 0, len(bindings))
				for _, b := range bindings {
					hostIP := ""
					if b.HostIP.IsValid() {
						hostIP = b.HostIP.String()
					}
					items = append(items, SafePortBinding{
						ContainerPort: key,
						HostIP:        hostIP,
						HostPort:      b.HostPort,
					})
				}
				portMap[key] = items
			}
			sort.Strings(portKeys)
			for _, k := range portKeys {
				out.Ports = append(out.Ports, portMap[k]...)
			}
		}

		if len(resp.NetworkSettings.Networks) > 0 {
			names := make([]string, 0, len(resp.NetworkSettings.Networks))
			for name := range resp.NetworkSettings.Networks {
				names = append(names, name)
			}
			sort.Strings(names)
			out.Networks = make([]SafeNetworkAttachment, 0, len(names))
			for _, name := range names {
				ep := resp.NetworkSettings.Networks[name]
				if ep == nil {
					continue
				}
				ipAddr := ""
				if ep.IPAddress.IsValid() {
					ipAddr = ep.IPAddress.String()
				}
				gw := ""
				if ep.Gateway.IsValid() {
					gw = ep.Gateway.String()
				}
				out.Networks = append(out.Networks, SafeNetworkAttachment{
					Network:    name,
					NetworkID:  ep.NetworkID,
					IPAddress:  ipAddr,
					Gateway:    gw,
					MacAddress: ep.MacAddress.String(),
				})
			}
		}
	}

	return out
}
