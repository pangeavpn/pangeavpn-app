package platform

import (
	"strings"
	"testing"
)

// Untagged on purpose: there is no Linux CI job, so a linux-tagged test would
// never run. The ruleset builder is pure text and can be checked anywhere.

func TestBuildNFTRuleset_IPv4Only(t *testing.T) {
	rules := buildNFTRuleset(lockRules([]string{"203.0.113.10", "2001:db8::10"}, "wg-test", false))

	for _, line := range strings.Split(rules, "\n") {
		if strings.Contains(line, "ip6 daddr") && !strings.Contains(line, `oifname "tailscale0"`) {
			t.Fatalf("unexpected IPv6 allow in nft ruleset:\n%s", rules)
		}
	}
	if strings.Contains(rules, "2001:db8::10") {
		t.Fatalf("unexpected IPv6 endpoint in nft ruleset:\n%s", rules)
	}
	if !strings.Contains(rules, `ip daddr 203.0.113.10 accept`) {
		t.Fatalf("missing IPv4 endpoint allow in nft ruleset:\n%s", rules)
	}
	if !strings.Contains(rules, `meta nfproto ipv4 oifname "wg-test" accept`) {
		t.Fatalf("missing IPv4-only tunnel allow rule in nft ruleset:\n%s", rules)
	}
}

// The ruleset is applied as one `nft -f` script, which the kernel runs as a
// single transaction; the script must carry the replacement with the delete.
func TestApplyNFTScript_ReplacesInOneTransaction(t *testing.T) {
	rules := buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", false))
	if !strings.Contains(rules, "policy drop;") {
		t.Fatalf("nft chain does not default to drop:\n%s", rules)
	}
	if !strings.Contains(rules, `oifname "lo" accept`) {
		t.Fatalf("nft ruleset does not permit loopback:\n%s", rules)
	}
}

// The kernel gives a chain its policy only after its rules have replaced the old ones, so the rules
// themselves have to end in a drop. Only the last look at what leaves may let the rest pass: that is
// guests' traffic, which the forward chain has judged.
func TestNFTChainsEndInADropOfTheirOwn(t *testing.T) {
	want := map[string]string{"host_rules": "drop", "output": "goto host_rules", "forward": "drop", "leaving": "meta skuid != 4294967295 goto host_rules"}
	for _, r := range []ksRules{lockRules(nil, "", false), lockRules([]string{"203.0.113.10"}, "wg-test", true),
		splitRules([]string{"203.0.113.10"}, "wg-test", true, splitPermits{CIDRs: []string{"198.51.100.0/24"}, Egress: true})} {
		ruleset := buildNFTRuleset(r)
		if n := strings.Count(ruleset, "  chain "); n != len(want) {
			t.Fatalf("%d chains, want %d:\n%s", n, len(want), ruleset)
		}
		for chain, last := range want {
			if body := nftChainBody(t, ruleset, chain); !strings.HasSuffix(body, "\n    "+last) {
				t.Errorf("chain %s doesn't end in %q:\n%s", chain, last, body)
			}
		}
	}
}

// Turning Allow LAN off must actually drop the LAN accepts from the ruleset.
func TestBuildNFTRuleset_AllowLANIsNotSticky(t *testing.T) {
	with := buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", true))
	if !strings.Contains(with, "ip daddr 192.168.0.0/16 accept") {
		t.Fatalf("LAN permit missing when allowLAN is on:\n%s", with)
	}
	without := buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", false))
	if strings.Contains(without, "ip daddr 192.168.0.0/16 accept") {
		t.Fatalf("LAN permit present when allowLAN is off:\n%s", without)
	}
}

// The nft table is IPv4-matched via `ip daddr`; a v6 prefix there is a parse
// error that rejects the entire ruleset.
func TestBuildNFTRuleset_LANPermitsAreIPv4Only(t *testing.T) {
	ruleset := buildNFTRuleset(lockRules([]string{"198.51.100.20"}, "wg0", true))

	if !strings.Contains(ruleset, "ip daddr 192.168.0.0/16 accept") {
		t.Fatalf("expected IPv4 LAN permits with allowLAN on:\n%s", ruleset)
	}
	for _, line := range strings.Split(ruleset, "\n") {
		if strings.Contains(line, "ip daddr") && strings.Contains(line, "::") {
			t.Errorf("IPv6 prefix in an `ip daddr` match: %s", line)
		}
	}
}

