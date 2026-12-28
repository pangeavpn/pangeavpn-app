package platform

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Replays a command plan against a model of the kernel's chain state, so a
// test can assert what the real firewall looked like at every step.
type iptablesModel struct {
	chains       map[string][]string
	outputJumps  []string
	forwardJumps []string
}

func newIPTablesModel() *iptablesModel {
	return &iptablesModel{chains: map[string][]string{}}
}

func (m *iptablesModel) jumps(hook string) *[]string {
	if hook == "FORWARD" {
		return &m.forwardJumps
	}
	return &m.outputJumps
}

// stripWait drops the leading "-w N" that every command carries.
func stripWait(args []string) []string {
	if len(args) >= 2 && args[0] == "-w" {
		return args[2:]
	}
	return args
}

func (m *iptablesModel) apply(rawArgs []string) {
	args := stripWait(rawArgs)
	switch {
	case len(args) >= 2 && args[0] == "-N":
		if _, exists := m.chains[args[1]]; !exists {
			m.chains[args[1]] = nil
		}
	case strings.HasPrefix(args[0], ":"): // of a script for iptables-restore
		m.chains[args[0][1:]] = nil
	case len(args) >= 2 && args[0] == "-F":
		m.chains[args[1]] = nil
	case len(args) >= 2 && args[0] == "-X":
		delete(m.chains, args[1])
	case len(args) >= 5 && args[0] == "-I" && (args[1] == "OUTPUT" || args[1] == "FORWARD"):
		jumps := m.jumps(args[1])
		*jumps = append([]string{args[len(args)-1]}, *jumps...)
	case len(args) >= 4 && args[0] == "-D" && (args[1] == "OUTPUT" || args[1] == "FORWARD"):
		jumps := m.jumps(args[1])
		target := args[len(args)-1]
		for i, jump := range *jumps {
			if jump == target {
				*jumps = append((*jumps)[:i], (*jumps)[i+1:]...)
				break
			}
		}
	case len(args) >= 2 && args[0] == "-A":
		m.chains[args[1]] = append(m.chains[args[1]], strings.Join(args[2:], " "))
	}
}

// liveChain returns the rules of the chain OUTPUT reaches that actually ends in
// a DROP. A jump to a half-built chain filters nothing.
func (m *iptablesModel) liveChain(prefix string) []string {
	for _, jump := range m.outputJumps {
		if !strings.HasPrefix(jump, prefix) {
			continue
		}
		rules := m.chains[jump]
		if len(rules) > 0 && rules[len(rules)-1] == "-j DROP" {
			return rules
		}
	}
	return nil
}

func (m *iptablesModel) liveChainName(prefix string) string {
	for _, jump := range m.outputJumps {
		if !strings.HasPrefix(jump, prefix) {
			continue
		}
		rules := m.chains[jump]
		if len(rules) > 0 && rules[len(rules)-1] == "-j DROP" {
			return jump
		}
	}
	return ""
}

// Matched by exact name: PANGEAVPN_KS6 is not a PANGEAVPN_KS chain.
func (m *iptablesModel) filtering(binary string) bool {
	for _, jump := range m.outputJumps {
		if isV6Chain(jump) != (binary == "ip6tables") {
			continue
		}
		rules := m.chains[jump]
		if len(rules) > 0 && rules[len(rules)-1] == "-j DROP" {
			return true
		}
	}
	return false
}

func isV6Chain(name string) bool {
	return name == ipt6ChainName || name == ipt6ChainNameAlt || name == ipt6FwdChainName || name == ipt6FwdChainNameAlt
}

// hookFiltering is filtering() for either hook: a jump to a chain that ends in
// DROP, for the family the binary serves.
func (m *iptablesModel) hookFiltering(hook, binary string) bool {
	for _, jump := range *m.jumps(hook) {
		if isV6Chain(jump) != (binary == "ip6tables") {
			continue
		}
		rules := m.chains[jump]
		if len(rules) > 0 && rules[len(rules)-1] == "-j DROP" {
			return true
		}
	}
	return false
}

// runHook is run() for the FORWARD hook, whose chains are staged separately.
func (m *iptablesModel) runHook(plan []iptablesCommand, hook string, armed bool) string {
	breach := ""
	for _, cmd := range plan {
		m.apply(cmd.Args)
		if !armed || breach != "" {
			continue
		}
		if !m.hookFiltering(hook, "iptables") {
			breach = "iptables " + strings.Join(cmd.Args, " ")
		} else if !m.hookFiltering(hook, "ip6tables") {
			breach = "ip6tables " + strings.Join(cmd.Args, " ")
		}
	}
	return breach
}

// liveHookChain returns the rules of the complete chain the hook reaches.
func (m *iptablesModel) liveHookChain(hook, binary string) []string {
	for _, jump := range *m.jumps(hook) {
		if isV6Chain(jump) != (binary == "ip6tables") {
			continue
		}
		rules := m.chains[jump]
		if len(rules) > 0 && rules[len(rules)-1] == "-j DROP" {
			return rules
		}
	}
	return nil
}

func (m *iptablesModel) liveHookChainName(hook, binary string) string {
	for _, jump := range *m.jumps(hook) {
		if isV6Chain(jump) != (binary == "ip6tables") {
			continue
		}
		rules := m.chains[jump]
		if len(rules) > 0 && rules[len(rules)-1] == "-j DROP" {
			return jump
		}
	}
	return ""
}

// run feeds a plan through the model, reporting the first command after which a
// family was left without a complete filtering chain (guard on when armed).
func (m *iptablesModel) run(plan []iptablesCommand, armed bool) string {
	breach := ""
	for _, cmd := range plan {
		m.apply(cmd.Args)
		if !armed || breach != "" {
			continue
		}
		if !m.filtering("iptables") {
			breach = "iptables " + strings.Join(cmd.Args, " ")
		} else if !m.filtering("ip6tables") {
			breach = "ip6tables " + strings.Join(cmd.Args, " ")
		}
	}
	return breach
}

func (m *iptablesModel) v4Live() string {
	for _, jump := range m.outputJumps {
		if isV6Chain(jump) {
			continue
		}
		rules := m.chains[jump]
		if len(rules) > 0 && rules[len(rules)-1] == "-j DROP" {
			return jump
		}
	}
	return ""
}

func (m *iptablesModel) v6Live() string {
	for _, jump := range m.outputJumps {
		if !isV6Chain(jump) {
			continue
		}
		rules := m.chains[jump]
		if len(rules) > 0 && rules[len(rules)-1] == "-j DROP" {
			return jump
		}
	}
	return ""
}

// The old code deleted the OUTPUT jump and rebuilt in place, leaving the host
// unfiltered for ~15 execs on every re-arm.
func TestIPTablesApplyPlan_NeverLeavesOutputUnfiltered(t *testing.T) {
	model := newIPTablesModel()

	// Cold start: nothing installed, so a gap before the first jumps land is
	// expected and harmless.
	model.run(iptablesApplyPlan(iptChainName, ipt6ChainName, lockRules([]string{"203.0.113.5"}, "wg-test", false)), false)
	if !model.filtering("iptables") || !model.filtering("ip6tables") {
		t.Fatalf("not filtering after the first apply: jumps=%v", model.outputJumps)
	}

	// Re-arm for a different server — what Switch does while the old tunnel is
	// still carrying traffic. From here the guard is on for BOTH families.
	second := iptablesApplyPlan(
		iptablesStagingChain(model.v4Live()),
		iptables6StagingChain(model.v6Live()),
		lockRules([]string{"198.51.100.9"}, "wg-test", false),
	)
	if breach := model.run(second, true); breach != "" {
		t.Fatalf("kill switch went fail-open during re-arm at %q", breach)
	}

	// A third arm must swap back rather than accumulate chains.
	third := iptablesApplyPlan(
		iptablesStagingChain(model.v4Live()),
		iptables6StagingChain(model.v6Live()),
		lockRules([]string{"203.0.113.7"}, "wg-test", true),
	)
	if breach := model.run(third, true); breach != "" {
		t.Fatalf("kill switch went fail-open during third arm at %q", breach)
	}
	if got := len(model.outputJumps); got != 2 {
		t.Fatalf("expected exactly one IPv4 and one IPv6 jump after settling, got %d: %v", got, model.outputJumps)
	}
	if got := len(model.chains); got != 2 {
		t.Fatalf("expected exactly two chains to survive, got %d: %v", got, model.chains)
	}
}

