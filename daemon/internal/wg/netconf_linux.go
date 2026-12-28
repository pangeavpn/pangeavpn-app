//go:build linux

package wg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
)

// Policy routing constants mirror wg-quick behaviour.
const (
	// policyRoutingTable is the custom routing table ID for tunnel routes.
	policyRoutingTable = 51820
	// policyRoutingFwmark is the firewall mark used to let WireGuard's own
	// UDP packets bypass the policy rule and use the real default route.
	policyRoutingFwmark uint32 = 51820
	// policyRulePriority must be lower than the standard main-table rule
	// (32766) so our rules are evaluated first.
	policyRulePriority = 32764
	// suppressRulePriority for the suppress_prefixlength rule on main table.
	suppressRulePriority = 32765
	// Tailscale marks its own packets and sends them round every tunnel by rules from 5210 up
	// (1310 on OpenWrt). A rule ahead of those carries them through ours, where the lock lets them out.
	tailscaleRulePriority        = 1290
	tailscaleFwmark       uint32 = 0x80000
	tailscaleFwmask       uint32 = 0xff0000
	// A subnet route of the tailnet may cover the address of one of the VPN's resolvers, and
	// Tailscale looks those up (5270) ahead of our table: names would go to that network.
	resolverRulePriority = 1291
)

// Interface configuration via netlink.

// configureLinuxAddresses assigns CIDR addresses to the named interface
// using netlink. The interface must already exist (created by tun.CreateTUN).
func configureLinuxAddresses(interfaceName string, addresses []string) error {
	link, err := netlink.LinkByName(interfaceName)
	if err != nil {
		return fmt.Errorf("lookup interface %s: %w", interfaceName, err)
	}

	for _, cidr := range addresses {
		addr, err := netlink.ParseAddr(cidr)
		if err != nil {
			return fmt.Errorf("parse address %s: %w", cidr, err)
		}
		if err := netlink.AddrAdd(link, addr); err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("add address %s to %s: %w", cidr, interfaceName, err)
		}
	}
	return nil
}

// bringLinuxInterfaceUp sets the interface to UP state via netlink.
func bringLinuxInterfaceUp(interfaceName string) error {
	link, err := netlink.LinkByName(interfaceName)
	if err != nil {
		return fmt.Errorf("lookup interface %s: %w", interfaceName, err)
	}
	if err := netlink.LinkSetUp(link); err != nil {
		return fmt.Errorf("bring up %s: %w", interfaceName, err)
	}
	return nil
}

// setLinuxMTU sets the MTU on the named interface via netlink.
func setLinuxMTU(interfaceName string, mtu int) error {
	link, err := netlink.LinkByName(interfaceName)
	if err != nil {
		return fmt.Errorf("lookup interface %s: %w", interfaceName, err)
	}
	if err := netlink.LinkSetMTU(link, mtu); err != nil {
		return fmt.Errorf("set mtu %d on %s: %w", mtu, interfaceName, err)
	}
	return nil
}

// Route management via netlink.

// routeOwnership records whether this process created a bypass route's entry
// in each table (vs. finding it via EEXIST); only owned entries get deleted.
type routeOwnership struct {
	ownsMain   bool
	ownsPolicy bool
}

func routeOwnershipKey(route routeSpec) string {
	return route.family + "|" + route.destination
}

// addLinuxEndpointRoutes installs /32 bypass routes for cloak/hub IPs in both
// tables independently, so one table's failure never skips the other.
func addLinuxEndpointRoutes(ctx context.Context, endpointHosts []string) ([]routeSpec, map[string]routeOwnership, error) {
	routes, resolveErr := resolveEndpointRoutes(ctx, endpointHosts)
	if resolveErr != nil {
		return nil, nil, fmt.Errorf("resolve endpoint hosts: %w", resolveErr)
	}
	if len(routes) == 0 {
		return nil, nil, nil
	}

	added := make([]routeSpec, 0, len(routes))
	ownership := make(map[string]routeOwnership, len(routes))
	var errs []error
	for _, route := range routes {
		gwRoute, err := linuxDefaultGateway(route.family)
		if err != nil {
			errs = append(errs, err)
			continue
		}

		mask := net.CIDRMask(32, 32)
		if route.family == "inet6" {
			mask = net.CIDRMask(128, 128)
		}
		dst := &net.IPNet{IP: net.ParseIP(route.destination), Mask: mask}

		mainRoute := &netlink.Route{Dst: dst, Gw: gwRoute.gw, LinkIndex: gwRoute.linkIndex}
		mainErr := netlink.RouteAdd(mainRoute)

		policyRoute := &netlink.Route{Dst: dst, Gw: gwRoute.gw, LinkIndex: gwRoute.linkIndex, Table: policyRoutingTable}
		policyErr := netlink.RouteAdd(policyRoute)

		mainOK := mainErr == nil || errors.Is(mainErr, os.ErrExist)
		policyOK := policyErr == nil || errors.Is(policyErr, os.ErrExist)
		if !mainOK && !policyOK {
			errs = append(errs, mainErr, policyErr)
			continue
		}

		added = append(added, route)
		ownership[routeOwnershipKey(route)] = routeOwnership{ownsMain: mainErr == nil, ownsPolicy: policyErr == nil}
	}
	return added, ownership, errors.Join(errs...)
}

// removeLinuxEndpointRoutes deletes only routes ownership marks as ours; a
// missing entry may belong to the host admin, another VPN, or a leaked session.
func removeLinuxEndpointRoutes(routes []routeSpec, ownership map[string]routeOwnership) {
	for _, route := range routes {
		mask := net.CIDRMask(32, 32)
		if route.family == "inet6" {
			mask = net.CIDRMask(128, 128)
		}
		dst := &net.IPNet{IP: net.ParseIP(route.destination), Mask: mask}

		own := ownership[routeOwnershipKey(route)]
		if own.ownsMain {
			_ = netlink.RouteDel(&netlink.Route{Dst: dst})
		}
		if own.ownsPolicy {
			_ = netlink.RouteDel(&netlink.Route{Dst: dst, Table: policyRoutingTable})
		}
	}
}

