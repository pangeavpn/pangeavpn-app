//go:build windows && (amd64 || arm64)

package platform

import (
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
// nothing else, though it holds the best default route, as under a Tailscale exit node.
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
	// Until the addresses finish duplicate detection a send fails whatever the lock says.
	send := func(dst string) error {
		conn, err := net.DialTimeout("udp", dst, 2*time.Second)
		if err != nil {
			return err
		}
		defer conn.Close()
		_, err = conn.Write([]byte("x"))
		return err
	}
	allowed := []string{"100.100.100.100:53", "100.64.0.9:443", "10.201.2.3:443", "172.29.0.9:443", "192.168.199.9:443", "[fd7a:115c:a1e0::2]:443"}
	blocked := []string{"9.9.9.9:443", "9.9.9.9:53", "203.0.113.5:443"}
	deadline := time.Now().Add(10 * time.Second)
	for _, dst := range append(allowed, blocked...) {
		for err = send(dst); err != nil; err = send(dst) {
			if time.Now().After(deadline) {
				t.Fatalf("%s cannot be reached even without a lock: %v", dst, err)
			}
			time.Sleep(200 * time.Millisecond)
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
	for _, dst := range allowed {
		if err := send(dst); err != nil {
			t.Errorf("%s blocked on Tailscale's adapter: %v", dst, err)
		}
	}
	for _, dst := range blocked {
		if err := send(dst); err == nil {
			t.Errorf("%s left through Tailscale's adapter", dst)
		}
	}
}