// The permitted set must not grow across switches.
func TestIPTablesApplyPlan_ReArmReplacesEndpoints(t *testing.T) {
	model := newIPTablesModel()
	model.run(iptablesApplyPlan(iptChainName, ipt6ChainName, lockRules([]string{"203.0.113.5"}, "wg-test", false)), false)
	model.run(iptablesApplyPlan(
		iptablesStagingChain(model.v4Live()),
		iptables6StagingChain(model.v6Live()),
		lockRules([]string{"198.51.100.9"}, "wg-test", false),
	), false)

	rules := strings.Join(model.liveChain("PANGEAVPN_KS"), "\n")
	if !strings.Contains(rules, "198.51.100.9") {
		t.Fatalf("re-armed chain is missing the new endpoint:\n%s", rules)
	}
	if strings.Contains(rules, "203.0.113.5") {
		t.Fatalf("re-armed chain still permits the previous server's endpoint:\n%s", rules)
	}
}

// Turning Allow LAN off must actually close the LAN hole on the next arm.
func TestIPTablesApplyPlan_AllowLANCanBeTurnedOff(t *testing.T) {
	model := newIPTablesModel()
	model.run(iptablesApplyPlan(iptChainName, ipt6ChainName, lockRules([]string{"203.0.113.5"}, "wg-test", true)), false)
	if !strings.Contains(strings.Join(model.liveChain("PANGEAVPN_KS"), "\n"), "-d 192.168.0.0/16 -j ACCEPT") {
		t.Fatal("LAN permit missing when allowLAN is on")
	}

	model.run(iptablesApplyPlan(
		iptablesStagingChain(model.v4Live()),
		iptables6StagingChain(model.v6Live()),
		lockRules([]string{"203.0.113.5"}, "wg-test", false),
	), false)
	if strings.Contains(strings.Join(model.liveChain("PANGEAVPN_KS"), "\n"), "-d 192.168.0.0/16 -j ACCEPT") {
		t.Fatal("LAN permit survived allowLAN being turned off")
	}
}

func TestIPTablesStagingChain_AlwaysAvoidsTheLiveChain(t *testing.T) {
	if got := iptablesStagingChain(""); got != iptChainName {
		t.Fatalf("cold start staged into %q, want %q", got, iptChainName)
	}
	if iptablesStagingChain(iptChainName) == iptChainName {
		t.Fatal("staged into the live IPv4 chain")
	}
	if iptablesStagingChain(iptChainNameAlt) == iptChainNameAlt {
		t.Fatal("staged into the live IPv4 chain")
	}
	if iptables6StagingChain(ipt6ChainName) == ipt6ChainName {
		t.Fatal("staged into the live IPv6 chain")
	}
	if iptables6StagingChain(ipt6ChainNameAlt) == ipt6ChainNameAlt {
		t.Fatal("staged into the live IPv6 chain")
	}
}

// A partial teardown can leave the v6 jump pointing at an emptied chain, so the
// jump alone is not proof it is filtering.
func TestIPTablesApplyPlan_AlwaysRebuildsIPv6(t *testing.T) {
	plan := iptablesApplyPlan(iptChainNameAlt, ipt6ChainNameAlt, lockRules(nil, "", false))
	var sawDrop, sawJump bool
	for _, cmd := range plan {
		if cmd.Binary != "ip6tables" {
			continue
		}
		args := strings.Join(stripWait(cmd.Args), " ")
		if args == "-A "+ipt6ChainNameAlt+" -j DROP" {
			sawDrop = true
		}
		if args == "-I OUTPUT 1 -j "+ipt6ChainNameAlt {
			sawJump = true
		}
	}
	if !sawDrop || !sawJump {
		t.Fatalf("re-arm did not rebuild the IPv6 chain (drop=%v jump=%v)", sawDrop, sawJump)
	}
}

// A v6 failure after the v4 swap would abort Enable with v4 already on the new
// endpoints, making Switch's "still on the old server" recovery wrong.
func TestIPTablesApplyPlan_IPv6PrecedesTheIPv4Swap(t *testing.T) {
	plan := iptablesApplyPlan(iptChainName, ipt6ChainName, lockRules([]string{"203.0.113.5"}, "wg-test", false))
	lastRequiredV6, firstV4Endpoint := -1, -1
	for i, cmd := range plan {
		args := strings.Join(stripWait(cmd.Args), " ")
		if cmd.Binary == "ip6tables" && !cmd.BestEffort {
			lastRequiredV6 = i
		}
		if cmd.Binary == "iptables" && firstV4Endpoint == -1 && strings.Contains(args, "-d 203.0.113.5") {
			firstV4Endpoint = i
		}
	}
	if lastRequiredV6 == -1 || firstV4Endpoint == -1 {
		t.Fatalf("plan shape unexpected (v6=%d v4=%d)", lastRequiredV6, firstV4Endpoint)
	}
	if lastRequiredV6 > firstV4Endpoint {
		t.Fatal("an IPv6 step that can fail runs after the IPv4 endpoints are staged")
	}
}

func TestIPTablesApplyPlan_EveryCommandCarriesTheLockWait(t *testing.T) {
	plans := [][]iptablesCommand{
		iptablesApplyPlan(iptChainName, ipt6ChainName, lockRules([]string{"203.0.113.5"}, "wg-test", true)),
		iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, lockRules(nil, "wg-test", true)),
		iptablesRemovePlan(),
	}
	for _, plan := range plans {
		for _, cmd := range plan {
			if len(cmd.Args) < 2 || cmd.Args[0] != "-w" {
				t.Fatalf("%s %v does not wait for the xtables lock; a busy lock would be "+
					"misread as 'rule absent'", cmd.Binary, cmd.Args)
			}
		}
	}
}

func TestIPTablesRemovePlan_ClearsEveryChainName(t *testing.T) {
	var seen []string
	for _, cmd := range iptablesRemovePlan() {
		if !cmd.BestEffort {
			t.Fatalf("teardown command %v is not best-effort; a missing object would abort cleanup", cmd.Args)
		}
		seen = append(seen, cmd.Binary+" "+strings.Join(stripWait(cmd.Args), " "))
	}
	joined := strings.Join(seen, "\n")
	for _, chain := range []string{iptChainName, iptChainNameAlt, ipt6ChainName, ipt6ChainNameAlt, iptFwdChainName, iptFwdChainNameAlt, ipt6FwdChainName, ipt6FwdChainNameAlt} {
		if !strings.Contains(joined, "-X "+chain) {
			t.Fatalf("teardown never deletes chain %s:\n%s", chain, joined)
		}
	}
	for _, hook := range []string{"OUTPUT", "FORWARD"} {
		if !strings.Contains(joined, "-D "+hook+" -j ") {
			t.Fatalf("teardown never unhooks the %s jumps:\n%s", hook, joined)
		}
	}
}

// Wraps a real *exec.ExitError, matching how runIPTablesCommand wraps failures.
func exitCodeError(t *testing.T, code int) error {
	t.Helper()
	script := fmt.Sprintf("exit %d", code)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", script)
	} else {
		cmd = exec.Command("sh", "-c", script)
	}
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Skipf("cannot synthesise an ExitError on this platform: %v", err)
	}
	if exitErr.ExitCode() != code {
		t.Skipf("synthesised exit code %d, wanted %d", exitErr.ExitCode(), code)
	}
	return err
}

