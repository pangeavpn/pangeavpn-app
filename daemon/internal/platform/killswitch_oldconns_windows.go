//go:build windows && (amd64 || arm64)

package platform

import (
	"fmt"
	"net/netip"
	"os"
	"slices"
	"unsafe"

	"github.com/sagernet/sing/common/winiphlpapi"
	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// Seams for tests, which must never close the real machine's connections.
var (
	tcpConnections   = winiphlpapi.GetExtendedTcpTable
	closeConnection  = deleteTCB
	addressesInUse   = unicastAddresses
	procSetTCPEntry  = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("SetTcpEntry")
	loopbackPrefixV4 = netip.MustParsePrefix("127.0.0.0/8")
)

// tcpStateDeleteTCB is MIB_TCP_STATE_DELETE_TCB.
const tcpStateDeleteTCB = 12

// deleteTCB makes Windows forget a connection; its program hears that it was cut off.
// MIB_TCPROW is the first five fields of this row.
func deleteTCB(row winiphlpapi.MibTcpRowOwnerPid) error {
	if err := procSetTCPEntry.Find(); err != nil {
		return err
	}
	row.DwState = tcpStateDeleteTCB
	if r, _, _ := procSetTCPEntry.Call(uintptr(unsafe.Pointer(&row))); r != 0 {
		return windows.Errno(r)
	}
	return nil
}

func unicastAddresses() (map[netip.Addr]uint64, error) {
	rows, err := winipcfg.GetUnicastIPAddressTable(windows.AF_INET)
	if err != nil {
		return nil, err
	}
	luids := make(map[netip.Addr]uint64, len(rows))
	for i := range rows {
		luids[rows[i].Address.Addr()] = uint64(rows[i].InterfaceLUID)
	}
	return luids, nil
}

// endOldConnections closes the IPv4 TCP connections from before the lock that it doesn't permit.
// The ALE layers stop what their programs send, but not the reset with which Windows itself gives
// one up, at any time later and from the real address. hush is the filter that keeps the resets of
// this very clean-up in; it goes when that is done, as it stops permitted TCP too. There is no such
// call for IPv6, so addQuietFilters holds those resets back for as long as the lock is on. ks.mu held.
func (ks *windowsKillSwitch) endOldConnections(hush uint64) {
	if hush == 0 {
		KillSwitchWarn("kill switch: connections from before the lock stay open, blocked")
		return
	}
	defer ks.retire([]uint64{hush})
	permitted, err := ks.permittedConnections()
	if err != nil {
		KillSwitchWarn("kill switch: connections from before the lock stay open, blocked: %v", err)
		return
	}
	rows, err := tcpConnections()
	if err != nil {
		KillSwitchWarn("kill switch: connections from before the lock stay open, blocked: %v", err)
		return
	}
	for _, row := range rows {
		if !permitted(row) {
			_ = closeConnection(row) // fails for one that has just ended by itself
		}
	}
}

// permittedConnections tells which connections the lock lets through, going by the permits that
// this arm put in. When in doubt it says yes: the lock itself still judges those. ks.mu held.
func (ks *windowsKillSwitch) permittedConnections() (func(winiphlpapi.MibTcpRowOwnerPid) bool, error) {
	luids, err := addressesInUse()
	if err != nil {
		return nil, fmt.Errorf("list addresses: %w", err)
	}
	var endpoints []netip.Addr
	for _, ip := range ks.lastEndpointIPs {
		if addr, err := netip.ParseAddr(ip); err == nil {
			endpoints = append(endpoints, addr)
		}
	}
	var ranges, lan []netip.Prefix
	for _, cidr := range ks.appliedSplit.CIDRs {
		if prefix, err := netip.ParsePrefix(cidr); err == nil {
			ranges = append(ranges, prefix)
		}
	}
	if ks.lastAllowLAN {
		for _, cidr := range LANAllowPrefixes {
			lan = append(lan, netip.MustParsePrefix(cidr))
		}
	}
	within := func(prefixes []netip.Prefix, addr netip.Addr) bool {
		return slices.ContainsFunc(prefixes, func(p netip.Prefix) bool { return p.Contains(addr) })
	}
	tailscale, self := tailscaleAdapter(), uint32(os.Getpid())
	return func(row winiphlpapi.MibTcpRowOwnerPid) bool {
		local, remote := winiphlpapi.DwordToAddr(row.DwLocalAddr), winiphlpapi.DwordToAddr(row.DwRemoteAddr)
		if _, own := luids[remote]; own || loopbackPrefixV4.Contains(local) || loopbackPrefixV4.Contains(remote) {
			return true
		}
		// The daemon's own: the tunnel's connection to its server, and those of the excluded apps.
		if row.DwOwningPid == self || slices.Contains(endpoints, remote) || within(ranges, remote) {
			return true
		}
		if luid := luids[local]; luid != 0 && (luid == ks.tunnelLUID || luid == tailscale) {
			return true
		}
		port := winiphlpapi.DwordToPort(row.DwRemotePort)
		return within(lan, remote) && port != dnsPort && port != dotPort
	}, nil
}
