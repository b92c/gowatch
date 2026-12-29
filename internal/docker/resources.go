package docker

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"sort"
	"strings"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

const bytesPerMiB = 1024 * 1024

// ContainerLimits represents CPU and memory resource limits for a container.
type ContainerLimits struct {
	CPUs         float64
	MemoryMB     int64
	MemorySwapMB int64
	CPUShares    int64
}

// NetworkContainerEndpoint describes a container attached to a Docker network.
type NetworkContainerEndpoint struct {
	ID          string
	Name        string
	IPv4Address string
	IPv6Address string
	MacAddress  string
}

// NetworkInfo summarizes a Docker network on a specific host.
type NetworkInfo struct {
	Host       string
	ID         string
	Name       string
	Driver     string
	Scope      string
	Subnets    []string
	Gateways   []string
	Containers []NetworkContainerEndpoint
	Internal   bool
	Attachable bool
}

// VolumeInfo summarizes a Docker volume on a specific host.
type VolumeInfo struct {
	Labels     map[string]string
	Options    map[string]string
	Host       string
	Name       string
	Driver     string
	Scope      string
	Mountpoint string
	CreatedAt  string
	SizeBytes  int64
	RefCount   int64
}

// InspectContainer returns the raw Docker inspect response for a container.
// Callers must sanitize sensitive fields (such as Config.Env values) before
// exposing them externally.
func (m *Manager) InspectContainer(ctx context.Context, host, containerID string) (container.InspectResponse, error) {
	cli, err := m.clientFor(host)
	if err != nil {
		return container.InspectResponse{}, err
	}
	res, err := cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return container.InspectResponse{}, err
	}
	return res.Container, nil
}

// InspectContainerResources returns the configured CPU and memory limits for a container.
func (m *Manager) InspectContainerResources(ctx context.Context, host, containerID string) (ContainerLimits, error) {
	cli, err := m.clientFor(host)
	if err != nil {
		return ContainerLimits{}, err
	}
	res, err := cli.ContainerInspect(ctx, containerID, client.ContainerInspectOptions{})
	if err != nil {
		return ContainerLimits{}, err
	}
	hc := res.Container.HostConfig
	if hc == nil {
		return ContainerLimits{}, nil
	}
	swapMB := int64(0)
	if hc.MemorySwap == -1 {
		swapMB = -1
	} else if hc.MemorySwap > 0 {
		swapMB = hc.MemorySwap / bytesPerMiB
	}
	return ContainerLimits{
		CPUs:         float64(hc.NanoCPUs) / 1e9,
		MemoryMB:     hc.Memory / bytesPerMiB,
		MemorySwapMB: swapMB,
		CPUShares:    hc.CPUShares,
	}, nil
}

// UpdateContainerResources updates live CPU and memory limits on a container.
func (m *Manager) UpdateContainerResources(ctx context.Context, host, containerID string, limits ContainerLimits) error {
	target := targetLabel(host, containerID)
	if err := m.checkWritable("container_update_resources", target); err != nil {
		return err
	}
	if err := validateContainerLimits(limits); err != nil {
		return err
	}
	cli, err := m.clientFor(host)
	if err != nil {
		return err
	}

	var memorySwap int64
	switch {
	case limits.MemorySwapMB == -1:
		memorySwap = -1
	case limits.MemorySwapMB > 0:
		memorySwap = limits.MemorySwapMB * bytesPerMiB
	case limits.MemoryMB > 0:
		// Prevent Docker from rejecting memory updates when previous swap is smaller.
		memorySwap = -1
	}

	resources := container.Resources{
		NanoCPUs:   int64(math.Round(limits.CPUs * 1e9)),
		Memory:     limits.MemoryMB * bytesPerMiB,
		MemorySwap: memorySwap,
		CPUShares:  limits.CPUShares,
	}
	if _, err := cli.ContainerUpdate(ctx, containerID, client.ContainerUpdateOptions{
		Resources: &resources,
	}); err != nil {
		audit.Global().RecordAction("container_update_resources_error", fmt.Sprintf("%s: %v", target, err))
		return err
	}

	audit.Global().RecordAction(
		"container_update_resources",
		fmt.Sprintf("%s (cpus=%.2f mem=%dMB swap=%dMB shares=%d)", target, limits.CPUs, limits.MemoryMB, limits.MemorySwapMB, limits.CPUShares),
	)
	return nil
}

func validateContainerLimits(limits ContainerLimits) error {
	const (
		maxMemoryMB = math.MaxInt64 / bytesPerMiB
		maxCPUs     = float64(math.MaxInt64) / 1e9
	)
	if math.IsNaN(limits.CPUs) || math.IsInf(limits.CPUs, 0) || limits.CPUs < 0 || limits.CPUs > maxCPUs {
		return fmt.Errorf("invalid CPUs %.2f: must be between 0 and %.0f", limits.CPUs, maxCPUs)
	}
	if limits.MemoryMB < 0 || limits.MemoryMB > maxMemoryMB || (limits.MemoryMB != 0 && limits.MemoryMB < 6) {
		return fmt.Errorf("invalid memory limit %d MB: must be 0 or between 6 and %d MB", limits.MemoryMB, maxMemoryMB)
	}
	if limits.MemorySwapMB < -1 || limits.MemorySwapMB > maxMemoryMB {
		return fmt.Errorf("invalid memory swap limit %d MB: must be between -1 and %d MB", limits.MemorySwapMB, maxMemoryMB)
	}
	if limits.MemoryMB > 0 && limits.MemorySwapMB > 0 && limits.MemorySwapMB < limits.MemoryMB {
		return fmt.Errorf("invalid memory swap limit %d MB: must be >= memory limit %d MB", limits.MemorySwapMB, limits.MemoryMB)
	}
	if limits.CPUShares != 0 && (limits.CPUShares < 2 || limits.CPUShares > 262144) {
		return fmt.Errorf("invalid CPU shares %d: must be 0 or between 2 and 262144", limits.CPUShares)
	}
	return nil
}

