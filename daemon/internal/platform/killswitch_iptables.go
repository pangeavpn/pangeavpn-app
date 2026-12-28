package platform

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// Each family alternates between two chain names so a rebuild can be staged
// under the one that isn't live.
const (
	iptChainName     = "PANGEAVPN_KS"
	iptChainNameAlt  = "PANGEAVPN_KS_B"
	ipt6ChainName    = "PANGEAVPN_KS6"
	ipt6ChainNameAlt = "PANGEAVPN_KS6_B"
)

// The FORWARD hook gets its own pair per family: what the host routes for
// containers and VMs never traverses OUTPUT.
const (
	iptFwdChainName     = "PANGEAVPN_KS_FWD"
	iptFwdChainNameAlt  = "PANGEAVPN_KS_FWD_B"
	ipt6FwdChainName    = "PANGEAVPN_KS6_FWD"
	ipt6FwdChainNameAlt = "PANGEAVPN_KS6_FWD_B"
)

// Wait for the xtables lock rather than failing; a lock failure is otherwise
// indistinguishable from "rule not present".
const iptWaitSeconds = "5"

// BestEffort commands may fail (clearing leftovers, retiring a chain that may
// not exist); everything else aborts the apply.
type iptablesCommand struct {
	Binary     string
	Args       []string
	BestEffort bool
	// TolerateExists survives a create racing a leftover chain a prior -X
	// couldn't remove because a duplicate jump still referenced it.
	TolerateExists bool
	Purpose        string
}

func withWait(args []string) []string {
	return append([]string{"-w", iptWaitSeconds}, args...)
}

func ipt4(purpose string, args ...string) iptablesCommand {
	return iptablesCommand{Binary: "iptables", Args: withWait(args), Purpose: purpose}
}

func ipt4Optional(args ...string) iptablesCommand {
	return iptablesCommand{Binary: "iptables", Args: withWait(args), BestEffort: true}
}

func ipt6(purpose string, args ...string) iptablesCommand {
	return iptablesCommand{Binary: "ip6tables", Args: withWait(args), Purpose: purpose}
}

func ipt6Optional(args ...string) iptablesCommand {
	return iptablesCommand{Binary: "ip6tables", Args: withWait(args), BestEffort: true}
}

func ipt4Create(purpose string, args ...string) iptablesCommand {
	return iptablesCommand{Binary: "iptables", Args: withWait(args), Purpose: purpose, TolerateExists: true}
}

func ipt6Create(purpose string, args ...string) iptablesCommand {
	return iptablesCommand{Binary: "ip6tables", Args: withWait(args), Purpose: purpose, TolerateExists: true}
}

func iptablesStagingChain(live string) string {
	if live == iptChainName {
		return iptChainNameAlt
	}
	return iptChainName
}

func iptables6StagingChain(live string) string {
	if live == ipt6ChainName {
		return ipt6ChainNameAlt
	}
	return ipt6ChainName
}

func iptablesForwardStagingChain(live string) string {
	if live == iptFwdChainName {
		return iptFwdChainNameAlt
	}
	return iptFwdChainName
}

func iptables6ForwardStagingChain(live string) string {
	if live == ipt6FwdChainName {
		return ipt6FwdChainNameAlt
	}
	return ipt6FwdChainName
}

