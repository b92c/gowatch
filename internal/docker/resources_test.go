package docker

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/netip"
	"reflect"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

type mockResourcesClient struct {
	inspectContainerFn func(ctx context.Context, containerID string, options client.ContainerInspectOptions) (client.ContainerInspectResult, error)
	updateContainerFn  func(ctx context.Context, containerID string, options client.ContainerUpdateOptions) (client.ContainerUpdateResult, error)
	networkListFn      func(ctx context.Context, options client.NetworkListOptions) (client.NetworkListResult, error)
	networkInspectFn   func(ctx context.Context, networkID string, options client.NetworkInspectOptions) (client.NetworkInspectResult, error)
	volumeListFn       func(ctx context.Context, options client.VolumeListOptions) (client.VolumeListResult, error)
	volumeInspectFn    func(ctx context.Context, volumeID string, options client.VolumeInspectOptions) (client.VolumeInspectResult, error)
}

func (m *mockResourcesClient) ContainerList(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
	return client.ContainerListResult{}, nil
}
func (m *mockResourcesClient) ContainerStart(context.Context, string, client.ContainerStartOptions) (client.ContainerStartResult, error) {
	return client.ContainerStartResult{}, nil
}
func (m *mockResourcesClient) ContainerStop(context.Context, string, client.ContainerStopOptions) (client.ContainerStopResult, error) {
	return client.ContainerStopResult{}, nil
}
func (m *mockResourcesClient) ContainerRestart(context.Context, string, client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
	return client.ContainerRestartResult{}, nil
}
func (m *mockResourcesClient) ContainerInspect(ctx context.Context, containerID string, options client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	if m.inspectContainerFn != nil {
		return m.inspectContainerFn(ctx, containerID, options)
	}
	return client.ContainerInspectResult{}, nil
}
func (m *mockResourcesClient) ContainerUpdate(ctx context.Context, containerID string, options client.ContainerUpdateOptions) (client.ContainerUpdateResult, error) {
	if m.updateContainerFn != nil {
		return m.updateContainerFn(ctx, containerID, options)
	}
	return client.ContainerUpdateResult{}, nil
}
func (m *mockResourcesClient) ExecCreate(context.Context, string, client.ExecCreateOptions) (client.ExecCreateResult, error) {
	return client.ExecCreateResult{}, nil
}
func (m *mockResourcesClient) ExecAttach(context.Context, string, client.ExecAttachOptions) (client.ExecAttachResult, error) {
	return client.ExecAttachResult{}, nil
}
func (m *mockResourcesClient) ExecInspect(context.Context, string, client.ExecInspectOptions) (client.ExecInspectResult, error) {
	return client.ExecInspectResult{}, nil
}
func (m *mockResourcesClient) ExecResize(context.Context, string, client.ExecResizeOptions) (client.ExecResizeResult, error) {
	return client.ExecResizeResult{}, nil
}
func (m *mockResourcesClient) NetworkList(ctx context.Context, options client.NetworkListOptions) (client.NetworkListResult, error) {
	if m.networkListFn != nil {
		return m.networkListFn(ctx, options)
	}
	return client.NetworkListResult{}, nil
}
func (m *mockResourcesClient) NetworkInspect(ctx context.Context, networkID string, options client.NetworkInspectOptions) (client.NetworkInspectResult, error) {
	if m.networkInspectFn != nil {
		return m.networkInspectFn(ctx, networkID, options)
	}
	return client.NetworkInspectResult{}, nil
}
func (m *mockResourcesClient) VolumeList(ctx context.Context, options client.VolumeListOptions) (client.VolumeListResult, error) {
	if m.volumeListFn != nil {
		return m.volumeListFn(ctx, options)
	}
	return client.VolumeListResult{}, nil
}
func (m *mockResourcesClient) VolumeInspect(ctx context.Context, volumeID string, options client.VolumeInspectOptions) (client.VolumeInspectResult, error) {
	if m.volumeInspectFn != nil {
		return m.volumeInspectFn(ctx, volumeID, options)
	}
	return client.VolumeInspectResult{}, nil
}
func (m *mockResourcesClient) ImageList(context.Context, client.ImageListOptions) (client.ImageListResult, error) {
	return client.ImageListResult{}, nil
}
func (m *mockResourcesClient) ImagePull(context.Context, string, client.ImagePullOptions) (client.ImagePullResponse, error) {
	return nil, nil
}
func (m *mockResourcesClient) ImageRemove(context.Context, string, client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
	return client.ImageRemoveResult{}, nil
}
func (m *mockResourcesClient) ImageBuild(context.Context, io.Reader, client.ImageBuildOptions) (client.ImageBuildResult, error) {
	return client.ImageBuildResult{}, nil
}
func (m *mockResourcesClient) ImageHistory(context.Context, string, ...client.ImageHistoryOption) (client.ImageHistoryResult, error) {
	return client.ImageHistoryResult{}, nil
}

