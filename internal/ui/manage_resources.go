package ui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/b92c/gowatch/internal/audit"
	"github.com/b92c/gowatch/internal/docker"
	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const (
	resourcesTabNetworks = 0
	resourcesTabVolumes  = 1

	resourcesNetworksTitle = " Networks & Volumes [Networks] (Tab Switch | 1 Networks | 2 Volumes | R Refresh | Esc Close) "
	resourcesVolumesTitle  = " Networks & Volumes [Volumes] (Tab Switch | 1 Networks | 2 Volumes | R Refresh | Esc Close) "
)

func newResourcesModal(t Theme) (*tview.Flex, *tview.Table, *tview.TextView) {
	table := tview.NewTable().
		SetBorders(true).
		SetSelectable(true, false).
		SetFixed(1, 0)
	table.SetBorder(true).
		SetTitle(resourcesNetworksTitle).
		SetTitleAlign(tview.AlignCenter).
		SetBorderColor(t.Accent)

	detail := tview.NewTextView().
		SetDynamicColors(true).
		SetScrollable(true)
	detail.SetBorder(true).
		SetTitle(" Details ").
		SetTitleAlign(tview.AlignLeft).
		SetBorderColor(t.Border)

	flex := tview.NewFlex().
		SetDirection(tview.FlexRow).
		AddItem(table, 0, 2, true).
		AddItem(detail, 0, 1, false)

	return flex, table, detail
}

func (d *Dashboard) wireResourcesModalEvents() {
	if d.resourcesTable == nil {
		return
	}
	d.resourcesTable.SetSelectionChangedFunc(func(row, _ int) {
		if !d.showingResourcesModal {
			return
		}
		d.updateResourcesDetail(row)
	})
}

func (d *Dashboard) toggleResourcesModal() {
	if d.showingResourcesModal {
		d.closeAllManagementModals()
		d.pages.SwitchToPage("dashboard")
		d.app.SetFocus(d.mainPanel())
		audit.Global().RecordAction("toggle_resources_modal", "open=false")
		return
	}
	d.closeAllManagementModals()
	d.showingAlertsModal = false
	d.showingTracesModal = false
	d.showingResourcesModal = true
	d.pages.SwitchToPage(resourcesModalPage)
	d.app.SetFocus(d.resourcesTable)
	d.renderResourcesModal()
	d.refreshResourcesModal()
	audit.Global().RecordAction("toggle_resources_modal", "open=true")
}

func (d *Dashboard) refreshResourcesModal() {
	if d.manager == nil {
		d.showStatusError("Management unavailable (no Docker manager configured)")
		return
	}
	mgr := d.manager
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		networks, netErr := mgr.ListNetworks(ctx)
		volumes, volErr := mgr.ListVolumes(ctx)

		d.queueUI(func() {
			if netErr != nil {
				if len(networks) > 0 {
					d.showStatusError("Partial host failure (showing available hosts): " + netErr.Error())
				} else {
					d.showStatusError(fmt.Sprintf("Failed to list networks: %v", netErr))
				}
			}
			if netErr == nil || len(networks) > 0 {
				d.managedNetworks = networks
			}
			if volErr != nil {
				if len(volumes) > 0 {
					d.showStatusError("Partial host failure (showing available hosts): " + volErr.Error())
				} else {
					d.showStatusError(fmt.Sprintf("Failed to list volumes: %v", volErr))
				}
			}
			if volErr == nil || len(volumes) > 0 {
				d.managedVolumes = volumes
			}
			if d.showingResourcesModal {
				d.renderResourcesModal()
			}
		})
	}()
}

