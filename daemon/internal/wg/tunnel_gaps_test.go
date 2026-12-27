package wg

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
)

func gapsOf(t *testing.T, allowed ...string) []string {
	t.Helper()
	var prefixes []netip.Prefix
	for _, a := range allowed {
		prefixes = append(prefixes, netip.MustParsePrefix(a))
	}
	var out []string
	for _, p := range tunnelGaps(prefixes) {
		out = append(out, p.String())
	}
	slices.Sort(out)
	return out
}

func TestTunnelGaps(t *testing.T) {
	cases := map[string]struct {
		allowed, want []string
	}{
		"everything":                 {[]string{"0.0.0.0/0"}, nil},
		"halves":                     {[]string{"0.0.0.0/1", "128.0.0.0/1"}, nil},
		"nothing":                    {nil, []string{"0.0.0.0/0"}},
		"a host entry splits no gap": {[]string{"0.0.0.0/1", "128.0.0.0/2", "192.0.0.0/3", "240.0.0.0/4", "224.0.0.0/4", "10.10.0.2/32"}, nil},
		"one site":                   {[]string{"0.0.0.0/1"}, []string{"128.0.0.0/1"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := gapsOf(t, tc.allowed...); !slices.Equal(got, tc.want) {
				t.Fatalf("gaps = %v, want %v", got, tc.want)
			}
		})
	}
}

// The config a real session runs: Allow LAN and excluded ranges carved out, the tunnel's own
// address and resolver put back inside 10/8.
func TestTunnelGaps_AreTheCarvedOutRangesWhole(t *testing.T) {
	config := "[Interface]\nAddress = 10.10.0.2/32\nDNS = 10.10.0.1\n\n[Peer]\nAllowedIPs = 0.0.0.0/0\n"
	excluded := append(LANExcludePrefixes(), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.7/32"))
	carved, err := TransformWGConfigExclude(config, excluded, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var allowed []string
	for line := range strings.SplitSeq(carved, "\n") {
		if list, ok := strings.CutPrefix(line, "AllowedIPs = "); ok {
			allowed = strings.Split(list, ", ")
		}
	}
	if !slices.Contains(allowed, "10.10.0.1/32") {
		t.Fatalf("the resolver is not in AllowedIPs: %v", allowed)
	}

	got := gapsOf(t, allowed...)
	want := []string{"10.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16", "172.16.0.0/12", "192.168.0.0/16", "198.51.100.0/24"}
	// The excluded host's own neighbour is a /32 as well, so the gap covers the pair.
	want = append(want, "203.0.113.6/31")
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("gaps = %v, want %v", got, want)
	}

	// Whatever is off the tunnel must be in a gap, and a gap may only overlap host entries.
	for _, gap := range got {
		for _, a := range allowed {
			p := netip.MustParsePrefix(a)
			if p.Bits() < 32 && p.Overlaps(netip.MustParsePrefix(gap)) {
				t.Errorf("gap %s overlaps the tunnel's %s", gap, a)
			}
		}
	}
}

// The anchor takes nothing from a route that is narrower than it, but a side route would.
func TestUnservedGaps_LeaveOutWhatAnotherRouteServes(t *testing.T) {
	served := map[string]string{
		"192.168.1.0/24":  "the LAN's own",
		"10.20.0.0/16":    "a subnet route of Tailscale's",
		"172.24.16.0/20":  "a virtual switch",
		"127.0.0.0/8":     "loopback",
		"100.100.0.0/16":  "narrower than its gap",
		"198.51.100.0/24": "the same range",
	}
	var routes []netip.Prefix
	for p := range served {
		routes = append(routes, netip.MustParsePrefix(p))
	}
	var gaps []netip.Prefix
	for _, p := range []string{"10.20.30.0/24", "100.64.0.0/10", "127.0.0.0/8", "172.24.16.4/31", "192.168.1.50/31", "192.168.2.0/24", "198.51.100.0/24", "203.0.113.8/31"} {
		gaps = append(gaps, netip.MustParsePrefix(p))
	}
	want := []netip.Prefix{netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.168.2.0/24"), netip.MustParsePrefix("203.0.113.8/31")}
	if got := unservedGaps(gaps, routes); !slices.Equal(got, want) {
		t.Fatalf("unserved = %v, want %v", got, want)
	}
	if got := unservedGaps(gaps, nil); !slices.Equal(got, gaps) {
		t.Fatalf("with no other route: %v, want all of %v", got, gaps)
	}
}
