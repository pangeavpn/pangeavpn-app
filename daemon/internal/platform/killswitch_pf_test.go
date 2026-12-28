package platform

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Untagged on purpose: there is no macOS CI job, and the ruleset is pure text
// that can be checked anywhere.

func TestBuildPFRules_IPv4AndIPv6AllowRules(t *testing.T) {
	rules, err := buildPFRules(lockRules([]string{"198.51.100.20", "2001:db8::20"}, "utun9", false))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}

	if !strings.Contains(rules, "pass out quick inet proto { tcp udp } to 198.51.100.20") {
		t.Fatalf("missing IPv4 endpoint allow rule:\n%s", rules)
	}
	if !strings.Contains(rules, "pass out quick inet6 proto { tcp udp } to 2001:db8::20") {
		t.Fatalf("missing IPv6 endpoint allow rule:\n%s", rules)
	}
	if !strings.Contains(rules, "pass out quick inet proto udp from any port 68 to 255.255.255.255 port 67") {
		t.Fatalf("missing DHCP allow rule:\n%s", rules)
	}
	// Bound to the tunnel, or its flows would pass on the physical interface too.
	if !strings.Contains(rules, "pass out quick on utun9 all keep state (if-bound)\n") {
		t.Fatalf("missing tunnel allow rule:\n%s", rules)
	}
}

func TestBuildPFRules_RejectsInvalidTunnelName(t *testing.T) {
	if _, err := buildPFRules(lockRules(nil, "utun9; block", false)); err == nil {
		t.Fatal("expected error for invalid tunnel interface name")
	}
}

func TestBuildPFRules_LANPrefixesUseMatchingAddressFamily(t *testing.T) {
	rules, err := buildPFRules(lockRules([]string{"198.51.100.20"}, "utun9", true))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}

	if !strings.Contains(rules, "pass out quick inet to 192.168.0.0/16") {
		t.Fatalf("missing IPv4 LAN allow rule:\n%s", rules)
	}
	for _, cidr := range []string{"fe80::/10", "ff02::/16", "fc00::/7"} {
		if !strings.Contains(rules, "pass out quick inet6 to "+cidr) {
			t.Fatalf("IPv6 LAN prefix %s not emitted as inet6:\n%s", cidr, rules)
		}
		if strings.Contains(rules, "pass out quick inet to "+cidr) {
			t.Fatalf("IPv6 LAN prefix %s emitted as inet, pfctl will reject it:\n%s", cidr, rules)
		}
	}
}

func TestBuildPFRules_TunnelRuleCoversBothFamilies(t *testing.T) {
	rules, err := buildPFRules(lockRules(nil, "utun9", false))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}
	if !strings.Contains(rules, "pass out quick on utun9 all") {
		t.Fatalf("tunnel rule should not be pinned to one address family:\n%s", rules)
	}
}

// The shipped outage: stateful lo0 filtering made macOS pf drop loopback TCP
// the moment the lock armed, so the app could no longer reach its own daemon.
func TestBuildPFRules_LoopbackIsStatelessBothDirections(t *testing.T) {
	rules, err := buildPFRules(lockRules([]string{"198.51.100.20"}, "utun9", false))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}
	if !strings.Contains(rules, "pass out quick on lo0 all no state") {
		t.Fatalf("outbound lo0 rule must be stateless:\n%s", rules)
	}
	if !strings.Contains(rules, "pass in quick on lo0 all no state") {
		t.Fatalf("inbound lo0 rule must exist and be stateless:\n%s", rules)
	}
}

// Unscoped, any root process bound to port 68 could reach any host on udp/67.
func TestBuildPFRules_DHCPRequestIsScopedToBroadcast(t *testing.T) {
	rules, err := buildPFRules(lockRules([]string{"198.51.100.20"}, "utun9", true))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}
	if strings.Contains(rules, "to any port 67") {
		t.Fatalf("DHCP request rule reaches any host:\n%s", rules)
	}
}