// Policy routing mirrors wg-quick's table 51820 + fwmark + suppress rule.

// The table and its ip rules are shared kernel state: two tunnel sessions in
// the same daemon reuse them, so refcounts gate installing/tearing them down.
var (
	linuxPolicyMu       sync.Mutex
	linuxPolicyRefCount int
	linuxResolverRefs   = map[netip.Addr]int{} // sessions per resolver with a rule of its own

	linuxPolicyRouteMu   sync.Mutex
	linuxPolicyRouteRefs = map[string]int{}
)

// addLinuxPolicyRouting sets up the custom routing table, routes, and ip rules.
func addLinuxPolicyRouting(interfaceName string, allowedIPs []string) error {
	link, err := netlink.LinkByName(interfaceName)
	if err != nil {
		return fmt.Errorf("lookup interface %s for routes: %w", interfaceName, err)
	}

	for _, prefix := range allowedIPs {
		routePrefixes, _, err := normalizedRoutesForPrefix(prefix)
		if err != nil {
			return err
		}
		for _, rp := range routePrefixes {
			_, dst, parseErr := net.ParseCIDR(rp)
			if parseErr != nil {
				return fmt.Errorf("parse route prefix %s: %w", rp, parseErr)
			}
			nlRoute := &netlink.Route{
				LinkIndex: link.Attrs().Index,
				Dst:       dst,
				Table:     policyRoutingTable,
			}
			if err := netlink.RouteAdd(nlRoute); err != nil && !errors.Is(err, os.ErrExist) {
				return fmt.Errorf("add route %s to table %d: %w", rp, policyRoutingTable, err)
			}
			incrementLinuxPolicyRouteRef(rp)
		}
	}

	linuxPolicyMu.Lock()
	defer linuxPolicyMu.Unlock()
	if linuxPolicyRefCount == 0 {
		if _, err := installLinuxPolicyRules(); err != nil {
			return err
		}
	}
	linuxPolicyRefCount++
	return nil
}

// removeLinuxPolicyRouting releases this session's share of the shared table
// and rules, tearing them down only once no session still needs them.
func removeLinuxPolicyRouting(interfaceName string, allowedIPs []string, endpoints []routeSpec) {
	tunnelIndex := linuxLinkIndex(interfaceName)
	removeLinuxSessionPolicyRoutes(tunnelIndex, allowedIPs)

	linuxPolicyMu.Lock()
	defer linuxPolicyMu.Unlock()
	if linuxPolicyRefCount > 0 {
		linuxPolicyRefCount--
	}
	if linuxPolicyRefCount > 0 {
		return
	}
	removeLinuxPolicyRules()
	clearPolicyRoutingTable(tunnelIndex, endpoints)
}

// linuxLinkIndex is 0 for an interface that is gone, and the kernel took its routes along then.
func linuxLinkIndex(interfaceName string) int {
	link, err := netlink.LinkByName(interfaceName)
	if err != nil {
		return 0
	}
	return link.Attrs().Index
}

// removeLinuxSessionPolicyRoutes deletes a prefix only once this is the last
// session still holding a reference to it.
func removeLinuxSessionPolicyRoutes(tunnelIndex int, allowedIPs []string) {
	for _, prefix := range allowedIPs {
		routePrefixes, _, err := normalizedRoutesForPrefix(prefix)
		if err != nil {
			continue
		}
		for _, rp := range routePrefixes {
			if !decrementLinuxPolicyRouteRef(rp) {
				continue
			}
			_, dst, parseErr := net.ParseCIDR(rp)
			if parseErr != nil || tunnelIndex == 0 {
				continue
			}
			_ = netlink.RouteDel(&netlink.Route{LinkIndex: tunnelIndex, Dst: dst, Table: policyRoutingTable})
		}
	}
}

// syncLinuxPolicyRoutes moves a live session's table-51820 routes from old to want, adding before
// removing. It returns what the session now holds references for, which is the union on failure.
func syncLinuxPolicyRoutes(interfaceName string, old, want []string) ([]string, error) {
	link, err := netlink.LinkByName(interfaceName)
	if err != nil {
		return old, fmt.Errorf("lookup interface %s for routes: %w", interfaceName, err)
	}
	index := link.Attrs().Index
	add := func(rp string) error {
		_, dst, err := net.ParseCIDR(rp)
		if err != nil {
			return fmt.Errorf("parse route prefix %s: %w", rp, err)
		}
		if err := netlink.RouteAdd(&netlink.Route{LinkIndex: index, Dst: dst, Table: policyRoutingTable}); err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("add route %s to table %d: %w", rp, policyRoutingTable, err)
		}
		return nil
	}
	del := func(rp string) {
		if _, dst, err := net.ParseCIDR(rp); err == nil {
			_ = netlink.RouteDel(&netlink.Route{LinkIndex: index, Dst: dst, Table: policyRoutingTable})
		}
	}
	return diffLinuxPolicyRoutes(old, want, add, del)
}

// diffLinuxPolicyRoutes takes a reference on every route of want (installing the ones old lacks)
// before dropping old's, so a route both share never leaves the kernel.
func diffLinuxPolicyRoutes(old, want []string, add func(rp string) error, del func(rp string)) ([]string, error) {
	var wantRoutes []string
	for _, prefix := range want {
		routePrefixes, _, err := normalizedRoutesForPrefix(prefix)
		if err != nil {
			return old, err
		}
		wantRoutes = append(wantRoutes, routePrefixes...)
	}
	var oldRoutes []string
	for _, prefix := range old {
		if routePrefixes, _, err := normalizedRoutesForPrefix(prefix); err == nil {
			oldRoutes = append(oldRoutes, routePrefixes...)
		}
	}
	had := make(map[string]struct{}, len(oldRoutes))
	for _, rp := range oldRoutes {
		had[rp] = struct{}{}
	}

	taken := make([]string, 0, len(wantRoutes))
	for _, rp := range wantRoutes {
		if _, ok := had[rp]; !ok {
			if err := add(rp); err != nil {
				return append(append([]string{}, old...), taken...), err
			}
		}
		incrementLinuxPolicyRouteRef(rp)
		taken = append(taken, rp)
	}
	for _, rp := range oldRoutes {
		if decrementLinuxPolicyRouteRef(rp) {
			del(rp)
		}
	}
	return want, nil
}