// iptablesApplyPlan never leaves OUTPUT unfiltered: it builds the replacement
// under an unreferenced name, hooking it up only after its terminal DROP.
func iptablesApplyPlan(staging, staging6 string, r ksRules) []iptablesCommand {
	plan := make([]iptablesCommand, 0, 32)
	cidrs := renderableSplitCIDRs(r.Split.CIDRs)

	// IPv6 rebuilds first so a v6 failure aborts before v4 permits move.
	plan = append(plan,
		ipt6Optional("-D", "OUTPUT", "-j", staging6),
		ipt6Optional("-F", staging6),
		ipt6Optional("-X", staging6),
		ipt6Create("create IPv6 chain", "-N", staging6),
		ipt6("allow IPv6 loopback", "-A", staging6, "-o", "lo", "-j", "ACCEPT"),
		iptables6Tailnet(staging6),
		ipt6("add IPv6 drop rule", "-A", staging6, "-j", "DROP"),
		ipt6("insert IPv6 jump", "-I", "OUTPUT", "1", "-j", staging6),
	)
	for _, stale := range []string{ipt6ChainName, ipt6ChainNameAlt} {
		if stale == staging6 {
			continue
		}
		plan = append(plan,
			ipt6Optional("-D", "OUTPUT", "-j", stale),
			ipt6Optional("-F", stale),
			ipt6Optional("-X", stale),
		)
	}

	plan = append(plan,
		ipt4Optional("-D", "OUTPUT", "-j", staging),
		ipt4Optional("-F", staging),
		ipt4Optional("-X", staging),
		ipt4Create("create chain", "-N", staging),
		ipt4("allow loopback", "-A", staging, "-o", "lo", "-j", "ACCEPT"),
		// Scoped to broadcast so it can't be used to reach an arbitrary remote
		// host on udp/67.
		ipt4("allow DHCP", "-A", staging, "-p", "udp", "--sport", "68", "--dport", "67", "-d", "255.255.255.255", "-j", "ACCEPT"),
	)

	// Ahead of the endpoint and resolver rules, as in writeNFTTailscale.
	plan = append(plan, iptablesTailnet(staging)...)

	for _, ip := range r.EndpointIPs {
		if strings.Contains(ip, ":") {
			continue // v6 endpoints unsupported; the v6 chain blocks all.
		}
		plan = append(plan, ipt4("allow endpoint "+ip, "-A", staging, "-d", ip, "-j", "ACCEPT"))
	}

	if r.Tunnel != "" {
		plan = append(plan, ipt4("allow tunnel interface", "-A", staging, "-o", r.Tunnel, "-j", "ACCEPT"))
	}

	daemonIPs := renderableDaemonIPs(r.Split.DaemonIPs, true)
	if r.AllowLAN || len(cidrs) > 0 || r.Split.Egress || len(daemonIPs) > 0 {
		plan = append(plan, iptablesResolverDrops(staging)...)
	}
	if r.AllowLAN || len(cidrs) > 0 {
		plan = append(plan, iptablesPortMappingDrops(staging)...)
	}
	if r.Split.Egress {
		plan = append(plan, ipt4("allow split egress", "-A", staging, "-m", "mark", "--mark", splitEgressMark, "-j", "ACCEPT"))
	}
	for _, ip := range daemonIPs {
		plan = append(plan, ipt4("allow daemon egress "+ip, "-A", staging, "-d", ip, "-m", "mark", "--mark", splitEgressMark, "-j", "ACCEPT"))
	}
	if r.AllowLAN {
		for _, cidr := range LANAllowPrefixes {
			plan = append(plan, ipt4("allow LAN "+cidr, "-A", staging, "-d", cidr, "-j", "ACCEPT"))
		}
	}
	for _, cidr := range cidrs {
		plan = append(plan, ipt4("allow split CIDR "+cidr, "-A", staging, "-d", cidr, "-j", "ACCEPT"))
	}

	// Complete from here; only now is it reachable.
	plan = append(plan,
		ipt4("add drop rule", "-A", staging, "-j", "DROP"),
		ipt4("insert jump", "-I", "OUTPUT", "1", "-j", staging),
	)

	for _, stale := range []string{iptChainName, iptChainNameAlt} {
		if stale == staging {
			continue
		}
		plan = append(plan,
			ipt4Optional("-D", "OUTPUT", "-j", stale),
			ipt4Optional("-F", stale),
			ipt4Optional("-X", stale),
		)
	}

	return plan
}

