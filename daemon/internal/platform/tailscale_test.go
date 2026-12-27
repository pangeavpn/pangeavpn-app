package platform

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// Public destinations stay out of Tailscale's interface, whatever else the lock allows.
func TestTailscaleDestinationsArePrivate(t *testing.T) {
	if got, want := tailscaleDestinationList(","), "100.64.0.0/10,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"; got != want {
		t.Fatalf("destinations = %s, want %s", got, want)
	}
	if tailscaleDestinationV6.String() != "fd7a:115c:a1e0::/48" {
		t.Fatalf("IPv6 destination = %s", tailscaleDestinationV6)
	}
	for _, dst := range tailscaleDestinations {
		if !dst.Addr().IsPrivate() && dst != cgnatPrefix {
			t.Errorf("%s is public", dst)
		}
	}
}

func TestTailscaleMayCarry(t *testing.T) {
	for addr, want := range map[string]bool{
		"100.100.100.100": true, "10.64.0.1": true, "172.31.0.1": true, "192.168.1.1": true,
		"1.1.1.1": false, "172.32.0.1": false, "127.0.0.53": false, "169.254.1.1": false,
	} {
		if got := TailscaleMayCarry(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: %t, want %t", addr, got, want)
		}
	}
	if TailscaleMayCarry(netip.Addr{}) {
		t.Error("no address at all")
	}
}

// iptTailnetRules is what both iptables chains hold for Tailscale's interface.
var iptTailnetRules = []string{
	"-o tailscale0 -d 100.64.0.0/10,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16 -j ACCEPT",
	"-o tailscale0 -j DROP",
}

// Order matters both ways: its resolver answers on port 53, and an endpoint or an excluded range
// must not match first. Guests are held to the same: the chain that judges them says so too.
func TestLinuxLocksSettleTailscaleBeforeEverythingElse(t *testing.T) {
	r := splitRules([]string{"203.0.113.5"}, "wg-test", true, splitBoth)
	model := splitIPTablesModel(r)
	nft := buildNFTRuleset(r)
	nftRules := []string{
		`oifname "tailscale0" ip daddr { 100.64.0.0/10, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } accept`,
		`oifname "tailscale0" ip6 daddr fd7a:115c:a1e0::/48 accept`,
		`oifname "tailscale0" drop`,
	}
	for _, c := range []struct {
		name, chain string
		order       []string
	}{
		{"nft host", nftChainBody(t, nft, "host_rules"), append(slices.Clone(nftRules), "ip daddr 203.0.113.5 accept", "udp dport { 53, 853 } drop", "ip daddr 198.51.100.0/24 accept")},
		{"nft guests", nftChainBody(t, nft, "forward"), append(slices.Clone(nftRules), `oifname "wg-test" accept`, "udp dport { 53, 853 } drop", "ip daddr 198.51.100.0/24 accept")},
		{"iptables host", strings.Join(model.liveChain("PANGEAVPN_KS"), "\n"), append(slices.Clone(iptTailnetRules), "-d 203.0.113.5 -j ACCEPT", "-p udp --dport 53 -j DROP", "-d 198.51.100.0/24 -j ACCEPT")},
		{"iptables guests", strings.Join(model.liveHookChain("FORWARD", "iptables"), "\n"), append(slices.Clone(iptTailnetRules), "-o wg-test -j ACCEPT", "-p udp --dport 53 -j DROP", "-d 198.51.100.0/24 -j ACCEPT")},
	} {
		last := -1
		for _, rule := range c.order {
			at := strings.Index(c.chain, rule)
			if at <= last {
				t.Fatalf("%s: %q at %d, want after %d:\n%s", c.name, rule, at, last, c.chain)
			}
			last = at
		}
	}
	for first, got := range map[string]string{
		"-o lo -j ACCEPT": strings.Join(model.chains[model.v6Live()], "\n"),
		"-m physdev --physdev-is-bridged -j ACCEPT": strings.Join(model.liveHookChain("FORWARD", "ip6tables"), "\n"),
	} {
		if want := first + "\n-o tailscale0 -d fd7a:115c:a1e0::/48 -j ACCEPT\n-j DROP"; got != want {
			t.Errorf("IPv6 chain:\n%s\nwant:\n%s", got, want)
		}
	}
}

const nftLANFromTailscale = "meta mark & 0xff0000 == 0x80000 ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, 224.0.0.0/4, 255.255.255.255/32, 100.64.0.0/10 }"

// Wherever the lock opens the LAN, by Allow LAN or an excluded range, Tailscale must not get to ask
// the router for a port mapping there: it would publish the user's real address.
func TestLinuxLocksKeepTailscaleFromPortMappings(t *testing.T) {
	for name, r := range map[string]ksRules{
		"allow LAN": lockRules([]string{"203.0.113.5"}, "wg-test", true),
		"ranges":    splitRules([]string{"203.0.113.5"}, "wg-test", false, splitPermits{CIDRs: []string{"192.168.0.0/16"}}),
		"no tunnel": lockRules([]string{"203.0.113.5"}, "", true),
	} {
		nft := nftChainBody(t, buildNFTRuleset(r), "host_rules")
		ipt := strings.Join(splitIPTablesModel(r).liveChain("PANGEAVPN_KS"), "\n")
		nftLAN, iptLAN := strings.Index(nft, "ip daddr 192.168.0.0/16 accept"), strings.Index(ipt, "-d 192.168.0.0/16 -j ACCEPT")
		if nftLAN < 0 || iptLAN < 0 {
			t.Fatalf("%s: the LAN isn't open, so the case proves nothing", name)
		}
		for _, rule := range []string{nftLANFromTailscale + " udp dport { 1900, 5351 } drop", nftLANFromTailscale + " meta l4proto tcp drop"} {
			if at := strings.Index(nft, rule); at < 0 || at > nftLAN {
				t.Errorf("%s: %q must come before the LAN accept:\n%s", name, rule, nft)
			}
		}
		for _, rule := range iptPortMappingDrops {
			if at := strings.Index(ipt, rule); at < 0 || at > iptLAN {
				t.Errorf("%s: %q must come before the LAN accept:\n%s", name, rule, ipt)
			}
		}
	}
	for _, cmd := range iptablesPortMappingDrops("X") {
		if !cmd.BestEffort {
			t.Errorf("%v is mandatory, so a kernel without xt_mark could not arm", cmd.Args)
		}
	}
}