func incrementLinuxPolicyRouteRef(prefix string) {
	linuxPolicyRouteMu.Lock()
	defer linuxPolicyRouteMu.Unlock()
	linuxPolicyRouteRefs[prefix]++
}

// decrementLinuxPolicyRouteRef reports whether the caller just released the
// last reference to prefix, meaning it is now safe to delete from the kernel.
func decrementLinuxPolicyRouteRef(prefix string) bool {
	linuxPolicyRouteMu.Lock()
	defer linuxPolicyRouteMu.Unlock()
	n, held := linuxPolicyRouteRefs[prefix]
	if !held || n <= 0 {
		return false
	}
	if n == 1 {
		delete(linuxPolicyRouteRefs, prefix)
		return true
	}
	linuxPolicyRouteRefs[prefix] = n - 1
	return false
}

// linuxPolicyRules are the ip rules every session shares, in install order. Both families
// send Tailscale's packets to our table: its IPv6 half only holds the blackhole.
func linuxPolicyRules() []*netlink.Rule {
	mark := func(family, priority int, mark, mask uint32, invert bool) *netlink.Rule {
		rule := netlink.NewRule()
		rule.Family = family
		rule.Priority = priority
		rule.Mark = mark
		rule.Mask = &mask
		rule.Invert = invert
		rule.Table = policyRoutingTable
		return rule
	}
	suppress := netlink.NewRule()
	suppress.Family = unix.AF_INET
	suppress.Priority = suppressRulePriority
	suppress.Table = unix.RT_TABLE_MAIN
	suppress.SuppressPrefixlen = 0

	return []*netlink.Rule{
		mark(unix.AF_INET, policyRulePriority, policyRoutingFwmark, policyRoutingFwmark, true),
		suppress,
		mark(unix.AF_INET6, policyRulePriority, policyRoutingFwmark, policyRoutingFwmark, true),
		mark(unix.AF_INET, tailscaleRulePriority, tailscaleFwmark, tailscaleFwmask, false),
		mark(unix.AF_INET6, tailscaleRulePriority, tailscaleFwmark, tailscaleFwmask, false),
	}
}

// ipv6Blackhole keeps IPv6 from silently going round the tunnel: AllowedIPs is v4-only.
func ipv6Blackhole() *netlink.Route {
	return &netlink.Route{
		Table: policyRoutingTable,
		Dst:   &net.IPNet{IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)},
		Type:  unix.RTN_UNREACHABLE,
	}
}

// installLinuxPolicyRules adds what is missing of the shared ip rules and the IPv6 blackhole, and
// reports whether anything was.
func installLinuxPolicyRules() (bool, error) {
	added := false
	if err := netlink.RouteAdd(ipv6Blackhole()); err == nil {
		added = true
	} else if !errors.Is(err, os.ErrExist) {
		return added, fmt.Errorf("add ipv6 blackhole route: %w", err)
	}
	rules := linuxPolicyRules()
	for server := range linuxResolverRefs {
		rules = append(rules, linuxResolverRule(server))
	}
	for _, rule := range rules {
		if err := netlink.RuleAdd(rule); err == nil {
			added = true
		} else if !errors.Is(err, os.ErrExist) {
			return added, fmt.Errorf("add ip rule %d: %w", rule.Priority, err)
		}
	}
	return added, nil
}

// ensureLinuxPolicyRules puts back the shared rules another program removed, while a session needs
// them: systemd-networkd drops every rule it did not make each time it sets a network card up.
func ensureLinuxPolicyRules() (bool, error) {
	linuxPolicyMu.Lock()
	defer linuxPolicyMu.Unlock()
	if linuxPolicyRefCount == 0 {
		return false, nil
	}
	return installLinuxPolicyRules()
}

// removeLinuxPolicyRules removes the shared ip rules, and any resolver's that a killed daemon left.
// Must only be called once no session still relies on them.
func removeLinuxPolicyRules() {
	for _, rule := range linuxPolicyRules() {
		_ = netlink.RuleDel(rule)
	}
	left, err := netlink.RuleListFiltered(netlink.FAMILY_V4,
		&netlink.Rule{Priority: resolverRulePriority, Table: policyRoutingTable},
		netlink.RT_FILTER_PRIORITY|netlink.RT_FILTER_TABLE)
	if err != nil {
		return
	}
	for i := range left {
		_ = netlink.RuleDel(&left[i])
	}
}

// linuxResolverRule sends lookups to one of the VPN's resolvers into the tunnel.
func linuxResolverRule(server netip.Addr) *netlink.Rule {
	rule := netlink.NewRule()
	rule.Family = unix.AF_INET
	rule.Priority = resolverRulePriority
	rule.Dst = &net.IPNet{IP: server.AsSlice(), Mask: net.CIDRMask(32, 32)}
	rule.Table = policyRoutingTable
	return rule
}

// ruledResolvers are the servers that need a rule. The lock keeps a public one out of Tailscale's
// interface as it is, and the daemon may have to reach that beside a tunnel that is down.
func ruledResolvers(servers []string) []netip.Addr {
	var out []netip.Addr
	for _, server := range servers {
		if addr, err := netip.ParseAddr(server); err == nil && platform.TailscaleMayCarry(addr) {
			out = append(out, addr)
		}
	}
	return out
}

// holdLinuxResolverRules adds the rules of a session's resolvers; ensureLinuxPolicyRules keeps them.
func holdLinuxResolverRules(servers []string) error {
	linuxPolicyMu.Lock()
	defer linuxPolicyMu.Unlock()
	var errs []error
	for _, server := range ruledResolvers(servers) {
		linuxResolverRefs[server]++
		if err := netlink.RuleAdd(linuxResolverRule(server)); err != nil && !errors.Is(err, os.ErrExist) {
			errs = append(errs, fmt.Errorf("add ip rule for resolver %s: %w", server, err))
		}
	}
	return errors.Join(errs...)
}

