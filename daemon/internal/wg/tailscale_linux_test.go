//go:build linux

package wg

import (
	"net"
	"net/netip"
	"path/filepath"
	"testing"

	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

// tailscaledRules mirrors what tailscaled installs: its marked packets skip every tunnel and
// use the main table.
func tailscaledRules() []*netlink.Rule {
	var out []*netlink.Rule
	for i, table := range []int{unix.RT_TABLE_MAIN, unix.RT_TABLE_DEFAULT} {
		mask := tailscaleFwmask
		rule := netlink.NewRule()
		rule.Family = unix.AF_INET
		rule.Priority = 5210 + 20*i
		rule.Mark = tailscaleFwmark
		rule.Mask = &mask
		rule.Table = table
		out = append(out, rule)
	}
	return out
}

func TestLinuxPolicyRules_CatchTailscaleBeforeItsOwnRules(t *testing.T) {
	const firstTailscaleRule = 1310 // OpenWrt; 5210 elsewhere.
	families := map[int]bool{}
	for _, rule := range linuxPolicyRules() {
		if rule.Mark != tailscaleFwmark {
			continue
		}
		families[rule.Family] = true
		if rule.Priority >= firstTailscaleRule || rule.Table != policyRoutingTable || rule.Invert {
			t.Errorf("rule %v must send Tailscale's packets to our table ahead of %d", rule, firstTailscaleRule)
		}
		if rule.Mask == nil || *rule.Mask != tailscaleFwmask {
			t.Errorf("rule %v must match only Tailscale's bits of the mark", rule)
		}
	}
	if !families[unix.AF_INET] || !families[unix.AF_INET6] {
		t.Errorf("Tailscale rules cover %v, want both families", families)
	}
	if policyRoutingFwmark&tailscaleFwmask == tailscaleFwmark {
		t.Error("our own transport would match the Tailscale rule and loop")
	}
}

// The kernel must route tailscaled's marked packets into the tunnel while a session is up,
// and back where Tailscale wants them once the last one is gone.
func TestAddLinuxPolicyRouting_LiveCarriesTailscaleThroughTheTunnel(t *testing.T) {
	requireThrowawayNetns(t)

	links := map[string]int{}
	for name, addr := range map[string]string{"pgtsnic0": "192.0.2.2/24", "pgtswg0": "10.7.0.2/32"} {
		if err := netlink.LinkAdd(&netlink.Dummy{LinkAttrs: netlink.LinkAttrs{Name: name}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = deleteLinuxInterface(name) })
		link, err := netlink.LinkByName(name)
		if err != nil {
			t.Fatal(err)
		}
		parsed, err := netlink.ParseAddr(addr)
		if err != nil {
			t.Fatal(err)
		}
		if err := netlink.AddrAdd(link, parsed); err != nil {
			t.Fatal(err)
		}
		if err := netlink.LinkSetUp(link); err != nil {
			t.Fatal(err)
		}
		links[name] = link.Attrs().Index
	}
	if err := netlink.RouteAdd(&netlink.Route{LinkIndex: links["pgtsnic0"], Gw: net.IPv4(192, 0, 2, 1)}); err != nil {
		t.Fatal(err)
	}
	for _, rule := range tailscaledRules() {
		if err := netlink.RuleAdd(rule); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = netlink.RuleDel(rule) })
	}

	leavesBy := func(mark uint32) int {
		t.Helper()
		routes, err := netlink.RouteGetWithOptions(net.IPv4(198, 51, 100, 7), &netlink.RouteGetOptions{Mark: mark})
		if err != nil || len(routes) == 0 {
			t.Fatalf("route for mark %#x: %v, %v", mark, routes, err)
		}
		return routes[0].LinkIndex
	}
	if got := leavesBy(tailscaleFwmark); got != links["pgtsnic0"] {
		t.Fatalf("before the VPN, Tailscale leaves by link %d, want the NIC %d", got, links["pgtsnic0"])
	}

	allowed := []string{"0.0.0.0/0"}
	if err := addLinuxPolicyRouting("pgtswg0", allowed); err != nil {
		t.Fatal(err)
	}
	if got := leavesBy(tailscaleFwmark); got != links["pgtswg0"] {
		t.Errorf("Tailscale leaves by link %d, want the tunnel %d", got, links["pgtswg0"])
	}
	if got := leavesBy(policyRoutingFwmark); got != links["pgtsnic0"] {
		t.Errorf("our own transport leaves by link %d, want the NIC %d", got, links["pgtsnic0"])
	}
	removeLinuxPolicyRouting("pgtswg0", allowed, nil)
	if got := leavesBy(tailscaleFwmark); got != links["pgtsnic0"] {
		t.Errorf("after the VPN, Tailscale leaves by link %d, want the NIC %d", got, links["pgtsnic0"])
	}
}

