package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestGuardRefusesWhatNoTunnelTook(t *testing.T) {
	v4, v6 := guardRules()
	for _, br := range lanBridges {
		var prefs []string
		for _, r := range v4 {
			if slices.Contains(r, br) {
				prefs = append(prefs, r[1])
			}
		}
		if !slices.IsSorted(prefs) || prefs[len(prefs)-1] != prefBlock {
			t.Errorf("%s: order %v", br, prefs)
		}
		if !slices.ContainsFunc(v6, func(r []string) bool { return slices.Contains(r, br) && slices.Contains(r, "prohibit") }) {
			t.Errorf("%s: IPv6 may leave", br)
		}
	}
}

func TestFirewallKeepsStrangersOut(t *testing.T) {
	for _, tun := range []string{"", "tun9"} {
		for _, c := range firewallPlan(tun) {
			all := strings.Join(c.rules, "\n")
			if tun == "" && (strings.Contains(all, "-o  ") || strings.Contains(all, "-i  ")) {
				t.Errorf("%s names an empty interface:\n%s", c.chain, all)
			}
			if c.hook == "FORWARD" {
				for _, br := range lanBridges {
					drop := slices.Index(c.rules, "-o "+br+" -m conntrack --ctstate INVALID,NEW -j DROP")
					if drop < slices.Index(c.rules, "-i br-lan -j RETURN") {
						t.Errorf("tun %q: no drop towards %s behind the LAN's own:\n%s", tun, br, all)
					}
				}
			}
			if c.hook == "INPUT" && tun != "" && !strings.Contains(all, "-i "+tun+" -m conntrack --ctstate INVALID,NEW -j DROP") {
				t.Errorf("the tunnel reaches the router itself:\n%s", all)
			}
		}
	}
}

func TestRestoreScriptHooksOnce(t *testing.T) {
	c := firewallPlan("tun9")[0]
	if n := strings.Count(restoreScript(c, false), "-I FORWARD 1 -j "+c.chain); n != 1 {
		t.Errorf("%d jumps", n)
	}
	if strings.Contains(restoreScript(c, true), "-I ") {
		t.Error("a second jump")
	}
}

func TestResolversFromConfig(t *testing.T) {
	raw := []byte(`{"profiles":[{"id":"a","wireguard":{"dns":["10.9.9.9"]}},{"id":"b","wireguard":{"configText":"[Interface]\nDNS = 10.8.0.1, example.lan, 1.1.1.1\n[Peer]\n"}}]}`)
	if got := resolversOf(raw, "b"); !slices.Equal(got, []string{"10.8.0.1", "1.1.1.1"}) {
		t.Errorf("config text: %v", got)
	}
	if got := resolversOf(raw, "a"); !slices.Equal(got, []string{"10.9.9.9"}) {
		t.Errorf("dns list: %v", got)
	}
	if got := resolversOf(raw, "gone"); got != nil {
		t.Errorf("unknown profile: %v", got)
	}
	if dnsmasqConf(nil) != "" {
		t.Error("no-resolv without a server ends every lookup")
	}
}

func TestTunnelOf(t *testing.T) {
	table := "203.0.113.7 via 192.168.0.1 dev apcli0 \n0.0.0.0/5 dev pangea0 scope link \n8.0.0.0/7 dev pangea0 scope link \n"
	if got := tunnelOf(table); got != "pangea0" {
		t.Errorf("got %q", got)
	}
	if got := tunnelOf("203.0.113.7 via 192.168.0.1 dev apcli0\n203.0.113.8 dev apcli0\n"); got != "" {
		t.Errorf("an uplink route taken for the tunnel: %q", got)
	}
}