func iptablesRemovePlan() []iptablesCommand {
	plan := make([]iptablesCommand, 0, 24)
	for _, chain := range []string{iptChainName, iptChainNameAlt} {
		plan = append(plan,
			ipt4Optional("-D", "OUTPUT", "-j", chain),
			ipt4Optional("-F", chain),
			ipt4Optional("-X", chain),
		)
	}
	for _, chain := range []string{ipt6ChainName, ipt6ChainNameAlt} {
		plan = append(plan,
			ipt6Optional("-D", "OUTPUT", "-j", chain),
			ipt6Optional("-F", chain),
			ipt6Optional("-X", chain),
		)
	}
	for _, chain := range []string{iptFwdChainName, iptFwdChainNameAlt} {
		plan = append(plan,
			ipt4Optional("-D", "FORWARD", "-j", chain),
			ipt4Optional("-F", chain),
			ipt4Optional("-X", chain),
		)
	}
	for _, chain := range []string{ipt6FwdChainName, ipt6FwdChainNameAlt} {
		plan = append(plan,
			ipt6Optional("-D", "FORWARD", "-j", chain),
			ipt6Optional("-F", chain),
			ipt6Optional("-X", chain),
		)
	}
	return plan
}

// A chain is live only if the hook's jump exists AND it still ends in DROP.
func iptablesLiveChainProbe(hook, chain string) (jump []string, terminal []string) {
	return withWait([]string{"-C", hook, "-j", chain}),
		withWait([]string{"-C", chain, "-j", "DROP"})
}

// Execution lives here rather than killswitch_linux.go so it stays testable
// without a Linux machine — there is no Linux CI job.

var runIPTablesCommand = func(ctx context.Context, binary string, args ...string) error {
	cmd := exec.CommandContext(ctx, binary, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w (%s)", binary, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

var readIPTables = func(ctx context.Context, binary string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, binary, args...).Output()
	if exitErr := (*exec.ExitError)(nil); errors.As(err, &exitErr) {
		err = fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(exitErr.Stderr)))
	}
	return string(out), err
}

// iptablesUnanswered: iptables works here, but got no further than to wait while another program held
// the lock that the older kind takes ("Another app is currently holding the xtables lock"), or was
// killed over it.
func iptablesUnanswered(err error) bool {
	var exitErr *exec.ExitError
	return errors.As(err, &exitErr) && (exitErr.ExitCode() < 0 || strings.Contains(err.Error(), "xtables lock"))
}

// iptablesLockLive: the lock is in force for this host's own traffic, if perhaps not a whole one.
// With an error nobody knows, which callers must not read as "no lock".
func iptablesLockLive(ctx context.Context) (bool, error) {
	table, err := listIPTables(ctx, "iptables")
	if errors.Is(err, exec.ErrNotFound) {
		return false, nil
	}
	return slices.ContainsFunc([]string{iptChainName, iptChainNameAlt}, func(chain string) bool {
		return slices.Contains(table["OUTPUT"], "-j "+chain) && slices.Contains(table[chain], "-j DROP")
	}), err
}

// iptablesLockFound: a chain of ours is in use at any hook, or iptables is there and can't say. What a
// failed load leaves can be taken away only where neither was so before it.
func iptablesLockFound(ctx context.Context) bool {
	for _, binary := range []string{"iptables", "ip6tables"} {
		table, err := listIPTables(ctx, binary)
		if err != nil && !errors.Is(err, exec.ErrNotFound) {
			return true
		}
		for _, half := range iptablesHalves {
			if half.binary == binary && (slices.Contains(table[half.hook], "-j "+half.chain) || slices.Contains(table[half.hook], "-j "+half.alternate)) {
				return true
			}
		}
	}
	return false
}

// iptablesHalves are the places where the lock is hooked up, each with the two names its chain goes by.
var iptablesHalves = []struct{ binary, hook, chain, alternate string }{
	{"iptables", "OUTPUT", iptChainName, iptChainNameAlt},
	{"iptables", "FORWARD", iptFwdChainName, iptFwdChainNameAlt},
	{"ip6tables", "OUTPUT", ipt6ChainName, ipt6ChainNameAlt},
	{"ip6tables", "FORWARD", ipt6FwdChainName, ipt6FwdChainNameAlt},
}