func TestProbeIPTablesRule_DistinguishesAbsentFromUnanswerable(t *testing.T) {
	original := runIPTablesCommand
	defer func() { runIPTablesCommand = original }()

	// Exit 0: the rule is there.
	runIPTablesCommand = func(context.Context, string, ...string) error { return nil }
	if present, determined := probeIPTablesRule(context.Background(), "iptables", nil); !present || !determined {
		t.Fatalf("exit 0 should mean present+determined, got present=%v determined=%v", present, determined)
	}

	// Exit 1: iptables' "no such rule".
	absent := exitCodeError(t, 1)
	runIPTablesCommand = func(context.Context, string, ...string) error { return absent }
	if present, determined := probeIPTablesRule(context.Background(), "iptables", nil); present || !determined {
		t.Fatalf("exit 1 should mean absent+determined, got present=%v determined=%v", present, determined)
	}

	// Exit 4: xtables lock held. Must NOT be read as "absent".
	locked := exitCodeError(t, 4)
	runIPTablesCommand = func(context.Context, string, ...string) error { return locked }
	if _, determined := probeIPTablesRule(context.Background(), "iptables", nil); determined {
		t.Fatal("xtables lock contention (exit 4) was reported as a determined answer; " +
			"reading it as 'rule absent' makes the rebuild stage into the live chain and tear it down")
	}

	// Non-exit failure (binary missing): also undeterminable.
	runIPTablesCommand = func(context.Context, string, ...string) error { return errors.New("exec: not found") }
	if _, determined := probeIPTablesRule(context.Background(), "iptables", nil); determined {
		t.Fatal("a failure to exec iptables was reported as a determined answer")
	}
}

// An unanswerable probe must refuse rather than guess.
func TestApplyIPTablesRules_RefusesWhenTheLiveChainIsUnknown(t *testing.T) {
	original := runIPTablesCommand
	defer func() { runIPTablesCommand = original }()
	withoutIPTablesRestore(t)

	locked := exitCodeError(t, 4)
	var mutating []string
	runIPTablesCommand = func(_ context.Context, binary string, args ...string) error {
		stripped := stripWait(args)
		switch stripped[0] {
		case "-C":
			return locked
		case "-S":
			return nil
		}
		mutating = append(mutating, binary+" "+strings.Join(stripped, " "))
		return nil
	}

	err := applyIPTablesRules(context.Background(), lockRules([]string{"203.0.113.5"}, "wg-test", false))
	if err == nil {
		t.Fatal("apply proceeded despite being unable to determine the live chain")
	}
	if len(mutating) != 0 {
		t.Fatalf("apply mutated the firewall before establishing the live chain: %v", mutating)
	}
}

// Jump without a DROP is not live; treating it as live means never rebuilding.
func TestLiveIPTablesChain_IgnoresAHookedButEmptiedChain(t *testing.T) {
	original := runIPTablesCommand
	defer func() { runIPTablesCommand = original }()

	absent := exitCodeError(t, 1)
	runIPTablesCommand = func(_ context.Context, _ string, args ...string) error {
		stripped := stripWait(args)
		// Jump to the primary chain is present; its terminal DROP is not.
		if len(stripped) >= 4 && stripped[0] == "-C" && stripped[1] == "OUTPUT" && stripped[3] == iptChainName {
			return nil
		}
		return absent
	}

	live, ok := liveIPTablesChain(context.Background(), "iptables", "OUTPUT", iptChainName, iptChainNameAlt)
	if !ok {
		t.Fatal("probe should have been able to answer")
	}
	if live != "" {
		t.Fatalf("a hooked-but-emptied chain was reported live as %q", live)
	}
}

// iptables is the v4 binary; a v6 prefix in the LAN permits makes it reject
// the rule and the whole arm fails.
func TestIPTablesApplyPlan_LANPermitsAreIPv4Only(t *testing.T) {
	plan := iptablesApplyPlan(iptChainName, ipt6ChainName, lockRules([]string{"198.51.100.20"}, "wg0", true))

	sawLAN := false
	for _, cmd := range plan {
		if cmd.Binary != "iptables" {
			continue
		}
		joined := strings.Join(cmd.Args, " ")
		if strings.Contains(joined, "192.168.0.0/16") {
			sawLAN = true
		}
		if strings.Contains(joined, "::") {
			t.Errorf("IPv6 address in an iptables command: %s", joined)
		}
	}
	if !sawLAN {
		t.Fatal("expected the IPv4 LAN permits to be present with allowLAN on")
	}
}

// unlistable has the look at a whole family fail, so that a clean-up has to try every chain.
func unlistable(t *testing.T) {
	t.Helper()
	original := readIPTables
	t.Cleanup(func() { readIPTables = original })
	readIPTables = func(context.Context, string, ...string) (string, error) {
		return "", errors.New("table is incompatible")
	}
}