// releaseLinuxResolverRules removes the rules no other session holds.
func releaseLinuxResolverRules(servers []string) {
	linuxPolicyMu.Lock()
	defer linuxPolicyMu.Unlock()
	for _, server := range ruledResolvers(servers) {
		if linuxResolverRefs[server]--; linuxResolverRefs[server] > 0 {
			continue
		}
		delete(linuxResolverRefs, server)
		_ = netlink.RuleDel(linuxResolverRule(server))
	}
}

// clearPolicyRoutingTable takes our routes out of table 51820 once the last session releases it.
// wg-quick uses that table too, and without its route another VPN's traffic leaves in the clear.
func clearPolicyRoutingTable(tunnelIndex int, endpoints []routeSpec) {
	for _, family := range []int{netlink.FAMILY_V4, netlink.FAMILY_V6} {
		filter := &netlink.Route{Table: policyRoutingTable}
		routes, err := netlink.RouteListFiltered(family, filter, netlink.RT_FILTER_TABLE)
		if err != nil {
			continue
		}
		for i := range routes {
			if ownPolicyRoute(routes[i], tunnelIndex, endpoints) {
				_ = netlink.RouteDel(&routes[i])
			}
		}
	}
	linuxPolicyRouteMu.Lock()
	linuxPolicyRouteRefs = map[string]int{}
	linuxPolicyRouteMu.Unlock()
}

// ownPolicyRoute reports whether a route in table 51820 is ours: into our tunnel, to one of our
// endpoints, or the IPv6 blackhole.
func ownPolicyRoute(route netlink.Route, tunnelIndex int, endpoints []routeSpec) bool {
	if tunnelIndex > 0 && route.LinkIndex == tunnelIndex {
		return true
	}
	if isDefaultDst(route.Dst) {
		return route.Type == unix.RTN_UNREACHABLE
	}
	ones, bits := route.Dst.Mask.Size()
	return ones == bits && slices.ContainsFunc(endpoints, func(e routeSpec) bool {
		return route.Dst.IP.Equal(net.ParseIP(e.destination))
	})
}

type linuxGatewayInfo struct {
	gw        net.IP
	linkIndex int
}

// linuxDefaultGateway returns the current default gateway IP and link index
// for the given address family using netlink.
func linuxDefaultGateway(family string) (linuxGatewayInfo, error) {
	nlFamily := netlink.FAMILY_V4
	if family == "inet6" {
		nlFamily = netlink.FAMILY_V6
	}

	routes, err := netlink.RouteList(nil, nlFamily)
	if err != nil {
		return linuxGatewayInfo{}, fmt.Errorf("list routes: %w", err)
	}

	for _, route := range routes {
		if !isDefaultDst(route.Dst) {
			continue
		}
		if route.Gw != nil {
			return linuxGatewayInfo{gw: route.Gw, linkIndex: route.LinkIndex}, nil
		}
		if route.LinkIndex > 0 {
			return linuxGatewayInfo{linkIndex: route.LinkIndex}, nil
		}
	}
	return linuxGatewayInfo{}, errors.New("default gateway not found")
}

// isDefaultDst reports whether dst is 0.0.0.0/0 or ::/0; netlink returns
// either nil or an explicit zero CIDR depending on kernel/library version.
func isDefaultDst(dst *net.IPNet) bool {
	if dst == nil {
		return true
	}
	ones, _ := dst.Mask.Size()
	return ones == 0 && dst.IP.IsUnspecified()
}

// deleteLinuxInterface removes the network interface via netlink.
func deleteLinuxInterface(interfaceName string) error {
	link, err := netlink.LinkByName(interfaceName)
	if err != nil {
		return nil // already gone
	}
	return netlink.LinkDel(link)
}

// DNS management via D-Bus (systemd-resolved) or resolv.conf fallback.

// linuxResolvSymlinkBackup records whether /etc/resolv.conf was a symlink and
// where it pointed; tracked in linuxExtra since linuxDNSOverride has no field.
type linuxResolvSymlinkBackup struct {
	wasSymlink bool
	target     string
}

// setResolvedLink is applyLinuxDNSResolved, a var for tests.
var setResolvedLink = applyLinuxDNSResolved

// resolvedAnswersLookups reports whether programs ask systemd-resolved at all. It may run without: then
// resolv.conf names other resolvers, as one written by hand does. Some programs may still reach it
// through nsswitch.conf, but not all of them go by that.
func resolvedAnswersLookups() bool {
	data, err := os.ReadFile(resolvConfPath)
	if err != nil {
		return false
	}
	servers, _ := resolvConfEntries(string(data))
	return len(servers) > 0 && !slices.ContainsFunc(servers, func(s string) bool { return s != "127.0.0.53" && s != "127.0.0.54" })
}

// applyLinuxDNSServers tells systemd-resolved over D-Bus, and edits /etc/resolv.conf unless that is
// enough. keep is told what was there before that file changes. If only the file refuses, lookups go
// where it says, and the override's mode is that of systemd-resolved.
func applyLinuxDNSServers(interfaceName string, dnsServers []string, keep func(*linuxDNSOverride, linuxResolvSymlinkBackup)) (*linuxDNSOverride, linuxResolvSymlinkBackup, error) {
	if strings.TrimSpace(interfaceName) == "" {
		return nil, linuxResolvSymlinkBackup{}, errors.New("interface name required for DNS")
	}

	normalized := uniqueStringsPreserveOrder(dnsServers)
	if len(normalized) == 0 {
		return nil, linuxResolvSymlinkBackup{}, nil
	}

	link, err := setResolvedLink(interfaceName, normalized)
	if err == nil && resolvedAnswersLookups() {
		return link, linuxResolvSymlinkBackup{}, nil
	}

	override, backup, fallbackErr := applyLinuxDNSResolvConf(normalized, keep)
	if fallbackErr == nil {
		if err == nil {
			override.interfaceName = interfaceName // the link was told as well
		}
		return override, backup, nil
	}
	if err == nil {
		return link, linuxResolvSymlinkBackup{}, nil
	}

	return nil, linuxResolvSymlinkBackup{}, fmt.Errorf(
		"DNS setup failed via resolved (%v) and resolv.conf (%v)",
		err, fallbackErr,
	)
}