// iptablesLockRules lists the lock as iptables prints it, for comparing with what the same program
// printed right after the load: no two versions, nor the legacy and the nft one, print a rule alike.
// whole: in both families and at both hooks every packet meets our chain ahead of any other rule, and
// none gets past its last one. Docker, libvirt and Tailscale put theirs first when they start, and
// what those accept never reaches ours.
func iptablesLockRules(ctx context.Context) (rules string, whole bool) {
	tables, err := listBothIPTables(ctx)
	if err != nil {
		return "", false
	}
	var b strings.Builder
	for _, half := range iptablesHalves {
		table := tables[half.binary]
		if len(table[half.hook]) == 0 {
			return "", false
		}
		jump := table[half.hook][0]
		chain := strings.TrimPrefix(jump, "-j ")
		if jump == chain || (chain != half.chain && chain != half.alternate) {
			return "", false
		}
		if len(table[chain]) == 0 || table[chain][len(table[chain])-1] != "-j DROP" {
			return "", false
		}
		fmt.Fprintf(&b, "%s %s %s\n%s\n", half.binary, half.hook, chain, strings.Join(table[chain], "\n"))
	}
	return b.String(), true
}

// iptablesTable is a family's filter table: every chain there is, with its rules in order.
type iptablesTable map[string][]string

// listBothIPTables reads the filter tables of both families, by the program each belongs to.
func listBothIPTables(ctx context.Context) (map[string]iptablesTable, error) {
	tables := map[string]iptablesTable{}
	for _, binary := range []string{"iptables", "ip6tables"} {
		table, err := listIPTables(ctx, binary)
		if err != nil {
			return nil, fmt.Errorf("list the rules of %s: %w", binary, err)
		}
		tables[binary] = table
	}
	return tables, nil
}

// listIPTables reads a family's filter table in one look, or else, when another program has put
// something into it that iptables can't show, only our two hooks and the chains of ours they lead to.
func listIPTables(ctx context.Context, binary string) (iptablesTable, error) {
	table := iptablesTable{}
	rules, err := readIPTables(ctx, binary, withWait([]string{"-S"})...)
	if err == nil {
		table.add(rules)
		return table, nil
	}
	if errors.Is(err, exec.ErrNotFound) || iptablesUnanswered(err) {
		return nil, err // nor would it say more about a part of it
	}
	for _, half := range iptablesHalves {
		if half.binary != binary {
			continue
		}
		rules, err := readIPTables(ctx, binary, withWait([]string{"-S", half.hook})...)
		if err != nil {
			return nil, err
		}
		table.add(rules)
		for _, chain := range []string{half.chain, half.alternate} {
			if !slices.Contains(table[half.hook], "-j "+chain) {
				continue
			}
			table.add("-N " + chain) // it is there, if perhaps not to be shown
			if rules, err := readIPTables(ctx, binary, withWait([]string{"-S", chain})...); err == nil {
				table.add(rules)
			}
		}
	}
	return table, nil
}

func (t iptablesTable) add(rules string) {
	for line := range strings.Lines(rules) {
		verb, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch chain, rule, _ := strings.Cut(rest, " "); verb {
		case "-N":
			if _, known := t[chain]; !known {
				t[chain] = nil
			}
		case "-A":
			t[chain] = append(t[chain], rule)
		}
	}
}

// applyIPTablesRules puts the rules in force at one stroke where it can, and else command by command:
// where iptables-restore is missing, or refuses because the kernel lacks one of the matches the lock
// can do without.
func applyIPTablesRules(ctx context.Context, r ksRules) error {
	if hasIPTablesRestore("iptables") && hasIPTablesRestore("ip6tables") {
		tables, err := listBothIPTables(ctx)
		if err == nil {
			err = restoreIPTablesRules(ctx, r, tables)
		} else if iptablesUnanswered(err) {
			return err // the commands would wait in vain as well
		}
		if err == nil || ctx.Err() != nil {
			return err
		}
		KillSwitchInfo("kill switch: iptables didn't take the rules in one piece, so they are loaded one by one: %v", err)
	}
	return applyIPTablesRulesSingly(ctx, r)
}

// hasIPTablesRestore: there is a restore program, and it is the same as iptables under another name. The
// legacy one and the one on top of nftables each keep rules that the other neither sees nor removes,
// and a host can have both.
var hasIPTablesRestore = func(binary string) bool {
	var files [2]string
	for i, name := range []string{binary, binary + "-restore"} {
		path, err := exec.LookPath(name)
		if err != nil {
			return false
		}
		if files[i], err = filepath.EvalSymlinks(path); err != nil {
			return false
		}
	}
	return files[0] == files[1]
}