// Disconnect has seconds for this. A host with none of our chains costs one look per family, and one
// with some costs only what is there: names that start alike are other chains.
func TestRemoveIPTablesRules_TouchesOnlyWhatIsThere(t *testing.T) {
	origRun, origRead := runIPTablesCommand, readIPTables
	defer func() { runIPTablesCommand, readIPTables = origRun, origRead }()
	const docker = "-P OUTPUT ACCEPT\n-N DOCKER\n-A FORWARD -j DOCKER\n"
	for name, tc := range map[string]struct {
		v4, v6 string
		want   []string
	}{
		"nothing of ours": {docker, docker, nil},
		"a lock left from before a change of backend": {
			docker + "-N PANGEAVPN_KS_B\n-A OUTPUT -j PANGEAVPN_KS_B\n-A PANGEAVPN_KS_B -j DROP\n", docker,
			[]string{"iptables -D OUTPUT -j PANGEAVPN_KS_B", "iptables -F PANGEAVPN_KS_B", "iptables -X PANGEAVPN_KS_B"},
		},
		"half a lock": {
			docker, "-N PANGEAVPN_KS6\n-A PANGEAVPN_KS6 -j DROP\n",
			[]string{"ip6tables -D OUTPUT -j PANGEAVPN_KS6", "ip6tables -F PANGEAVPN_KS6", "ip6tables -X PANGEAVPN_KS6"},
		},
	} {
		var ran []string
		readIPTables = func(_ context.Context, binary string, args ...string) (string, error) {
			if got := strings.Join(stripWait(args), " "); got != "-S" {
				t.Fatalf("%s: read %q", name, got)
			}
			return map[string]string{"iptables": tc.v4, "ip6tables": tc.v6}[binary], nil
		}
		runIPTablesCommand = func(_ context.Context, binary string, args ...string) error {
			ran = append(ran, binary+" "+strings.Join(stripWait(args), " "))
			return nil
		}
		if err := removeIPTablesRules(context.Background()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !slices.Equal(ran, tc.want) {
			t.Errorf("%s: ran %q, want %q", name, ran, tc.want)
		}
	}

	// Out of time, nothing is known to be gone.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	readIPTables = func(ctx context.Context, _ string, _ ...string) (string, error) { return "", ctx.Err() }
	runIPTablesCommand = func(ctx context.Context, _ string, _ ...string) error { return ctx.Err() }
	if err := removeIPTablesRules(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("a clean-up that never ran reported %v", err)
	}
}

func xtablesBusy(t *testing.T) error {
	t.Helper()
	return fmt.Errorf("%w (Another app is currently holding the xtables lock. Stopped waiting after 5s.)", exitCodeError(t, 4))
}

// Another program can hold the lock of the old iptables for longer than ours waits. That is no sign of
// a host without rules: the sweep has to say that it failed, and a load gives up instead of waiting
// once for each command.
func TestIPTablesThatDoesNotAnswerIsNotOneWithoutRules(t *testing.T) {
	origRun, origRead := runIPTablesCommand, readIPTables
	t.Cleanup(func() { runIPTablesCommand, readIPTables = origRun, origRead })
	busy := xtablesBusy(t)
	var asked, ran []string
	runIPTablesCommand = func(_ context.Context, binary string, args ...string) error {
		ran = append(ran, binary)
		if binary == "iptables" {
			return busy
		}
		return nil
	}
	readIPTables = func(_ context.Context, binary string, _ ...string) (string, error) {
		asked = append(asked, binary)
		if binary == "iptables" {
			return "", busy
		}
		return "-N PANGEAVPN_KS6\n-A PANGEAVPN_KS6 -j DROP\n", nil
	}
	if err := removeIPTablesRules(t.Context()); err == nil || !strings.Contains(err.Error(), busy.Error()) {
		t.Errorf("the sweep reported %v", err)
	}
	if !slices.Contains(ran, "ip6tables") || slices.Contains(ran, "iptables") {
		t.Errorf("the sweep ran %q, want what the other family holds taken away all the same", ran)
	}

	prev := hasIPTablesRestore
	t.Cleanup(func() { hasIPTablesRestore = prev })
	hasIPTablesRestore = func(string) bool { return true }
	asked, ran = nil, nil
	if err := applyIPTablesRules(t.Context(), lockRules(nil, "", false)); !errors.Is(err, busy) {
		t.Errorf("the load reported %v", err)
	}
	if len(asked) != 1 || len(ran) != 0 {
		t.Errorf("the load asked %q and ran %q, want one question", asked, ran)
	}
}

// On an nft-only host the iptables chains were never created, and a sweep that
// counted that backend's failures stranded Clear — leaving the switch "active".
func TestRemoveIPTablesRules_SkipsAnUnusableBackend(t *testing.T) {
	original := runIPTablesCommand
	defer func() { runIPTablesCommand = original }()
	unlistable(t)

	var attempted []string
	runIPTablesCommand = func(_ context.Context, binary string, args ...string) error {
		stripped := stripWait(args)
		if len(stripped) == 2 && stripped[0] == "-S" && stripped[1] == "OUTPUT" {
			if binary == "ip6tables" {
				return errors.New("can't initialize ip6tables table 'filter'")
			}
			return nil
		}
		attempted = append(attempted, binary)
		if binary == "ip6tables" {
			return errors.New("can't initialize ip6tables table 'filter'")
		}
		return exitCodeError(t, 1)
	}

	if err := removeIPTablesRules(context.Background()); err != nil {
		t.Fatalf("clear failed over a backend that cannot hold rules: %v", err)
	}
	for _, binary := range attempted {
		if binary == "ip6tables" {
			t.Fatal("swept ip6tables after it failed to list OUTPUT")
		}
	}
}

// The usable backend still has to report a real half-teardown.
func TestRemoveIPTablesRules_StillReportsUsableBackendFailures(t *testing.T) {
	original := runIPTablesCommand
	defer func() { runIPTablesCommand = original }()
	unlistable(t)

	locked := exitCodeError(t, 4)
	runIPTablesCommand = func(_ context.Context, _ string, args ...string) error {
		stripped := stripWait(args)
		if len(stripped) == 2 && stripped[0] == "-S" && stripped[1] == "OUTPUT" {
			return nil
		}
		return locked
	}

	if err := removeIPTablesRules(context.Background()); err == nil {
		t.Fatal("xtables lock contention was reported as a complete teardown")
	}
}

// nf_tables iptables exits 2 for a -D/-C jump whose chain is absent (legacy
// exits 1); a clear that finds no chain must not report teardown incomplete.
func TestRemoveIPTablesRules_TreatsAMissingChainAsAlreadyGone(t *testing.T) {
	original := runIPTablesCommand
	defer func() { runIPTablesCommand = original }()
	unlistable(t)

	noChainJump := exitCodeError(t, 2)
	noChain := exitCodeError(t, 1)
	runIPTablesCommand = func(_ context.Context, _ string, args ...string) error {
		stripped := stripWait(args)
		switch {
		case len(stripped) >= 2 && stripped[0] == "-S" && stripped[1] == "OUTPUT":
			return nil
		case stripped[0] == "-D" || stripped[0] == "-C":
			return noChainJump
		default:
			return noChain
		}
	}

	if err := removeIPTablesRules(context.Background()); err != nil {
		t.Fatalf("clearing an already-clean firewall reported a failure: %v", err)
	}
}

// Same backend quirk on the apply side: with no chain installed yet the jump
// probe exits 2, which must read as "nothing live", not "unanswerable".
func TestLiveIPTablesChain_NoChainOnNfTablesMeansNothingLive(t *testing.T) {
	original := runIPTablesCommand
	defer func() { runIPTablesCommand = original }()

	noChainJump := exitCodeError(t, 2)
	noChain := exitCodeError(t, 1)
	runIPTablesCommand = func(_ context.Context, _ string, args ...string) error {
		stripped := stripWait(args)
		if stripped[0] == "-C" {
			return noChainJump
		}
		return noChain
	}

	live, ok := liveIPTablesChain(context.Background(), "iptables", "OUTPUT", iptChainName, iptChainNameAlt)
	if !ok {
		t.Fatal("a firewall with no kill-switch chain was reported as unanswerable")
	}
	if live != "" {
		t.Fatalf("live chain = %q, want none", live)
	}
}

// Docker, libvirt and friends never traverse OUTPUT; the forward chain has to
// hold across re-arms exactly like the output one.
func TestIPTablesForwardPlan_NeverLeavesForwardUnfiltered(t *testing.T) {
	model := newIPTablesModel()

	model.runHook(iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, lockRules(nil, "wg-test", false)), "FORWARD", false)
	if !model.hookFiltering("FORWARD", "iptables") || !model.hookFiltering("FORWARD", "ip6tables") {
		t.Fatalf("not filtering FORWARD after the first apply: jumps=%v", model.forwardJumps)
	}

	second := iptablesForwardPlan(
		iptablesForwardStagingChain(model.liveHookChainName("FORWARD", "iptables")),
		iptables6ForwardStagingChain(model.liveHookChainName("FORWARD", "ip6tables")),
		lockRules(nil, "wg-test", true),
	)
	if breach := model.runHook(second, "FORWARD", true); breach != "" {
		t.Fatalf("forward filtering went fail-open during re-arm at %q", breach)
	}

	third := iptablesForwardPlan(
		iptablesForwardStagingChain(model.liveHookChainName("FORWARD", "iptables")),
		iptables6ForwardStagingChain(model.liveHookChainName("FORWARD", "ip6tables")),
		lockRules(nil, "wg-test", false),
	)
	if breach := model.runHook(third, "FORWARD", true); breach != "" {
		t.Fatalf("forward filtering went fail-open during third arm at %q", breach)
	}
	if got := len(model.forwardJumps); got != 2 {
		t.Fatalf("expected one IPv4 and one IPv6 FORWARD jump after settling, got %d: %v", got, model.forwardJumps)
	}
	if got := len(model.chains); got != 2 {
		t.Fatalf("expected exactly two forward chains to survive, got %d: %v", got, model.chains)
	}
}

// A guest may leave through the tunnel and get its replies back, and nothing
// else: the endpoint itself is only for the host's own WireGuard socket.
func TestIPTablesForwardPlan_PermitsTunnelBothWaysAndNothingElse(t *testing.T) {
	model := newIPTablesModel()
	model.runHook(iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, lockRules(nil, "wg-test", false)), "FORWARD", false)

	rules := strings.Join(model.liveHookChain("FORWARD", "iptables"), "\n")
	for _, want := range []string{"-o wg-test -j ACCEPT", "-i wg-test -j ACCEPT"} {
		if !strings.Contains(rules, want) {
			t.Errorf("forward chain lacks %q:\n%s", want, rules)
		}
	}
	if strings.Contains(strings.Replace(rules, iptTailnetRules[0], "", 1), "-d ") {
		t.Errorf("forward chain permits a destination with allowLAN off:\n%s", rules)
	}
	if !strings.HasSuffix(rules, "-j DROP") {
		t.Errorf("forward chain does not end in DROP:\n%s", rules)
	}
	v6 := strings.Join(model.liveHookChain("FORWARD", "ip6tables"), "\n")
	if strings.Contains(v6, "wg-test") {
		t.Errorf("IPv6 forward chain permits the tunnel, which carries IPv4 only:\n%s", v6)
	}
}

