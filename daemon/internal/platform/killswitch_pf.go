package platform

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strings"
)

const (
	pfBlockOut = "block out quick all"
	pfBlockIn  = "block in quick all"
)

var tunnelNamePattern = regexp.MustCompile(`^[a-zA-Z0-9]+$`)

// pfSplitAnchor is the child anchor holding the split rules in kernel memory only:
// the boot job reloads the anchor file, which must never re-arm them.
const pfSplitAnchor = "split"

// Untagged so the ruleset text is testable off-macOS; applying it lives in
// killswitch_darwin.go.

// buildPFRules generates the PF ruleset for the kill-switch anchor file; the split and Tailscale
// rules go to the child anchors it hooks (pfSplitRules, pfTailscaleRules), never into the file.
func buildPFRules(r ksRules) (string, error) {
	tunnelInterface := r.Tunnel
	if tunnelInterface != "" && !tunnelNamePattern.MatchString(tunnelInterface) {
		return "", fmt.Errorf("invalid tunnel interface name %q", tunnelInterface)
	}

	var rules []string

	// Loopback must be stateless: macOS pf drops stateful loopback TCP
	// (unchecksummed TSO segments), which cut the app off from the daemon.
	rules = append(rules, "pass out quick on lo0 all no state")
	rules = append(rules, "pass in quick on lo0 all no state")

	// Ahead of the endpoint and resolver rules: Tailscale's own resolver answers on its interface,
	// and our endpoints must never go there.
	rules = append(rules, fmt.Sprintf("anchor %q", pfTailscaleAnchor))

	// Allow traffic to VPN transport endpoint IPs, v4 and v6 alike.
	for _, ip := range r.EndpointIPs {
		if strings.Contains(ip, ":") {
			rules = append(rules, fmt.Sprintf("pass out quick inet6 proto { tcp udp } to %s", ip))
			continue
		}
		rules = append(rules, fmt.Sprintf("pass out quick inet proto { tcp udp } to %s", ip))
	}

	// DHCP: requests go to broadcast only; the reply comes back from the server.
	rules = append(rules, "pass out quick inet proto udp from any port 68 to 255.255.255.255 port 67")
	rules = append(rules, "pass in quick inet proto udp from any port 67 to any port 68")

	// The tunnel pass precedes every LAN rule so a tunnel-side resolver is not
	// caught by the LAN resolver blocks below.
	if tunnelInterface != "" {
		// Bound to the tunnel: any other state would also pass the flow's next packet on the
		// physical interface, should the routes into the tunnel go before the app does.
		for _, traffic := range pfFromTunnel(r.TunnelAddrs) {
			rules = append(rules, fmt.Sprintf("pass out quick on %s %s keep state (if-bound)", tunnelInterface, traffic))
		}
	}

	if r.AllowLAN {
		rules = append(rules, pfAllowLANRules()...)
	}
	rules = append(rules, fmt.Sprintf("anchor %q", pfSplitAnchor))
	rules = append(rules, fmt.Sprintf("anchor %q", pfSteerAnchor))

	// quick, or the last matching rule would win: macOS adds anchors of its own after ours, and the
	// one for Internet Sharing and virtual machines passes everything on the network card.
	rules = append(rules, pfBlockOut, pfBlockIn)

	return strings.Join(rules, "\n") + "\n", nil
}

// pfFromTunnel is what may go into the tunnel, in pf's words: what has its address. A daemon that
// crashed takes its tunnel with it, and another VPN's can get the same number before the next one runs.
func pfFromTunnel(addrs []string) []string {
	var v4, v6, traffic []string
	for _, a := range addrs {
		switch ip, err := netip.ParseAddr(a); {
		case err != nil:
		case ip.Is4():
			v4 = append(v4, ip.String())
		default:
			v6 = append(v6, ip.String())
		}
	}
	if v4 != nil {
		traffic = append(traffic, "inet from { "+strings.Join(v4, " ")+" }")
	}
	if v6 != nil {
		traffic = append(traffic, "inet6 from { "+strings.Join(v6, " ")+" }")
	}
	if traffic == nil {
		return []string{"all"} // not known: the VPN has to work all the same
	}
	return traffic
}

// pfAnchorBlocks reads pfctl's listing of our anchor: is the rule there that stops what nothing
// before it let through?
func pfAnchorBlocks(anchorRules string) bool {
	return slices.ContainsFunc(strings.Split(anchorRules, "\n"), func(line string) bool {
		f := strings.Fields(line)
		return len(f) > 1 && f[0] == "block" && strings.HasSuffix(strings.Join(f, " "), " out quick all")
	})
}

// pfCallsAnchor reads pfctl's listing of the main ruleset. pf keeps an anchor's rules when the
// ruleset that called it is flushed or replaced, and evaluates none of them.
func pfCallsAnchor(mainRules, anchor string) bool {
	want := fmt.Sprintf("anchor %q all", anchor)
	return slices.ContainsFunc(strings.Split(mainRules, "\n"), func(line string) bool {
		return strings.TrimSpace(line) == want
	})
}

// pfConfWithAnchor returns conf with our two lines at its end, and whether that changed it: one of
// them alone loads a lock that pf never evaluates, or evaluates one that is never loaded.
func pfConfWithAnchor(conf, anchorLine, loadLine string) (string, bool) {
	var kept []string
	have := map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSuffix(conf, "\n"), "\n") {
		if t := strings.TrimSpace(line); t == anchorLine || t == loadLine {
			have[t] = true
			continue
		}
		kept = append(kept, line)
	}
	if have[anchorLine] && have[loadLine] {
		return conf, false
	}
	return strings.Join(append(kept, anchorLine, loadLine), "\n") + "\n", true
}

