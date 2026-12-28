//go:build windows && (amd64 || arm64)

package platform

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/sagernet/sing/common/winiphlpapi"
)

const hushName = "PangeaVPN Hush Old Connections"

func tcpRow(local, remote string, pid int) winiphlpapi.MibTcpRowOwnerPid {
	word := func(addr netip.Addr) uint32 {
		b := addr.As4()
		return *(*uint32)(unsafe.Pointer(&b))
	}
	port := func(p uint16) uint32 {
		b := [4]byte{byte(p >> 8), byte(p)}
		return *(*uint32)(unsafe.Pointer(&b))
	}
	from, to := netip.MustParseAddrPort(local), netip.MustParseAddrPort(remote)
	return winiphlpapi.MibTcpRowOwnerPid{
		DwState: 5, DwOwningPid: uint32(pid),
		DwLocalAddr: word(from.Addr()), DwLocalPort: port(from.Port()),
		DwRemoteAddr: word(to.Addr()), DwRemotePort: port(to.Port()),
	}
}

func rowName(row winiphlpapi.MibTcpRowOwnerPid) string {
	return netip.AddrPortFrom(winiphlpapi.DwordToAddr(row.DwRemoteAddr), winiphlpapi.DwordToPort(row.DwRemotePort)).String()
}

const otherPID = 1 // never this test's own

func TestWindowsLockEndsOldConnections(t *testing.T) {
	const card, tunnel, tailnet = "192.168.1.5:50000", "10.9.0.2:50000", "100.101.1.1:50000"
	for _, c := range []struct {
		name          string
		local, remote string
		pid           int
		allowLAN      bool
		ends          bool
	}{
		{"a website", card, "198.51.100.9:443", otherPID, false, true},
		{"a website, LAN allowed", card, "198.51.100.9:443", otherPID, true, true},
		{"the VPN server", card, "203.0.113.7:443", otherPID, false, false},
		{"the daemon's own", card, "198.51.100.9:443", os.Getpid(), false, false},
		{"an excluded range", card, "192.0.2.77:443", otherPID, false, false},
		{"inside the tunnel", tunnel, "198.51.100.9:443", otherPID, false, false},
		{"to a tailnet device", tailnet, "100.88.7.6:22", otherPID, false, false},
		{"loopback", "127.0.0.1:50000", "127.0.0.1:80", otherPID, false, false},
		{"to its own address", card, "192.168.1.5:80", otherPID, false, false},
		{"the LAN", card, "192.168.1.20:445", otherPID, false, true},
		{"the LAN, allowed", card, "192.168.1.20:445", otherPID, true, false},
		{"the router's DNS, LAN allowed", card, "192.168.1.1:53", otherPID, true, true},
		{"the router's DNS over TLS, LAN allowed", card, "192.168.1.1:853", otherPID, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newWindowsSplitHarness(t)
			h.tailscale = 0x7001
			h.addresses = map[netip.Addr]uint64{
				netip.MustParseAddr("192.168.1.5"): 0x1001, netip.MustParseAddr("10.9.0.2"): 0x5001,
				netip.MustParseAddr("100.101.1.1"): 0x7001, netip.MustParseAddr("127.0.0.1"): 0x1,
			}
			h.ks.tunnelLUID = 0x5001
			h.ks.split = splitPermits{CIDRs: []string{"192.0.2.0/24"}}
			h.conns = []winiphlpapi.MibTcpRowOwnerPid{tcpRow(c.local, c.remote, c.pid)}
			h.arm([]string{"203.0.113.7"}, c.allowLAN)
			if ended := len(h.ended) == 1; ended != c.ends {
				t.Errorf("ended: %v, want %v", ended, c.ends)
			}
		})
	}
}

// Closing a connection makes Windows send a reset, so the hush must be in from before the first
// goes until after the last, and not a moment longer: it stops the VPN's own TCP too.
func TestWindowsLockHushesTheOldConnectionsItEnds(t *testing.T) {
	h := newWindowsSplitHarness(t)
	h.conns = []winiphlpapi.MibTcpRowOwnerPid{
		tcpRow("192.168.1.5:50000", "198.51.100.9:443", otherPID), tcpRow("192.168.1.5:50001", "198.51.100.10:443", otherPID),
	}
	h.onEnd = func() {
		if h.bfe.inTxn || h.bfe.byKey(pangeaBlockAllOutboundV4FilterKey) == nil {
			t.Error("a connection was ended before the lock was in: its program can open another")
		}
		hush := h.bfe.named(hushName)
		if len(hush) != 1 || hush[0].layer != cFWPM_LAYER_OUTBOUND_TRANSPORT_V4 || hush[0].action != cFWP_ACTION_BLOCK ||
			!isEphemeralFilter(&wtFwpmFilter0{flags: hush[0].flags}) {
			t.Errorf("no filter keeps the reset in: %+v", hush)
		}
	}
	gone := func(when string) {
		t.Helper()
		if n := len(h.bfe.named(hushName)); n != 0 {
			t.Errorf("%s: permitted TCP is still stopped", when)
		}
	}
	h.arm([]string{"203.0.113.7"}, false)
	if got := []string{rowName(h.ended[0]), rowName(h.ended[1])}; !slices.Equal(got, []string{"198.51.100.9:443", "198.51.100.10:443"}) {
		t.Errorf("ended %v", got)
	}
	gone("armed")

	h.arm([]string{"203.0.113.8"}, false) // the lock was on: nothing got past it since
	if len(h.ended) != 2 {
		t.Errorf("a re-arm of a whole lock ended %d more", len(h.ended)-2)
	}

	for name, fail := range map[string]func(){
		"no list of connections": func() { h.connsErr = errors.New("no table") },
		"no list of addresses":   func() { h.connsErr, h.addressesErr = nil, errors.New("no table") },
	} {
		fail()
		h.warnings = nil
		if err := h.ks.rebuild([]string{"203.0.113.7"}, false, false); err != nil {
			t.Fatal(err)
		}
		gone(name)
		if len(h.ended) != 2 || !slices.ContainsFunc(h.warnings, func(w string) bool { return strings.Contains(w, "stay open") }) {
			t.Errorf("%s: %d ended, warnings %q", name, len(h.ended), h.warnings)
		}
	}

	// Without the hush every connection ended would send the very packet this is about.
	h.connsErr, h.addressesErr = nil, nil
	h.bfe.failAdd = func(name string) bool { return name == hushName }
	if err := h.ks.rebuild([]string{"203.0.113.7"}, false, false); err != nil {
		t.Fatal(err)
	}
	if len(h.ended) != 2 || !h.ks.Active() {
		t.Errorf("no hush: %d ended, lock on: %v", len(h.ended), h.ks.Active())
	}
}

// Windows must take the row as it is and cut the connection off for real.
func TestLiveWFPEndsAConnection(t *testing.T) {
	requireLive(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	rows, err := winiphlpapi.GetExtendedTcpTable()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(rows, func(r winiphlpapi.MibTcpRowOwnerPid) bool {
		return rowName(r) == ln.Addr().String() && int(r.DwOwningPid) == os.Getpid()
	})
	if i < 0 {
		t.Fatal("the connection is not in Windows' list")
	}
	if err := deleteTCB(rows[i]); err != nil {
		t.Fatalf("SetTcpEntry: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, io.EOF) {
		t.Errorf("read: %v, want it cut off", err)
	}
	luids, err := unicastAddresses()
	if err != nil || luids[netip.MustParseAddr("127.0.0.1")] == 0 {
		t.Errorf("addresses: %v, %v", luids, err)
	}
}
