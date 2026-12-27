package wg

import (
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

func stubTailscaleAdapter(t *testing.T, luid uint64) {
	t.Helper()
	prev := tailscaleAdapter
	tailscaleAdapter = func() uint64 { return luid }
	t.Cleanup(func() { tailscaleAdapter = prev })
}

func TestPlanSideRoutes_NoAnchorWithoutTailscaleOrWithADefaultOfItsOwn(t *testing.T) {
	stubTailscaleAdapter(t, 0)
	if anchored, side, err := planSideRoutes([]string{"0.0.0.0/1", "128.0.0.0/2"}, nil); anchored || side != nil || err != nil {
		t.Fatalf("without Tailscale: %v, %v, %v", anchored, side, err)
	}
	stubTailscaleAdapter(t, 77)
	for _, allowed := range [][]string{{"0.0.0.0/0"}, {"10.10.0.1/32"}, nil} {
		if anchored, side, err := planSideRoutes(allowed, nil); anchored || side != nil || err != nil {
			t.Fatalf("AllowedIPs %v: %v, %v, %v", allowed, anchored, side, err)
		}
	}
}

// Nobody without Tailscale pays for this: no table read, no route, no log line.
func TestLayTailscaleRoutes_LeavesOtherSessionsAlone(t *testing.T) {
	stubTailscaleAdapter(t, 0)
	m := newSwitchManager(nil)
	session := &tunnelSession{windowsLUID: 42, windowsAllowedIPs: []string{"0.0.0.0/1"}}
	routes, settle := m.layTailscaleRoutes(session, session.windowsAllowedIPs, nil)
	settle(nil)
	m.followTailscale(session, nil)
	if !slices.Equal(routes, session.windowsAllowedIPs) || session.besideTailscale || len(m.logs.Since(0)) != 0 {
		t.Fatalf("routes %v, session %+v, logs %v", routes, session, m.logs.Since(0))
	}
}

// tailscalesPick is how Tailscale chooses the interface its own packets leave by.
func tailscalesPick(t *testing.T) uint64 {
	t.Helper()
	table, err := winipcfg.GetIPForwardTable2(windowsFamilyV4)
	if err != nil {
		t.Fatal(err)
	}
	best, pick := ^uint32(0), uint64(0)
	for _, row := range table {
		ipif, err := row.InterfaceLUID.IPInterface(windowsFamilyV4)
		if row.DestinationPrefix.PrefixLength != 0 || err != nil || row.Metric+ipif.Metric >= best || uint64(row.InterfaceLUID) == tailscaleAdapter() {
			continue
		}
		best, pick = row.Metric+ipif.Metric, uint64(row.InterfaceLUID)
	}
	return pick
}

func interfaceFor(t *testing.T, dst string) uint64 {
	t.Helper()
	var index uint32
	if err := windows.GetBestInterfaceEx(&windows.SockaddrInet4{Addr: netip.MustParseAddr(dst).As4()}, &index); err != nil {
		t.Fatalf("route to %s: %v", dst, err)
	}
	luid, err := winipcfg.LUIDFromIndex(index)
	if err != nil {
		t.Fatal(err)
	}
	return uint64(luid)
}

func hostSideRoutes(t *testing.T) []string {
	t.Helper()
	table, err := winipcfg.GetIPForwardTable2(windowsFamilyV4)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := range table {
		if table[i].Metric == sideRouteMetric {
			out = append(out, table[i].DestinationPrefix.Prefix().String())
		}
	}
	slices.Sort(out)
	return out
}

// A real tunnel and a real adapter with Tailscale's GUID: Tailscale must find the tunnel, and the
// carved-out ranges must keep leaving by the NIC, through every change a session goes through.
func TestStartWindows_LiveAnchorsTailscaleInTheTunnel(t *testing.T) {
	if os.Getenv("PANGEA_LIVE_LOCK") != "1" {
		t.Skip("set PANGEA_LIVE_LOCK=1 on a disposable admin machine")
	}
	if tailscaleAdapter() != 0 {
		t.Fatal("Tailscale itself is running here")
	}
	nic := interfaceFor(t, "9.9.9.9")
	guid, err := windows.GUIDFromString("{37217669-42da-4657-a55b-0d995d328250}")
	if err != nil {
		t.Fatal(err)
	}
	startTailscale := func() tun.Device {
		dev, err := tun.CreateTUNWithRequestedGUID("Tailscale", &guid, 1280)
		if err != nil {
			t.Fatalf("create the adapter (is wintun.dll in System32?): %v", err)
		}
		// As an exit node would: its gateway must never pass for the NIC's.
		luid := winipcfg.LUID(tailscaleAdapter())
		if err := luid.SetIPAddresses([]netip.Prefix{netip.MustParsePrefix("100.101.102.103/32")}); err != nil {
			t.Fatal(err)
		}
		if err := luid.AddRoute(anchorPrefix, netip.MustParseAddr("100.100.100.100"), 0); err != nil {
			t.Fatal(err)
		}
		return dev
	}

	profile := func(excluded ...string) state.WireGuardProfile {
		config := "[Interface]\nPrivateKey = " + testSwitchPrivateKey + "\nAddress = 10.77.0.2/32\nDNS = 10.77.0.1\n\n[Peer]\nPublicKey = " +
			testSwitchPeerKey + "\nEndpoint = 127.0.0.1:7\nAllowedIPs = 0.0.0.0/0\n"
		ranges := LANExcludePrefixes()
		for _, e := range excluded {
			ranges = append(ranges, netip.MustParsePrefix(e))
		}
		carved, err := TransformWGConfigExclude(config, ranges, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return state.WireGuardProfile{TunnelName: "pangealive0", ConfigText: carved}
	}
	lan := []string{"10.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16"}

	m := newWireGuardGoManager(state.NewLogStore(256))
	t.Cleanup(func() {
		if t.Failed() {
			for _, entry := range m.logs.Since(0) {
				t.Log(entry.Msg)
			}
		}
	})
	p := profile("198.51.100.0/24")
	tailscale := startTailscale()
	if err := m.Start(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(t.Context(), p) })
	session, _ := m.session(sanitizeTunnelName(p.TunnelName))
	tunnel := session.windowsLUID

	check := func(step string, pick uint64, side []string, leaves map[string]uint64) {
		t.Helper()
		if got := tailscalesPick(t); got != pick {
			t.Errorf("%s: Tailscale would leave by %d, want %d (tunnel %d, NIC %d)", step, got, pick, tunnel, nic)
		}
		want := slices.Sorted(slices.Values(side))
		if got := hostSideRoutes(t); !slices.Equal(got, want) {
			t.Errorf("%s: side routes %v, want %v", step, got, want)
		}
		for dst, luid := range leaves {
			if got := interfaceFor(t, dst); got != luid {
				t.Errorf("%s: %s leaves by %d, want %d (tunnel %d, NIC %d)", step, dst, got, luid, tunnel, nic)
			}
		}
	}
	follow := func() {
		t.Helper()
		if _, err := m.EnsureEndpointRoutes(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	apply := func(next state.WireGuardProfile) {
		t.Helper()
		p = next
		if err := m.ApplyAllowedIPs(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}

	check("connect with Tailscale running", tunnel, append([]string{"198.51.100.0/24"}, lan...), map[string]uint64{
		"9.9.9.9": tunnel, "10.77.0.1": tunnel, "198.51.100.7": nic, "10.233.0.9": nic, "192.168.233.9": nic,
	})
	apply(profile("203.0.113.0/24"))
	check("another range excluded", tunnel, append([]string{"203.0.113.0/24"}, lan...), map[string]uint64{
		"198.51.100.7": tunnel, "203.0.113.9": nic, "10.233.0.9": nic,
	})
	// A subnet route of Tailscale's around the excluded range goes on serving it.
	wider, subnets := netip.MustParsePrefix("203.0.112.0/23"), winipcfg.LUID(tailscaleAdapter())
	if err := subnets.AddRoute(wider, netip.IPv4Unspecified(), 0); err != nil {
		t.Fatal(err)
	}
	follow()
	check("the range is in a route of Tailscale's", tunnel, lan, map[string]uint64{"203.0.113.9": uint64(subnets), "203.0.111.9": tunnel})
	if err := subnets.DeleteRoute(wider, netip.IPv4Unspecified()); err != nil {
		t.Fatal(err)
	}
	follow()
	check("that route is gone", tunnel, append([]string{"203.0.113.0/24"}, lan...), map[string]uint64{"203.0.113.9": nic})

	// Another VPN whose only route is a default one, as Windows' own makes, serves those ranges now.
	other, err := tun.CreateTUN("pangealive1", 1280)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	otherLUID, err := windowsInterfaceLUID(other, "pangealive1")
	if err != nil {
		t.Fatal(err)
	}
	otherVPN := winipcfg.LUID(otherLUID)
	if err := otherVPN.SetIPAddresses([]netip.Prefix{netip.MustParsePrefix("10.88.0.2/32")}); err != nil {
		t.Fatal(err)
	}
	ipif, err := otherVPN.IPInterface(windowsFamilyV4)
	if err != nil {
		t.Fatal(err)
	}
	ipif.UseAutomaticMetric, ipif.Metric = false, 1
	if err := ipif.Set(); err != nil {
		t.Fatal(err)
	}
	if err := otherVPN.AddRoute(anchorPrefix, netip.IPv4Unspecified(), 0); err != nil {
		t.Fatal(err)
	}
	follow()
	check("another VPN has the default route", otherLUID, nil, map[string]uint64{"10.233.0.9": otherLUID, "203.0.113.9": otherLUID, "9.9.9.9": tunnel})
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if _, err := otherVPN.Interface(); err != nil {
			break
		}
	}
	follow()
	check("the other VPN is gone", tunnel, append([]string{"203.0.113.0/24"}, lan...), map[string]uint64{"10.233.0.9": nic, "203.0.113.9": nic})

	if err := m.Start(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if now, _ := m.session(sanitizeTunnelName(p.TunnelName)); now != session {
		t.Fatal("the second start rebuilt the tunnel instead of switching in place")
	}
	check("switched in place", tunnel, append([]string{"203.0.113.0/24"}, lan...), map[string]uint64{"203.0.113.9": nic, "9.9.9.9": tunnel})

	if err := tailscale.Close(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); tailscaleAdapter() != 0 && time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
	}
	follow()
	check("Tailscale gone", nic, nil, map[string]uint64{"9.9.9.9": tunnel, "203.0.113.9": nic, "10.233.0.9": nic})

	tailscale = startTailscale()
	t.Cleanup(func() { _ = tailscale.Close() })
	follow()
	check("Tailscale started mid-session", tunnel, append([]string{"203.0.113.0/24"}, lan...), map[string]uint64{"9.9.9.9": tunnel, "203.0.113.9": nic})

	if err := m.Stop(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	check("disconnected", nic, nil, nil)

	gateway, ok, err := bestWindowsDefaultRoute(windowsFamilyV4, nil)
	if err != nil || !ok {
		t.Fatalf("no gateway: %v", err)
	}
	if err := addSideRoutes([]windowsSideRoute{{gateway.interfaceLUID, netip.MustParsePrefix("203.0.113.0/24"), gateway.nextHop}}); err != nil {
		t.Fatal(err)
	}
	check("a daemon crashed", nic, []string{"203.0.113.0/24"}, nil)
	RestoreOrphanedState()
	check("the next one started", nic, nil, nil)
	for _, entry := range m.logs.Since(0) {
		if strings.Contains(entry.Msg, "Tailscale may not work") && !strings.Contains(entry.Msg, errOtherVPN.Error()) {
			t.Errorf("logged a problem: %s", entry.Msg)
		}
	}
}
