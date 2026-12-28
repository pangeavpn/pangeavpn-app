package platform

import (
	"net"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
)

var besideTailscale = pfTailscale{Running: true, Interface: "utun4", Tunnel: "utun9"}

// Its rules settle its interface first: its resolver answers on port 53, and an endpoint must not
// match there. Steering takes only what everything else, the split permits included, refused.
func TestPFLockHooksTailscaleFirstAndSteeringLast(t *testing.T) {
	rules, err := buildPFRules(lockRules([]string{"203.0.113.5"}, "utun9", true))
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, rule := range []string{
		"pass in quick on lo0 all no state\n", `anchor "tailscale"` + "\n", "to 203.0.113.5\n", "pass out quick on utun9 all keep state (if-bound)\n",
		"port { 53 853 }\n", `anchor "split"` + "\n", `anchor "steer"` + "\n", "block out quick all\n",
	} {
		at := strings.Index(rules, rule)
		if at <= last {
			t.Fatalf("%q at %d, want after %d:\n%s", rule, at, last, rules)
		}
		last = at
	}
	if strings.Contains(strings.ReplaceAll(rules, " route-to lo0 ", ""), "route-to") || strings.Contains(rules, pfSteerTag) {
		t.Fatalf("the anchor file, which the boot job loads, steers:\n%s", rules)
	}
}

func TestPFTailscaleRulesPermitOnlyPrivateDestinations(t *testing.T) {
	const v4 = "{ 100.64.0.0/10 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 }"
	want := []string{
		"pass out quick on utun4 inet to " + v4 + " no state",
		"pass out quick on utun4 inet6 to fd7a:115c:a1e0::/48 no state",
		"pass in quick on utun4 inet from " + v4 + " no state",
		"pass in quick on utun4 inet6 from fd7a:115c:a1e0::/48 no state",
		"pass out quick on utun4 route-to lo0 inet6 all no state tag PANGEA_DROP",
		"block quick on utun4 all",
	}
	if got := pfTailscaleRules(pfTailscale{Running: true, Interface: "utun4"}); !slices.Equal(got, want) {
		t.Fatalf("without a tunnel:\n%s", strings.Join(got, "\n"))
	}
	got := pfTailscaleRules(besideTailscale)
	if !slices.Equal(got[:len(want)], want) {
		t.Fatalf("with a tunnel:\n%s", strings.Join(got, "\n"))
	}
	for _, rule := range got[len(want):] {
		if !strings.Contains(rule, " on utun9 ") || !strings.Contains(rule, "tagged "+pfSteerTag) {
			t.Errorf("%q is not about steered packets on the tunnel alone", rule)
		}
	}
}

// A floating state would match a steered flow on the physical interface as well, and pf would send
// its next packet out there.
func TestPFSteeringKeepsNoStateThePhysicalInterfaceCouldMatch(t *testing.T) {
	steered := 0
	for _, rule := range slices.Concat(pfTailscaleRules(besideTailscale), pfSteerRules(besideTailscale)) {
		switch {
		case !strings.HasPrefix(rule, "pass") || !strings.Contains(rule, pfSteerTag):
		case strings.Contains(rule, "route-to"):
			steered++
			if !strings.Contains(rule, " no state ") || !strings.Contains(rule, "on ! utun9 route-to utun9 ") {
				t.Errorf("steering rule: %q", rule)
			}
		case !strings.HasSuffix(rule, "keep state (if-bound)"):
			t.Errorf("state not bound to the tunnel: %q", rule)
		}
	}
	if steered != 1 {
		t.Fatalf("%d steering rules, want 1", steered)
	}
}

func TestPFSteeringLeavesPrivateDestinationsBlocked(t *testing.T) {
	rules := pfSteerRules(besideTailscale)
	if !strings.HasPrefix(rules[0], "block out quick inet to {") {
		t.Fatalf("first rule = %q", rules[0])
	}
	for _, cidr := range LANAllowPrefixes {
		if !strings.Contains(rules[0], " "+cidr+" ") {
			t.Errorf("%s is steered to the VPN's end", cidr)
		}
	}
}