func TestServerPlan(t *testing.T) {
	var list []server
	if err := json.Unmarshal([]byte(`[{"id":"dead","load":null},{"id":"busy","load":90},{"id":"idle","load":10}]`), &list); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ chosen, stay, avoid, want string }{
		{chosen: "busy", stay: "idle", avoid: "busy", want: "busy"},
		{want: "idle busy dead"},
		{stay: "busy", want: "busy idle dead"},
		{stay: "gone", want: "idle busy dead"},
		{avoid: "idle", want: "busy dead idle"},
		{stay: "busy", avoid: "busy", want: "idle dead busy"},
	} {
		if got := strings.Join(serverPlan(list, c.chosen, c.stay, c.avoid), " "); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestNeedsConnect(t *testing.T) {
	for _, c := range []struct {
		st     status
		chosen string
		stuck  bool
		want   bool
	}{
		{st: status{State: "DISCONNECTED"}, want: true},
		{st: status{State: "CONNECTED"}, want: false},
		{st: status{State: "ERROR", Reconnecting: true}, want: false},
		{st: status{State: "ERROR", Reconnecting: true, Exhausted: true}, want: true},
		{st: status{State: "ERROR", Offline: true, Exhausted: true}, want: false},

		{st: status{State: "CONNECTED", ServerID: "lon1"}, chosen: "lon1", want: false},
		{st: status{State: "CONNECTED", ServerID: "lon1"}, chosen: "lon2", want: true},
		{st: status{State: "CONNECTED", ServerID: "lon1"}, chosen: "", want: false},
		{st: status{State: "CONNECTED", ServerID: "lon1"}, chosen: "", stuck: true, want: true},
		{st: status{State: "CONNECTED", ServerID: "lon1", Offline: true}, chosen: "lon2", stuck: true, want: false},
		{st: status{State: "CONNECTED"}, chosen: "lon2", want: false},
		{st: status{State: "CONNECTING", ServerID: "lon1"}, chosen: "lon2", want: false},
		{st: status{State: "ERROR", ServerID: "lon1", Reconnecting: true}, chosen: "lon2", want: true},
		{st: status{State: "ERROR", ServerID: "lon1", Reconnecting: true}, chosen: "lon1", want: false},
		{st: status{State: "ERROR", ServerID: "lon1", Reconnecting: true}, chosen: "lon1", stuck: true, want: true},
		{st: status{State: "ERROR", ServerID: "lon1", Offline: true}, chosen: "lon2", stuck: true, want: false},
	} {
		if got := needsConnect(c.st, c.chosen, c.stuck); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestForwardAllowsOnlyTheLANOut(t *testing.T) {
	for _, c := range firewallPlan("tun9") {
		if c.table != "filter" {
			continue
		}
		if !slices.Contains(c.rules, "-i br-lan -o tun9 -j ACCEPT") {
			t.Error("the LAN can't enter the tunnel")
		}
		for _, r := range c.rules {
			if !strings.HasPrefix(r, "-i br-") {
				t.Errorf("lets others through: %s", r)
			}
		}
	}
}

func TestDNSServers(t *testing.T) {
	if got, err := dnsServers("9.9.9.9, 1.1.1.1"); err != nil || !slices.Equal(got, []string{"9.9.9.9", "1.1.1.1"}) {
		t.Errorf("%v %v", got, err)
	}
	for _, bad := range []string{"", "dns.example.org", "1.1.1.1 x"} {
		if got, err := dnsServers(bad); err == nil {
			t.Errorf("%q taken as %v", bad, got)
		}
	}
}

func TestTailnetComesBeforeTheTunnel(t *testing.T) {
	v4, _ := guardRules()
	tailnet := slices.IndexFunc(v4, func(r []string) bool { return slices.Contains(r, tailnetTable) })
	if tailnet < 0 || v4[tailnet][1] >= prefTunnel {
		t.Fatal("the tunnel's rule takes the tailnet's packets")
	}
	if !slices.Contains(v4[tailnet], "suppress_prefixlength") {
		t.Error("an exit node would carry the LAN past the VPN")
	}
}

func TestLookupsWaitForTheTunnel(t *testing.T) {
	for _, tun := range []string{"", "tun9"} {
		held := slices.Contains(firewallPlan(tun)[1].rules, "-i br-lan -p udp -m udp --dport 53 -j DROP")
		if held != (tun == "") {
			t.Errorf("tunnel %q: the LAN's lookups held back: %v", tun, held)
		}
	}
}
