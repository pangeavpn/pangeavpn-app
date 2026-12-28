//go:build linux

package platform

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Matches iptables/nft interface name constraints; rejected names are never
// interpolated into the nft script text.
var validTunnelInterfaceName = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`).MatchString

func init() {
	newPlatformKillSwitch = func() KillSwitch {
		return &linuxKillSwitch{}
	}
}

var (
	_ SplitTunnelPermitter  = (*linuxKillSwitch)(nil)
	_ DaemonEgressPermitter = (*linuxKillSwitch)(nil)
	_ Reasserter            = (*linuxKillSwitch)(nil)
)

// Seams so lifecycle tests never run nft or iptables.
var (
	nftAvailable = hasNFT
	nftApply     = applyNFTRules
	nftRemove    = removeNFTRules
	iptApply     = applyIPTablesRules
	iptRemove    = removeIPTablesRules
	nftLive      = nftTableFound
	nftRules     = listNFTTable
	iptLive      = iptablesLockFound
	iptRules     = iptablesLockRules
	hostBridges  = listBridges
)

type linuxKillSwitch struct {
	mu       sync.Mutex
	active   bool
	useNFT   bool // true = nftables, false = iptables
	allowLAN bool
	// bridges is what the last nft render knew of, and loaded how nft or iptables listed the lock
	// right after the last render, "" when it could not.
	bridges []hostBridge
	loaded  string
	// saved is what this process last wrote to the state file.
	saved KillSwitchState
	// clearing: a Clear was asked for since the last Enable, so a failed one
	// must not have Reassert put the lock back.
	clearing bool
	// split is what every render carries for split tunnelling; never persisted.
	split splitPermits
	// shared is every daemon-only address seen this process; no render permits it to all apps.
	shared []string

	// Cached kernel probe under its own lock, so a 1Hz status poll neither
	// forks nft each time nor holds up Enable/Clear behind a slow probe.
	probeMu sync.Mutex
	liveAt  time.Time
	live    bool
}

const (
	liveProbeTTL     = 1500 * time.Millisecond
	liveProbeTimeout = 3 * time.Second
	// lockCleanupGrace is for taking down what a failed Enable loaded.
	lockCleanupGrace = 5 * time.Second
)

func (ks *linuxKillSwitch) Enable(ctx context.Context, endpointHosts []string, allowLAN bool, locked bool) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	return ks.enable(ctx, endpointHosts, allowLAN, locked)
}

// enable is Enable with ks.mu held.
func (ks *linuxKillSwitch) enable(ctx context.Context, endpointHosts []string, allowLAN bool, locked bool) error {
	ips, err := resolveEndpointHosts(ctx, endpointHosts)
	if err != nil {
		return fmt.Errorf("kill switch enable: %w", err)
	}
	ips = withoutDaemonIPs(ips, ks.shared)

	var tunnelInterface string
	var prev KillSwitchState
	if ks.active {
		prev = ks.state()
		tunnelInterface = prev.TunnelInterface
		if prev.Locked {
			// Never let a re-arm silently drop a previously recorded Lockdown.
			locked = true
		}
	}

	// A lock the previous process or the boot unit left is as good as one of our own: a load that
	// fails leaves it standing, so there is nothing to undo. One that may be there counts as one.
	nftHeld, iptHeld := nftLive(ctx), iptLive(ctx)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("kill switch enable: %w", err)
	}
	// A cancelled connect kills the program that loads the rules, maybe after the kernel took them.
	undo := func(held bool, remove func(context.Context) error) {
		if ks.active || held {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), lockCleanupGrace)
		defer cancel()
		if err := remove(cleanupCtx); err != nil {
			KillSwitchWarn("kill switch enable: rules of a failed attempt may still be loaded: %v", err)
		}
		ks.probeMu.Lock()
		ks.liveAt = time.Time{}
		ks.probeMu.Unlock()
	}

	// Re-apply unconditionally rather than trusting in-memory state: an
	// external actor can remove the live rules without this process knowing.
	rules := ksRules{EndpointIPs: ips, Tunnel: tunnelInterface, AllowLAN: allowLAN, Split: ks.split, Bridges: ks.lookAtBridges()}
	nftWorks := nftAvailable(ctx)
	nftErr := errors.New("not installed")
	if nftWorks {
		if nftErr = nftApply(ctx, rules); nftErr != nil {
			undo(nftHeld, nftRemove)
			if ctx.Err() != nil {
				return fmt.Errorf("kill switch enable (nft): %w", nftErr)
			}
		}
	}
	useNFT := nftErr == nil
	if !useNFT {
		if err := iptApply(ctx, rules); err != nil {
			undo(iptHeld, iptRemove)
			return fmt.Errorf("kill switch enable: neither iptables nor nft holds the lock: %w; nft: %w", err, nftErr)
		}
		if nftWorks {
			KillSwitchWarn("kill switch: nft refused the lock, so iptables holds it: %v", nftErr)
		}
	}
	ks.useNFT, ks.bridges = useNFT, rules.Bridges
	ks.loaded, _ = ks.liveRules(ctx)

	// Both backends have to pass a packet, so what the other one still holds from before would
	// keep to its old permits. The new lock is complete by now.
	if useNFT && iptHeld {
		if err := iptRemove(ctx); err != nil {
			KillSwitchWarn("kill switch: the lock moved to nftables, but iptables may still hold its old rules: %v", err)
		}
	} else if !useNFT && (nftHeld || !nftWorks) { // without nft there is no telling whether it still holds any
		if err := nftRemove(ctx); err != nil {
			KillSwitchWarn("kill switch: the lock moved to iptables, but nftables may still hold its old rules: %v", err)
		}
	}

	// Rules are live from here. Marking active before the save means a save
	// failure still leaves them trackable by Clear.
	ks.active = true
	ks.allowLAN = allowLAN
	ks.clearing = false

	// Saved only after the rules land: saving first let a failed re-apply leave
	// phantom state that the next attempt's equality check would match.
	st := prev
	st.Active = true
	st.AllowLAN = allowLAN
	st.EndpointIPs = ips
	st.Version = KillSwitchStateVersion
	st.TunnelInterface = tunnelInterface
	st.Locked = locked
	st.Backend = ks.backend()
	if err := ks.save(st); err != nil {
		return fmt.Errorf("kill switch enable: save state: %w", err)
	}
	return nil
}

func (ks *linuxKillSwitch) save(st KillSwitchState) error {
	ks.saved = st
	return saveKillSwitchState(st)
}

// state is what the file says about the lock this process holds. Another one can have removed it, as
// --clear-killswitch does, or spoilt it. A lock rendered from that would let nothing through, the VPN
// included, and none would be back after a restart, so what was last saved counts and is saved again.
// ks.mu held.
func (ks *linuxKillSwitch) state() KillSwitchState {
	if st, err := loadKillSwitchState(); err == nil && st.Active {
		return st
	}
	ks.saved.EndpointIPs = withoutDaemonIPs(ks.saved.EndpointIPs, ks.shared)
	if err := saveKillSwitchState(ks.saved); err != nil {
		KillSwitchWarn("kill switch: its state file is gone and can't be written again: %v", err)
	}
	return ks.saved
}

// backend names the live backend for the state file. ks.mu held.
func (ks *linuxKillSwitch) backend() string {
	if ks.useNFT {
		return killSwitchBackendNFT
	}
	return killSwitchBackendIPTables
}

func (ks *linuxKillSwitch) Update(ctx context.Context, tunnel TunnelRef) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()

	if !ks.active {
		return fmt.Errorf("kill switch not active")
	}

	tunnelInterface := strings.TrimSpace(tunnel.Name)
	if tunnelInterface == "" {
		return fmt.Errorf("empty tunnel interface name")
	}

	st := ks.state()
	if err := ks.render(ctx, ksRules{EndpointIPs: st.EndpointIPs, Tunnel: tunnelInterface, AllowLAN: ks.allowLAN, Split: ks.split}); err != nil {
		return fmt.Errorf("kill switch update %w", err)
	}

	// Persisted only after the rules land, so state never claims a permit
	// that a failed apply never installed.
	st.TunnelInterface = tunnelInterface
	if err := ks.save(st); err != nil {
		return fmt.Errorf("kill switch update: save state: %w", err)
	}
	return nil
}

// render re-applies the live backend's rules. ks.mu held.
func (ks *linuxKillSwitch) render(ctx context.Context, r ksRules) error {
	r.EndpointIPs = withoutDaemonIPs(r.EndpointIPs, ks.shared)
	if ks.useNFT {
		r.Bridges = ks.lookAtBridges()
		if err := nftApply(ctx, r); err != nil {
			return fmt.Errorf("(nft): %w", err)
		}
		ks.bridges = r.Bridges
	} else if err := iptApply(ctx, r); err != nil {
		return fmt.Errorf("(iptables): %w", err)
	}
	ks.loaded, _ = ks.liveRules(ctx)
	return nil
}

// liveRules lists the lock as the armed backend has it; not whole is one that is gone, or that iptables
// shows a way past. ks.mu held.
func (ks *linuxKillSwitch) liveRules(ctx context.Context) (rules string, whole bool) {
	if ks.useNFT {
		return nftRules(ctx)
	}
	return iptRules(ctx)
}

// lookAtBridges lists the bridges as the next render has to take them. One that led outside at the last
// render does so for as long as it is there, as the route that showed it is away for a moment with
// every new lease. ks.mu held.
func (ks *linuxKillSwitch) lookAtBridges() []hostBridge {
	bridges := hostBridges()
	for i, bridge := range bridges {
		if bridge.Outside || slices.ContainsFunc(ks.bridges, func(was hostBridge) bool { return was.Outside && was.Name == bridge.Name }) {
			bridges[i].Outside = true
		} else {
			bridges[i].MAC = "" // changes with the guests, and no rule names it
		}
	}
	return bridges
}

func (ks *linuxKillSwitch) Clear(ctx context.Context) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	// Dropped first: a re-arm after a failed Clear must not bring the permits back.
	ks.split, ks.shared = splitPermits{}, nil
	ks.clearing = true

	// Tear down both backends unconditionally: which one is live cannot be
	// trusted after a restart (useNFT is in-memory only, never persisted).
	var errs []string
	if err := nftRemove(ctx); err != nil {
		// A host without a working nft never held rules there, unless it had one when the lock went on.
		st, _ := loadKillSwitchState()
		if !errors.Is(err, errNFTUnusable) || ks.useNFT || st.Backend == killSwitchBackendNFT {
			errs = append(errs, fmt.Sprintf("remove nft rules: %v", err))
		}
	}
	if err := iptRemove(ctx); err != nil {
		errs = append(errs, fmt.Sprintf("remove iptables rules: %v", err))
	}
	if len(errs) > 0 {
		// Leave active + persisted state untouched so a half-removed chain
		// keeps Active() true and gets retried instead of stranding silently.
		return fmt.Errorf("kill switch clear incomplete: %s", strings.Join(errs, "; "))
	}

	ks.active, ks.bridges = false, nil
	if err := removeKillSwitchState(); err != nil {
		return fmt.Errorf("kill switch clear: remove state: %w", err)
	}
	return nil
}

func (ks *linuxKillSwitch) Active() bool {
	ks.mu.Lock()
	active := ks.active
	ks.mu.Unlock()
	if active {
		return true
	}
	return ks.lockLive()
}

// Reassert re-renders the lock from the persisted state if the armed backend no
// longer holds it whole. Held under ks.mu, so it cannot re-arm after a Clear.
func (ks *linuxKillSwitch) Reassert(ctx context.Context) (bool, error) {
	ks.mu.Lock()
	defer ks.mu.Unlock()

	if ks.clearing {
		return false, nil
	}
	if !ks.active {
		// Saved as on, but this process has not managed to take it over yet.
		st, err := loadKillSwitchState()
		if err != nil || !st.Active {
			return false, nil
		}
		endpoints := st.EndpointIPs
		if st.Version < KillSwitchStateVersion {
			endpoints = nil
		}
		if err := ks.enable(ctx, endpoints, st.AllowLAN, st.Locked); err != nil {
			return false, fmt.Errorf("kill switch reassert: %w", err)
		}
		return true, nil
	}
	st := ks.state()
	probeCtx, cancel := context.WithTimeout(ctx, liveProbeTimeout)
	defer cancel()
	// Held means as loaded: a lock that was emptied, or got a rule of someone else's, is there too.
	now, whole := ks.liveRules(probeCtx)
	held := whole && (now == ks.loaded || ks.loaded == "")
	current := ks.loaded != "" && (!ks.useNFT || slices.Equal(ks.bridges, ks.lookAtBridges()))
	if held && current {
		return false, nil
	}
	if ks.useNFT && !nftAvailable(ctx) {
		// The program is gone. Its package may have flushed all rules as it went, so another has to hold the lock.
		if err := ks.enable(ctx, st.EndpointIPs, ks.allowLAN, st.Locked); err != nil {
			return false, fmt.Errorf("kill switch reassert: %w", err)
		}
		return true, nil
	}
	if err := ks.render(ctx, ksRules{EndpointIPs: st.EndpointIPs, Tunnel: st.TunnelInterface, AllowLAN: ks.allowLAN, Split: ks.split}); err != nil {
		return false, fmt.Errorf("kill switch reassert %w", err)
	}
	return !held, nil
}

// SetSplitEgress lets the daemon's marked bypass sockets out of the lock.
func (ks *linuxKillSwitch) SetSplitEgress(ctx context.Context, on bool) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	next := ks.split.clone()
	next.Egress = on
	return ks.setSplit(ctx, next)
}

// SetSplitCIDRs permits the excluded destination ranges, resolvers excepted.
func (ks *linuxKillSwitch) SetSplitCIDRs(ctx context.Context, cidrs []string) error {
	normalized, err := normalizeSplitCIDRs(cidrs)
	if err != nil {
		return fmt.Errorf("kill switch split permits: %w", err)
	}
	ks.mu.Lock()
	defer ks.mu.Unlock()
	next := ks.split.clone()
	next.CIDRs = normalized
	return ks.setSplit(ctx, next)
}

// SetDaemonEgress permits hosts' addresses to the daemon's marked sockets only.
func (ks *linuxKillSwitch) SetDaemonEgress(ctx context.Context, hosts, dedicated []string) error {
	ips := resolveDaemonEgressHosts(ctx, hosts, dedicated)
	ks.mu.Lock()
	defer ks.mu.Unlock()
	grew := len(unionSorted(ks.shared, ips)) != len(ks.shared)
	ks.shared = unionSorted(ks.shared, ips)
	next := ks.split.clone()
	next.DaemonIPs = ips
	if ks.split.equal(next) && !grew {
		return nil
	}
	// setSplit re-renders through render, which strips shared from the endpoints.
	err := ks.setSplit(ctx, next)
	if ks.active {
		pruneSharedFromState(ks.shared)
	}
	return err
}

// setSplit re-renders an armed lock with next; an idle switch, or one that is being cleared, only
// records it for the next Enable. Always renders, so a retry repairs an earlier failed narrowing.
func (ks *linuxKillSwitch) setSplit(ctx context.Context, next splitPermits) error {
	if !ks.active || ks.clearing {
		ks.split = next
		return nil
	}
	st := ks.state()
	if err := ks.render(ctx, ksRules{EndpointIPs: st.EndpointIPs, Tunnel: st.TunnelInterface, AllowLAN: ks.allowLAN, Split: next}); err != nil {
		ks.split = narrowedSplit(ks.split, next)
		return fmt.Errorf("kill switch split permits %w", err)
	}
	ks.split = next
	return nil
}

// lockLive asks the kernel whether either backend still holds the lock: one
// left by a previous process counts even though this one never armed it.
func (ks *linuxKillSwitch) lockLive() bool {
	ks.probeMu.Lock()
	defer ks.probeMu.Unlock()
	if time.Since(ks.liveAt) < liveProbeTTL {
		return ks.live
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveProbeTimeout)
	defer cancel()
	nft, nftErr := nftTableLive(ctx)
	ipt, iptErr := false, error(nil)
	if !nft {
		ipt, iptErr = iptablesLockLive(ctx)
	}
	ks.live = nft || ipt
	if !ks.live && (nftErr != nil || iptErr != nil) {
		// Not to be found out now. To call it a lock without knowing of one would have Lockdown left off.
		st, err := loadKillSwitchState()
		ks.live = err == nil && st.Active
	}
	ks.liveAt = time.Now()
	return ks.live
}

// nftTableLive: our table is loaded. With an error nobody knows. Without nft none is counted, though
// the kernel can keep one: Enable and Clear see to that.
func nftTableLive(ctx context.Context) (bool, error) {
	out, err := exec.CommandContext(ctx, "nft", "list", "tables").Output()
	if errors.Is(err, exec.ErrNotFound) {
		return false, nil
	}
	return slices.Contains(strings.Split(string(out), "\n"), "table "+nftFamily+" "+nftTableName), err
}

// nftTableFound: our table is loaded, or nft is there and can't say.
func nftTableFound(ctx context.Context) bool {
	live, err := nftTableLive(ctx)
	return live || err != nil
}

func listNFTTable(ctx context.Context) (rules string, live bool) {
	out, err := exec.CommandContext(ctx, "nft", "list", "table", nftFamily, nftTableName).Output()
	return string(out), err == nil
}

func hasNFT(ctx context.Context) bool {
	cmd := exec.CommandContext(ctx, "nft", "--version")
	return cmd.Run() == nil
}

func applyNFTRules(ctx context.Context, r ksRules) error {
	if r.Tunnel != "" && !validTunnelInterfaceName(r.Tunnel) {
		return fmt.Errorf("invalid tunnel interface name %q", r.Tunnel)
	}

	// nft -f runs the whole script as one kernel transaction, so there is never a moment with no
	// rules in place.
	script := nftScript(r)
	err := runNFT(ctx, script, "-f", "-")
	if err == nil || ctx.Err() != nil || runNFT(ctx, nftFIBProbe, "-c", "-f", "-") == nil {
		return err
	}
	// The kernel has no fib module, or lost it with an update that waits for a restart. The lock needs it
	// for one rule only, by which it judges again what no program of this host sent.
	if runNFT(ctx, strings.Replace(script, nftFIBRule, "", 1), "-f", "-") != nil {
		return err
	}
	KillSwitchWarn("kill switch: this kernel lacks a part of nftables (fib), so the lock is on without the second look at packets the system itself sends: %v", err)
	return nil
}

func runNFT(ctx context.Context, script string, args ...string) error {
	cmd := exec.CommandContext(ctx, "nft", args...)
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("apply nft rules: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// errNFTUnusable: nft is missing or does not work, and the kernel doesn't take our word either, so
// whether a table of ours is loaded can't be told.
var errNFTUnusable = errors.New("nft does not work here")

func removeNFTRules(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "nft", "delete", "table", nftFamily, nftTableName)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if trimmed := strings.ToLower(string(out)); strings.Contains(trimmed, "no such") || strings.Contains(trimmed, "does not exist") {
		return nil
	}
	err = fmt.Errorf("delete nft table: %w (%s)", err, strings.TrimSpace(string(out)))
	if ctx.Err() == nil && exec.CommandContext(ctx, "nft", "list", "tables").Run() != nil && ctx.Err() == nil {
		direct := deleteNFTTable()
		if direct == nil {
			return nil
		}
		return fmt.Errorf("%w: %w; %w", errNFTUnusable, err, direct)
	}
	return err
}

// DropTunnelPermit removes the tunnel accepts while the lock stays, so an idle
// Lockdown lock names no interface at all.
func (ks *linuxKillSwitch) DropTunnelPermit(ctx context.Context) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()

	if !ks.active {
		return nil
	}
	st := ks.state()
	if st.TunnelInterface == "" {
		return nil
	}
	if err := ks.render(ctx, ksRules{EndpointIPs: st.EndpointIPs, AllowLAN: ks.allowLAN, Split: ks.split}); err != nil {
		return fmt.Errorf("kill switch drop tunnel %w", err)
	}
	st.TunnelInterface = ""
	if err := ks.save(st); err != nil {
		return fmt.Errorf("kill switch drop tunnel: save state: %w", err)
	}
	return nil
}