// ListNetworks lists all Docker networks across local and configured remote hosts.
func (m *Manager) ListNetworks(ctx context.Context) ([]NetworkInfo, error) {
	targets := m.allTargets()
	if len(targets) == 0 {
		return nil, nil
	}

	var (
		out  []NetworkInfo
		errs []error
	)
	for _, t := range targets {
		res, err := t.client.NetworkList(ctx, client.NetworkListOptions{})
		if err != nil {
			errs = append(errs, fmt.Errorf("host %q: %w", t.host, err))
			continue
		}
		for _, item := range res.Items {
			out = append(out, networkToInfo(t.host, item.Network, nil))
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})

	return out, errors.Join(errs...)
}

// InspectNetwork returns detailed information about a Docker network on the given host.
func (m *Manager) InspectNetwork(ctx context.Context, host, networkID string) (NetworkInfo, error) {
	cli, err := m.clientFor(host)
	if err != nil {
		return NetworkInfo{}, err
	}
	res, err := cli.NetworkInspect(ctx, networkID, client.NetworkInspectOptions{})
	if err != nil {
		return NetworkInfo{}, err
	}
	return networkToInfo(normalizeHostLabel(host), res.Network.Network, res.Network.Containers), nil
}

func networkToInfo(host string, n network.Network, containers map[string]network.EndpointResource) NetworkInfo {
	var subnets, gateways []string
	for _, cfg := range n.IPAM.Config {
		if cfg.Subnet.IsValid() {
			subnets = append(subnets, cfg.Subnet.String())
		}
		if cfg.Gateway.IsValid() {
			gateways = append(gateways, cfg.Gateway.String())
		}
	}

	var endpoints []NetworkContainerEndpoint
	for id, ep := range containers {
		var ipv4, ipv6 string
		if ep.IPv4Address.IsValid() {
			ipv4 = ep.IPv4Address.String()
		}
		if ep.IPv6Address.IsValid() {
			ipv6 = ep.IPv6Address.String()
		}
		endpoints = append(endpoints, NetworkContainerEndpoint{
			ID:          id,
			Name:        ep.Name,
			IPv4Address: ipv4,
			IPv6Address: ipv6,
			MacAddress:  ep.MacAddress.String(),
		})
	}
	sort.Slice(endpoints, func(i, j int) bool {
		if endpoints[i].Name != endpoints[j].Name {
			return endpoints[i].Name < endpoints[j].Name
		}
		return endpoints[i].ID < endpoints[j].ID
	})

	return NetworkInfo{
		Host:       host,
		ID:         n.ID,
		Name:       n.Name,
		Driver:     n.Driver,
		Scope:      n.Scope,
		Subnets:    subnets,
		Gateways:   gateways,
		Internal:   n.Internal,
		Attachable: n.Attachable,
		Containers: endpoints,
	}
}

// ListVolumes lists all Docker volumes across local and configured remote hosts.
func (m *Manager) ListVolumes(ctx context.Context) ([]VolumeInfo, error) {
	targets := m.allTargets()
	if len(targets) == 0 {
		return nil, nil
	}

	var (
		out  []VolumeInfo
		errs []error
	)
	for _, t := range targets {
		res, err := t.client.VolumeList(ctx, client.VolumeListOptions{})
		if err != nil {
			errs = append(errs, fmt.Errorf("host %q: %w", t.host, err))
			continue
		}
		for _, v := range res.Items {
			out = append(out, volumeToInfo(t.host, v))
		}
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		return out[i].Name < out[j].Name
	})

	return out, errors.Join(errs...)
}

// InspectVolume returns detailed information about a Docker volume on the given host.
func (m *Manager) InspectVolume(ctx context.Context, host, name string) (VolumeInfo, error) {
	cli, err := m.clientFor(host)
	if err != nil {
		return VolumeInfo{}, err
	}
	res, err := cli.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	if err != nil {
		return VolumeInfo{}, err
	}
	return volumeToInfo(normalizeHostLabel(host), res.Volume), nil
}

func volumeToInfo(host string, v volume.Volume) VolumeInfo {
	sizeBytes := int64(-1)
	refCount := int64(-1)
	if v.UsageData != nil {
		sizeBytes = v.UsageData.Size
		refCount = v.UsageData.RefCount
	}
	return VolumeInfo{
		Host:       host,
		Name:       v.Name,
		Driver:     v.Driver,
		Scope:      v.Scope,
		Mountpoint: v.Mountpoint,
		CreatedAt:  v.CreatedAt,
		Labels:     maps.Clone(v.Labels),
		Options:    maps.Clone(v.Options),
		SizeBytes:  sizeBytes,
		RefCount:   refCount,
	}
}

func normalizeHostLabel(host string) string {
	h := strings.TrimSpace(host)
	if h == "" {
		return localHostDisplayName
	}
	return h
}
