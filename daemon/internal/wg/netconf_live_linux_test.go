//go:build linux

package wg

import (
	"context"
	"net"
	"strings"
	"testing"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// liveDummy makes a network card that swallows what it is given.
func liveDummy(t *testing.T, name string, addrs ...string) netlink.Link {
	t.Helper()
	if err := netlink.LinkAdd(&netlink.Dummy{LinkAttrs: netlink.LinkAttrs{Name: name}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = deleteLinuxInterface(name) })
	link, err := netlink.LinkByName(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		addr, err := netlink.ParseAddr(a)
		if err != nil {
			t.Fatal(err)
		}
		if err := netlink.AddrAdd(link, addr); err != nil {
			t.Fatal(err)
		}
	}
	if err := netlink.LinkSetUp(link); err != nil {
		t.Fatal(err)
	}
	return link
}

func liveDefaultRoute(t *testing.T, link netlink.Link, gw string, metric int) {
	t.Helper()
	if err := netlink.RouteAdd(&netlink.Route{LinkIndex: link.Attrs().Index, Gw: net.ParseIP(gw), Priority: metric}); err != nil {
		t.Fatal(err)
	}
}

// liveRouteTo is the card the kernel would send an ordinary app's packet out of.
func liveRouteTo(t *testing.T, dst string) int {
	t.Helper()
	routes, err := netlink.RouteGet(net.ParseIP(dst))
	if err != nil || len(routes) == 0 {
		t.Fatalf("route to %s: %v, %v", dst, routes, err)
	}
	return routes[0].LinkIndex
}

// liveSession brings the tunnel's routing up on a stand-in tunnel, as startLinux would.
func liveSession(t *testing.T, name string, endpoints ...string) (*wireGuardGoManager, state.WireGuardProfile, netlink.Link) {
	t.Helper()
	tunnel := liveDummy(t, name, "10.10.0.2/32")
	allowed := []string{"0.0.0.0/0"}
	routes, ownership, err := addLinuxEndpointRoutes(context.Background(), endpoints)
	if err != nil {
		t.Fatal(err)
	}
	if err := addLinuxPolicyRouting(name, allowed); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		linuxPolicyMu.Lock()
		held := linuxPolicyRefCount > 0
		linuxPolicyMu.Unlock()
		if held {
			removeLinuxPolicyRouting(name, allowed, routes)
		}
	})
	m := &wireGuardGoManager{logs: state.NewLogStore(64), sessions: map[string]*tunnelSession{}}
	key := sanitizeTunnelName(name)
	m.storeSession(key, &tunnelSession{interfaceName: name, linuxAllowedIPs: allowed, endpointRoutes: routes})
	storeLinuxExtra(key, &linuxSessionExtra{endpointRouteOwnership: ownership})
	t.Cleanup(func() { takeLinuxExtra(key) })
	return m, state.WireGuardProfile{TunnelName: name}, tunnel
}

func livePolicyRules(t *testing.T) int {
	t.Helper()
	n := 0
	for _, family := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		rules, err := netlink.RuleList(family)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range rules {
			for _, ours := range linuxPolicyRules() {
				if ours.Family == family && ours.Priority == r.Priority {
					n++
				}
			}
		}
	}
	return n
}

func liveTableRoutes(t *testing.T, family int) []netlink.Route {
	t.Helper()
	routes, err := netlink.RouteListFiltered(family, &netlink.Route{Table: policyRoutingTable}, netlink.RT_FILTER_TABLE)
	if err != nil {
		t.Fatal(err)
	}
	return routes
}

// systemd-networkd removes every rule it did not make when a card comes up; apps then go to the
// card until the health tick puts the rules back.
func TestLivePolicyRulesComeBackOnTheHealthTick(t *testing.T) {
	requireThrowawayNetns(t)
	card := liveDummy(t, "pgcard0", "192.0.2.2/24")
	liveDefaultRoute(t, card, "192.0.2.1", 0)
	m, profile, tunnel := liveSession(t, "pgwgrules0")

	tick := func() {
		t.Helper()
		if repaired, err := m.EnsureEndpointRoutes(context.Background(), profile); err != nil || repaired {
			t.Fatalf("health tick: repaired = %t, %v", repaired, err)
		}
	}
	notes := func() int {
		n := 0
		for _, entry := range m.logs.Since(0) {
			if strings.Contains(entry.Msg, "put them back") {
				n++
			}
		}
		return n
	}

	tick()
	if n := notes(); n != 0 {
		t.Fatalf("a tick with nothing missing logged %d notes", n)
	}
	if got := liveRouteTo(t, "198.51.100.7"); got != tunnel.Attrs().Index {
		t.Fatalf("baseline: apps go to card %d, not the tunnel", got)
	}

	removeLinuxPolicyRules()
	if err := netlink.RouteDel(ipv6Blackhole()); err != nil {
		t.Fatal(err)
	}
	if got := liveRouteTo(t, "198.51.100.7"); got != card.Attrs().Index {
		t.Fatalf("without the rules apps go to %d, want the card: the test proves nothing", got)
	}
	tick()
	tick()
	if got := liveRouteTo(t, "198.51.100.7"); got != tunnel.Attrs().Index {
		t.Errorf("after the tick apps still go to %d, not the tunnel", got)
	}
	if got, want := livePolicyRules(t), len(linuxPolicyRules()); got != want {
		t.Errorf("%d of our rules are there, want %d", got, want)
	}
	if v6 := liveTableRoutes(t, netlink.FAMILY_V6); len(v6) != 1 || v6[0].Type != unix.RTN_UNREACHABLE {
		t.Errorf("IPv6 blackhole not put back: %v", v6)
	}
	if n := notes(); n != 1 {
		t.Errorf("logged %d notes, want 1", n)
	}

	// Once nobody holds the rules, a late tick must not bring them back.
	removeLinuxPolicyRouting(profile.TunnelName, []string{"0.0.0.0/0"}, nil)
	tick()
	if got := livePolicyRules(t); got != 0 {
		t.Errorf("a tick after the teardown left %d rules", got)
	}
}