// Windows blocks unsolicited inbound; the pf lock should too, keeping only what
// the lock itself needs: loopback, the DHCP reply, and (opted in) the LAN.
func TestBuildPFRules_BlocksInboundByDefault(t *testing.T) {
	rules, err := buildPFRules(lockRules([]string{"198.51.100.20"}, "utun9", false))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}
	if !strings.HasSuffix(rules, pfBlockOut+"\n"+pfBlockIn+"\n") {
		t.Fatalf("no inbound block:\n%s", rules)
	}
	if !strings.Contains(rules, "pass in quick inet proto udp from any port 67 to any port 68") {
		t.Fatalf("the DHCP reply cannot get through an inbound block without its own pass:\n%s", rules)
	}
	if strings.Contains(rules, "pass in quick inet from") || strings.Contains(rules, "pass in quick inet6 from") {
		t.Fatalf("inbound LAN passes emitted without allowLAN:\n%s", rules)
	}
}

func TestBuildPFRules_AllowLANAdmitsTheLANInbound(t *testing.T) {
	rules, err := buildPFRules(lockRules([]string{"198.51.100.20"}, "utun9", true))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}
	for _, want := range []string{"pass in quick inet from 192.168.0.0/16", "pass in quick inet6 from fe80::/10"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("missing %q: Allow LAN means the LAN can reach this host too:\n%s", want, rules)
		}
	}
}

// Allow LAN must not reopen the resolver hole: DNS/DoT to a LAN address is
// blocked, while the tunnel pass ahead of it keeps a tunnel-side resolver working.
func TestBuildPFRules_AllowLANStillBlocksResolversOnTheLAN(t *testing.T) {
	rules, err := buildPFRules(lockRules([]string{"198.51.100.20"}, "utun9", true))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}
	tunnel := strings.Index(rules, "pass out quick on utun9 all")
	v4Block := strings.Index(rules, "block out quick inet proto { tcp udp } to 192.168.0.0/16 port { 53 853 }")
	v6Block := strings.Index(rules, "route-to lo0 inet6 proto { tcp udp } to fc00::/7 port { 53 853 } no state tag "+pfDropTag)
	lan := strings.Index(rules, "pass out quick inet to 10.0.0.0/8")
	if v4Block < 0 || v6Block < 0 {
		t.Fatalf("resolver blocks missing under allowLAN:\n%s", rules)
	}
	if !(tunnel < v4Block && v4Block < lan) {
		t.Fatalf("order wrong (tunnel=%d block=%d lan=%d); the block must follow the tunnel pass and precede every LAN pass:\n%s", tunnel, v4Block, lan, rules)
	}

	without, err := buildPFRules(lockRules([]string{"198.51.100.20"}, "utun9", false))
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}
	if strings.Contains(without, "port { 53 853 }") {
		t.Fatalf("resolver blocks emitted with allowLAN off and no split permits:\n%s", without)
	}
}

// Where a rule stops IPv6 it has to divert the packet, and the first rule of all has to end it there.
func TestPFDivertsBlockedIPv6AndDropsItOnTheWay(t *testing.T) {
	for _, tunnel := range []string{"utun9", ""} {
		rules, err := buildPFRules(lockRules([]string{"198.51.100.20"}, tunnel, true))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(rules), "\n")
		if lines[0] != "block out quick on lo0 all tagged PANGEA_DROP" {
			t.Errorf("the first rule is %q: what is diverted gets out on the loopback interface", lines[0])
		}
		if got := lines[len(lines)-3]; got != "pass out quick on ! lo0 route-to lo0 inet6 all no state tag PANGEA_DROP" {
			t.Errorf("%q precedes the block of all else", got)
		}
		for _, line := range lines {
			if strings.HasPrefix(line, "block out") && strings.Contains(line, "inet6") {
				t.Errorf("%q leaves the sender without a result", line)
			}
			if strings.Contains(line, pfDropTag) && line != lines[0] && !strings.Contains(line, " route-to lo0 ") {
				t.Errorf("%q lets out what should be dropped", line)
			}
		}
	}
}

// pfEvaluatedRules is what pf evaluates: the anchor file with the in-memory split
// anchor's rules in place of its hook.
func pfEvaluatedRules(t *testing.T, r ksRules, gid int) string {
	t.Helper()
	rules, err := buildPFRules(r)
	if err != nil {
		t.Fatalf("buildPFRules: %v", err)
	}
	hook := `anchor "` + pfSplitAnchor + `"` + "\n"
	if strings.Count(rules, hook) != 1 {
		t.Fatalf("anchor file must hook the split anchor exactly once:\n%s", rules)
	}
	split := strings.Join(pfSplitRules(r.Split, gid), "\n")
	if split != "" {
		split += "\n"
	}
	return strings.Replace(rules, hook, split, 1)
}

