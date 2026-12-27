package platform

import (
	"net/netip"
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

// Order matters both ways: its resolver answers on port 53, and an endpoint must not match first.
func TestLinuxLocksSettleTailscaleBeforeEverythingElse(t *testing.T) {
	r := splitRules([]string{"203.0.113.5"}, "wg-test", true, splitBoth)
	model := splitIPTablesModel(r)
	backends := map[string]struct {
		chain              string
		accept, drop, next string
		dns                string
	}{
		"nft": {
			chain:  buildNFTRuleset(r),
			accept: `oifname "tailscale0" ip daddr { 100.64.0.0/10, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16 } accept`,
			drop:   `oifname "tailscale0" drop`,
			next:   "ip daddr 203.0.113.5 accept",
			dns:    "udp dport { 53, 853 } drop",
		},
		"iptables": {
			chain:  strings.Join(model.liveChain("PANGEAVPN_KS"), "\n"),
			accept: "-o tailscale0 -d 100.64.0.0/10,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16 -j ACCEPT",
			drop:   "-o tailscale0 -j DROP",
			next:   "-d 203.0.113.5 -j ACCEPT",
			dns:    "-p udp --dport 53 -j DROP",
		},
	}
	for name, b := range backends {
		last := -1
		for _, rule := range []string{b.accept, b.drop, b.next, b.dns} {
			at := strings.Index(b.chain, rule)
			if at <= last {
				t.Fatalf("%s: %q at %d, want after %d:\n%s", name, rule, at, last, b.chain)
			}
			last = at
		}
	}
	if !strings.Contains(backends["nft"].chain, `oifname "tailscale0" ip6 daddr fd7a:115c:a1e0::/48 accept`) {
		t.Errorf("nft lacks the IPv6 tailnet accept:\n%s", backends["nft"].chain)
	}
	v6 := strings.Join(model.chains[model.v6Live()], "\n")
	if want := "-o lo -j ACCEPT\n-o tailscale0 -d fd7a:115c:a1e0::/48 -j ACCEPT\n-j DROP"; v6 != want {
		t.Errorf("IPv6 chain:\n%s\nwant:\n%s", v6, want)
	}
}