// applyLinuxDNSResolved sets DNS servers on the tunnel interface link via
// systemd-resolved's D-Bus API.
func applyLinuxDNSResolved(interfaceName string, dnsServers []string) (*linuxDNSOverride, error) {
	link, err := netlink.LinkByName(interfaceName)
	if err != nil {
		return nil, fmt.Errorf("lookup interface for resolved: %w", err)
	}
	ifIndex := link.Attrs().Index

	conn, err := dbus.SystemBus()
	if err != nil {
		return nil, fmt.Errorf("connect to system dbus: %w", err)
	}
	defer conn.Close()

	resolved := conn.Object("org.freedesktop.resolve1", "/org/freedesktop/resolve1")

	// Build DNS server array: each entry is (family int32, address []byte).
	type dnsEntry struct {
		Family  int32
		Address []byte
	}
	entries := make([]dnsEntry, 0, len(dnsServers))
	for _, server := range dnsServers {
		ip := net.ParseIP(strings.TrimSpace(server))
		if ip == nil {
			continue
		}
		if v4 := ip.To4(); v4 != nil {
			entries = append(entries, dnsEntry{Family: 2, Address: v4}) // AF_INET
		} else {
			entries = append(entries, dnsEntry{Family: 10, Address: ip.To16()}) // AF_INET6
		}
	}
	if len(entries) == 0 {
		return nil, errors.New("no valid DNS server IPs")
	}

	call := resolved.Call("org.freedesktop.resolve1.Manager.SetLinkDNS", 0,
		int32(ifIndex), entries)
	if call.Err != nil {
		return nil, fmt.Errorf("SetLinkDNS: %w", call.Err)
	}

	// Set routing domain "~." so all queries go through this link.
	type domainEntry struct {
		Domain      string
		RoutingOnly bool
	}
	domains := []domainEntry{{Domain: ".", RoutingOnly: true}}
	call = resolved.Call("org.freedesktop.resolve1.Manager.SetLinkDomains", 0,
		int32(ifIndex), domains)
	if call.Err != nil {
		// Revert DNS on failure.
		_ = resolved.Call("org.freedesktop.resolve1.Manager.RevertLink", 0, int32(ifIndex))
		return nil, fmt.Errorf("SetLinkDomains: %w", call.Err)
	}

	return &linuxDNSOverride{
		mode:          linuxDNSModeResolvedLink,
		interfaceName: interfaceName,
	}, nil
}

// Tailscale writes resolv.conf itself where systemd-resolved isn't asked. It moves the file it finds
// to the backup, forwards to the resolvers named there, and moves it back when it is turned off. To a
// change it answers by doing the same again. Vars for tests only.
var (
	resolvConfPath            = "/etc/resolv.conf"
	tailscaleResolvConfBackup = "/etc/resolv.pre-tailscale-backup.conf"
)

const (
	resolvConfHeader = "# Managed by PangeaVPN"
	// tailscaleResolvConfMark is what Tailscale knows its own file by.
	tailscaleResolvConfMark = "generated by tailscale"
)

type resolvConfOwner int

const (
	resolvConfForeign resolvConfOwner = iota
	resolvConfMissing
	resolvConfOurs
	resolvConfTailscale
)

// resolvConfOwnerOf never takes a symlink for ours or Tailscale's: both write the file itself.
func resolvConfOwnerOf(path string) resolvConfOwner {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return resolvConfMissing
	}
	if err != nil || !info.Mode().IsRegular() {
		return resolvConfForeign
	}
	data, err := os.ReadFile(path)
	switch {
	case err != nil:
		return resolvConfForeign
	case strings.Contains(string(data), resolvConfHeader): // first: older versions kept Tailscale's mark below it
		return resolvConfOurs
	case strings.Contains(string(data), tailscaleResolvConfMark):
		return resolvConfTailscale
	}
	return resolvConfForeign
}

// applyLinuxDNSResolvConf replaces /etc/resolv.conf via rename rather than
// following a generator's symlink (systemd-resolved, resolvconf) through to its target.
func applyLinuxDNSResolvConf(dnsServers []string, keep func(*linuxDNSOverride, linuxResolvSymlinkBackup)) (*linuxDNSOverride, linuxResolvSymlinkBackup, error) {
	override, backup, err := snapshotResolvConf()
	if err != nil {
		return nil, backup, err
	}
	if keep != nil {
		keep(override, backup)
	}
	rendered := renderResolvConf(override.resolvConfData, dnsServers)
	if err := atomicReplaceFile(resolvConfPath, rendered, override.resolvConfMode); err != nil {
		return nil, backup, fmt.Errorf("write %s: %w", resolvConfPath, err)
	}
	return override, backup, nil
}

// snapshotResolvConf reads what a disconnect has to put back. That is never Tailscale's file, which
// is dead once Tailscale is off, but the one Tailscale has set aside for it.
func snapshotResolvConf() (*linuxDNSOverride, linuxResolvSymlinkBackup, error) {
	override := &linuxDNSOverride{
		mode:           linuxDNSModeResolvConf,
		resolvConfPath: resolvConfPath,
		resolvConfMode: 0o644,
	}
	var backup linuxResolvSymlinkBackup

	path := resolvConfPath
	if owner := resolvConfOwnerOf(path); owner == resolvConfTailscale || owner == resolvConfMissing {
		path = tailscaleResolvConfBackup
	}
	lst, lstatErr := os.Lstat(path)
	switch {
	case lstatErr == nil && lst.Mode()&os.ModeSymlink != 0:
		target, readErr := os.Readlink(path)
		if readErr != nil {
			return nil, backup, fmt.Errorf("readlink %s: %w", path, readErr)
		}
		override.resolvConfHad = true
		backup.wasSymlink = true
		backup.target = target
		if existing, readErr := os.ReadFile(path); readErr == nil {
			override.resolvConfData = existing
		} else if !errors.Is(readErr, os.ErrNotExist) {
			return nil, backup, fmt.Errorf("read %s: %w", path, readErr)
		}
	case lstatErr == nil:
		override.resolvConfHad = true
		override.resolvConfMode = lst.Mode().Perm()
		existing, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, backup, fmt.Errorf("read %s: %w", path, readErr)
		}
		override.resolvConfData = existing
	case errors.Is(lstatErr, os.ErrNotExist):
		override.resolvConfHad = false
	default:
		return nil, backup, fmt.Errorf("lstat %s: %w", path, lstatErr)
	}
	return override, backup, nil
}