func TestInspectContainerResources(t *testing.T) {
	t.Run("reads host config limits", func(t *testing.T) {
		cli := &mockResourcesClient{
			inspectContainerFn: func(_ context.Context, id string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
				if id != "c1" {
					t.Fatalf("unexpected containerID %q", id)
				}
				return client.ContainerInspectResult{
					Container: container.InspectResponse{
						HostConfig: &container.HostConfig{
							Resources: container.Resources{
								NanoCPUs:   1_500_000_000,
								Memory:     512 * bytesPerMiB,
								MemorySwap: 1024 * bytesPerMiB,
								CPUShares:  512,
							},
						},
					},
				}, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
		got, err := mgr.InspectContainerResources(context.Background(), "", "c1")
		if err != nil {
			t.Fatalf("InspectContainerResources error: %v", err)
		}
		want := ContainerLimits{
			CPUs:         1.5,
			MemoryMB:     512,
			MemorySwapMB: 1024,
			CPUShares:    512,
		}
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	})

	t.Run("preserves unlimited swap -1 and nil HostConfig", func(t *testing.T) {
		cli := &mockResourcesClient{
			inspectContainerFn: func(_ context.Context, id string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
				if id == "nilhc" {
					return client.ContainerInspectResult{}, nil
				}
				return client.ContainerInspectResult{
					Container: container.InspectResponse{
						HostConfig: &container.HostConfig{
							Resources: container.Resources{
								Memory:     256 * bytesPerMiB,
								MemorySwap: -1,
							},
						},
					},
				}, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})

		got, err := mgr.InspectContainerResources(context.Background(), "local", "unlimited")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.MemorySwapMB != -1 || got.MemoryMB != 256 {
			t.Fatalf("got %+v, want MemoryMB=256 MemorySwapMB=-1", got)
		}

		gotNil, err := mgr.InspectContainerResources(context.Background(), "local", "nilhc")
		if err != nil {
			t.Fatalf("unexpected error for nil HostConfig: %v", err)
		}
		if gotNil != (ContainerLimits{}) {
			t.Fatalf("got %+v, want zero ContainerLimits", gotNil)
		}
	})

	t.Run("returns inspect or host errors", func(t *testing.T) {
		cli := &mockResourcesClient{
			inspectContainerFn: func(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
				return client.ContainerInspectResult{}, errors.New("boom")
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
		if _, err := mgr.InspectContainerResources(context.Background(), "local", "c1"); err == nil {
			t.Fatal("expected inspect error")
		}
		if _, err := mgr.InspectContainerResources(context.Background(), "missing-host", "c1"); err == nil {
			t.Fatal("expected unknown host error")
		}
	})
}

func TestUpdateContainerResources(t *testing.T) {
	t.Run("read-only mode blocks update", func(t *testing.T) {
		called := false
		cli := &mockResourcesClient{
			updateContainerFn: func(context.Context, string, client.ContainerUpdateOptions) (client.ContainerUpdateResult, error) {
				called = true
				return client.ContainerUpdateResult{}, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{ReadOnly: true})
		err := mgr.UpdateContainerResources(context.Background(), "local", "c1", ContainerLimits{CPUs: 1})
		if !errors.Is(err, ErrReadOnly) {
			t.Fatalf("got err %v, want ErrReadOnly", err)
		}
		if called {
			t.Fatal("ContainerUpdate should not be called in read-only mode")
		}
	})

	t.Run("validation rejects invalid limits", func(t *testing.T) {
		cli := &mockResourcesClient{
			updateContainerFn: func(context.Context, string, client.ContainerUpdateOptions) (client.ContainerUpdateResult, error) {
				t.Fatal("ContainerUpdate should not be called on invalid input")
				return client.ContainerUpdateResult{}, nil
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})

		invalidCases := []struct {
			name   string
			limits ContainerLimits
		}{
			{name: "negative cpus", limits: ContainerLimits{CPUs: -0.5}},
			{name: "nan cpus", limits: ContainerLimits{CPUs: math.NaN()}},
			{name: "inf cpus", limits: ContainerLimits{CPUs: math.Inf(1)}},
			{name: "memory below 6MB", limits: ContainerLimits{MemoryMB: 5}},
			{name: "negative memory", limits: ContainerLimits{MemoryMB: -10}},
			{name: "swap below -1", limits: ContainerLimits{MemorySwapMB: -2}},
			{name: "swap less than memory", limits: ContainerLimits{MemoryMB: 256, MemorySwapMB: 128}},
			{name: "cpu shares 1", limits: ContainerLimits{CPUShares: 1}},
			{name: "cpu shares above max", limits: ContainerLimits{CPUShares: 262145}},
			{name: "negative cpu shares", limits: ContainerLimits{CPUShares: -1}},
		}
		for _, tc := range invalidCases {
			if err := mgr.UpdateContainerResources(context.Background(), "local", "c1", tc.limits); err == nil {
				t.Errorf("%s: expected validation error, got nil", tc.name)
			}
		}
	})

	t.Run("maps limits and swap semantics to container.Resources", func(t *testing.T) {
		cases := []struct {
			name     string
			limits   ContainerLimits
			wantSwap int64
		}{
			{
				name:     "memory with zero swap defaults swap to -1",
				limits:   ContainerLimits{CPUs: 1.25, MemoryMB: 256, MemorySwapMB: 0, CPUShares: 1024},
				wantSwap: -1,
			},
			{
				name:     "explicit -1 swap",
				limits:   ContainerLimits{CPUs: 0.5, MemoryMB: 6, MemorySwapMB: -1, CPUShares: 2},
				wantSwap: -1,
			},
			{
				name:     "explicit positive swap",
				limits:   ContainerLimits{CPUs: 2.0, MemoryMB: 512, MemorySwapMB: 1024, CPUShares: 262144},
				wantSwap: 1024 * bytesPerMiB,
			},
			{
				name:     "zero memory and zero swap",
				limits:   ContainerLimits{CPUs: 1.0, MemoryMB: 0, MemorySwapMB: 0, CPUShares: 0},
				wantSwap: 0,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var gotOpts client.ContainerUpdateOptions
				cli := &mockResourcesClient{
					updateContainerFn: func(_ context.Context, id string, opts client.ContainerUpdateOptions) (client.ContainerUpdateResult, error) {
						if id != "c1" {
							t.Fatalf("unexpected id %q", id)
						}
						gotOpts = opts
						return client.ContainerUpdateResult{}, nil
					},
				}
				mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
				if err := mgr.UpdateContainerResources(context.Background(), "", "c1", tc.limits); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if gotOpts.Resources == nil {
					t.Fatal("expected non-nil Resources")
				}
				wantNano := int64(math.Round(tc.limits.CPUs * 1e9))
				wantMem := tc.limits.MemoryMB * bytesPerMiB
				if gotOpts.Resources.NanoCPUs != wantNano {
					t.Errorf("NanoCPUs = %d, want %d", gotOpts.Resources.NanoCPUs, wantNano)
				}
				if gotOpts.Resources.Memory != wantMem {
					t.Errorf("Memory = %d, want %d", gotOpts.Resources.Memory, wantMem)
				}
				if gotOpts.Resources.MemorySwap != tc.wantSwap {
					t.Errorf("MemorySwap = %d, want %d", gotOpts.Resources.MemorySwap, tc.wantSwap)
				}
				if gotOpts.Resources.CPUShares != tc.limits.CPUShares {
					t.Errorf("CPUShares = %d, want %d", gotOpts.Resources.CPUShares, tc.limits.CPUShares)
				}
			})
		}
	})

	t.Run("propagates ContainerUpdate error", func(t *testing.T) {
		cli := &mockResourcesClient{
			updateContainerFn: func(context.Context, string, client.ContainerUpdateOptions) (client.ContainerUpdateResult, error) {
				return client.ContainerUpdateResult{}, errors.New("daemon rejected")
			},
		}
		mgr := NewManagerWithHosts(cli, nil, nil, ManagerOptions{})
		if err := mgr.UpdateContainerResources(context.Background(), "local", "c1", ContainerLimits{CPUs: 1}); err == nil {
			t.Fatal("expected error from ContainerUpdate")
		}
	})
}

func TestListAndInspectNetworks(t *testing.T) {
	localCli := &mockResourcesClient{
		networkListFn: func(context.Context, client.NetworkListOptions) (client.NetworkListResult, error) {
			return client.NetworkListResult{
				Items: []network.Summary{
					{
						Network: network.Network{
							ID:         "net-2",
							Name:       "zeta",
							Driver:     "bridge",
							Scope:      "local",
							Internal:   true,
							Attachable: false,
							IPAM: network.IPAM{
								Config: []network.IPAMConfig{
									{
										Subnet:  netip.MustParsePrefix("172.18.0.0/16"),
										Gateway: netip.MustParseAddr("172.18.0.1"),
									},
								},
							},
						},
					},
					{
						Network: network.Network{
							ID:     "net-1",
							Name:   "alpha",
							Driver: "bridge",
							Scope:  "local",
						},
					},
				},
			}, nil
		},
		networkInspectFn: func(_ context.Context, id string, _ client.NetworkInspectOptions) (client.NetworkInspectResult, error) {
			if id != "net-2" {
				return client.NetworkInspectResult{}, errors.New("not found")
			}
			mac, _ := net.ParseMAC("02:42:ac:12:00:02")
			return client.NetworkInspectResult{
				Network: network.Inspect{
					Network: network.Network{
						ID:         "net-2",
						Name:       "zeta",
						Driver:     "bridge",
						Scope:      "local",
						Internal:   true,
						Attachable: true,
						IPAM: network.IPAM{
							Config: []network.IPAMConfig{
								{
									Subnet:  netip.MustParsePrefix("172.18.0.0/16"),
									Gateway: netip.MustParseAddr("172.18.0.1"),
								},
							},
						},
					},
					Containers: map[string]network.EndpointResource{
						"cid-b": {
							Name:        "web",
							MacAddress:  network.HardwareAddr(mac),
							IPv4Address: netip.MustParsePrefix("172.18.0.2/16"),
							IPv6Address: netip.MustParsePrefix("fd00::2/64"),
						},
						"cid-a": {
							Name:        "api",
							IPv4Address: netip.MustParsePrefix("172.18.0.3/16"),
						},
					},
				},
			}, nil
		},
	}

	remoteErrCli := &mockResourcesClient{
		networkListFn: func(context.Context, client.NetworkListOptions) (client.NetworkListResult, error) {
			return client.NetworkListResult{}, errors.New("unreachable")
		},
	}

	mgr := NewManagerWithHosts(
		localCli,
		func(name string) (ManagementClient, bool) {
			if name == "remote-bad" {
				return remoteErrCli, true
			}
			return nil, false
		},
		func() []string { return []string{"remote-bad"} },
		ManagerOptions{},
	)

	nets, err := mgr.ListNetworks(context.Background())
	if err == nil {
		t.Fatal("expected partial error from remote-bad")
	}
	if len(nets) != 2 {
		t.Fatalf("got %d networks, want 2", len(nets))
	}
	if nets[0].Name != "alpha" || nets[1].Name != "zeta" {
		t.Fatalf("unexpected network sort order: %+v", nets)
	}
	if !reflect.DeepEqual(nets[1].Subnets, []string{"172.18.0.0/16"}) {
		t.Errorf("Subnets = %v", nets[1].Subnets)
	}
	if !reflect.DeepEqual(nets[1].Gateways, []string{"172.18.0.1"}) {
		t.Errorf("Gateways = %v", nets[1].Gateways)
	}

	inspected, err := mgr.InspectNetwork(context.Background(), "", "net-2")
	if err != nil {
		t.Fatalf("InspectNetwork error: %v", err)
	}
	if inspected.Host != "local" || !inspected.Internal || !inspected.Attachable {
		t.Fatalf("unexpected inspected network: %+v", inspected)
	}
	if len(inspected.Containers) != 2 {
		t.Fatalf("got %d containers, want 2", len(inspected.Containers))
	}
	if inspected.Containers[0].Name != "api" || inspected.Containers[1].Name != "web" {
		t.Fatalf("containers not sorted by name: %+v", inspected.Containers)
	}
	if inspected.Containers[1].MacAddress != "02:42:ac:12:00:02" ||
		inspected.Containers[1].IPv4Address != "172.18.0.2/16" ||
		inspected.Containers[1].IPv6Address != "fd00::2/64" {
		t.Fatalf("unexpected endpoint fields: %+v", inspected.Containers[1])
	}

	if _, err := mgr.InspectNetwork(context.Background(), "unknown", "net-2"); err == nil {
		t.Fatal("expected unknown host error")
	}
}

func TestListAndInspectVolumes(t *testing.T) {
	localCli := &mockResourcesClient{
		volumeListFn: func(context.Context, client.VolumeListOptions) (client.VolumeListResult, error) {
			return client.VolumeListResult{
				Items: []volume.Volume{
					{
						Name:       "vol-b",
						Driver:     "local",
						Scope:      "local",
						Mountpoint: "/var/lib/docker/volumes/vol-b/_data",
						CreatedAt:  "2026-01-01T00:00:00Z",
						Labels:     map[string]string{"env": "prod"},
						Options:    map[string]string{"type": "tmpfs"},
						UsageData:  &volume.UsageData{Size: 4096, RefCount: 2},
					},
					{
						Name:   "vol-a",
						Driver: "local",
						Scope:  "local",
					},
				},
			}, nil
		},
		volumeInspectFn: func(_ context.Context, name string, _ client.VolumeInspectOptions) (client.VolumeInspectResult, error) {
			if name != "vol-b" {
				return client.VolumeInspectResult{}, errors.New("not found")
			}
			return client.VolumeInspectResult{
				Volume: volume.Volume{
					Name:       "vol-b",
					Driver:     "local",
					Scope:      "local",
					Mountpoint: "/var/lib/docker/volumes/vol-b/_data",
					CreatedAt:  "2026-01-01T00:00:00Z",
					Labels:     map[string]string{"env": "prod"},
					Options:    map[string]string{"type": "tmpfs"},
					UsageData:  &volume.UsageData{Size: 4096, RefCount: 2},
				},
			}, nil
		},
	}

	remoteCli := &mockResourcesClient{
		volumeListFn: func(context.Context, client.VolumeListOptions) (client.VolumeListResult, error) {
			return client.VolumeListResult{}, errors.New("timeout")
		},
	}

	mgr := NewManagerWithHosts(
		localCli,
		func(name string) (ManagementClient, bool) {
			if name == "remote" {
				return remoteCli, true
			}
			return nil, false
		},
		func() []string { return []string{"remote"} },
		ManagerOptions{},
	)

	vols, err := mgr.ListVolumes(context.Background())
	if err == nil {
		t.Fatal("expected partial error from remote")
	}
	if len(vols) != 2 {
		t.Fatalf("got %d volumes, want 2", len(vols))
	}
	if vols[0].Name != "vol-a" || vols[1].Name != "vol-b" {
		t.Fatalf("unexpected volume sort order: %+v", vols)
	}
	if vols[0].SizeBytes != -1 || vols[0].RefCount != -1 {
		t.Errorf("expected -1/-1 when UsageData is nil, got %d/%d", vols[0].SizeBytes, vols[0].RefCount)
	}
	if vols[1].SizeBytes != 4096 || vols[1].RefCount != 2 {
		t.Errorf("got size=%d ref=%d, want 4096/2", vols[1].SizeBytes, vols[1].RefCount)
	}

	inspected, err := mgr.InspectVolume(context.Background(), "", "vol-b")
	if err != nil {
		t.Fatalf("InspectVolume error: %v", err)
	}
	if inspected.Host != "local" || inspected.Labels["env"] != "prod" || inspected.Options["type"] != "tmpfs" {
		t.Fatalf("unexpected inspected volume: %+v", inspected)
	}
	if _, err := mgr.InspectVolume(context.Background(), "local", "missing"); err == nil {
		t.Fatal("expected inspect error for missing volume")
	}
	if err := validateContainerLimits(ContainerLimits{MemoryMB: 1 << 50}); err == nil {
		t.Fatal("expected overflow memory limit to be rejected")
	}
}