// KS-R2-4: the boot job reloads the anchor file before the daemon runs, so split
// permits must only ever live in the kernel's split anchor.
func TestBuildPFRules_SplitRulesStayOutOfTheAnchorFile(t *testing.T) {
	for _, tunnel := range []string{"utun9", ""} {
		for _, allowLAN := range []bool{false, true} {
			rules, err := buildPFRules(splitRules([]string{"198.51.100.20"}, tunnel, allowLAN, splitBoth))
			if err != nil {
				t.Fatalf("buildPFRules: %v", err)
			}
			for _, leak := range []string{"198.51.100.0/24", "203.0.113.0/25", "group"} {
				if strings.Contains(rules, leak) {
					t.Fatalf("tunnel %q: the anchor file carries %q:\n%s", tunnel, leak, rules)
				}
			}
			hook, blockAll := pfLineIndex(rules, `anchor "split"`), pfLineIndex(rules, pfBlockOut)
			if hook < 0 || hook > blockAll || (tunnel != "" && hook < pfLineIndex(rules, "pass out quick on utun9 all")) {
				t.Fatalf("tunnel %q: split hook at %d, want after the tunnel pass and before the block of all else (%d):\n%s", tunnel, hook, blockAll, rules)
			}
			if allowLAN && hook < pfLineIndex(rules, "pass in quick inet from 192.168.0.0/16") {
				t.Fatalf("split hook precedes the LAN rules:\n%s", rules)
			}
		}
	}
	split := strings.Join(pfSplitRules(splitBoth, 437), "\n")
	for _, want := range []string{"pass out quick inet to 198.51.100.0/24", "pass out quick inet to 203.0.113.0/25", "group 437"} {
		if !strings.Contains(split, want) {
			t.Fatalf("split anchor lacks %q:\n%s", want, split)
		}
	}
	if strings.Contains(split, "pass in") {
		t.Fatalf("split anchor admits unsolicited inbound from an excluded range:\n%s", split)
	}
}

func pfLineIndex(rules, want string) int {
	for i, line := range strings.Split(rules, "\n") {
		if line == want {
			return i
		}
	}
	return -1
}

// Excluded ranges pass out (replies by state), but a resolver inside one is still
// blocked first; every split rule lands before block out all, tunnel or not.
func TestBuildPFRules_SplitRangesPassButResolversInThemDoNot(t *testing.T) {
	split := splitPermits{CIDRs: []string{"198.51.100.0/24", "203.0.113.0/25"}}
	for _, tunnel := range []string{"utun9", ""} {
		rules := pfEvaluatedRules(t, splitRules([]string{"198.51.100.20"}, tunnel, false, split), 0)
		blockAll := pfLineIndex(rules, pfBlockOut)
		for _, cidr := range split.CIDRs {
			block := pfLineIndex(rules, "block out quick inet proto { tcp udp } to "+cidr+" port { 53 853 }")
			out := pfLineIndex(rules, "pass out quick inet to "+cidr)
			if block < 0 || out < 0 {
				t.Fatalf("tunnel %q: rules for %s missing:\n%s", tunnel, cidr, rules)
			}
			if !(block < out && out < blockAll) {
				t.Fatalf("tunnel %q: %s order wrong (block=%d out=%d blockAll=%d):\n%s", tunnel, cidr, block, out, blockAll, rules)
			}
			if pfLineIndex(rules, "pass in quick inet from "+cidr) >= 0 {
				t.Fatalf("tunnel %q: %s admits unsolicited inbound:\n%s", tunnel, cidr, rules)
			}
		}
		if tunnel != "" && pfLineIndex(rules, "pass out quick on utun9 all") > pfLineIndex(rules, "block out quick inet proto { tcp udp } to 198.51.100.0/24 port { 53 853 }") {
			t.Fatalf("a resolver block precedes the tunnel pass, so tunnel DNS would break:\n%s", rules)
		}
		if strings.Contains(rules, "group") {
			t.Fatalf("group rule rendered without the egress permit:\n%s", rules)
		}
	}
}