func (d *Dashboard) renderResourcesModal() {
	if d.resourcesTable == nil || d.resourcesDetail == nil {
		return
	}

	prevRow, _ := d.resourcesTable.GetSelection()
	d.resourcesTable.Clear()

	var headers []string
	var rowCount int
	if d.resourcesTab == resourcesTabVolumes {
		d.resourcesTable.SetTitle(resourcesVolumesTitle)
		headers = []string{"Host", "Name", "Driver", "Scope", "Size", "Mountpoint"}
		rowCount = len(d.managedVolumes)
	} else {
		d.resourcesTab = resourcesTabNetworks
		d.resourcesTable.SetTitle(resourcesNetworksTitle)
		headers = []string{"Host", "Name", "Driver", "Scope", "Subnets", "Flags"}
		rowCount = len(d.managedNetworks)
	}

	for col, h := range headers {
		cell := tview.NewTableCell(h).
			SetTextColor(d.theme.Accent).
			SetSelectable(false).
			SetAttributes(tcell.AttrBold)
		d.resourcesTable.SetCell(0, col, cell)
	}

	if rowCount == 0 {
		emptyMsg := "No networks found"
		if d.resourcesTab == resourcesTabVolumes {
			emptyMsg = "No volumes found"
		}
		d.resourcesTable.SetCell(1, 0, tview.NewTableCell(emptyMsg).
			SetTextColor(d.theme.Muted).
			SetSelectable(false))
		d.resourcesDetail.SetText(d.theme.Tag(d.theme.Muted) + emptyMsg + "[-]")
		return
	}

	if d.resourcesTab == resourcesTabVolumes {
		for i, v := range d.managedVolumes {
			row := i + 1
			host := v.Host
			if host == "" {
				host = "local"
			}
			mp := v.Mountpoint
			if mp == "" {
				mp = "-"
			}
			vals := []string{
				host,
				v.Name,
				v.Driver,
				v.Scope,
				formatSignedBytes(v.SizeBytes),
				mp,
			}
			for col, val := range vals {
				color := d.theme.Text
				if col == 0 {
					color = d.theme.Muted
				} else if col == 1 {
					color = d.theme.Info
				}
				d.resourcesTable.SetCell(row, col, tview.NewTableCell(val).SetTextColor(color))
			}
		}
	} else {
		for i, n := range d.managedNetworks {
			row := i + 1
			host := n.Host
			if host == "" {
				host = "local"
			}
			subnets := strings.Join(n.Subnets, ", ")
			if subnets == "" {
				subnets = "-"
			}
			vals := []string{
				host,
				n.Name,
				n.Driver,
				n.Scope,
				subnets,
				formatNetworkFlags(n),
			}
			for col, val := range vals {
				color := d.theme.Text
				if col == 0 {
					color = d.theme.Muted
				} else if col == 1 {
					color = d.theme.Info
				}
				d.resourcesTable.SetCell(row, col, tview.NewTableCell(val).SetTextColor(color))
			}
		}
	}

	targetRow := 1
	if prevRow >= 1 && prevRow <= rowCount {
		targetRow = prevRow
	}
	d.resourcesTable.Select(targetRow, 0)
	d.updateResourcesDetail(targetRow)
}

func (d *Dashboard) updateResourcesDetail(row int) {
	if d.resourcesDetail == nil {
		return
	}
	idx := row - 1

	if d.resourcesTab == resourcesTabVolumes {
		if idx < 0 || idx >= len(d.managedVolumes) {
			d.resourcesDetail.SetText(d.theme.Tag(d.theme.Muted) + "No volume selected.[-]")
			return
		}
		vol := d.managedVolumes[idx]
		d.resourcesDetail.SetText(formatVolumeDetail(d.theme, vol))
		if d.manager == nil {
			return
		}
		mgr := d.manager
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			inspected, err := mgr.InspectVolume(ctx, vol.Host, vol.Name)
			if err != nil {
				return
			}
			d.queueUI(func() {
				if !d.showingResourcesModal || d.resourcesTab != resourcesTabVolumes {
					return
				}
				curRow, _ := d.resourcesTable.GetSelection()
				curIdx := curRow - 1
				if curIdx < 0 || curIdx >= len(d.managedVolumes) {
					return
				}
				cur := d.managedVolumes[curIdx]
				if cur.Host == vol.Host && cur.Name == vol.Name {
					d.resourcesDetail.SetText(formatVolumeDetail(d.theme, inspected))
				}
			})
		}()
		return
	}

	if idx < 0 || idx >= len(d.managedNetworks) {
		d.resourcesDetail.SetText(d.theme.Tag(d.theme.Muted) + "No network selected.[-]")
		return
	}
	net := d.managedNetworks[idx]
	d.resourcesDetail.SetText(formatNetworkDetail(d.theme, net))
	if d.manager == nil {
		return
	}
	mgr := d.manager
	netKey := net.ID
	if netKey == "" {
		netKey = net.Name
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		inspected, err := mgr.InspectNetwork(ctx, net.Host, netKey)
		if err != nil {
			return
		}
		d.queueUI(func() {
			if !d.showingResourcesModal || d.resourcesTab != resourcesTabNetworks {
				return
			}
			curRow, _ := d.resourcesTable.GetSelection()
			curIdx := curRow - 1
			if curIdx < 0 || curIdx >= len(d.managedNetworks) {
				return
			}
			cur := d.managedNetworks[curIdx]
			if cur.Host == net.Host && cur.ID == net.ID && cur.Name == net.Name {
				d.resourcesDetail.SetText(formatNetworkDetail(d.theme, inspected))
			}
		})
	}()
}

func (d *Dashboard) handleResourcesModalInput(event *tcell.EventKey) *tcell.EventKey {
	if event.Key() == tcell.KeyEscape {
		d.toggleResourcesModal()
		return nil
	}
	if _, native := scrollKeys[event.Key()]; native {
		return event
	}
	if event.Key() == tcell.KeyTab {
		d.resourcesTab = 1 - d.resourcesTab
		d.renderResourcesModal()
		return nil
	}
	if event.Key() == tcell.KeyRune {
		switch event.Rune() {
		case '?':
			d.openHelp()
			return nil
		case '1':
			d.resourcesTab = resourcesTabNetworks
			d.renderResourcesModal()
			return nil
		case '2':
			d.resourcesTab = resourcesTabVolumes
			d.renderResourcesModal()
			return nil
		case 'r', 'R':
			d.refreshResourcesModal()
			return nil
		}
	}
	if action, ok := d.keymap.Lookup(event); ok {
		switch action {
		case ActionToggleResources, ActionClearFilter:
			d.toggleResourcesModal()
			return nil
		case ActionHelp:
			d.openHelp()
			return nil
		}
	}
	return event
}