// atomicReplaceFile renames a temp file over path, replacing the directory
// entry itself rather than following a symlink the way os.WriteFile does.
func atomicReplaceFile(path string, data []byte, mode os.FileMode) error {
	if mode == 0 {
		mode = 0o644
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".resolv.conf.pangea-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()

	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		os.Remove(tmpPath)
		return writeErr
	}
	if closeErr != nil {
		os.Remove(tmpPath)
		return closeErr
	}
	if err := os.Chmod(tmpPath, mode); err != nil {
		os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}

// renderResolvConf keeps the search domains and options of the file it replaces, but no comments: they
// say who wrote that one, and Tailscale takes ours for its own by them and goes on using the old
// resolvers.
func renderResolvConf(previous []byte, dnsServers []string) []byte {
	normalizedPrevious := strings.ReplaceAll(string(previous), "\r\n", "\n")
	lines := strings.Split(normalizedPrevious, "\n")

	preserved := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(trimmed), "nameserver ") {
			continue
		}
		if trimmed == "" || trimmed[0] == '#' || trimmed[0] == ';' {
			continue
		}
		preserved = append(preserved, line)
	}

	out := make([]string, 0, len(preserved)+len(dnsServers)+1)
	out = append(out, resolvConfHeader)
	for _, server := range dnsServers {
		trimmed := strings.TrimSpace(server)
		if trimmed != "" {
			out = append(out, "nameserver "+trimmed)
		}
	}
	out = append(out, preserved...)
	return []byte(strings.Join(out, "\n") + "\n")
}

// restoreLinuxDNSServers reverses the DNS changes made by applyLinuxDNSServers.
func restoreLinuxDNSServers(override *linuxDNSOverride, backup linuxResolvSymlinkBackup) error {
	if override == nil {
		return nil
	}

	switch override.mode {
	case linuxDNSModeResolvedLink:
		if strings.TrimSpace(override.interfaceName) == "" {
			return errors.New("interface name required to revert resolved DNS")
		}
		return clearResolvedLink(override.interfaceName)

	case linuxDNSModeResolvConf:
		// First, as the file that goes back may be systemd-resolved's own list of servers, and Tailscale
		// reads that only once.
		if override.interfaceName != "" {
			_ = clearResolvedLink(override.interfaceName)
		}
		return restoreResolvConf(override, backup)

	default:
		return fmt.Errorf("unsupported DNS mode: %s", override.mode)
	}
}

// clearResolvedLink is a var for tests.
var clearResolvedLink = revertLinuxDNSResolved

func revertLinuxDNSResolved(interfaceName string) error {
	link, err := netlink.LinkByName(strings.TrimSpace(interfaceName))
	if err != nil {
		return nil // interface already removed, resolved auto-reverts
	}
	conn, err := dbus.SystemBus()
	if err != nil {
		return fmt.Errorf("dbus connect for DNS revert: %w", err)
	}
	defer conn.Close()
	resolved := conn.Object("org.freedesktop.resolve1", "/org/freedesktop/resolve1")
	call := resolved.Call("org.freedesktop.resolve1.Manager.RevertLink", 0,
		int32(link.Attrs().Index))
	if call.Err != nil {
		return fmt.Errorf("RevertLink: %w", call.Err)
	}
	return nil
}

// resolvConfInUse reports whether lookups still go by the file we wrote: it is in place, or Tailscale
// has it as its backup. Otherwise another program has written a newer one since.
func resolvConfInUse(path string) bool {
	switch resolvConfOwnerOf(path) {
	case resolvConfOurs, resolvConfMissing:
		return true
	case resolvConfTailscale:
		owner := resolvConfOwnerOf(tailscaleResolvConfBackup)
		return owner == resolvConfOurs || owner == resolvConfMissing
	}
	return false
}