// nftChainBody returns the lines between "chain <name> {" and its closing brace.
func nftChainBody(t *testing.T, ruleset, chain string) string {
	t.Helper()
	start := strings.Index(ruleset, "chain "+chain+" {")
	if start < 0 {
		t.Fatalf("ruleset has no %q chain:\n%s", chain, ruleset)
	}
	rest := ruleset[start:]
	end := strings.Index(rest, "\n  }")
	if end < 0 {
		t.Fatalf("%q chain never closes:\n%s", chain, ruleset)
	}
	return rest[:end]
}

// Traffic the host forwards for containers and VMs never traverses the output
// hook, so the lock needs a forward chain that drops by default too.
func TestBuildNFTRuleset_ForwardChainDropsByDefault(t *testing.T) {
	ruleset := buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", false))
	forward := nftChainBody(t, ruleset, "forward")
	if !strings.Contains(forward, "type filter hook forward priority 0; policy drop;") {
		t.Fatalf("forward chain is not a drop-by-default forward hook:\n%s", forward)
	}
}

// A guest may only leave through the tunnel, and its replies must come back.
func TestBuildNFTRuleset_ForwardChainPermitsTunnelBothWays(t *testing.T) {
	ruleset := buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", false))
	forward := nftChainBody(t, ruleset, "forward")
	for _, want := range []string{`meta nfproto ipv4 oifname "wg-test" accept`, `meta nfproto ipv4 iifname "wg-test" accept`} {
		if !strings.Contains(forward, want) {
			t.Errorf("forward chain lacks %q:\n%s", want, forward)
		}
	}
	if strings.Contains(forward, "203.0.113.10") {
		t.Errorf("forward chain permits the endpoint itself; only the host's own WireGuard socket may reach it:\n%s", forward)
	}
}

// With no tunnel yet (a lock held while disconnected) nothing forwarded may leave.
func TestBuildNFTRuleset_ForwardChainWithoutTunnelPermitsNoEgress(t *testing.T) {
	ruleset := buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "", false))
	forward := nftChainBody(t, ruleset, "forward")
	if strings.Contains(strings.ReplaceAll(forward, `oifname "tailscale0"`, ""), "oifname") {
		t.Fatalf("forward chain names an egress interface with no tunnel up:\n%s", forward)
	}
	if strings.Contains(forward, `oifname ""`) {
		t.Fatalf("forward chain carries an empty interface match, which nft rejects:\n%s", forward)
	}
}

// br_netfilter runs bridged container-to-container frames through the forward hook; they never leave
// the host, so they pass. That goes for bridges known to be of that kind, and no other: at boot the
// one with the network card in it is made after the lock.
func TestBuildNFTRuleset_ForwardChainKeepsBridgedTrafficWorking(t *testing.T) {
	r := lockRules([]string{"203.0.113.10"}, "wg-test", false)
	if forward := nftChainBody(t, buildNFTRuleset(r), "forward"); strings.Contains(forward, "bridge") {
		t.Errorf("a bridge nobody knows is let through:\n%s", forward)
	}
	r.Bridges = []hostBridge{{Name: "docker0"}, {Name: "virbr0", MAC: "52:54:00:12:34:57"}}
	forward := nftChainBody(t, buildNFTRuleset(r), "forward")
	if !strings.Contains(forward, `meta oifkind "bridge" oifname { "docker0", "virbr0" } accept`) {
		t.Errorf("forward chain would drop same-bridge container traffic:\n%s", forward)
	}
}

// A bridge with a network card in it leads off the host, so there only bridged frames pass, and not
// what the host routes. Those are addressed to it.
func TestBuildNFTRuleset_ForwardChainLetsNothingRoutedOutByABridge(t *testing.T) {
	r := lockRules([]string{"203.0.113.10"}, "wg-test", false)
	r.Bridges = []hostBridge{{Name: "br0", MAC: "52:54:00:12:34:56", Outside: true}, {Name: "br1", Outside: true}, {Name: "docker0"}}
	forward := nftChainBody(t, buildNFTRuleset(r), "forward")
	for _, want := range []string{
		`meta oifkind "bridge" oifname { "docker0" } accept`,
		`iifname "br0" oifname "br0" ether daddr != 52:54:00:12:34:56 accept`,
	} {
		if !strings.Contains(forward, want) {
			t.Errorf("no %q in:\n%s", want, forward)
		}
	}
	if strings.Contains(forward, `"br1"`) || strings.Count(forward, `"br0"`) != 2 {
		t.Errorf("a bridge that leads outside is let through:\n%s", forward)
	}

	for _, name := range []string{`br"0`, `br\0`, "br*", "*", "br\n0", ""} {
		r.Bridges = []hostBridge{{Name: name}, {Name: name, MAC: "52:54:00:12:34:56", Outside: true}}
		if forward = nftChainBody(t, buildNFTRuleset(r), "forward"); strings.Contains(forward, "bridge") || strings.Contains(forward, "ether") {
			t.Errorf("a bridge that can't be named is let through:\n%s", forward)
		}
	}
}