var runIPTablesRestore = func(ctx context.Context, binary, script string) error {
	cmd := exec.CommandContext(ctx, binary+"-restore", "-w", iptWaitSeconds, "--noflush")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s-restore: %w (%s)", binary, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// restoreIPTablesRules has the kernel swap each family's rules in one transaction, so that a failure
// leaves either family with the old lock or the new one. tables is what both hold now.
func restoreIPTablesRules(ctx context.Context, r ksRules, tables map[string]iptablesTable) error {
	staging := make([]string, len(iptablesHalves))
	for i, half := range iptablesHalves {
		staging[i] = half.chain
		if slices.Contains(tables[half.binary][half.hook], "-j "+half.chain) {
			staging[i] = half.alternate
		}
	}
	plan := slices.Concat(iptablesApplyPlan(staging[0], staging[2], r), iptablesForwardPlan(staging[1], staging[3], r))
	for _, binary := range []string{"ip6tables", "iptables"} { // as in the plan: IPv4 permits move last
		script, err := iptablesRestoreScript(binary, plan, tables[binary])
		if err != nil {
			return err
		}
		if err := runIPTablesRestore(ctx, binary, script); err != nil {
			return err
		}
	}
	// Its word is not enough: a chain that wasn't emptied first would keep the old permits.
	tables, err := listBothIPTables(ctx)
	if err != nil {
		return err
	}
	for i, half := range iptablesHalves {
		table := tables[half.binary]
		rules := table[staging[i]]
		if want := iptablesRuleCount(plan, staging[i]); len(rules) != want || rules[want-1] != "-j DROP" || !slices.Contains(table[half.hook], "-j "+staging[i]) {
			return fmt.Errorf("%s-restore left %d rules in %s where %d were loaded", half.binary, len(rules), staging[i], want)
		}
	}
	return nil
}

// iptablesRestoreScript is one family's part of a plan as a transaction for iptables-restore. table is
// what the family holds now: what is best effort as a command would have the whole script refused.
func iptablesRestoreScript(binary string, plan []iptablesCommand, table iptablesTable) (string, error) {
	created := map[string]bool{}
	var chains, rules strings.Builder
	for _, cmd := range plan {
		if cmd.Binary == binary && stripIPTablesWait(cmd.Args)[0] == "-N" {
			chain := stripIPTablesWait(cmd.Args)[1]
			created[chain] = true
			fmt.Fprintf(&chains, ":%s - [0:0]\n", chain) // empties a leftover of that name
		}
	}
	for _, cmd := range plan {
		if cmd.Binary != binary {
			continue
		}
		args, times := stripIPTablesWait(cmd.Args), 1
		switch args[0] {
		case "-N":
			continue
		case "-D":
			times = 0
			for _, rule := range table[args[1]] {
				if rule == strings.Join(args[2:], " ") {
					times++
				}
			}
		case "-F", "-X":
			if _, there := table[args[1]]; !there || created[args[1]] {
				continue
			}
		}
		for _, arg := range args {
			if arg == "" || strings.ContainsAny(arg, " \t\r\n\"'\\") {
				return "", fmt.Errorf("%q can't be written into a script", arg)
			}
		}
		rules.WriteString(strings.Repeat(strings.Join(args, " ")+"\n", times))
	}
	return "*filter\n" + chains.String() + rules.String() + "COMMIT\n", nil
}

// iptablesRuleCount is how many rules a plan makes in chain: iptables splits one with a list of
// addresses into one for each.
func iptablesRuleCount(plan []iptablesCommand, chain string) int {
	count := 0
	for _, cmd := range plan {
		args := stripIPTablesWait(cmd.Args)
		if args[0] != "-A" || args[1] != chain {
			continue
		}
		rules := 1
		for i, arg := range args {
			if arg == "-d" || arg == "-s" {
				rules *= strings.Count(args[i+1], ",") + 1
			}
		}
		count += rules
	}
	return count
}

func stripIPTablesWait(args []string) []string {
	return args[len(withWait(nil)):]
}

// applyIPTablesRulesSingly refuses rather than guesses when the live chain is unknown: guessing "nothing
// installed" while a chain is live would stage into it and tear it down.
func applyIPTablesRulesSingly(ctx context.Context, r ksRules) error {
	live, ok := liveIPTablesChain(ctx, "iptables", "OUTPUT", iptChainName, iptChainNameAlt)
	if !ok {
		return errors.New("cannot determine the live IPv4 kill-switch chain; refusing to rebuild")
	}
	live6, ok := liveIPTablesChain(ctx, "ip6tables", "OUTPUT", ipt6ChainName, ipt6ChainNameAlt)
	if !ok {
		return errors.New("cannot determine the live IPv6 kill-switch chain; refusing to rebuild")
	}
	liveFwd, ok := liveIPTablesChain(ctx, "iptables", "FORWARD", iptFwdChainName, iptFwdChainNameAlt)
	if !ok {
		return errors.New("cannot determine the live IPv4 forward chain; refusing to rebuild")
	}
	liveFwd6, ok := liveIPTablesChain(ctx, "ip6tables", "FORWARD", ipt6FwdChainName, ipt6FwdChainNameAlt)
	if !ok {
		return errors.New("cannot determine the live IPv6 forward chain; refusing to rebuild")
	}

	plan := iptablesApplyPlan(iptablesStagingChain(live), iptables6StagingChain(live6), r)
	plan = append(plan, iptablesForwardPlan(iptablesForwardStagingChain(liveFwd), iptables6ForwardStagingChain(liveFwd6), r)...)
	for _, cmd := range plan {
		err := runIPTablesCommand(ctx, cmd.Binary, cmd.Args...)
		if err == nil || cmd.BestEffort {
			continue
		}
		if cmd.TolerateExists && strings.Contains(strings.ToLower(err.Error()), "exist") {
			continue
		}
		return fmt.Errorf("%s: %w", cmd.Purpose, err)
	}
	return nil
}

// Returns "" when neither chain is live; ok=false when the probes couldn't
// answer, which callers must not read as "absent".
func liveIPTablesChain(ctx context.Context, binary, hook, primary, alternate string) (string, bool) {
	for _, chain := range []string{primary, alternate} {
		exists, ok := iptablesChainExists(ctx, binary, chain)
		if !ok {
			return "", false
		}
		if !exists {
			continue
		}
		jumpArgs, terminalArgs := iptablesLiveChainProbe(hook, chain)

		hooked, ok := probeIPTablesRule(ctx, binary, jumpArgs)
		if !ok {
			return "", false
		}
		if !hooked {
			continue
		}
		complete, ok := probeIPTablesRule(ctx, binary, terminalArgs)
		if !ok {
			return "", false
		}
		if complete {
			return chain, true
		}
	}
	return "", true
}

// A jump probe (-C/-D OUTPUT -j X) against a chain that isn't there exits 2
// on the nf_tables backend, not 1, so the chain is checked before its jump.
func iptablesChainExists(ctx context.Context, binary, chain string) (exists bool, determined bool) {
	return probeIPTablesRule(ctx, binary, withWait([]string{"-S", chain}))
}

// Only exit 1 means "no such rule". Anything else (2 usage, 3/4 resource or
// xtables lock, exec failure) means the question went unanswered.
func probeIPTablesRule(ctx context.Context, binary string, args []string) (present bool, determined bool) {
	err := runIPTablesCommand(ctx, binary, args...)
	if err == nil {
		return true, true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, true
	}
	return false, false
}

// A backend that cannot list OUTPUT cannot be holding rules either — the
// binary is missing, or its family is unavailable (no IPv6, no legacy tables).
func iptablesBackendUsable(ctx context.Context, binary string) bool {
	return runIPTablesCommand(ctx, binary, withWait([]string{"-S", "OUTPUT"})...) == nil
}

// iptablesHolds asks which of our chains a family has, in one look, as a disconnect has only seconds.
// A family that can't be listed whole may have any of them, unless it does not work at all.
func iptablesHolds(ctx context.Context, binary string) (func(chain string) bool, error) {
	rules, err := readIPTables(ctx, binary, withWait([]string{"-S"})...)
	if iptablesUnanswered(err) {
		return func(string) bool { return false }, err
	}
	if err != nil {
		usable := iptablesBackendUsable(ctx, binary)
		return func(string) bool { return usable }, nil
	}
	words := strings.Fields(rules)
	return func(chain string) bool { return slices.Contains(words, chain) }, nil
}

// Both families are swept whichever backend is in use (which is live cannot be trusted
// after a restart); an unusable one is skipped rather than counted as a failure.
func removeIPTablesRules(ctx context.Context) error {
	var failures []string
	holds := map[string]func(chain string) bool{}
	for _, binary := range []string{"iptables", "ip6tables"} {
		var err error
		if holds[binary], err = iptablesHolds(ctx, binary); err != nil {
			failures = append(failures, fmt.Sprintf("%s doesn't say what it holds: %v", binary, err))
		}
	}
	// With no time left every look fails like that of a family that does not work.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("iptables teardown incomplete: %w", err)
	}
	for _, cmd := range iptablesRemovePlan() {
		if !holds[cmd.Binary](cmd.Args[len(cmd.Args)-1]) { // each names its chain last
			continue
		}
		err := runIPTablesCommand(ctx, cmd.Binary, cmd.Args...)
		if err == nil {
			continue
		}
		if gone, determined := iptablesTargetAbsent(ctx, cmd); determined && gone {
			continue
		}
		failures = append(failures, fmt.Sprintf("%s %s: %v", cmd.Binary, strings.Join(cmd.Args, " "), err))
	}
	if len(failures) > 0 {
		return fmt.Errorf("iptables teardown incomplete: %s", strings.Join(failures, "; "))
	}
	return nil
}