// Bridged container-to-container frames pass through FORWARD via br_netfilter
// and never leave the host; a kernel without xt_physdev must still arm, though.
func TestIPTablesForwardPlan_BridgedAcceptIsBestEffort(t *testing.T) {
	plan := iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, lockRules(nil, "wg-test", false))
	saw := map[string]bool{}
	for _, cmd := range plan {
		args := strings.Join(stripWait(cmd.Args), " ")
		if !strings.Contains(args, "--physdev-is-bridged") {
			continue
		}
		if !cmd.BestEffort {
			t.Fatalf("%s %s is required; a kernel without xt_physdev could never arm", cmd.Binary, args)
		}
		saw[cmd.Binary] = true
	}
	if !saw["iptables"] || !saw["ip6tables"] {
		t.Fatalf("bridged traffic is not accepted for both families: %v", saw)
	}
}

// A lock held with no tunnel (Lockdown while disconnected) forwards nothing.
func TestIPTablesForwardPlan_WithoutTunnelHasNoInterfaceAccept(t *testing.T) {
	model := newIPTablesModel()
	model.runHook(iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, lockRules(nil, "", false)), "FORWARD", false)
	for _, rule := range model.liveHookChain("FORWARD", "iptables") {
		if (strings.HasPrefix(rule, "-o ") || strings.HasPrefix(rule, "-i ")) && !slices.Contains(iptTailnetRules, rule) {
			t.Fatalf("forward chain names an interface with no tunnel up: %q", rule)
		}
	}
}

func TestIPTablesForwardPlan_FollowsAllowLAN(t *testing.T) {
	model := newIPTablesModel()
	model.runHook(iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, lockRules(nil, "wg-test", true)), "FORWARD", false)
	if !strings.Contains(strings.Join(model.liveHookChain("FORWARD", "iptables"), "\n"), "-d 192.168.0.0/16 -j ACCEPT") {
		t.Fatal("forward LAN permit missing when allowLAN is on")
	}
}

func TestIPTablesForwardStagingChain_AlwaysAvoidsTheLiveChain(t *testing.T) {
	if got := iptablesForwardStagingChain(""); got != iptFwdChainName {
		t.Fatalf("cold start staged into %q, want %q", got, iptFwdChainName)
	}
	if iptablesForwardStagingChain(iptFwdChainName) == iptFwdChainName || iptablesForwardStagingChain(iptFwdChainNameAlt) == iptFwdChainNameAlt {
		t.Fatal("staged into the live IPv4 forward chain")
	}
	if iptables6ForwardStagingChain(ipt6FwdChainName) == ipt6FwdChainName || iptables6ForwardStagingChain(ipt6FwdChainNameAlt) == ipt6FwdChainNameAlt {
		t.Fatal("staged into the live IPv6 forward chain")
	}
}

// The live-chain probe must ask about the hook it is given, or a FORWARD
// rebuild would stage into a chain OUTPUT happens to reach.
func TestLiveIPTablesChain_ProbesTheGivenHook(t *testing.T) {
	original := runIPTablesCommand
	defer func() { runIPTablesCommand = original }()

	absent := exitCodeError(t, 1)
	var hooksProbed []string
	runIPTablesCommand = func(_ context.Context, _ string, args ...string) error {
		stripped := stripWait(args)
		if len(stripped) >= 4 && stripped[0] == "-C" && stripped[2] == "-j" {
			hooksProbed = append(hooksProbed, stripped[1])
		}
		return absent
	}

	if _, ok := liveIPTablesChain(context.Background(), "iptables", "FORWARD", iptFwdChainName, iptFwdChainNameAlt); !ok {
		t.Fatal("probe should have been able to answer")
	}
	for _, hook := range hooksProbed {
		if hook != "FORWARD" {
			t.Fatalf("probed %s while asked about FORWARD", hook)
		}
	}
}

// Allow LAN must not reopen the resolver hole in either hook: the drops sit after
// the tunnel accept (a tunnel-side resolver still resolves) and before the LAN accepts.
func TestIPTablesPlans_AllowLANStillBlocksResolversOnTheLAN(t *testing.T) {
	model := newIPTablesModel()
	model.run(iptablesApplyPlan(iptChainName, ipt6ChainName, lockRules([]string{"203.0.113.5"}, "wg-test", true)), false)
	model.runHook(iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, lockRules(nil, "wg-test", true)), "FORWARD", false)

	chains := map[string][]string{
		"OUTPUT":  model.liveChain("PANGEAVPN_KS"),
		"FORWARD": model.liveHookChain("FORWARD", "iptables"),
	}
	for hook, rules := range chains {
		joined := strings.Join(rules, "\n")
		tunnel := strings.Index(joined, "-o wg-test -j ACCEPT")
		lan := strings.Index(joined, "-d 192.168.0.0/16 -j ACCEPT")
		for _, drop := range []string{"-p udp --dport 53 -j DROP", "-p tcp --dport 53 -j DROP", "-p udp --dport 853 -j DROP", "-p tcp --dport 853 -j DROP"} {
			at := strings.Index(joined, drop)
			if at < 0 {
				t.Fatalf("%s chain lacks %q under allowLAN:\n%s", hook, drop, joined)
			}
			if !(tunnel < at && at < lan) {
				t.Fatalf("%s chain: %q at %d must follow the tunnel accept (%d) and precede the LAN accepts (%d):\n%s", hook, drop, at, tunnel, lan, joined)
			}
		}
	}

	bare := newIPTablesModel()
	bare.run(iptablesApplyPlan(iptChainName, ipt6ChainName, lockRules([]string{"203.0.113.5"}, "wg-test", false)), false)
	if strings.Contains(strings.Join(bare.liveChain("PANGEAVPN_KS"), "\n"), "--dport 53 -j DROP") {
		t.Fatal("resolver drops emitted with allowLAN off and no split permits, where only the tunnel is reachable anyway")
	}
}

var iptResolverDrops = []string{
	"-p udp --dport 53 -j DROP",
	"-p udp --dport 853 -j DROP",
	"-p tcp --dport 53 -j DROP",
	"-p tcp --dport 853 -j DROP",
}

var iptPortMappingDrops = []string{
	"-d " + strings.Join(LANAllowPrefixes, ",") + " -m mark --mark 0x80000/0xff0000 -p udp --dport 1900 -j DROP",
	"-d " + strings.Join(LANAllowPrefixes, ",") + " -m mark --mark 0x80000/0xff0000 -p udp --dport 5351 -j DROP",
	"-d " + strings.Join(LANAllowPrefixes, ",") + " -m mark --mark 0x80000/0xff0000 -p tcp -j DROP",
}

func splitIPTablesModel(r ksRules) *iptablesModel {
	model := newIPTablesModel()
	model.run(iptablesApplyPlan(iptChainName, ipt6ChainName, r), false)
	model.runHook(iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, r), "FORWARD", false)
	return model
}

