//go:build windows && (amd64 || arm64)

package platform

import (
	"context"
	"encoding/binary"
	"net"
	"net/netip"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// The real BFE must let tailnet and private destinations into an adapter with Tailscale's GUID and
// nothing else, though it holds the best default route, as under a Tailscale exit node. Without a
// tunnel, nothing at all.
func TestLiveWFPTailscaleAdapterCarriesOnlyTheTailnet(t *testing.T) {
	if os.Getenv("PANGEA_LIVE_LOCK") != "1" {
		t.Skip("set PANGEA_LIVE_LOCK=1 on a disposable admin machine")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs admin")
	}
	if TailscaleLUID() != 0 {
		t.Skip("Tailscale itself is running here")
	}
	isolateStateDir(t)
	dev, err := tun.CreateTUNWithRequestedGUID("Tailscale", &tailscaleAdapterGUID, 1280)
	if err != nil {
		t.Fatalf("create the adapter (is wintun.dll in System32?): %v", err)
	}
	t.Cleanup(func() { _ = dev.Close() })
	luid := winipcfg.LUID(TailscaleLUID())
	if luid == 0 {
		t.Fatal("an adapter with Tailscale's GUID was not found")
	}
	if err := luid.SetIPAddresses([]netip.Prefix{netip.MustParsePrefix("100.101.102.103/32"), netip.MustParsePrefix("fd7a:115c:a1e0::1/128")}); err != nil {
		t.Fatal(err)
	}
	for _, family := range []winipcfg.AddressFamily{windows.AF_INET, windows.AF_INET6} {
		row, err := luid.IPInterface(family)
		if err != nil {
			t.Fatal(err)
		}
		row.UseAutomaticMetric, row.Metric, row.DadTransmits = false, 0, 0
		if err := row.Set(); err != nil {
			t.Fatal(err)
		}
	}
	for _, route := range []netip.Prefix{netip.MustParsePrefix("0.0.0.0/1"), netip.MustParsePrefix("128.0.0.0/1"), netip.MustParsePrefix("::/1")} {
		nextHop := netip.IPv4Unspecified()
		if route.Addr().Is6() {
			nextHop = netip.IPv6Unspecified()
		}
		if err := luid.AddRoute(route, nextHop, 0); err != nil {
			t.Fatal(err)
		}
	}
	if err := luid.AddRoute(netip.MustParsePrefix("fd7a:115c:a1e0::/48"), netip.IPv6Unspecified(), 0); err != nil {
		t.Fatal(err)
	}
	// What reaches the adapter is the only proof: a send can succeed and still be dropped.
	seen := make(chan string, 256)
	go func() {
		bufs, sizes := [][]byte{make([]byte, 2048)}, make([]int, 1)
		for {
			if _, err := dev.Read(bufs, sizes, 0); err != nil {
				return
			}
			select {
			case seen <- udpDestination(bufs[0][:sizes[0]]):
			default:
			}
		}
	}()
	arrives := func(dst string, within time.Duration) bool {
		for len(seen) > 0 {
			<-seen
		}
		conn, err := net.Dial("udp", dst)
		if err != nil {
			return false
		}
		defer conn.Close()
		timeout := time.After(within)
		for {
			_, _ = conn.Write([]byte("x"))
			select {
			case got := <-seen:
				if got == dst {
					return true
				}
			case <-time.After(100 * time.Millisecond):
			case <-timeout:
				return false
			}
		}
	}
	allowed := []string{"100.100.100.100:53", "100.64.0.9:443", "10.201.2.3:443", "172.29.0.9:443", "192.168.199.9:443", "[fd7a:115c:a1e0::2]:443"}
	blocked := []string{"9.9.9.9:443", "9.9.9.9:53", "203.0.113.5:443", "[2606:4700::1111]:443"}
	for _, dst := range append(allowed, blocked...) {
		if !arrives(dst, 10*time.Second) {
			t.Fatalf("%s does not reach the adapter even without a lock", dst)
		}
	}

	ks := NewKillSwitch()
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ks.Clear(t.Context()); err != nil {
			t.Errorf("clear: %v", err)
		}
	}()
	refused := func(state string, dsts ...string) {
		t.Helper()
		for _, dst := range dsts {
			if arrives(dst, time.Second) {
				t.Errorf("%s: %s left through Tailscale's adapter", state, dst)
			}
		}
	}
	refused("no tunnel yet", append(allowed, blocked...)...)
	// The permit names an adapter by number only, so one that isn't there will do for the tunnel.
	if err := ks.Update(t.Context(), TunnelRef{Name: "PangeaVPN", WindowsLUID: 0x35_0000_fe00_0000}); err != nil {
		t.Fatal(err)
	}
	for _, dst := range allowed {
		if !arrives(dst, 3*time.Second) {
			t.Errorf("%s blocked on Tailscale's adapter", dst)
		}
	}
	refused("with a tunnel", blocked...)
	if err := ks.(interface {
		DropTunnelPermit(context.Context) error
	}).DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	refused("the tunnel gone", append(allowed, blocked...)...)
}

// udpDestination reads "address:port" off a UDP packet without extension headers, "" off any other.
func udpDestination(packet []byte) string {
	var dst netip.Addr
	var udp []byte
	switch {
	case len(packet) >= 28 && packet[0]>>4 == 4 && packet[9] == 17:
		dst = netip.AddrFrom4([4]byte(packet[16:20]))
		udp = packet[int(packet[0]&0xf)*4:]
	case len(packet) >= 48 && packet[0]>>4 == 6 && packet[6] == 17:
		dst = netip.AddrFrom16([16]byte(packet[24:40]))
		udp = packet[40:]
	}
	if len(udp) < 4 {
		return ""
	}
	return netip.AddrPortFrom(dst, binary.BigEndian.Uint16(udp[2:])).String()
}