// Checks whether a failed teardown step had nothing to do, without re-running
// the mutation. Deletes are checked with -C; chain flush/delete with -S.
func iptablesTargetAbsent(ctx context.Context, cmd iptablesCommand) (absent bool, determined bool) {
	args := cmd.Args
	if len(args) >= 2 && args[0] == "-w" {
		args = args[2:]
	}
	if len(args) < 2 {
		return false, false
	}
	switch args[0] {
	case "-D":
		if len(args) >= 4 && args[len(args)-2] == "-j" {
			exists, ok := iptablesChainExists(ctx, cmd.Binary, args[len(args)-1])
			if !ok || !exists {
				return !exists, ok
			}
		}
		present, ok := probeIPTablesRule(ctx, cmd.Binary, withWait(append([]string{"-C"}, args[1:]...)))
		return !present, ok
	case "-F", "-X":
		exists, ok := iptablesChainExists(ctx, cmd.Binary, args[1])
		return !exists, ok
	}
	return false, false
}

// iptablesForwardPlan stages the FORWARD chains the way iptablesApplyPlan stages
// OUTPUT. The physdev accept is best-effort: a kernel without it must still arm.
func iptablesForwardPlan(staging, staging6 string, r ksRules) []iptablesCommand {
	plan := make([]iptablesCommand, 0, 24)
	cidrs := renderableSplitCIDRs(r.Split.CIDRs)

	plan = append(plan,
		ipt6Optional("-D", "FORWARD", "-j", staging6),
		ipt6Optional("-F", staging6),
		ipt6Optional("-X", staging6),
		ipt6Create("create IPv6 forward chain", "-N", staging6),
		ipt6Optional("-A", staging6, "-m", "physdev", "--physdev-is-bridged", "-j", "ACCEPT"),
		iptables6Tailnet(staging6),
		ipt6("add IPv6 forward drop rule", "-A", staging6, "-j", "DROP"),
		ipt6("insert IPv6 forward jump", "-I", "FORWARD", "1", "-j", staging6),
	)
	for _, stale := range []string{ipt6FwdChainName, ipt6FwdChainNameAlt} {
		if stale == staging6 {
			continue
		}
		plan = append(plan,
			ipt6Optional("-D", "FORWARD", "-j", stale),
			ipt6Optional("-F", stale),
			ipt6Optional("-X", stale),
		)
	}

	plan = append(plan,
		ipt4Optional("-D", "FORWARD", "-j", staging),
		ipt4Optional("-F", staging),
		ipt4Optional("-X", staging),
		ipt4Create("create forward chain", "-N", staging),
		ipt4Optional("-A", staging, "-m", "physdev", "--physdev-is-bridged", "-j", "ACCEPT"),
	)
	plan = append(plan, iptablesTailnet(staging)...)
	// The tunnel carries IPv4 only, so only the v4 chain ever names it.
	if r.Tunnel != "" {
		plan = append(plan,
			ipt4("allow forwarding to tunnel", "-A", staging, "-o", r.Tunnel, "-j", "ACCEPT"),
			ipt4("allow forwarding from tunnel", "-A", staging, "-i", r.Tunnel, "-j", "ACCEPT"),
		)
	}
	if r.AllowLAN || len(cidrs) > 0 {
		plan = append(plan, iptablesResolverDrops(staging)...)
	}
	if r.AllowLAN {
		for _, cidr := range LANAllowPrefixes {
			plan = append(plan, ipt4("allow forwarding to LAN "+cidr, "-A", staging, "-d", cidr, "-j", "ACCEPT"))
		}
	}
	// Routed guests' replies only match by source (physdev covers bridged ones), and
	// only as replies; without xt_conntrack guests just get none, the lock still arms.
	for _, cidr := range cidrs {
		plan = append(plan,
			ipt4("allow forwarding to split CIDR "+cidr, "-A", staging, "-d", cidr, "-j", "ACCEPT"),
			ipt4Optional("-A", staging, "-s", cidr, "-m", "conntrack", "--ctdir", "REPLY", "-j", "ACCEPT"),
		)
	}
	plan = append(plan,
		ipt4("add forward drop rule", "-A", staging, "-j", "DROP"),
		ipt4("insert forward jump", "-I", "FORWARD", "1", "-j", staging),
	)
	for _, stale := range []string{iptFwdChainName, iptFwdChainNameAlt} {
		if stale == staging {
			continue
		}
		plan = append(plan,
			ipt4Optional("-D", "FORWARD", "-j", stale),
			ipt4Optional("-F", stale),
			ipt4Optional("-X", stale),
		)
	}
	return plan
}