func TestBuildPFRules_SplitEgressPassesTheGroupExceptToResolvers(t *testing.T) {
	rules := pfEvaluatedRules(t, splitRules([]string{"198.51.100.20"}, "utun9", false, splitPermits{Egress: true}), 437)
	block := pfLineIndex(rules, "block out quick inet proto { tcp udp } to any port { 53 853 } group 437")
	pass := pfLineIndex(rules, "pass out quick inet proto { tcp udp } from any to any group 437")
	blockAll := pfLineIndex(rules, pfBlockOut)
	if block < 0 || pass < 0 || !(block < pass && pass < blockAll) {
		t.Fatalf("group rules missing or misordered (block=%d pass=%d blockAll=%d):\n%s", block, pass, blockAll, rules)
	}
	if pfLineIndex(rules, "pass out quick on utun9 all") > block {
		t.Fatalf("group rules precede the tunnel pass:\n%s", rules)
	}
}

// Without a resolved group there is nothing safe to match on: no pass at all.
func TestBuildPFRules_SplitEgressWithoutAGroupRendersNothing(t *testing.T) {
	rules := pfEvaluatedRules(t, splitRules(nil, "utun9", false, splitPermits{Egress: true}), 0)
	if strings.Contains(rules, "group") {
		t.Fatalf("egress pass rendered with no group:\n%s", rules)
	}
	if off := pfEvaluatedRules(t, splitRules(nil, "utun9", false, splitPermits{}), 437); strings.Contains(off, "group") {
		t.Fatalf("egress pass rendered with the permit off:\n%s", off)
	}
}

func TestBuildPFRules_RevalidatesSplitCIDRs(t *testing.T) {
	split := splitPermits{CIDRs: append([]string{"198.51.100.0/24"}, hostileSplitCIDRs...)}
	rules := pfEvaluatedRules(t, splitRules(nil, "utun9", false, split), 0)
	for _, bad := range hostileSplitCIDRs {
		if bad != "" && strings.Contains(rules, bad) {
			t.Errorf("invalid range %q reached the anchor:\n%s", bad, rules)
		}
	}
	if pfLineIndex(rules, "pass out quick inet to 198.51.100.0/24") < 0 {
		t.Fatalf("valid range lost alongside the invalid ones:\n%s", rules)
	}
	if strings.Contains(rules, "pass out quick inet to \n") || strings.Contains(rules, "from \n") {
		t.Fatalf("empty range rendered:\n%s", rules)
	}
}

// The check for a live lock looks for the block of all else; no other rule may pass for it.
func TestPFAnchorBlocksKnowsOnlyTheBlockOfAllElse(t *testing.T) {
	rules := pfEvaluatedRules(t, splitRules([]string{"198.51.100.20"}, "utun9", true, splitBoth), 437)
	for _, line := range strings.Split(rules, "\n") {
		if got := pfAnchorBlocks(line); got != (line == pfBlockOut) {
			t.Errorf("%q taken for the block: %v", line, got)
		}
	}
	for listing, want := range map[string]bool{
		"pass out quick on lo0 all no state\nblock drop out quick all\nblock drop in quick all\n": true,
		"block drop in quick all\n": false,
		"block drop out all\n":      false, // an older version's: a rule after our anchor could override it
		"":                          false,
	} {
		if got := pfAnchorBlocks(listing); got != want {
			t.Errorf("pfctl's %q: blocks %v, want %v", listing, got, want)
		}
	}
}

func TestPFCallsAnchor(t *testing.T) {
	const ours = "com.pangeavpn.killswitch"
	for listing, want := range map[string]bool{
		"scrub-anchor \"com.apple/*\" all fragment reassemble\nanchor \"com.apple/*\" all\nanchor \"" + ours + "\" all\n": true,
		"No ALTQ support in kernel\nanchor \"com.apple/*\" all\n":                                                         false,
		"anchor \"" + ours + ".old\" all\nscrub-anchor \"" + ours + "\" all\n":                                            false,
		"": false,
	} {
		if got := pfCallsAnchor(listing, ours); got != want {
			t.Errorf("%q: calls our anchor %v, want %v", listing, got, want)
		}
	}
}

