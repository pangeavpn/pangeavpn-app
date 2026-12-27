package platform

import (
	"fmt"
	"net"
	"strings"
)

const (
	nftTableName = "pangeavpn_killswitch"
	nftFamily    = "inet"
)

// Untagged so the ruleset text is testable off-Linux; applying it lives in
// killswitch_linux.go.

// nftScript puts the lock in force in one transaction, over whatever lock there is. That one's rules
// are swapped, but its chains stay: the kernel hooks up a new chain with its policy still at accept,
// and unhooks the old one, so that replacing the table lets a stray packet out now and then.
func nftScript(r ksRules) string {
	return fmt.Sprintf("add table %[1]s %[2]s\nflush table %[1]s %[2]s\n", nftFamily, nftTableName) + buildNFTRuleset(r)
}

// buildNFTRuleset generates a complete nftables ruleset for the kill switch. Each chain ends in a
// drop of its own, for the moment in which its policy does not apply yet.
func buildNFTRuleset(r ksRules) string {
	var b strings.Builder
	cidrs := renderableSplitCIDRs(r.Split.CIDRs)

	fmt.Fprintf(&b, "table %s %s {\n", nftFamily, nftTableName)
	fmt.Fprintf(&b, "  chain output {\n")
	fmt.Fprintf(&b, "    type filter hook output priority 0; policy drop;\n")
	fmt.Fprintf(&b, "\n")

	// Allow loopback.
	fmt.Fprintf(&b, "    oifname \"lo\" accept\n")

	// Allow DHCP, scoped to broadcast so it can't be used to reach an
	// arbitrary remote host on udp/67, and to IPv4 only.
	fmt.Fprintf(&b, "    meta nfproto ipv4 udp sport 68 udp dport 67 ip daddr 255.255.255.255 accept\n")

	writeNFTTailscale(&b)

	// Allow traffic to endpoint IPs.
	for _, ip := range r.EndpointIPs {
		if strings.Contains(ip, ":") {
			continue
		}
		fmt.Fprintf(&b, "    ip daddr %s accept\n", ip)
	}

	// Allow IPv4 traffic on tunnel interface.
	if r.Tunnel != "" {
		fmt.Fprintf(&b, "    meta nfproto ipv4 oifname \"%s\" accept\n", r.Tunnel)
	}

	daemonIPs := renderableDaemonIPs(r.Split.DaemonIPs, true)
	if r.AllowLAN || len(cidrs) > 0 || r.Split.Egress || len(daemonIPs) > 0 {
		writeNFTResolverDrops(&b)
	}
	if r.Split.Egress {
		fmt.Fprintf(&b, "    meta nfproto ipv4 meta mark %s accept\n", splitEgressMark)
	}
	// Only the daemon's marked sockets: an unmarked app reaching a shared CDN address
	// off-tunnel would leak every site that edge serves.
	for _, ip := range daemonIPs {
		fmt.Fprintf(&b, "    ip daddr %s meta mark %s accept\n", ip, splitEgressMark)
	}

	// Allow LAN ranges so captive portals and gateway probes work on
	// restrictive WiFi. Only applied when the user opts in.
	if r.AllowLAN {
		for _, cidr := range LANAllowPrefixes {
			fmt.Fprintf(&b, "    ip daddr %s accept\n", cidr)
		}
	}
	for _, cidr := range cidrs {
		fmt.Fprintf(&b, "    ip daddr %s accept\n", cidr)
	}

	fmt.Fprintf(&b, "    drop\n  }\n")
	writeNFTForwardChain(&b, r, cidrs)
	fmt.Fprintf(&b, "}\n")

	return b.String()
}

// writeNFTTailscale settles everything bound for Tailscale's interface, ahead of the endpoint
// and resolver rules: its own resolver answers there, and our endpoints must never go there.
func writeNFTTailscale(b *strings.Builder) {
	fmt.Fprintf(b, "    oifname \"%s\" ip daddr { %s } accept\n", TailscaleInterface, tailscaleDestinationList(", "))
	fmt.Fprintf(b, "    oifname \"%s\" ip6 daddr %s accept\n", TailscaleInterface, tailscaleDestinationV6)
	fmt.Fprintf(b, "    oifname \"%s\" drop\n", TailscaleInterface)
}

// writeNFTResolverDrops keeps lookups behind the tunnel once anything else may
// leave. Placed after the tunnel accept, so only an off-tunnel resolver is caught.
func writeNFTResolverDrops(b *strings.Builder) {
	fmt.Fprintf(b, "    udp dport { 53, 853 } drop\n")
	fmt.Fprintf(b, "    tcp dport { 53, 853 } drop\n")
}

// outerBridge is a bridge with a way off this host: a network card is one of its ports, or the
// default route goes out of it. MAC is the host's own address on it.
type outerBridge struct{ Name, MAC string }

// writeNFTForwardChain covers what the output hook never sees: packets the
// host routes for containers and VMs. Same policy as the host's own traffic.
func writeNFTForwardChain(b *strings.Builder, r ksRules, cidrs []string) {
	tunnelInterface, allowLAN := r.Tunnel, r.AllowLAN
	fmt.Fprintf(b, "  chain forward {\n")
	fmt.Fprintf(b, "    type filter hook forward priority 0; policy drop;\n")
	fmt.Fprintf(b, "\n")
	writeNFTBridgeRules(b, r.OuterBridges)

	if tunnelInterface != "" {
		fmt.Fprintf(b, "    meta nfproto ipv4 oifname \"%s\" accept\n", tunnelInterface)
		fmt.Fprintf(b, "    meta nfproto ipv4 iifname \"%s\" accept\n", tunnelInterface)
	}

	if allowLAN || len(cidrs) > 0 {
		writeNFTResolverDrops(b)
	}
	if allowLAN {
		for _, cidr := range LANAllowPrefixes {
			fmt.Fprintf(b, "    ip daddr %s accept\n", cidr)
		}
	}
	// Routed guests' replies come back by source: oifkind only covers bridged ones.
	// Reply direction only, or a guest inside the range could reach anywhere.
	for _, cidr := range cidrs {
		fmt.Fprintf(b, "    ip daddr %s accept\n", cidr)
		fmt.Fprintf(b, "    ip saddr %s ct direction reply accept\n", cidr)
	}

	fmt.Fprintf(b, "    drop\n  }\n")
}

// writeNFTBridgeRules lets guests on this host reach each other: br_netfilter runs bridged frames
// through the forward hook too, and a packet routed to an inner bridge stays on the host. Over an
// outer bridge only bridged frames pass. A routed packet can be told from those, as it was addressed
// to the host.
func writeNFTBridgeRules(b *strings.Builder, outer []outerBridge) {
	if len(outer) == 0 {
		fmt.Fprintf(b, "    meta oifkind \"bridge\" accept\n")
		return
	}
	names := make([]string, 0, len(outer))
	for _, bridge := range outer {
		if strings.ContainsAny(bridge.Name, "\"\\\n") {
			return // can't be excluded by name, so no bridge is let through
		}
		names = append(names, `"`+bridge.Name+`"`)
	}
	fmt.Fprintf(b, "    meta oifkind \"bridge\" oifname != { %s } accept\n", strings.Join(names, ", "))
	for _, bridge := range outer {
		if mac, err := net.ParseMAC(bridge.MAC); err == nil && len(mac) == 6 {
			fmt.Fprintf(b, "    iifname \"%s\" oifname \"%s\" ether daddr != %s accept\n", bridge.Name, bridge.Name, mac)
		}
	}
}