// iptablesTailnet and iptables6Tailnet are writeNFTTailscale for one chain of either family.
func iptablesTailnet(chain string) []iptablesCommand {
	return []iptablesCommand{
		ipt4("allow tailnet", "-A", chain, "-o", TailscaleInterface, "-d", tailscaleDestinationList(","), "-j", "ACCEPT"),
		ipt4("block the rest of Tailscale's interface", "-A", chain, "-o", TailscaleInterface, "-j", "DROP"),
	}
}

func iptables6Tailnet(chain string) iptablesCommand {
	return ipt6("allow IPv6 tailnet", "-A", chain, "-o", TailscaleInterface, "-d", tailscaleDestinationV6.String(), "-j", "ACCEPT")
}

// iptablesResolverDrops keeps lookups behind the tunnel once anything else may
// leave. Placed after the tunnel accept, only an off-tunnel resolver is caught.
func iptablesResolverDrops(chain string) []iptablesCommand {
	drops := make([]iptablesCommand, 0, 4)
	for _, proto := range []string{"udp", "tcp"} {
		for _, port := range []string{"53", "853"} {
			drops = append(drops, ipt4("block off-tunnel resolver "+proto+"/"+port, "-A", chain, "-p", proto, "--dport", port, "-j", "DROP"))
		}
	}
	return drops
}

// iptablesPortMappingDrops is writeNFTPortMappingDrops. A kernel without xt_mark must still arm.
func iptablesPortMappingDrops(chain string) []iptablesCommand {
	drop := func(match ...string) iptablesCommand {
		args := []string{"-A", chain, "-d", strings.Join(LANAllowPrefixes, ","), "-m", "mark", "--mark", tailscaleMark + "/" + tailscaleMarkMask}
		return ipt4Optional(append(append(args, match...), "-j", "DROP")...)
	}
	drops := make([]iptablesCommand, 0, len(portMappingPorts)+1)
	for _, port := range portMappingPorts {
		drops = append(drops, drop("-p", "udp", "--dport", port))
	}
	return append(drops, drop("-p", "tcp"))
}