// restoreResolvConf puts back what was there before the VPN. A running Tailscale takes that up as it
// did ours, but only if the file is never missing on the way.
func restoreResolvConf(override *linuxDNSOverride, backup linuxResolvSymlinkBackup) error {
	path := strings.TrimSpace(override.resolvConfPath)
	if path == "" {
		path = resolvConfPath
	}
	if !resolvConfInUse(path) {
		return nil
	}
	if backup.wasSymlink {
		// The generator's symlink, not stale captured content over whatever it has since regenerated.
		if err := atomicReplaceSymlink(path, backup.target); err != nil {
			return fmt.Errorf("restore resolv.conf symlink: %w", err)
		}
		return nil
	}
	if override.resolvConfHad {
		return atomicReplaceFile(path, override.resolvConfData, override.resolvConfMode)
	}
	if resolvConfOwnerOf(path) == resolvConfTailscale {
		return atomicReplaceFile(path, nil, 0o644) // for Tailscale to let go of ours
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

// atomicReplaceSymlink is atomicReplaceFile for a symlink.
func atomicReplaceSymlink(path, target string) error {
	tmpPath := filepath.Join(filepath.Dir(path), fmt.Sprintf(".resolv.conf.pangea-%d", os.Getpid()))
	_ = os.Remove(tmpPath)
	if err := os.Symlink(target, tmpPath); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		os.Remove(tmpPath)
		return err
	}
	return nil
}

// remindTailscale puts our file in place once more after Tailscale has set it aside. Tailscale may have
// read the one before just as we wrote ours, and then goes on asking the old resolvers. Once will do:
// from now on it finds ours whenever it looks.
func remindTailscale(dns *linuxDNSOverride) error {
	if dns.tailscaleTold || resolvConfOwnerOf(dns.resolvConfPath) != resolvConfTailscale || resolvConfOwnerOf(tailscaleResolvConfBackup) != resolvConfOurs {
		return nil
	}
	ours, err := os.ReadFile(tailscaleResolvConfBackup)
	if err == nil {
		err = atomicReplaceFile(dns.resolvConfPath, ours, dns.resolvConfMode)
	}
	dns.tailscaleTold = err == nil
	return err
}

// ensureSessionDNS writes resolv.conf again once another program has, as NetworkManager does on a new
// network. What that wrote is then what a disconnect puts back. A resolved link keeps its servers.
func ensureSessionDNS(session *tunnelSession, want []string) (bool, error) {
	dns := session.linuxDNSOverride
	if dns == nil || dns.mode != linuxDNSModeResolvConf {
		return false, nil
	}
	if resolvConfInUse(dns.resolvConfPath) {
		return false, remindTailscale(dns)
	}
	tunnelKey, extra := linuxExtraOf(session.interfaceName)
	if extra == nil {
		return false, nil
	}
	var kept error
	override, backup, err := applyLinuxDNSResolvConf(want, func(override *linuxDNSOverride, backup linuxResolvSymlinkBackup) {
		kept = persistLinuxSessionState(tunnelKey, newLinuxPersistedSession(session.interfaceName,
			session.linuxAllowedIPs, session.endpointRoutes, extra.endpointRouteOwnership, override, backup))
	})
	if err != nil {
		return false, errors.Join(err, kept)
	}
	override.interfaceName = dns.interfaceName
	session.linuxDNSOverride, extra.dnsSymlinkBackup = override, backup
	return true, kept
}

// linuxBypassGateway picks a non-tunnel default gateway, accepting a
// link-scope one with no gateway address to match linuxDefaultGateway.
func linuxBypassGateway(tunnelIndex int) (linuxGatewayInfo, bool, error) {
	routes, err := netlink.RouteList(nil, netlink.FAMILY_V4)
	if err != nil {
		return linuxGatewayInfo{}, false, fmt.Errorf("list routes: %w", err)
	}
	gateway, found := pickBypassGateway(routes, tunnelIndex)
	return gateway, found, nil
}

// pickBypassGateway takes the default route the host itself uses: the lowest metric, and the
// kernel's own order between equals. A host with cable and Wi-Fi has two.
func pickBypassGateway(routes []netlink.Route, tunnelIndex int) (linuxGatewayInfo, bool) {
	var best linuxGatewayInfo
	metric := 0
	found := false
	for _, route := range routes {
		if !isDefaultDst(route.Dst) || route.LinkIndex == tunnelIndex || route.LinkIndex <= 0 {
			continue
		}
		if route.Gw != nil && route.Gw.IsUnspecified() {
			continue
		}
		if found && route.Priority >= metric {
			continue
		}
		best = linuxGatewayInfo{linkIndex: route.LinkIndex, gw: route.Gw}
		metric = route.Priority
		found = true
	}
	return best, found
}

// gatewaysEqual compares two possibly-nil gateway addresses; nil means a
// link-scope default with no gateway of its own.
func gatewaysEqual(a, b net.IP) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(b)
}

// ensureLinuxBypassRoute points one table's host route at gateway. It uses
// RouteReplace (one netlink message) so there is no delete/add gap.
func ensureLinuxBypassRoute(destination *net.IPNet, gateway linuxGatewayInfo, table int) (bool, error) {
	filter := &netlink.Route{Dst: destination, Table: table}
	existing, err := netlink.RouteListFiltered(netlink.FAMILY_V4, filter, netlink.RT_FILTER_DST|netlink.RT_FILTER_TABLE)
	if err != nil {
		return false, fmt.Errorf("list route %s in table %d: %w", destination.String(), table, err)
	}
	for _, route := range existing {
		if route.LinkIndex == gateway.linkIndex && gatewaysEqual(route.Gw, gateway.gw) {
			return false, nil
		}
	}

	replacement := &netlink.Route{Dst: destination, Gw: gateway.gw, LinkIndex: gateway.linkIndex, Table: table}
	if err := netlink.RouteReplace(replacement); err != nil {
		return false, fmt.Errorf("re-pin route %s in table %d: %w", destination.String(), table, err)
	}
	return true, nil
}

// ensureSessionEndpointRoutes re-pins the endpoint bypass routes to the host's
// current default gateway in both tables, reporting whether it repaired anything.
func ensureSessionEndpointRoutes(_ context.Context, session *tunnelSession, _ map[uint64]struct{}) (bool, error) {
	if session == nil || len(session.endpointRoutes) == 0 {
		return false, nil
	}

	tunnelIndex := 0
	if link, err := netlink.LinkByName(session.interfaceName); err == nil {
		tunnelIndex = link.Attrs().Index
	}
	// No off-tunnel gateway to pin to right now: mid-roam, or the link is down.
	// A quiet skip leaves it for a later tick instead of logging every 3s.
	gateway, ok, err := linuxBypassGateway(tunnelIndex)
	if err != nil {
		return false, err
	}
	if !ok {
		return false, nil
	}

	repaired := false
	var errs []error
	for _, endpointRoute := range session.endpointRoutes {
		if endpointRoute.family != "inet" {
			continue
		}
		ip := net.ParseIP(endpointRoute.destination)
		if ip == nil {
			continue
		}
		destination := &net.IPNet{IP: ip, Mask: net.CIDRMask(32, 32)}

		for _, table := range []int{unix.RT_TABLE_MAIN, policyRoutingTable} {
			changed, err := ensureLinuxBypassRoute(destination, gateway, table)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			repaired = repaired || changed
		}
	}

	return repaired, errors.Join(errs...)
}

// Crash recovery: persist pre-state so a fresh daemon can undo it.