// The whole OUTPUT chain, in order: drops once after the tunnel, then the mark,
// the LAN, the excluded ranges, and DROP last.
func TestIPTablesApplyPlan_SplitOutputOrder(t *testing.T) {
	cases := map[string]struct {
		tunnel   string
		allowLAN bool
	}{
		"tunnel":             {"wg-test", false},
		"no tunnel":          {"", false},
		"tunnel + allow LAN": {"wg-test", true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			model := splitIPTablesModel(splitRules([]string{"203.0.113.5"}, tc.tunnel, tc.allowLAN, splitBoth))
			want := []string{
				"-o lo -j ACCEPT",
				"-p udp --sport 68 --dport 67 -d 255.255.255.255 -j ACCEPT",
				"-o tailscale0 -d 100.64.0.0/10,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16 -j ACCEPT",
				"-o tailscale0 -j DROP",
				"-d 203.0.113.5 -j ACCEPT",
			}
			if tc.tunnel != "" {
				want = append(want, "-o "+tc.tunnel+" -j ACCEPT")
			}
			want = append(want, iptResolverDrops...)
			want = append(want, iptPortMappingDrops...)
			want = append(want, "-m mark --mark 0x100ca6c -j ACCEPT")
			if tc.allowLAN {
				for _, cidr := range LANAllowPrefixes {
					want = append(want, "-d "+cidr+" -j ACCEPT")
				}
			}
			for _, cidr := range splitBoth.CIDRs {
				want = append(want, "-d "+cidr+" -j ACCEPT")
			}
			want = append(want, "-j DROP")

			got := model.liveChain("PANGEAVPN_KS")
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("OUTPUT chain:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			v6 := strings.Join(model.chains[model.v6Live()], "\n")
			if strings.Contains(v6, "mark") || strings.Contains(v6, "198.51.100.0/24") {
				t.Fatalf("IPv6 chain carries split permits; bypass is IPv4 only:\n%s", v6)
			}
		})
	}
}

// Forward: drops after the tunnel, then each excluded range both ways (routed
// guests' replies only match by source, and only as replies), DROP last, never the mark.
func TestIPTablesForwardPlan_SplitOrderAndReplies(t *testing.T) {
	for _, tunnel := range []string{"wg-test", ""} {
		r := splitRules([]string{"203.0.113.5"}, tunnel, false, splitBoth)
		model := splitIPTablesModel(r)
		want := append([]string{"-m physdev --physdev-is-bridged -j ACCEPT"}, iptTailnetRules...)
		if tunnel != "" {
			want = append(want, "-o "+tunnel+" -j ACCEPT", "-i "+tunnel+" -j ACCEPT")
		}
		want = append(want, iptResolverDrops...)
		for _, cidr := range splitBoth.CIDRs {
			want = append(want, "-d "+cidr+" -j ACCEPT", "-s "+cidr+" -m conntrack --ctdir REPLY -j ACCEPT")
		}
		want = append(want, "-j DROP")
		for _, cmd := range iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, r) {
			joined := strings.Join(cmd.Args, " ")
			if strings.Contains(joined, " -s ") && !strings.Contains(joined, "--ctdir REPLY") {
				t.Errorf("tunnel %q: FORWARD accepts by source alone: %s", tunnel, joined)
			}
			// A kernel without xt_conntrack must still arm; guests then just get no replies.
			if strings.Contains(joined, "--ctdir") && !cmd.BestEffort {
				t.Errorf("tunnel %q: reply accept is mandatory, so a host without conntrack could not arm: %s", tunnel, joined)
			}
		}

		got := model.liveHookChain("FORWARD", "iptables")
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Fatalf("tunnel %q FORWARD chain:\n%s\n\nwant:\n%s", tunnel, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		if v6 := strings.Join(model.liveHookChain("FORWARD", "ip6tables"), "\n"); strings.Contains(v6, "198.51.100.0/24") {
			t.Fatalf("IPv6 forward chain carries an IPv4 range:\n%s", v6)
		}
	}
}

// Egress alone reopens OUTPUT for the marked sockets, so the drops return there;
// guests never carry the mark, so FORWARD stays as it was.
func TestIPTablesPlans_EgressOnly(t *testing.T) {
	model := splitIPTablesModel(splitRules([]string{"203.0.113.5"}, "wg-test", false, splitPermits{Egress: true}))
	output := strings.Join(model.liveChain("PANGEAVPN_KS"), "\n")
	drop := strings.Index(output, "-p tcp --dport 853 -j DROP")
	mark := strings.Index(output, "-m mark --mark 0x100ca6c -j ACCEPT")
	if drop < 0 || mark < 0 || mark < drop {
		t.Fatalf("OUTPUT chain must drop resolvers before accepting the mark:\n%s", output)
	}
	forward := strings.Join(model.liveHookChain("FORWARD", "iptables"), "\n")
	if strings.Contains(forward, "--dport") || strings.Contains(forward, "mark") {
		t.Fatalf("FORWARD chain changed for egress alone:\n%s", forward)
	}

	ranges := splitIPTablesModel(splitRules([]string{"203.0.113.5"}, "wg-test", false, splitPermits{CIDRs: []string{"198.51.100.0/24"}}))
	if strings.Contains(strings.Join(ranges.liveChain("PANGEAVPN_KS"), "\n"), splitEgressMark) {
		t.Fatal("mark accepted without the egress permit")
	}
}

func TestIPTablesPlans_RevalidateSplitCIDRs(t *testing.T) {
	split := splitPermits{CIDRs: append([]string{"198.51.100.0/24"}, hostileSplitCIDRs...)}
	r := splitRules(nil, "wg-test", false, split)
	plans := append(iptablesApplyPlan(iptChainName, ipt6ChainName, r), iptablesForwardPlan(iptFwdChainName, ipt6FwdChainName, r)...)
	saw := false
	for _, cmd := range plans {
		joined := strings.Join(cmd.Args, " ")
		for _, bad := range hostileSplitCIDRs {
			if bad != "" && strings.Contains(joined, bad) {
				t.Errorf("invalid range %q reached %s %s", bad, cmd.Binary, joined)
			}
		}
		saw = saw || strings.Contains(joined, "-d 198.51.100.0/24")
	}
	if !saw {
		t.Fatal("valid range lost alongside the invalid ones")
	}
}

// Taking the split permits away again must leave a chain with no trace of them.
func TestIPTablesApplyPlan_SplitPermitsCanBeWithdrawn(t *testing.T) {
	model := splitIPTablesModel(splitRules([]string{"203.0.113.5"}, "wg-test", false, splitBoth))
	model.run(iptablesApplyPlan(
		iptablesStagingChain(model.v4Live()),
		iptables6StagingChain(model.v6Live()),
		lockRules([]string{"203.0.113.5"}, "wg-test", false),
	), true)
	output := strings.Join(model.liveChain("PANGEAVPN_KS"), "\n")
	for _, gone := range []string{"mark", "198.51.100.0/24", "--dport 53"} {
		if strings.Contains(output, gone) {
			t.Fatalf("%q survived withdrawing the split permits:\n%s", gone, output)
		}
	}
}