func TestPFConfWithAnchorHasBothLinesLast(t *testing.T) {
	const anchor, load, apple = `anchor "a"`, `load anchor "a" from "/f"`, "anchor \"com.apple/*\"\nload anchor \"com.apple\" from \"/etc/pf.anchors/com.apple\"\n"
	want := apple + anchor + "\n" + load + "\n"
	for name, conf := range map[string]string{
		"new":              apple,
		"no final newline": strings.TrimSuffix(apple, "\n"),
		"anchor line gone": load + "\n" + apple,
		"load line gone":   anchor + "\n" + apple,
	} {
		if got, changed := pfConfWithAnchor(conf, anchor, load); got != want || !changed {
			t.Errorf("%s: changed %v to\n%s", name, changed, got)
		}
	}
	if got, changed := pfConfWithAnchor(want, anchor, load); changed || got != want {
		t.Errorf("a complete file was changed to\n%s", got)
	}
	commented := "#" + anchor + "\n#" + load + "\n"
	if got, _ := pfConfWithAnchor(commented, anchor, load); got != commented+anchor+"\n"+load+"\n" {
		t.Errorf("commented lines counted as ours:\n%s", got)
	}
}

// The boot job runs before the daemon does, so it carries the same main ruleset in its own words.
func TestTheBootJobHasTheSameMainRules(t *testing.T) {
	const ours, file = "com.pangeavpn.killswitch", "/etc/pf.anchors/com.pangeavpn.killswitch"
	_, job, _ := strings.Cut(bootJob(t, file), "|| printf ")
	last := 0
	for _, rule := range pfOwnMainRules(`anchor "`+ours+`"`, `load anchor "`+ours+`" from "`+file+`"`) {
		at := strings.Index(job, "'"+rule+"'")
		if at < last {
			t.Errorf("%s is missing or out of order in\n%s", rule, job)
		}
		last = at
	}
}

// The lock has to be in force after boot, whatever has become of /etc/pf.conf.
func TestTheBootJobHooksTheLockItself(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	for name, tc := range map[string]struct {
		load, rules string
		own         bool
	}{
		"pf.conf as the daemon left it":    {"true", `anchor "com.apple/*" all\nanchor "com.pangeavpn.killswitch" all`, false},
		"put back by a macOS update":       {"true", `anchor "com.apple/*" all`, true},
		"broken, so nothing of it is in":   {"false", ``, true},
		"broken, after Apple's own reload": {"false", `anchor "com.apple/*" all`, true},
	} {
		dir := t.TempDir()
		anchor, pfctl, log := filepath.Join(dir, "anchor"), filepath.Join(dir, "pfctl"), filepath.Join(dir, "log")
		stub := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n'-f /etc/pf.conf') %s ;;\n'-s rules') printf '%s\\n' ;;\n'-f -') cat >> %s ;;\n-E) echo on >> %s ;;\nesac\n", tc.load, tc.rules, log, log)
		for path, content := range map[string]string{anchor: "block out quick all\n", pfctl: stub} {
			if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		job := strings.ReplaceAll(bootJob(t, anchor), "/sbin/pfctl", pfctl)
		if out, err := exec.Command("/bin/sh", "-c", job).CombinedOutput(); err != nil {
			t.Fatalf("%s: %v (%s)", name, err, out)
		}
		want := "on\n"
		if tc.own {
			want = strings.Join(pfOwnMainRules(`anchor "com.pangeavpn.killswitch"`, `load anchor "com.pangeavpn.killswitch" from "`+anchor+`"`), "\n") + "\non\n"
		}
		if got, _ := os.ReadFile(log); string(got) != want {
			t.Errorf("%s: pf was given\n%s\nwant\n%s", name, got, want)
		}
	}
}

// bootJob is the command that the installer has launchd run at boot.
func bootJob(t *testing.T, anchorFile string) string {
	t.Helper()
	script, err := os.ReadFile("../../../apps/desktop/build/pkg-scripts/postinstall")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(script), "\n") {
		if job, found := strings.CutPrefix(strings.TrimSpace(line), "<string>test -s "); found {
			return strings.ReplaceAll("test -s "+strings.TrimSuffix(job, "</string>"), "${PF_ANCHOR_FILE}", anchorFile)
		}
	}
	t.Fatal("no boot job in postinstall")
	return ""
}

// pfState mirrors XNU's DIOCKILLSTATES view: an outbound state's source is its
// local address, an inbound one's its remote address.
type pfState struct {
	out           bool
	local, remote netip.Addr
	desc          string
}