// Allow LAN applies to guests as it does to the host, and only when opted in.
func TestBuildNFTRuleset_ForwardChainFollowsAllowLAN(t *testing.T) {
	with := nftChainBody(t, buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", true)), "forward")
	if !strings.Contains(with, "ip daddr 192.168.0.0/16 accept") {
		t.Fatalf("forward chain lacks the LAN permit with allowLAN on:\n%s", with)
	}
	without := nftChainBody(t, buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", false)), "forward")
	if strings.Contains(without, "    ip daddr 192.168.0.0/16") {
		t.Fatalf("forward chain permits the LAN with allowLAN off:\n%s", without)
	}
}

// Allow LAN must not reopen the resolver hole: a query to the LAN router on the
// DNS or DoT port is a leak, while a tunnel-side resolver still passes via the tunnel.
func TestBuildNFTRuleset_AllowLANStillBlocksResolversOnTheLAN(t *testing.T) {
	ruleset := buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", true))
	for _, chain := range []string{"host_rules", "forward"} {
		body := nftChainBody(t, ruleset, chain)
		udpDrop := strings.Index(body, "udp dport { 53, 853 } drop")
		tcpDrop := strings.Index(body, "tcp dport { 53, 853 } drop")
		tunnel := strings.Index(body, `oifname "wg-test" accept`)
		lan := strings.Index(body, "ip daddr 10.0.0.0/8 accept")
		if udpDrop < 0 || tcpDrop < 0 {
			t.Fatalf("%s chain lacks the resolver drops under allowLAN:\n%s", chain, body)
		}
		if !(tunnel < udpDrop && udpDrop < lan && tcpDrop < lan) {
			t.Fatalf("%s chain order wrong (tunnel=%d udpDrop=%d tcpDrop=%d lan=%d); drops must follow the tunnel accept and precede every LAN accept:\n%s", chain, tunnel, udpDrop, tcpDrop, lan, body)
		}
	}

	without := buildNFTRuleset(lockRules([]string{"203.0.113.10"}, "wg-test", false))
	if strings.Contains(without, "dport { 53, 853 } drop") {
		t.Fatalf("resolver drops emitted with allowLAN off and no split permits, where nothing but the tunnel is reachable anyway:\n%s", without)
	}
}

// The host's own packets are judged by the same rules twice: on their way out, and once their
// interface is final. A guest's must only meet the forward chain.
func TestBuildNFTRuleset_JudgesTheHostsPacketsAgainAfterAReroute(t *testing.T) {
	outer := hostBridge{Name: "br0", MAC: "02:00:00:00:00:01", Outside: true}
	for want, r := range map[string]ksRules{
		"": {Tunnel: "wg-test", Bridges: []hostBridge{outer}},
		`meta oifkind "bridge" oifname { "docker0" } accept`: {Tunnel: "wg-test", Bridges: []hostBridge{outer, {Name: "docker0"}}},
	} {
		ruleset := buildNFTRuleset(r)
		if output := nftChainBody(t, ruleset, "output"); nftLineIndex(output, "goto host_rules") < 0 || strings.Contains(output, "accept") {
			t.Errorf("the output chain has rules of its own:\n%s", output)
		}
		if host := nftChainBody(t, ruleset, "host_rules"); !strings.HasSuffix(strings.TrimSpace(host), "drop") {
			t.Errorf("the host's rules don't end in a drop:\n%s", host)
		}
		leaving := nftChainBody(t, ruleset, "leaving")
		bridge, local, socket := nftLineIndex(leaving, want), nftLineIndex(leaving, "fib saddr type local goto host_rules"), nftLineIndex(leaving, "meta skuid != 4294967295 goto host_rules")
		accepts := 2 // one is the policy
		if want == "" {
			bridge, accepts = 0, 1
		}
		if bridge < 0 || local < 0 || local < bridge || socket < 0 || socket < bridge || strings.Count(leaving, "accept") != accepts {
			t.Errorf("want an accept for %q alone, then both kinds of host packets:\n%s", want, leaving)
		}
	}
}

// nftLineIndex is the line number of the first rule line equal to want, or -1.
func nftLineIndex(body, want string) int {
	for i, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == want {
			return i
		}
	}
	return -1
}

func nftLineCount(body, want string) int {
	n := 0
	for _, line := range strings.Split(body, "\n") {
		if strings.TrimSpace(line) == want {
			n++
		}
	}
	return n
}

var splitBoth = splitPermits{Egress: true, CIDRs: []string{"198.51.100.0/24", "203.0.113.0/25"}}

// Split permits open the lock beyond the tunnel, so the resolver drops must come
// back even with Allow LAN off: once, after the tunnel, before every other accept.
func TestBuildNFTRuleset_SplitPermitsKeepResolversBehindTheTunnel(t *testing.T) {
	for _, tunnel := range []string{"wg-test", ""} {
		ruleset := buildNFTRuleset(splitRules([]string{"203.0.113.10"}, tunnel, false, splitBoth))
		output := nftChainBody(t, ruleset, "host_rules")
		forward := nftChainBody(t, ruleset, "forward")

		for chain, body := range map[string]string{"host_rules": output, "forward": forward} {
			udpDrop := nftLineIndex(body, "udp dport { 53, 853 } drop")
			tcpDrop := nftLineIndex(body, "tcp dport { 53, 853 } drop")
			if udpDrop < 0 || tcpDrop < 0 {
				t.Fatalf("tunnel %q: %s chain lacks the resolver drops with split ranges:\n%s", tunnel, chain, body)
			}
			if nftLineCount(body, "udp dport { 53, 853 } drop") != 1 || nftLineCount(body, "tcp dport { 53, 853 } drop") != 1 {
				t.Fatalf("tunnel %q: %s chain emits the resolver drops more than once:\n%s", tunnel, chain, body)
			}
			if tunnel != "" {
				if at := nftLineIndex(body, `meta nfproto ipv4 oifname "wg-test" accept`); at < 0 || at > udpDrop {
					t.Fatalf("%s chain: the tunnel accept (%d) must precede the drops (%d):\n%s", chain, at, udpDrop, body)
				}
			}
			for _, cidr := range splitBoth.CIDRs {
				if at := nftLineIndex(body, "ip daddr "+cidr+" accept"); at < 0 || at < udpDrop || at < tcpDrop {
					t.Fatalf("tunnel %q: %s chain: accept for %s at %d, drops at %d/%d:\n%s", tunnel, chain, cidr, at, udpDrop, tcpDrop, body)
				}
			}
		}

		mark := nftLineIndex(output, "meta nfproto ipv4 meta mark 0x100ca6c accept")
		if mark < 0 || mark < nftLineIndex(output, "tcp dport { 53, 853 } drop") {
			t.Fatalf("tunnel %q: output chain must accept the IPv4-scoped egress mark after the drops:\n%s", tunnel, output)
		}
		if mark > nftLineIndex(output, "ip daddr 198.51.100.0/24 accept") {
			t.Fatalf("tunnel %q: the mark accept must precede the range accepts:\n%s", tunnel, output)
		}
		if strings.Contains(forward, "meta mark") {
			t.Fatalf("forward chain accepts the egress mark, which only the host's own sockets carry:\n%s", forward)
		}
		if strings.Contains(ruleset, `oifname ""`) {
			t.Fatalf("empty interface match rendered:\n%s", ruleset)
		}
	}
}

// Routed guests' replies from an excluded range only match by source address, and
// only as replies: a guest inside the range must not reach anything else (KS-R2-1).
func TestBuildNFTRuleset_ForwardChainAcceptsSplitRangesBothWays(t *testing.T) {
	for _, tunnel := range []string{"wg-test", ""} {
		for _, allowLAN := range []bool{false, true} {
			ruleset := buildNFTRuleset(splitRules([]string{"203.0.113.10"}, tunnel, allowLAN, splitBoth))
			forward := nftChainBody(t, ruleset, "forward")
			for _, cidr := range splitBoth.CIDRs {
				for _, want := range []string{"ip daddr " + cidr + " accept", "ip saddr " + cidr + " ct direction reply accept"} {
					if nftLineIndex(forward, want) < 0 {
						t.Errorf("tunnel %q: forward chain lacks %q:\n%s", tunnel, want, forward)
					}
				}
			}
			for _, line := range strings.Split(forward, "\n") {
				if strings.Contains(line, "saddr") && !strings.HasSuffix(strings.TrimSpace(line), "ct direction reply accept") {
					t.Errorf("tunnel %q: forward chain accepts by source alone: %q", tunnel, strings.TrimSpace(line))
				}
			}
			if output := nftChainBody(t, ruleset, "host_rules"); strings.Contains(output, "ip saddr") {
				t.Fatalf("output chain accepts by source address:\n%s", output)
			}
		}
	}
}

// Egress alone must still bring the resolver drops back to the output chain, but
// the forward chain carries nothing extra: guests never hold the mark.
func TestBuildNFTRuleset_EgressOnlyTouchesTheOutputChain(t *testing.T) {
	ruleset := buildNFTRuleset(splitRules([]string{"203.0.113.10"}, "wg-test", false, splitPermits{Egress: true}))
	output := nftChainBody(t, ruleset, "host_rules")
	forward := nftChainBody(t, ruleset, "forward")
	if nftLineIndex(output, "udp dport { 53, 853 } drop") < 0 || nftLineIndex(output, "meta nfproto ipv4 meta mark 0x100ca6c accept") < 0 {
		t.Fatalf("output chain lacks the drops or the mark accept:\n%s", output)
	}
	if strings.Contains(forward, "dport { 53, 853 }") || strings.Contains(forward, "mark") {
		t.Fatalf("forward chain changed for egress alone:\n%s", forward)
	}

	cidrsOnly := nftChainBody(t, buildNFTRuleset(splitRules(nil, "wg-test", false, splitPermits{CIDRs: []string{"198.51.100.0/24"}})), "host_rules")
	if strings.Contains(cidrsOnly, splitEgressMark) {
		t.Fatalf("mark accepted without the egress permit:\n%s", cidrsOnly)
	}
}

// The full output order: endpoints, tunnel, drops, mark, LAN, split ranges.
func TestBuildNFTRuleset_OutputOrderWithEverything(t *testing.T) {
	output := nftChainBody(t, buildNFTRuleset(splitRules([]string{"203.0.113.10"}, "wg-test", true, splitBoth)), "host_rules")
	order := []string{
		`oifname "lo" accept`,
		"ip daddr 203.0.113.10 accept",
		`meta nfproto ipv4 oifname "wg-test" accept`,
		"udp dport { 53, 853 } drop",
		"tcp dport { 53, 853 } drop",
		nftLANFromTailscale + " udp dport { 1900, 5351 } drop",
		nftLANFromTailscale + " meta l4proto tcp drop",
		"meta nfproto ipv4 meta mark 0x100ca6c accept",
		"ip daddr 10.0.0.0/8 accept",
		"ip daddr 100.64.0.0/10 accept",
		"ip daddr 198.51.100.0/24 accept",
		"ip daddr 203.0.113.0/25 accept",
	}
	last := -1
	for _, want := range order {
		at := nftLineIndex(output, want)
		if at <= last {
			t.Fatalf("%q at line %d, want after line %d:\n%s", want, at, last, output)
		}
		last = at
	}
	if nftLineCount(output, "udp dport { 53, 853 } drop") != 1 {
		t.Fatalf("drops emitted twice with allowLAN and split both on:\n%s", output)
	}
}

func TestBuildNFTRuleset_RevalidatesSplitCIDRs(t *testing.T) {
	split := splitPermits{CIDRs: append([]string{"198.51.100.0/24"}, hostileSplitCIDRs...)}
	ruleset := buildNFTRuleset(splitRules(nil, "wg-test", false, split))
	for _, bad := range hostileSplitCIDRs {
		if bad != "" && strings.Contains(ruleset, bad) {
			t.Errorf("invalid range %q reached the nft script:\n%s", bad, ruleset)
		}
	}
	if !strings.Contains(ruleset, "ip daddr 198.51.100.0/24 accept") {
		t.Fatalf("valid range lost alongside the invalid ones:\n%s", ruleset)
	}
}

// Named priorities are rejected by older nft, which would silently move the
// host to the iptables fallback.
func TestBuildNFTRuleset_UsesNumericPriorities(t *testing.T) {
	ruleset := buildNFTRuleset(splitRules([]string{"203.0.113.10"}, "wg-test", true, splitBoth))
	for _, line := range strings.Split(ruleset, "\n") {
		_, after, ok := strings.Cut(line, " priority ")
		if !ok {
			continue
		}
		if after == "" || !strings.ContainsAny(after[:1], "-0123456789") {
			t.Errorf("non-numeric priority: %s", strings.TrimSpace(line))
		}
	}
}

func TestNFTScriptKeepsTheChainsItFinds(t *testing.T) {
	script := nftScript(ksRules{EndpointIPs: []string{"203.0.113.5"}})
	if strings.Contains(script, "delete ") || !strings.HasPrefix(script, "add table inet pangeavpn_killswitch\nflush table inet pangeavpn_killswitch\ntable inet ") {
		t.Fatalf("replacing the table lets packets out:\n%s", script)
	}
}