// pfAllowLANRules opens the LAN both ways for captive portals and local devices,
// except to resolvers: a LAN router on 53/853 would carry every lookup outside.
func pfAllowLANRules() []string {
	var rules []string
	for _, cidr := range LANAllowPrefixes {
		rules = append(rules, fmt.Sprintf("block out quick inet proto { tcp udp } to %s port { 53 853 }", cidr))
	}
	for _, cidr := range LANAllowPrefixesV6 {
		rules = append(rules, fmt.Sprintf("block out quick inet6 proto { tcp udp } to %s port { 53 853 }", cidr))
	}
	for _, cidr := range LANAllowPrefixes {
		rules = append(rules, fmt.Sprintf("pass out quick inet to %s", cidr))
		if pfUnicastSource(cidr) {
			rules = append(rules, fmt.Sprintf("pass in quick inet from %s", cidr))
		}
	}
	for _, cidr := range LANAllowPrefixesV6 {
		rules = append(rules, fmt.Sprintf("pass out quick inet6 to %s", cidr))
		if pfUnicastSource(cidr) {
			rules = append(rules, fmt.Sprintf("pass in quick inet6 from %s", cidr))
		}
	}
	return rules
}

// pfKillArgs ends flows between each local address and each range, both ways. A
// lone `-k <cidr>` would also end every outbound state whose local address is in it.
func pfKillArgs(locals []netip.Addr, cidrs []string) [][]string {
	var out [][]string
	for _, cidr := range cidrs {
		for _, local := range locals {
			if !local.Is4() {
				continue // the ranges are all IPv4
			}
			host := netip.PrefixFrom(local, local.BitLen()).String()
			out = append(out, []string{"-k", host, "-k", cidr}, []string{"-k", cidr, "-k", host})
		}
	}
	return out
}

// pfKillLANArgs ends every flow with the ranges Allow LAN had opened, whichever side opened it. Only
// what came in needs our own addresses: `-k <range> -k 0.0.0.0/0` would end all that leaves from a
// private address, our transport's connection with it.
func pfKillLANArgs(locals []netip.Addr) [][]string {
	var out [][]string
	for _, lan := range []struct {
		any  string
		v4   bool
		list []string
	}{{"0.0.0.0/0", true, LANAllowPrefixes}, {"::/0", false, LANAllowPrefixesV6}} {
		for _, cidr := range lan.list {
			out = append(out, []string{"-k", lan.any, "-k", cidr})
			if !pfUnicastSource(cidr) {
				continue
			}
			for _, local := range locals {
				if local.Is4() == lan.v4 {
					out = append(out, []string{"-k", cidr, "-k", netip.PrefixFrom(local, local.BitLen()).String()})
				}
			}
		}
	}
	return out
}

// pfKillLocalAddrs lists the host's addresses off the tunnel: flows from the tunnel address stay in
// the tunnel, which the lock still passes.
func pfKillLocalAddrs(tunnel string) ([]netip.Addr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, iface := range ifaces {
		if iface.Name == tunnel || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			n, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			if a, ok := netip.AddrFromSlice(n.IP); ok && !a.IsLoopback() {
				out = append(out, a.Unmap())
			}
		}
	}
	return out, nil
}

// pfUnicastSource: multicast and broadcast never appear as a source address.
func pfUnicastSource(cidr string) bool {
	return cidr != "224.0.0.0/4" && cidr != "255.255.255.255/32" && cidr != "ff02::/16"
}

// pfSplitRules lets excluded ranges and the egress group out, resolvers excepted. No pass in:
// replies ride the pass out's state, so a host in a range gets no unsolicited way in.
func pfSplitRules(split splitPermits, egressGID int) []string {
	cidrs := renderableSplitCIDRs(split.CIDRs)
	var rules []string
	for _, cidr := range cidrs {
		rules = append(rules, fmt.Sprintf("block out quick inet proto { tcp udp } to %s port { 53 853 }", cidr))
	}
	for _, cidr := range cidrs {
		rules = append(rules, fmt.Sprintf("pass out quick inet to %s", cidr))
	}
	if split.Egress && egressGID > 0 {
		rules = append(rules, fmt.Sprintf("block out quick proto { tcp udp } to any port { 53 853 } group %d", egressGID))
		rules = append(rules, fmt.Sprintf("pass out quick inet proto { tcp udp } from any to any group %d", egressGID))
	}
	return append(rules, pfDaemonEgressRules(split.DaemonIPs, egressGID)...)
}

// pfDaemonEgressRules passes only the egress broker's memberless group, which carries the
// daemon's pinned sockets and nothing else; without a verified gid nothing passes at all.
func pfDaemonEgressRules(ips []string, egressGID int) []string {
	if egressGID <= 0 {
		return nil
	}
	var rules []string
	for _, ip := range renderableDaemonIPs(ips, true) {
		rules = append(rules,
			fmt.Sprintf("block out quick inet proto { tcp udp } to %s port { 53 853 }", ip),
			fmt.Sprintf("pass out quick inet proto tcp to %s group %d", ip, egressGID))
	}
	return rules
}