// Without Tailscale or a tunnel nothing of it exists, so the lock is what it was before.
func TestPFSteersOnlyForTailscaleAndIntoATunnel(t *testing.T) {
	for name, tailscale := range map[string]pfTailscale{"nothing": {}, "no Tailscale": {Tunnel: "utun9"}, "no tunnel": {Running: true, Interface: "utun4"}} {
		if rules := slices.Concat(pfSteerRules(tailscale), pfTranslationRules(tailscale)); len(rules) != 0 {
			t.Errorf("%s: steers with %q", name, rules)
		}
	}
	if rules := pfTailscaleRules(pfTailscale{Tunnel: "utun9"}); len(rules) != 0 {
		t.Errorf("no Tailscale: %q", rules)
	}
}

// Tailscale has no address before it has signed in, and it can't sign in until it is steered.
func TestPFSteersTailscaleBeforeItHasSignedIn(t *testing.T) {
	starting := pfTailscale{Running: true, Tunnel: "utun9"}
	if len(pfSteerRules(starting)) == 0 || len(pfTranslationRules(starting)) == 0 {
		t.Fatal("not steered")
	}
	rules := pfTailscaleRules(starting)
	if len(rules) != 2 {
		t.Fatalf("rules = %q, want those on the tunnel", rules)
	}
	for _, rule := range rules {
		if !strings.Contains(rule, " on utun9 ") || !strings.Contains(rule, "tagged "+pfSteerTag) {
			t.Errorf("%q is not about steered packets on the tunnel alone", rule)
		}
	}
}

func TestTailscaleProcessesAreKnownByName(t *testing.T) {
	for comm, want := range map[string]bool{
		"io.tailscale.ipn": true, "IPNExtension": true, "tailscaled": true,
		"Tailscale": false, "tailscale": false, "com.wireguard.ma": false, "": false,
	} {
		if got := isTailscaleProcess(comm); got != want {
			t.Errorf("%q: %v, want %v", comm, got, want)
		}
	}
}

func TestPFTailscaleNamesAreChecked(t *testing.T) {
	for _, bad := range []pfTailscale{{Interface: "utun4 all"}, {Interface: "utun4", Tunnel: "utun9\npass all"}, {Interface: "utun9", Tunnel: "utun9"}} {
		if bad.valid() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if err := besideTailscale.valid(); err != nil {
		t.Error(err)
	}
}

// An app's own connection must outlive this: pf lets none go on whose state is gone.
func TestPFEndSteeredArgs_LeaveTheAppsFlowsAlone(t *testing.T) {
	mac, peer := netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("203.0.113.5")
	args := pfEndSteeredArgs("utun9", []netip.Addr{mac, netip.MustParseAddr("fd12::5")})
	if want := [][]string{{"-i", "utun9", "-k", "192.168.1.5/32"}}; !reflect.DeepEqual(args, want) {
		t.Fatalf("pfctl %v, want %v", args, want)
	}
	for _, s := range []struct {
		pfState
		ends bool
	}{
		{pfState{true, mac, peer, "steered"}, true},
		{pfState{true, netip.MustParseAddr("10.66.0.2"), peer, "an app's own"}, false},
	} {
		if got := pfKillMatches(args[0][2:], s.pfState); got != s.ends {
			t.Errorf("%s: ended %v, want %v", s.desc, got, s.ends)
		}
	}
}

func TestTailscaleInterfaceIsKnownByItsAddress(t *testing.T) {
	addrs := map[string][]string{
		"en0":   {"192.168.1.5/24", "fd7a:115c:a1e0::9/64"},
		"utun3": {"fe80::1/64"},
		"utun4": {"100.80.1.2/32"}, // another mesh VPN's
		"utun5": {"fd7a:115c:a1e0::7/48"},
		"utun6": {"100.101.102.103/32", "fd7a:115c:a1e0::1/48"},
	}
	list := func(iface net.Interface) ([]net.Addr, error) {
		var out []net.Addr
		for _, cidr := range addrs[iface.Name] {
			ip, n, err := net.ParseCIDR(cidr)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, &net.IPNet{IP: ip, Mask: n.Mask})
		}
		return out, nil
	}
	var ifaces []net.Interface
	for _, name := range []string{"en0", "utun3", "utun4", "utun5", "utun6"} {
		iface := net.Interface{Name: name, Flags: net.FlagUp}
		if name == "utun5" {
			iface.Flags = 0
		}
		ifaces = append(ifaces, iface)
	}
	if got := tailscaleInterfaceAmong(ifaces, list); got != "utun6" {
		t.Errorf("found %q, want utun6", got)
	}
	if got := tailscaleInterfaceAmong(ifaces[:4], list); got != "" {
		t.Errorf("found %q among interfaces that aren't Tailscale's or are down", got)
	}
}