// Another VPN brought up by wg-quick keeps its default route in the table we use too. It must
// outlive our disconnect and our crash, or its traffic goes out in the clear.
func TestLiveAnotherVPNKeepsItsRouteInTheSharedTable(t *testing.T) {
	for _, how := range []string{"disconnect", "crash"} {
		t.Run(how, func(t *testing.T) {
			requireThrowawayNetns(t)
			card := liveDummy(t, "pgcard1", "192.0.2.2/24")
			liveDefaultRoute(t, card, "192.0.2.1", 0)
			work := liveDummy(t, "pgwork1", "10.77.0.2/32")
			workRoute := &netlink.Route{LinkIndex: work.Attrs().Index, Table: policyRoutingTable, Dst: &net.IPNet{IP: net.IPv4zero, Mask: net.CIDRMask(0, 32)}}
			if err := netlink.RouteAdd(workRoute); err != nil {
				t.Fatal(err)
			}

			const name = "pgwgshared1"
			m, _, tunnel := liveSession(t, name, "203.0.113.5")
			session, _ := m.session(sanitizeTunnelName(name))
			if got := liveRouteTo(t, "198.51.100.7"); got != tunnel.Attrs().Index {
				t.Fatalf("baseline: apps go to card %d, not our tunnel", got)
			}

			if how == "crash" {
				ownership := takeLinuxExtra(sanitizeTunnelName(name)).endpointRouteOwnership
				persisted := newLinuxPersistedSession(name, session.linuxAllowedIPs, session.endpointRoutes, ownership, nil, linuxResolvSymlinkBackup{})
				if err := persistLinuxSessionState(sanitizeTunnelName(name), persisted); err != nil {
					t.Fatal(err)
				}
				if err := deleteLinuxInterface(name); err != nil { // the kernel does this for a dead process
					t.Fatal(err)
				}
				RestoreOrphanedState()
			} else {
				removeLinuxPolicyRouting(name, session.linuxAllowedIPs, session.endpointRoutes)
			}

			left := liveTableRoutes(t, netlink.FAMILY_V4)
			if len(left) != 1 || left[0].LinkIndex != work.Attrs().Index {
				t.Errorf("table 51820 holds %v, want the other VPN's route alone", left)
			}
			if v6 := liveTableRoutes(t, netlink.FAMILY_V6); len(v6) != 0 {
				t.Errorf("our IPv6 blackhole stayed: %v", v6)
			}
			if got := livePolicyRules(t); got != 0 {
				t.Errorf("%d of our rules stayed", got)
			}
		})
	}
}

// Connect and the health tick must agree on the card: with Wi-Fi's lower card number but the
// cable's better metric, the tick used to move the route to the VPN server onto Wi-Fi.
func TestLiveHealthTickKeepsTheServerOnTheHostsBestCard(t *testing.T) {
	requireThrowawayNetns(t)
	wifi := liveDummy(t, "pgwifi2", "192.168.1.2/24")
	cable := liveDummy(t, "pgcable2", "10.0.0.2/24")
	liveDefaultRoute(t, wifi, "192.168.1.1", 600)
	liveDefaultRoute(t, cable, "10.0.0.1", 100)
	if wifi.Attrs().Index >= cable.Attrs().Index {
		t.Fatal("Wi-Fi needs the lower number for this to prove anything")
	}

	const server = "203.0.113.5"
	m, profile, _ := liveSession(t, "pgwgmetric2", server)
	if got := liveRouteTo(t, server); got != cable.Attrs().Index {
		t.Fatalf("connect put the server on card %d, want the cable", got)
	}
	if repaired, err := m.EnsureEndpointRoutes(context.Background(), profile); err != nil || repaired {
		t.Errorf("a tick with nothing wrong: repaired = %t, %v", repaired, err)
	}
	if got := liveRouteTo(t, server); got != cable.Attrs().Index {
		t.Errorf("the tick moved the server to card %d", got)
	}

	// The cable is pulled: its routes go, and the tick follows the host to Wi-Fi.
	if err := netlink.LinkSetDown(cable); err != nil {
		t.Fatal(err)
	}
	if repaired, err := m.EnsureEndpointRoutes(context.Background(), profile); err != nil || !repaired {
		t.Errorf("cable pulled: repaired = %t, %v", repaired, err)
	}
	if got := liveRouteTo(t, server); got != wifi.Attrs().Index {
		t.Errorf("cable pulled, but the server is on card %d", got)
	}
}