// Whole means both families and both hooks, with ours the first word in each, and the rules there as
// they were loaded: a rule slipped into one of our chains opens the lock as well.
func TestIPTablesLockRulesShowEveryChange(t *testing.T) {
	listed := map[string]string{
		"iptables": "-P INPUT ACCEPT\n-P FORWARD DROP\n-P OUTPUT ACCEPT\n-N DOCKER-USER\n-N PANGEAVPN_KS\n-N PANGEAVPN_KS_FWD_B\n" +
			"-A FORWARD -j PANGEAVPN_KS_FWD_B\n-A FORWARD -j DOCKER-USER\n-A OUTPUT -j PANGEAVPN_KS\n-A OUTPUT -j ts-output\n" +
			"-A PANGEAVPN_KS -o lo -j ACCEPT\n-A PANGEAVPN_KS -d 203.0.113.5/32 -j ACCEPT\n-A PANGEAVPN_KS -j DROP\n-A PANGEAVPN_KS_FWD_B -j DROP\n",
		"ip6tables": "-P INPUT ACCEPT\n-P FORWARD ACCEPT\n-P OUTPUT ACCEPT\n-N PANGEAVPN_KS6\n-N PANGEAVPN_KS6_FWD\n" +
			"-A FORWARD -j PANGEAVPN_KS6_FWD\n-A OUTPUT -j PANGEAVPN_KS6\n" +
			"-A PANGEAVPN_KS6 -o lo -j ACCEPT\n-A PANGEAVPN_KS6 -j DROP\n-A PANGEAVPN_KS6_FWD -j DROP\n",
	}
	prev := readIPTables
	t.Cleanup(func() { readIPTables = prev })
	// Where another program put something into the table that iptables can't show, it lists single chains only.
	for _, whole := range []bool{true, false} {
		list := func(tables map[string]string) (string, bool) {
			readIPTables = func(_ context.Context, binary string, args ...string) (string, error) {
				if args = stripWait(args); len(args) == 1 {
					if !whole {
						return "", errors.New("table `filter' is incompatible, use 'nft' tool")
					}
					return tables[binary], nil
				}
				var out strings.Builder
				for line := range strings.Lines(tables[binary]) {
					if f := strings.Fields(line); f[1] == args[1] {
						out.WriteString(line)
					}
				}
				if out.Len() == 0 {
					return "", errors.New("no chain by that name")
				}
				return out.String(), nil
			}
			return iptablesLockRules(context.Background())
		}
		loaded, ok := list(listed)
		if !ok || loaded == "" {
			t.Fatalf("a whole lock is not recognised (listed whole: %v)", whole)
		}
		// What others do behind our jump, or in chains of theirs, is none of our business.
		others := maps.Clone(listed)
		others["iptables"] = strings.Replace(others["iptables"], "-A OUTPUT -j ts-output\n", "", 1) + "-A DOCKER-USER -j RETURN\n"
		others["ip6tables"] = "# Warning: iptables-legacy tables present, use iptables-legacy to see them\n" + others["ip6tables"]
		if now, ok := list(others); !ok || now != loaded {
			t.Errorf("another program's rules count as ours (listed whole: %v):\n%s\nloaded:\n%s", whole, now, loaded)
		}
		for name, change := range map[string]struct{ binary, from, to string }{
			"no IPv6 half":                           {"ip6tables", "-A OUTPUT -j PANGEAVPN_KS6\n", ""},
			"no IPv6 for guests":                     {"ip6tables", "-A FORWARD -j PANGEAVPN_KS6_FWD\n", ""},
			"Docker ahead for guests":                {"iptables", "-A FORWARD -j PANGEAVPN", "-A FORWARD -i docker0 ! -o docker0 -j ACCEPT\n-A FORWARD -j PANGEAVPN"},
			"another chain ahead":                    {"iptables", "-A FORWARD -j PANGEAVPN", "-A FORWARD -j ts-forward\n-A FORWARD -j PANGEAVPN"},
			"ours, for some packets only":            {"iptables", "-A OUTPUT -j PANGEAVPN_KS\n", "-A OUTPUT -p tcp -j PANGEAVPN_KS\n"},
			"a chain that no longer ends there":      {"iptables", "-A PANGEAVPN_KS -j DROP\n", ""},
			"an emptied chain":                       {"ip6tables", "-A PANGEAVPN_KS6 -o lo -j ACCEPT\n-A PANGEAVPN_KS6 -j DROP\n", ""},
			"an ACCEPT slipped in first":             {"iptables", "-A PANGEAVPN_KS -o lo", "-A PANGEAVPN_KS -j ACCEPT\n-A PANGEAVPN_KS -o lo"},
			"an ACCEPT slipped in ahead of the drop": {"iptables", "-A PANGEAVPN_KS -j DROP", "-A PANGEAVPN_KS -p udp -j ACCEPT\n-A PANGEAVPN_KS -j DROP"},
			"the same for guests":                    {"iptables", "-A PANGEAVPN_KS_FWD_B -j DROP", "-A PANGEAVPN_KS_FWD_B -j ACCEPT\n-A PANGEAVPN_KS_FWD_B -j DROP"},
			"the same for IPv6":                      {"ip6tables", "-A PANGEAVPN_KS6 -j DROP", "-A PANGEAVPN_KS6 -j RETURN\n-A PANGEAVPN_KS6 -j DROP"},
			"a permit widened":                       {"iptables", "203.0.113.5/32", "203.0.113.0/24"},
			"a permit taken away":                    {"iptables", "-A PANGEAVPN_KS -d 203.0.113.5/32 -j ACCEPT\n", ""},
		} {
			tables := maps.Clone(listed)
			tables[change.binary] = strings.Replace(tables[change.binary], change.from, change.to, 1)
			if tables[change.binary] == listed[change.binary] {
				t.Fatalf("%s: changes nothing", name)
			}
			if now, ok := list(tables); ok && now == loaded {
				t.Errorf("goes unnoticed (listed whole: %v): %s", whole, name)
			}
		}
	}
}

func withoutIPTablesRestore(t *testing.T) {
	t.Helper()
	prev := hasIPTablesRestore
	t.Cleanup(func() { hasIPTablesRestore = prev })
	hasIPTablesRestore = func(string) bool { return false }
}

// list prints the model the way iptables -S does, a rule for each address.
func (m *iptablesModel) list(binary string) string {
	var b strings.Builder
	v6 := binary == "ip6tables"
	for chain := range m.chains {
		if isV6Chain(chain) == v6 {
			fmt.Fprintf(&b, "-N %s\n", chain)
		}
	}
	for _, hook := range []string{"OUTPUT", "FORWARD"} {
		for _, jump := range *m.jumps(hook) {
			if isV6Chain(jump) == v6 {
				fmt.Fprintf(&b, "-A %s -j %s\n", hook, jump)
			}
		}
	}
	for chain, rules := range m.chains {
		for _, rule := range rules {
			if isV6Chain(chain) != v6 {
				continue
			}
			before, after, _ := strings.Cut(rule, "-d ")
			list, after, _ := strings.Cut(after, " ")
			for addr := range strings.SplitSeq(list, ",") {
				if addr == "" {
					fmt.Fprintf(&b, "-A %s %s\n", chain, rule)
				} else {
					fmt.Fprintf(&b, "-A %s %s-d %s %s\n", chain, before, addr, after)
				}
			}
		}
	}
	return b.String()
}

// modelIPTables has the lock's calls of iptables and iptables-restore end up in a model, which counts them.
func modelIPTables(t *testing.T) (m *iptablesModel, commands, restores *int) {
	t.Helper()
	m, commands, restores = newIPTablesModel(), new(int), new(int)
	prevRun, prevRead, prevRestore, prevHas := runIPTablesCommand, readIPTables, runIPTablesRestore, hasIPTablesRestore
	t.Cleanup(func() {
		runIPTablesCommand, readIPTables, runIPTablesRestore, hasIPTablesRestore = prevRun, prevRead, prevRestore, prevHas
	})
	absent := exitCodeError(t, 1)
	hasIPTablesRestore = func(string) bool { return true }
	readIPTables = func(_ context.Context, binary string, _ ...string) (string, error) { return m.list(binary), nil }
	runIPTablesRestore = func(_ context.Context, _, script string) error {
		*restores++
		for line := range strings.Lines(script) {
			m.apply(strings.Fields(line))
		}
		return nil
	}
	runIPTablesCommand = func(_ context.Context, _ string, args ...string) error {
		switch args = stripWait(args); args[0] {
		case "-S":
			if _, there := m.chains[args[1]]; !there {
				return absent
			}
		case "-C":
			rules, own := m.chains[args[1]]
			if own && (len(rules) == 0 || rules[len(rules)-1] != "-j DROP") || !own && !slices.Contains(*m.jumps(args[1]), args[3]) {
				return absent
			}
		default:
			*commands++
			m.apply(args)
		}
		return nil
	}
	return m, commands, restores
}

