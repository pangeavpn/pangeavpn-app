package platform

import (
	"flag"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

var updateRules = flag.Bool("update-rules", false, "write testdata/lock_rules.txt anew")

const lockRulesFile = "testdata/lock_rules.txt"

// lockStates are the states a lock can be in, each adding one thing to the plain one, and all at once.
var lockStates = []struct {
	name  string
	rules ksRules
}{
	{"lockdown, no VPN", ksRules{}},
	{"connecting", ksRules{EndpointIPs: []string{"203.0.113.10", "2001:db8::10"}}},
	{"connected", ksRules{EndpointIPs: []string{"203.0.113.10"}, Tunnel: "utun9"}},
	{"connected, Allow LAN", ksRules{EndpointIPs: []string{"203.0.113.10"}, Tunnel: "utun9", AllowLAN: true}},
	{"lockdown, Allow LAN", ksRules{AllowLAN: true}},
	{"connected, excluded range", ksRules{Tunnel: "utun9", Split: splitPermits{CIDRs: []string{"198.51.100.0/24"}}}},
	{"connected, excluded app", ksRules{Tunnel: "utun9", Split: splitPermits{Egress: true}}},
	{"connected, server behind a shared address", ksRules{Tunnel: "utun9", Split: splitPermits{DaemonIPs: []string{"198.51.100.80"}}}},
	{"connected, containers on a bridge of their own", ksRules{Tunnel: "utun9", Bridges: []hostBridge{{Name: "docker0"}}}},
	{"connected, the host's card is in a bridge", ksRules{Tunnel: "utun9", Bridges: []hostBridge{{Name: "br0", MAC: "02:00:00:00:00:01", Outside: true}}}},
	{"all at once", ksRules{EndpointIPs: []string{"203.0.113.10"}, Tunnel: "utun9", AllowLAN: true,
		Split:   splitPermits{Egress: true, CIDRs: []string{"198.51.100.0/24"}, DaemonIPs: []string{"198.51.100.80"}},
		Bridges: []hostBridge{{Name: "br0", MAC: "02:00:00:00:00:01", Outside: true}, {Name: "docker0"}, {Name: "virbr0"}}}},
}

// One permit too many is a leak, and the live leak tests only notice it if they happen to send what it
// lets out. So every rule of every state is written down, and a change shows up in review as itself.
func TestTheLockHasTheRulesWrittenDownAndNoOthers(t *testing.T) {
	var b strings.Builder
	b.WriteString("Every rule of the lock, by state. Written by: go test ./internal/platform -run WrittenDown -update-rules\n" +
		"Read a change here as what it is: one more way out, or one less.\n")
	for _, s := range lockStates {
		fmt.Fprintf(&b, "\n======== %s\n---- nftables\n%s---- iptables\n", s.name, buildNFTRuleset(s.rules))
		for _, c := range slices.Concat(iptablesApplyPlan(iptChainName, ipt6ChainName, s.rules), iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, s.rules)) {
			if rule := strings.Join(c.Args, " "); strings.Contains(rule, " -A ") {
				fmt.Fprintf(&b, "%s %s\n", c.Binary, rule)
			}
		}
		fmt.Fprintf(&b, "---- pf\n%s", pfEvaluatedRules(t, s.rules, 4242))
	}
	// What pf's own anchors for Tailscale hold: which of its rules hook them, the states above show.
	for _, s := range []struct {
		name string
		pfTailscale
	}{
		{"no Tailscale", pfTailscale{Tunnel: "utun9"}},
		{"Tailscale up, no VPN", pfTailscale{Interface: "utun4", Running: true}},
		{"Tailscale starting, connected", pfTailscale{Running: true, Tunnel: "utun9"}},
		{"Tailscale stopped, its interface still there", pfTailscale{Interface: "utun4", Tunnel: "utun9"}},
		{"Tailscale up, connected", pfTailscale{Interface: "utun4", Running: true, Tunnel: "utun9"}},
	} {
		fmt.Fprintf(&b, "\n======== %s\n", s.name)
		for anchor, rules := range [][]string{pfTailscaleRules(s.pfTailscale), pfSteerRules(s.pfTailscale), pfTranslationRules(s.pfTailscale)} {
			fmt.Fprintf(&b, "---- pf %s\n%s", []string{"Tailscale's anchor", "steering anchor", "translation"}[anchor], strings.Join(append(rules, ""), "\n"))
		}
	}
	got := b.String()
	if *updateRules {
		if err := os.WriteFile(lockRulesFile, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(lockRulesFile)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.ReplaceAll(string(raw), "\r\n", "\n") // a checkout on Windows
	if got == want {
		return
	}
	gotLines, wantLines := strings.Split(got, "\n"), strings.Split(want, "\n")
	state := ""
	for i := range max(len(gotLines), len(wantLines)) {
		g, w := "(nothing)", "(nothing)"
		if i < len(gotLines) {
			g = gotLines[i]
		}
		if i < len(wantLines) {
			w = wantLines[i]
		}
		if strings.HasPrefix(w, "====") {
			state = strings.Trim(w, "= ")
		}
		if g != w {
			t.Fatalf("%s:%d, %s:\n  the lock has %q\n  written down %q\nIf that is meant, run this test with -update-rules and read the diff.", lockRulesFile, i+1, state, g, w)
		}
	}
}