type linuxPersistedRoute struct {
	Family      string `json:"family"`
	Destination string `json:"destination"`
	OwnsMain    bool   `json:"ownsMain"`
	OwnsPolicy  bool   `json:"ownsPolicy"`
}

type linuxPersistedDNS struct {
	Mode                    string `json:"mode"`
	InterfaceName           string `json:"interfaceName"`
	ResolvConfPath          string `json:"resolvConfPath"`
	ResolvConfData          []byte `json:"resolvConfData"`
	ResolvConfMode          uint32 `json:"resolvConfMode"`
	ResolvConfHad           bool   `json:"resolvConfHad"`
	ResolvConfWasSymlink    bool   `json:"resolvConfWasSymlink"`
	ResolvConfSymlinkTarget string `json:"resolvConfSymlinkTarget"`
}

func newLinuxPersistedDNS(override *linuxDNSOverride, backup linuxResolvSymlinkBackup) *linuxPersistedDNS {
	if override == nil {
		return nil
	}
	return &linuxPersistedDNS{
		Mode:                    string(override.mode),
		InterfaceName:           override.interfaceName,
		ResolvConfPath:          override.resolvConfPath,
		ResolvConfData:          override.resolvConfData,
		ResolvConfMode:          uint32(override.resolvConfMode),
		ResolvConfHad:           override.resolvConfHad,
		ResolvConfWasSymlink:    backup.wasSymlink,
		ResolvConfSymlinkTarget: backup.target,
	}
}

func (d *linuxPersistedDNS) toOverride() (*linuxDNSOverride, linuxResolvSymlinkBackup) {
	override := &linuxDNSOverride{
		mode:           linuxDNSMode(d.Mode),
		interfaceName:  d.InterfaceName,
		resolvConfPath: d.ResolvConfPath,
		resolvConfData: d.ResolvConfData,
		resolvConfMode: os.FileMode(d.ResolvConfMode),
		resolvConfHad:  d.ResolvConfHad,
	}
	backup := linuxResolvSymlinkBackup{wasSymlink: d.ResolvConfWasSymlink, target: d.ResolvConfSymlinkTarget}
	return override, backup
}

type linuxPersistedSession struct {
	InterfaceName  string                `json:"interfaceName"`
	AllowedIPs     []string              `json:"allowedIPs"`
	EndpointRoutes []linuxPersistedRoute `json:"endpointRoutes"`
	DNS            *linuxPersistedDNS    `json:"dns,omitempty"`
}

func newLinuxPersistedSession(interfaceName string, allowedIPs []string, endpointRoutes []routeSpec, ownership map[string]routeOwnership, dnsOverride *linuxDNSOverride, backup linuxResolvSymlinkBackup) *linuxPersistedSession {
	routes := make([]linuxPersistedRoute, 0, len(endpointRoutes))
	for _, r := range endpointRoutes {
		own := ownership[routeOwnershipKey(r)]
		routes = append(routes, linuxPersistedRoute{
			Family: r.family, Destination: r.destination,
			OwnsMain: own.ownsMain, OwnsPolicy: own.ownsPolicy,
		})
	}
	return &linuxPersistedSession{
		InterfaceName:  interfaceName,
		AllowedIPs:     allowedIPs,
		EndpointRoutes: routes,
		DNS:            newLinuxPersistedDNS(dnsOverride, backup),
	}
}

func linuxSessionStateDir() (string, error) {
	dir, err := platform.AppSupportDir()
	if err != nil {
		return "", err
	}
	stateDir := filepath.Join(dir, "wg-linux-sessions")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", fmt.Errorf("create linux session state dir: %w", err)
	}
	return stateDir, nil
}

func linuxSessionStateFile(tunnelKey string) (string, error) {
	dir, err := linuxSessionStateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, tunnelKey+".json"), nil
}

// persistLinuxSessionState writes the network pre-state to disk so a fresh
// daemon can undo it if this process dies before Stop runs.
func persistLinuxSessionState(tunnelKey string, session *linuxPersistedSession) error {
	path, err := linuxSessionStateFile(tunnelKey)
	if err != nil {
		return err
	}
	data, err := json.Marshal(session)
	if err != nil {
		return fmt.Errorf("marshal linux session state: %w", err)
	}
	return os.WriteFile(path, data, 0o600)
}

// clearLinuxSessionState removes the persisted pre-state after a normal stop
// or a completed startup restore.
func clearLinuxSessionState(tunnelKey string) {
	path, err := linuxSessionStateFile(tunnelKey)
	if err != nil {
		return
	}
	_ = os.Remove(path)
}

// restoreOrphanedLinuxNetworkState undoes network changes left behind by a
// daemon process that died before Stop ran, using state persisted at Start.
func restoreOrphanedLinuxNetworkState() {
	dir, err := linuxSessionStateDir()
	if err != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return
	}

	recovered := false
	var endpoints []routeSpec
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			continue
		}
		var persisted linuxPersistedSession
		if err := json.Unmarshal(data, &persisted); err != nil {
			_ = os.Remove(path)
			continue
		}
		recovered = true

		if persisted.DNS != nil {
			override, backup := persisted.DNS.toOverride()
			_ = restoreLinuxDNSServers(override, backup)
		}

		routes := make([]routeSpec, 0, len(persisted.EndpointRoutes))
		ownership := make(map[string]routeOwnership, len(persisted.EndpointRoutes))
		for _, r := range persisted.EndpointRoutes {
			route := routeSpec{family: r.Family, destination: r.Destination}
			routes = append(routes, route)
			ownership[routeOwnershipKey(route)] = routeOwnership{ownsMain: r.OwnsMain, ownsPolicy: r.OwnsPolicy}
		}
		removeLinuxEndpointRoutes(routes, ownership)
		endpoints = append(endpoints, routes...)

		_ = os.Remove(path)
	}

	// A fresh process owns no live sessions, so the shared rules and our routes always go here,
	// independent of ref counts. The dead tunnel took its own routes along.
	if recovered {
		removeLinuxPolicyRules()
		clearPolicyRoutingTable(0, endpoints)
	}
}