// Whatever a crash, an older version or another program has left, one script per family has to bring
// it to the same rules as the commands do, name nothing that isn't there, and be one transaction.
func TestIPTablesRestoreDoesWhatTheCommandsDo(t *testing.T) {
	for name, before := range map[string]iptablesModel{
		"nothing":              {},
		"a lock":               {chains: map[string][]string{iptChainName: {"-j DROP"}, ipt6ChainName: {"-j DROP"}, iptFwdChainName: {"-j DROP"}, ipt6FwdChainName: {"-j DROP"}}, outputJumps: []string{iptChainName, ipt6ChainName}, forwardJumps: []string{iptFwdChainName, ipt6FwdChainName}},
		"under the other name": {chains: map[string][]string{iptChainNameAlt: {"-j DROP"}, ipt6ChainNameAlt: {"-j DROP"}}, outputJumps: []string{iptChainNameAlt, ipt6ChainNameAlt}},
		"a load cut short":     {chains: map[string][]string{iptChainName: {"-j DROP"}, iptChainNameAlt: {"-j ACCEPT", "-j DROP"}}, outputJumps: []string{iptChainNameAlt, iptChainName}},
		"chains never hooked":  {chains: map[string][]string{iptChainName: {"-j ACCEPT"}, ipt6FwdChainNameAlt: nil}},
		"a jump twice":         {chains: map[string][]string{iptChainName: {"-j DROP"}}, outputJumps: []string{iptChainName, "ts-output", iptChainName}},
		"chains emptied":       {chains: map[string][]string{iptChainName: nil, ipt6ChainName: nil}, outputJumps: []string{iptChainName, ipt6ChainName}},
	} {
		for _, state := range lockStates {
			load := func(singly bool) *iptablesModel {
				m, commands, restores := modelIPTables(t)
				if m.outputJumps, m.forwardJumps = slices.Clone(before.outputJumps), slices.Clone(before.forwardJumps); before.chains != nil {
					m.chains = maps.Clone(before.chains)
				}
				if singly {
					withoutIPTablesRestore(t)
				}
				if err := applyIPTablesRules(context.Background(), state.rules); err != nil {
					t.Fatalf("%s, %s: %v", name, state.name, err)
				}
				if (*commands == 0) == singly || (*restores == 2) == singly {
					t.Fatalf("%s, %s: %d commands and %d scripts", name, state.name, *commands, *restores)
				}
				return m
			}
			one, all := load(true), load(false)
			for _, hook := range []string{"OUTPUT", "FORWARD"} {
				for _, binary := range []string{"iptables", "ip6tables"} {
					if want, got := one.liveHookChain(hook, binary), all.liveHookChain(hook, binary); len(got) == 0 || !slices.Equal(got, want) {
						t.Errorf("%s, %s: %s of %s is\n%q, by commands\n%q", name, state.name, hook, binary, got, want)
					}
				}
			}
			others := slices.DeleteFunc(slices.Concat(all.outputJumps, all.forwardJumps), func(jump string) bool { return strings.HasPrefix(jump, "PANGEAVPN") })
			if ours := len(all.outputJumps) + len(all.forwardJumps) - len(others); ours != 4 || len(all.chains) != 4 {
				t.Errorf("%s, %s: leaves %d jumps to %d chains: %v %v", name, state.name, ours, len(all.chains), all.outputJumps, all.forwardJumps)
			}
			if name == "a jump twice" && !slices.Equal(others, []string{"ts-output"}) {
				t.Errorf("another program's jump: %v", others)
			}
		}
	}

	plan := iptablesApplyPlan(iptChainNameAlt, ipt6ChainNameAlt, lockRules([]string{"203.0.113.5"}, "wg-test", false))
	table := iptablesTable{}
	table.add("-N PANGEAVPN_KS6\n-A OUTPUT -j PANGEAVPN_KS6\n-A PANGEAVPN_KS6 -j DROP\n")
	script, err := iptablesRestoreScript("ip6tables", plan, table)
	if err != nil {
		t.Fatal(err)
	}
	want := `*filter
:PANGEAVPN_KS6_B - [0:0]
-A PANGEAVPN_KS6_B -o lo -j ACCEPT
-A PANGEAVPN_KS6_B -o tailscale0 -d fd7a:115c:a1e0::/48 -j ACCEPT
-A PANGEAVPN_KS6_B -j DROP
-I OUTPUT 1 -j PANGEAVPN_KS6_B
-D OUTPUT -j PANGEAVPN_KS6
-F PANGEAVPN_KS6
-X PANGEAVPN_KS6
COMMIT
`
	if script != want {
		t.Errorf("script:\n%s\nwant:\n%s", script, want)
	}
}

// A restore program that refuses, or that says it has loaded the rules and has not, must not cost the lock.
func TestIPTablesRestoreFallsBackToCommands(t *testing.T) {
	rules := lockRules([]string{"203.0.113.5"}, "wg-test", true)
	for name, restore := range map[string]func(m *iptablesModel) func(context.Context, string, string) error{
		"refuses": func(*iptablesModel) func(context.Context, string, string) error {
			return func(context.Context, string, string) error {
				return errors.New("line 5 failed: No such file or directory")
			}
		},
		"refuses IPv4 only": func(m *iptablesModel) func(context.Context, string, string) error {
			model := runIPTablesRestore
			return func(ctx context.Context, binary, script string) error {
				if binary == "iptables" {
					return errors.New("unknown option \"--physdev-is-bridged\"")
				}
				return model(ctx, binary, script)
			}
		},
		"does nothing": func(*iptablesModel) func(context.Context, string, string) error {
			return func(context.Context, string, string) error { return nil }
		},
		"leaves an old permit in the chain": func(m *iptablesModel) func(context.Context, string, string) error {
			model := runIPTablesRestore
			return func(ctx context.Context, binary, script string) error {
				err := model(ctx, binary, script)
				for chain, rules := range m.chains {
					m.chains[chain] = append([]string{"-j ACCEPT"}, rules...)
				}
				return err
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, commands, _ := modelIPTables(t)
			runIPTablesRestore = restore(m)
			for range 2 {
				if err := applyIPTablesRules(context.Background(), rules); err != nil {
					t.Fatal(err)
				}
				want := splitIPTablesModel(rules)
				for _, hook := range []string{"OUTPUT", "FORWARD"} {
					for _, binary := range []string{"iptables", "ip6tables"} {
						if got := m.liveHookChain(hook, binary); !slices.Equal(got, want.liveHookChain(hook, binary)) {
							t.Errorf("%s of %s is %q", hook, binary, got)
						}
					}
				}
			}
			if *commands == 0 {
				t.Error("no command run")
			}
		})
	}
	t.Run("a name that would need quoting", func(t *testing.T) {
		_, commands, restores := modelIPTables(t)
		rules := lockRules(nil, "wg\n-I OUTPUT 1 -j ACCEPT", false)
		if err := applyIPTablesRules(context.Background(), rules); err != nil {
			t.Fatal(err)
		}
		if *commands == 0 || *restores > 1 {
			t.Errorf("%d commands, %d scripts", *commands, *restores)
		}
	})
}

// iptables and iptables-restore can be of two kinds on one host, and then each would miss the other's rules.
func TestHasIPTablesRestoreOnlyOfTheSameKind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no links there")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, multi := range []string{"xtables-nft-multi", "xtables-legacy-multi"} {
		if err := os.WriteFile(filepath.Join(dir, multi), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) {
		_ = os.Remove(filepath.Join(dir, name))
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	link("iptables", "xtables-nft-multi")
	if hasIPTablesRestore("iptables") {
		t.Error("found one that isn't there")
	}
	link("iptables-restore", "xtables-legacy-multi")
	if hasIPTablesRestore("iptables") {
		t.Error("took the legacy one for that of the nft one")
	}
	link("iptables-nft-restore", "xtables-nft-multi")
	link("iptables-restore", "iptables-nft-restore")
	if !hasIPTablesRestore("iptables") {
		t.Error("didn't find its own")
	}
}