// pfKillMatches ports XNU's predicate: one -k leaves the destination zeroed, matching anything.
func pfKillMatches(args []string, s pfState) bool {
	var keys []netip.Prefix
	for i := 0; i+1 < len(args); i += 2 {
		keys = append(keys, netip.MustParsePrefix(args[i+1]))
	}
	src, dst := s.local, s.remote
	if !s.out {
		src, dst = s.remote, s.local
	}
	return keys[0].Contains(src) && (len(keys) < 2 || keys[1].Contains(dst))
}

// KS-R2-2: ending a removed range's flows must never reach a state whose local
// address merely lies inside it, like the transport's own connection.
func TestPFKillArgs_EndOnlyFlowsBetweenTheHostAndTheRange(t *testing.T) {
	mac := netip.MustParseAddr("192.168.1.5")
	states := []pfState{
		{true, mac, netip.MustParseAddr("203.0.113.10"), "transport to the endpoint"},
		{true, mac, netip.MustParseAddr("198.51.100.7"), "flow to another excluded range"},
		{true, netip.MustParseAddr("10.66.0.2"), netip.MustParseAddr("93.184.216.34"), "tunnelled flow"},
		{true, mac, netip.MustParseAddr("192.168.1.20"), "flow into the range"},
		{false, mac, netip.MustParseAddr("192.168.1.20"), "flow from the range"},
	}
	args := pfKillArgs([]netip.Addr{mac}, []string{"192.168.1.0/24"})
	for _, a := range args {
		if strings.Count(strings.Join(a, " "), "-k") != 2 || !slices.Contains(a, mac.String()+"/32") {
			t.Errorf("pfctl %v is not scoped to a local address on one side", a)
		}
	}
	var killed []string
	for _, s := range states {
		if slices.ContainsFunc(args, func(a []string) bool { return pfKillMatches(a, s) }) {
			killed = append(killed, s.desc)
		}
	}
	if want := []string{"flow into the range", "flow from the range"}; !slices.Equal(killed, want) {
		t.Fatalf("killed %q, want only %q", killed, want)
	}
	if got := pfKillArgs(nil, []string{"192.168.1.0/24"}); len(got) != 0 {
		t.Fatalf("no local address still ran %v", got)
	}
}

func TestPFKillLANArgs_EndEveryLANFlowAndNoOther(t *testing.T) {
	mac, mac6 := netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("fd12::5")
	states := []struct {
		pfState
		ends bool
	}{
		{pfState{true, mac, netip.MustParseAddr("203.0.113.10"), "transport to the endpoint"}, false},
		{pfState{true, netip.MustParseAddr("10.66.0.2"), netip.MustParseAddr("93.184.216.34"), "tunnelled flow"}, false},
		{pfState{true, mac, netip.MustParseAddr("192.168.1.20"), "flow to a printer"}, true},
		{pfState{false, mac, netip.MustParseAddr("192.168.1.20"), "flow from a neighbour"}, true},
		{pfState{true, mac, netip.MustParseAddr("239.255.255.250"), "multicast"}, true},
		{pfState{true, mac6, netip.MustParseAddr("fd12::20"), "IPv6 flow to a printer"}, true},
		{pfState{false, mac6, netip.MustParseAddr("fe80::20"), "IPv6 flow from a neighbour"}, true},
	}
	args := pfKillLANArgs([]netip.Addr{mac, mac6})
	for _, s := range states {
		if got := slices.ContainsFunc(args, func(a []string) bool { return pfKillMatches(a, s.pfState) }); got != s.ends {
			t.Errorf("%s: ended %v, want %v", s.desc, got, s.ends)
		}
	}
}

func TestPFKillLocalAddrsSkipsLoopbackAndTheTunnel(t *testing.T) {
	all, err := pfKillLocalAddrs("")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if a.Is4In6() || a.IsLoopback() {
			t.Fatalf("local addresses include %s", a)
		}
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		addrs, _ := iface.Addrs()
		var own []netip.Addr
		for _, addr := range addrs {
			if n, ok := addr.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
				a, _ := netip.AddrFromSlice(n.IP.To4())
				own = append(own, a)
			}
		}
		if len(own) == 0 {
			continue
		}
		rest, err := pfKillLocalAddrs(iface.Name)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range own {
			if slices.Contains(rest, a) {
				t.Fatalf("tunnel %s's own address %s would have its flows killed", iface.Name, a)
			}
		}
		return
	}
	t.Skip("no interface with an IPv4 address")
}