// A subnet route of the tailnet that covers the VPN's resolver must not take the lookups: the
// resolver of the network behind it would see every public name.
func TestLinuxResolverRules_LiveKeepLookupsOutOfSubnetRoutes(t *testing.T) {
	requireThrowawayNetns(t)

	links := map[string]int{}
	for _, name := range []string{"pgrswg0", "pgrsts0"} {
		if err := netlink.LinkAdd(&netlink.Dummy{LinkAttrs: netlink.LinkAttrs{Name: name}}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = deleteLinuxInterface(name) })
		link, err := netlink.LinkByName(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := netlink.LinkSetUp(link); err != nil {
			t.Fatal(err)
		}
		links[name] = link.Attrs().Index
	}
	const tailscaleTable = 52
	_, subnet, _ := net.ParseCIDR("10.0.0.0/8")
	if err := netlink.RouteAdd(&netlink.Route{LinkIndex: links["pgrsts0"], Dst: subnet, Table: tailscaleTable}); err != nil {
		t.Fatal(err)
	}
	accepted := netlink.NewRule()
	accepted.Family, accepted.Priority, accepted.Table = unix.AF_INET, 5270, tailscaleTable
	if err := netlink.RuleAdd(accepted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = netlink.RuleDel(accepted) })

	expect := func(when, dst, name string) {
		t.Helper()
		routes, err := netlink.RouteGet(net.ParseIP(dst))
		if err != nil || len(routes) == 0 {
			t.Fatalf("%s: route to %s: %v, %v", when, dst, routes, err)
		}
		if routes[0].LinkIndex != links[name] {
			t.Errorf("%s: %s leaves by link %d, want %s", when, dst, routes[0].LinkIndex, name)
		}
	}
	const resolver, second, office = "10.64.0.1", "10.64.0.2", "10.1.2.3"
	if got := ruledResolvers([]string{resolver, "127.0.0.53", "1.1.1.1", "2606:4700::1111", ""}); len(got) != 1 || got[0].String() != resolver {
		t.Errorf("rules for %v, want only the resolver a subnet route may cover", got)
	}
	allowed := []string{"0.0.0.0/0"}
	start := func(servers ...string) {
		t.Helper()
		if err := addLinuxPolicyRouting("pgrswg0", allowed); err != nil {
			t.Fatal(err)
		}
		if err := holdLinuxResolverRules(servers); err != nil {
			t.Fatal(err)
		}
	}
	stop := func(servers ...string) {
		releaseLinuxResolverRules(servers)
		removeLinuxPolicyRouting("pgrswg0", allowed, nil)
	}
	left := func(when string) {
		t.Helper()
		rules, err := netlink.RuleList(netlink.FAMILY_V4)
		if err != nil {
			t.Fatal(err)
		}
		for _, rule := range rules {
			if rule.Table == policyRoutingTable {
				t.Errorf("%s: still there: %v", when, rule)
			}
		}
	}

	expect("before the VPN", resolver, "pgrsts0")
	start(resolver, "127.0.0.53", "")
	expect("connected", resolver, "pgrswg0")
	expect("connected", office, "pgrsts0") // the rest of the subnet stays Tailscale's

	_ = netlink.RuleDel(linuxResolverRule(netip.MustParseAddr(resolver)))
	expect("rule removed by another program", resolver, "pgrsts0")
	if restored, err := ensureLinuxPolicyRules(); !restored || err != nil {
		t.Errorf("the health tick reports restored=%v, %v", restored, err)
	}
	expect("after the health tick", resolver, "pgrswg0")

	start(resolver, second)
	stop(resolver, second)
	expect("one of two sessions stopped", resolver, "pgrswg0")
	expect("one of two sessions stopped", second, "pgrsts0")
	stop(resolver, "127.0.0.53", "")
	expect("disconnected", resolver, "pgrsts0")
	left("disconnected")

	// Killed: the next daemon has the session's record and none of its counts.
	start(resolver)
	if err := persistLinuxSessionState("crashed", newLinuxPersistedSession("pgrswg0", allowed, nil, nil, nil, linuxResolvSymlinkBackup{})); err != nil {
		t.Fatal(err)
	}
	linuxPolicyMu.Lock()
	linuxPolicyRefCount = 0
	clear(linuxResolverRefs)
	linuxPolicyMu.Unlock()
	restoreOrphanedLinuxNetworkState()
	expect("after a crash", resolver, "pgrsts0")
	left("after a crash")
	if dir, err := linuxSessionStateDir(); err != nil {
		t.Error(err)
	} else if files, _ := filepath.Glob(filepath.Join(dir, "*.json")); len(files) > 0 {
		t.Errorf("records left: %v", files)
	}
}