func formatNetworkFlags(n docker.NetworkInfo) string {
	var flags []string
	if n.Internal {
		flags = append(flags, "internal")
	}
	if n.Attachable {
		flags = append(flags, "attachable")
	}
	if len(flags) == 0 {
		return "-"
	}
	return strings.Join(flags, ", ")
}

func formatNetworkDetail(t Theme, net docker.NetworkInfo) string {
	accent, muted, text := t.Tag(t.Accent), t.Tag(t.Muted), t.Tag(t.Text)
	info := t.Tag(t.Info)

	subnets := strings.Join(net.Subnets, ", ")
	if subnets == "" {
		subnets = "-"
	}
	gateways := strings.Join(net.Gateways, ", ")
	if gateways == "" {
		gateways = "-"
	}
	host := net.Host
	if host == "" {
		host = "local"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%sNetwork:[-] %s%s[-]  %s(%s)[-]\n", accent, info, tview.Escape(net.Name), muted, tview.Escape(host))
	fmt.Fprintf(&b, "%sID:[-] %s%s[-]  %sDriver:[-] %s%s[-]  %sScope:[-] %s%s[-]\n",
		muted, text, tview.Escape(net.ID),
		muted, text, tview.Escape(net.Driver),
		muted, text, tview.Escape(net.Scope))
	fmt.Fprintf(&b, "%sSubnets:[-] %s%s[-]  %sGateways:[-] %s%s[-]\n",
		muted, text, tview.Escape(subnets),
		muted, text, tview.Escape(gateways))
	fmt.Fprintf(&b, "%sInternal:[-] %s%t[-]  %sAttachable:[-] %s%t[-]\n",
		muted, text, net.Internal,
		muted, text, net.Attachable)
	fmt.Fprintf(&b, "%sConnected Containers (%d):[-]\n", accent, len(net.Containers))
	if len(net.Containers) == 0 {
		fmt.Fprintf(&b, "  %snone[-]\n", muted)
		return b.String()
	}
	for _, c := range net.Containers {
		name := c.Name
		if name == "" {
			name = c.ID
		}
		ipv4 := c.IPv4Address
		if ipv4 == "" {
			ipv4 = "-"
		}
		ipv6 := c.IPv6Address
		if ipv6 == "" {
			ipv6 = "-"
		}
		mac := c.MacAddress
		if mac == "" {
			mac = "-"
		}
		fmt.Fprintf(&b, "  • %s%s[-]  %sIPv4:[-] %s%s[-]  %sIPv6:[-] %s%s[-]  %sMAC:[-] %s%s[-]\n",
			info, tview.Escape(name),
			muted, text, tview.Escape(ipv4),
			muted, text, tview.Escape(ipv6),
			muted, text, tview.Escape(mac))
	}
	return b.String()
}

func formatVolumeDetail(t Theme, vol docker.VolumeInfo) string {
	accent, muted, text := t.Tag(t.Accent), t.Tag(t.Muted), t.Tag(t.Text)
	info := t.Tag(t.Info)

	host := vol.Host
	if host == "" {
		host = "local"
	}
	mp := vol.Mountpoint
	if mp == "" {
		mp = "-"
	}
	created := vol.CreatedAt
	if created == "" {
		created = "-"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "%sVolume:[-] %s%s[-]  %s(%s)[-]\n", accent, info, tview.Escape(vol.Name), muted, tview.Escape(host))
	fmt.Fprintf(&b, "%sDriver:[-] %s%s[-]  %sScope:[-] %s%s[-]  %sSize:[-] %s%s[-]  %sRefCount:[-] %s%d[-]\n",
		muted, text, tview.Escape(vol.Driver),
		muted, text, tview.Escape(vol.Scope),
		muted, text, tview.Escape(formatSignedBytes(vol.SizeBytes)),
		muted, text, vol.RefCount)
	fmt.Fprintf(&b, "%sMountpoint:[-] %s%s[-]\n", muted, text, tview.Escape(mp))
	fmt.Fprintf(&b, "%sCreated:[-] %s%s[-]\n", muted, text, tview.Escape(created))
	fmt.Fprintf(&b, "%sLabels:[-] %s%s[-]\n", muted, text, tview.Escape(formatSortedMap(vol.Labels)))
	fmt.Fprintf(&b, "%sOptions:[-] %s%s[-]\n", muted, text, tview.Escape(formatSortedMap(vol.Options)))
	return b.String()
}

func formatSortedMap(m map[string]string) string {
	if len(m) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, m[k]))
	}
	return strings.Join(parts, ", ")
}
