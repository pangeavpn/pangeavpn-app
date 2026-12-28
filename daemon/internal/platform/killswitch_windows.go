//go:build windows && (amd64 || arm64)

package platform

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

func init() {
	newPlatformKillSwitch = func() KillSwitch {
		ks := &windowsKillSwitch{}
		go ks.watchGuests(routesChanged)
		return ks
	}
}

var (
	_ SplitTunnelPermitter  = (*windowsKillSwitch)(nil)
	_ DaemonEgressPermitter = (*windowsKillSwitch)(nil)
	_ TailscaleFollower     = (*windowsKillSwitch)(nil)
	_ Reasserter            = (*windowsKillSwitch)(nil)
	_ RemnantFinder         = (*windowsKillSwitch)(nil)
)

type windowsKillSwitch struct {
	mu     sync.Mutex
	active bool
	// clearing: a Clear was asked for since the last Enable, so a failed one
	// must not have Reassert put the lock back.
	clearing        bool
	engine          *wfpEngine // static session — block filters are persistent and outlive this handle
	probe           *wfpEngine // read-only handle hasFilter asks about the persistent filters
	tunnelFilterIds []uint64   // WFP filter IDs for the tunnel interface permits, both ALE layers

	// Per-arm permit filter IDs so a re-arm can retire the previous set instead
	// of stacking. Without this every node visited stays permitted until Clear.
	endpointFilterIds []uint64
	lanFilterIds      []uint64

	// What endpointFilterIds/lanFilterIds actually enforce. The re-arm fast
	// path compares against these, not disk, which can be missing/corrupt.
	lastEndpointIPs []string
	lastAllowLAN    bool

	// Permits that a change could not delete. They still let traffic out and nothing else knows
	// them, so every later change and Reassert's ticks try again.
	staleFilterIds []uint64
	// tunnelLUID is the device of the last Update; the egress permit excludes it.
	tunnelLUID uint64

	// Forward-layer permits mirroring the ALE ones: the tunnel by interface
	// index, the LAN ranges under Allow LAN.
	forwardTunnelFilterId uint64
	forwardLANFilterIds   []uint64
	// forwardLAN is what the forward LAN IDs permit; it trails lastAllowLAN after a
	// failed swap until reconcileForward retries it.
	forwardLAN bool
	// forwardWarned is the last forward failure told, so a retry doesn't repeat it.
	forwardWarned string
	// permitRetry spaces out Reassert's tries at permits that could not be added or deleted.
	permitRetry tickBackoff
	// bootTimeFailed stops retrying the best-effort boot-time twins every arm.
	bootTimeFailed bool

	// split is what the service wants through the lock, appliedSplit what the
	// split IDs enforce. In memory only: a fresh process starts with none.
	split                 splitPermits
	appliedSplit          splitPermits
	splitEgressFilterIds  []uint64
	splitCIDRFilterIds    []uint64
	daemonEgressFilterIds []uint64
	forwardSplitFilterIds []uint64
	// shared is every daemon-only address seen this process: never an all-app permit,
	// even after a failed swap narrowed split.DaemonIPs or the session moved on.
	shared []string
	// forwardSplitCIDRs is what the forward split IDs permit; it trails appliedSplit
	// after a failed forward swap until applySplit retries it.
	forwardSplitCIDRs []string

	// tailscaleFilterIds permit the user's Tailscale adapter, tailscaleLUID; both zero without
	// one or without a tunnel. tailscaleWarned is the last failure told, so the health loop doesn't repeat it.
	tailscaleFilterIds []uint64
	tailscaleLUID      uint64
	tailscaleWarned    string
	tailscaleRetry     tickBackoff

	// gate lets guests out while there is a tunnel. guestsBlocked: the filter that holds them back
	// otherwise is in. guestCards is what guestCardFilterIds enforce.
	gate               guestGate
	guestsBlocked      bool
	guestsRetry        tickBackoff
	guestsWarned       string
	guestCards         guestCards
	guestCardFilterIds []uint64
	guestCardsKnown    bool // false after a failure, when other filters may be in
	guestCardsWarned   string
}

// openWFPEngine is replaced by tests so they can never reach the real BFE.
var openWFPEngine = wfpOpen

// Seams for tests: the image the egress permit names, the LUID to index lookup and Tailscale's adapter.
var (
	tailscaleAdapter      = TailscaleLUID
	splitEgressImage      = os.Executable
	interfaceIndexForLUID = func(luid uint64) (uint32, error) {
		row, err := winipcfg.LUID(luid).Interface()
		if err != nil {
			return 0, err
		}
		return row.InterfaceIndex, nil
	}
)

func (ks *windowsKillSwitch) Enable(ctx context.Context, endpointHosts []string, allowLAN bool, locked bool) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	// Before the arm: one that gets only part of the lock in leaves the rest to Reassert.
	ks.clearing = false
	return afterLockArmed(ks.arm(ctx, endpointHosts, allowLAN, locked))
}

// Reassert rebuilds the lock when one of its filters is gone, as after another program's reset, or
// when this process has not managed to take over a lock saved as on. Held under ks.mu, so it
// cannot re-arm after a Clear.
func (ks *windowsKillSwitch) Reassert(ctx context.Context) (bool, error) {
	ks.mu.Lock()
	defer ks.mu.Unlock()

	if ks.clearing {
		return false, nil
	}
	if !ks.active {
		st, err := loadKillSwitchState()
		if err != nil || !st.Active {
			return false, nil
		}
		if st.Version < KillSwitchStateVersion {
			st.EndpointIPs = nil
		}
		if err := afterLockArmed(ks.arm(ctx, st.EndpointIPs, st.AllowLAN, st.Locked)); err != nil {
			return false, fmt.Errorf("kill switch reassert: %w", err)
		}
		return true, nil
	}
	if ks.engine != nil {
		err := ks.checkPersistentFilters()
		if err == nil {
			if ks.permitRetry.due() {
				stale, tunnel, forward := ks.retireStale(), ks.restoreTunnelPermit(), ks.reconcileForward()
				ks.permitRetry.done(stale == nil && tunnel && forward)
			}
			if ks.guestsRetry.sitOut > 0 && ks.guestsRetry.due() {
				ks.blockGuests()
			}
			ks.followGuests()
			ks.gate.tell()
			return false, nil
		}
		KillSwitchWarn("kill switch: the lock is not whole (%v); rebuilding it", err)
	}
	if err := afterLockArmed(ks.rebuild(ks.lastEndpointIPs, ks.lastAllowLAN, false)); err != nil {
		return false, fmt.Errorf("kill switch reassert: %w", err)
	}
	return true, nil
}

// tickBackoff spaces out the tries at something the health loop asks for on every tick: with each
// failure in a row it sits out twice as many ticks.
type tickBackoff struct{ sitOut, left int }

const maxTicksOut = 64 // some three minutes

func (b *tickBackoff) due() bool {
	if b.left > 0 {
		b.left--
		return false
	}
	return true
}

func (b *tickBackoff) done(ok bool) {
	if ok {
		*b = tickBackoff{}
		return
	}
	b.sitOut = min(max(1, 2*b.sitOut), maxTicksOut)
	b.left = b.sitOut
}

// checkPersistentFilters returns an error unless the engine has every filter of the lock itself.
// Each counts: with only the IPv6 block gone, all IPv6 is open. ks.mu held.
func (ks *windowsKillSwitch) checkPersistentFilters() error {
	for _, step := range persistentLockFilters {
		live, err := ks.engine.filterExistsByKey(step.key)
		if err != nil {
			return err
		}
		if !live {
			return fmt.Errorf("%q is missing", step.name)
		}
	}
	if ks.guestsBlocked {
		live, err := ks.engine.filterExistsByKey(pangeaBlockGuestsFilterKey)
		if err != nil {
			return err
		}
		if !live {
			return errors.New(`"block guests" is missing`)
		}
	}
	return nil
}

// arm is Enable's body, run with ks.mu held.
func (ks *windowsKillSwitch) arm(ctx context.Context, endpointHosts []string, allowLAN bool, locked bool) error {
	ips, err := resolveEndpointHosts(ctx, endpointHosts)
	if err != nil {
		return fmt.Errorf("kill switch enable: %w", err)
	}
	ips = withoutDaemonIPs(v4Permits(ips), ks.shared)

	// A re-arm trusts its handle only while the persistent filters are still
	// installed; otherwise the lock is rebuilt from scratch.
	if ks.active && ks.engine != nil {
		if err := ks.checkPersistentFilters(); err != nil {
			KillSwitchWarn("kill switch re-arm: the lock is not whole (%v); rebuilding it", err)
			return ks.rebuild(ips, allowLAN, locked)
		}
	}

	// Re-entry: swap the permit set in one transaction — new permits in before
	// old ones out, so the lock is never wider than old ∪ new nor too narrow.
	if ks.active && ks.engine != nil {
		prev, err := loadKillSwitchState()
		if err != nil {
			KillSwitchWarn("kill switch re-arm: state reload failed, reconstructing from live filters: %v", err)
		}

		// Against live engine state, not disk: a corrupt/missing state file
		// must never read as "filters already match" unverified.
		if stringSlicesEqual(ks.lastEndpointIPs, ips) && ks.lastAllowLAN == allowLAN {
			_ = ks.retireStale() // tried again on the next tick
			ks.reconcileSplit()
			// Filters already match, but a caller re-arming an existing lock as a
			// Lockdown lock still has to be recorded — see persistLockedUpgrade.
			prev.Active = true
			prev.EndpointIPs = ips
			prev.Version = KillSwitchStateVersion
			prev.AllowLAN = allowLAN
			return persistLockedUpgrade(prev, locked)
		}

		var endpointIds, lanIds []uint64
		stale := slices.Clone(ks.staleFilterIds)
		err = ks.engine.transact(func(func(func() error) error) (err error) {
			ks.staleFilterIds = slices.Clone(stale) // this runs again if BFE refuses the change as a whole
			endpointIds, lanIds = make([]uint64, 0, 2*len(ips)), make([]uint64, 0, len(LANAllowPrefixes))
			defer func() {
				if err != nil {
					ks.retire(slices.Concat(endpointIds, lanIds))
				}
			}()
			for _, ip := range ips {
				ids, err := ks.engine.addPermitEndpointIP(ip)
				endpointIds = append(endpointIds, ids...)
				if err != nil {
					return fmt.Errorf("permit %s: %w", ip, err)
				}
			}
			if allowLAN {
				for _, cidr := range LANAllowPrefixes {
					id, err := ks.engine.addPermitIPv4Subnet(cidr)
					if err != nil {
						return fmt.Errorf("permit LAN %s: %w", cidr, err)
					}
					lanIds = append(lanIds, id)
				}
			}
			// Old permits out last.
			ks.retire(slices.Concat(ks.endpointFilterIds, ks.lanFilterIds))
			return nil
		})
		if err != nil {
			return fmt.Errorf("kill switch re-enable: %w", err)
		}
		ks.endpointFilterIds = endpointIds
		ks.lanFilterIds = lanIds
		ks.lastEndpointIPs = ips
		ks.lastAllowLAN = allowLAN
		if err := ks.retireStale(); err != nil {
			// Until they go, every app can still reach the departed server, or the LAN.
			KillSwitchWarn("kill switch re-arm could not retire the old permits yet: %v", err)
			ks.permitRetry = tickBackoff{}
		}
		ks.reconcileSplit()

		prev.Active = true // the load above may have failed; rules are live
		prev.EndpointIPs = ips
		prev.Version = KillSwitchStateVersion
		prev.AllowLAN = allowLAN
		// Raise-only, same as persistLockedUpgrade: a plain reconnect (locked
		// false) must never clear a Lockdown marker a crash could still need.
		prev.Locked = prev.Locked || locked
		if err := saveKillSwitchState(prev); err != nil {
			KillSwitchWarn("kill switch re-arm: save state failed: %v", err)
		}
		return nil
	}

	prev, _ := loadKillSwitchState()
	return ks.build(prev, ips, allowLAN, locked)
}

// rebuild gives up the handle and builds the lock from scratch. ks.mu held.
func (ks *windowsKillSwitch) rebuild(ips []string, allowLAN, locked bool) error {
	prev, _ := loadKillSwitchState()
	if !prev.Active {
		// The file is gone or unreadable, but the lock was on.
		prev = KillSwitchState{Active: true, AllowLAN: ks.lastAllowLAN, EndpointIPs: ks.lastEndpointIPs, Version: KillSwitchStateVersion}
	}
	if ks.engine != nil {
		_ = ks.engine.close()
	}
	ks.engine, ks.active = nil, false
	// Raise-only, as in the other re-arms.
	return ks.build(prev, ips, allowLAN, locked || prev.Locked)
}

// build installs the whole lock. prev is the saved state from before: a lock that was on stays
// recorded as on if this fails, or nothing would try to put it back. ks.mu held.
func (ks *windowsKillSwitch) build(prev KillSwitchState, ips []string, allowLAN, locked bool) (err error) {
	// Persist state for crash recovery. No PreviousPolicy — WFP doesn't
	// modify the Windows Firewall outbound policy.
	st := prev
	st.Active = true
	st.AllowLAN = allowLAN
	st.EndpointIPs = ips
	st.Version = KillSwitchStateVersion
	st.TunnelInterface = ""
	st.Locked = locked
	if err := saveKillSwitchState(st); err != nil {
		if !prev.Active {
			return fmt.Errorf("kill switch enable: save state: %w", err)
		}
		// The file still says that the lock is on. A full disk must not keep its filters out.
		KillSwitchWarn("kill switch enable: save state failed: %v", err)
	}
	defer func() {
		if err != nil {
			ks.settleFailedBuild(prev)
		}
	}()

	engine, err := openWFPEngine()
	if err != nil {
		return fmt.Errorf("kill switch enable: %w", err)
	}
	split, releaseSplit := ks.splitSpec(ks.split)
	defer releaseSplit()
	// The sweep of the install takes its permit too, and the gate would still count as open.
	ks.gate.set(0, nil)
	var cards *guestCards // nil leaves the filters that are in; followGuestCards tells of the failure
	if found, err := findGuestCards(); err == nil {
		cards = &found
	}
	ids, err := installWindowsLock(engine, ips, allowLAN, split, cards)
	var splitErr *splitInstallError
	if errors.As(err, &splitErr) {
		// The lock matters more than the exclusions: arm without them.
		KillSwitchWarn("kill switch enable: split-tunnel permits not installed, excluded traffic stays blocked: %v", splitErr.err)
		split = windowsSplitSpec{}
		ids, err = installWindowsLock(engine, ips, allowLAN, split, cards)
	}
	if err != nil {
		engine.close()
		return fmt.Errorf("kill switch enable: %w", err)
	}

	ks.engine = engine
	ks.active = true
	ks.endpointFilterIds = ids.endpoint
	ks.lanFilterIds = ids.lan
	ks.lastEndpointIPs = ips
	ks.lastAllowLAN = allowLAN
	// The sweep inside installWindowsLock retired any tunnel permit too; a tunnel
	// that is still up gets a new one below.
	ks.tunnelFilterIds = nil
	ks.staleFilterIds = nil
	ks.forwardTunnelFilterId = 0
	ks.forwardLANFilterIds, ks.forwardLAN = nil, false
	// ...and every split permit, so these IDs are the whole split set now.
	ks.splitEgressFilterIds = ids.splitEgress
	ks.splitCIDRFilterIds = ids.splitCIDR
	ks.daemonEgressFilterIds = ids.daemonEgress
	ks.forwardSplitFilterIds, ks.forwardSplitCIDRs = nil, nil
	ks.appliedSplit = split.applied()
	// Before the block, or a PC that is a virtual machine would lose its network for a moment.
	ks.guestCardFilterIds, ks.guestCardsKnown = ids.guestCards, ids.guestCardsKnown
	if cards != nil {
		ks.guestCards = *cards
	}
	ks.followGuestCards()
	ks.blockGuests()
	ks.endOldConnections(ids.hush)
	ks.restoreTunnelPermit()
	// The forward blocks are in the persistent set just installed; the permits
	// that keep guests usable are best-effort on top of them.
	ks.reconcileForward()
	ks.installBootTimeLock()
	if err := engine.addQuietFilters(); err != nil { // the lock holds without them
		KillSwitchWarn("kill switch: closed ports still answer: %v", err)
	}
	ks.tailscaleFilterIds, ks.tailscaleLUID = nil, 0
	ks.followTailscale()
	ks.followGuests()
	return nil
}

// settleFailedBuild makes the saved state fit what a failed build left. ks.mu held.
func (ks *windowsKillSwitch) settleFailedBuild(prev KillSwitchState) {
	var err error
	// The first block an install adds: without it none of the others is there.
	blocked, _ := ks.hasFilter(true, pangeaBlockAllOutboundV4FilterKey)
	switch {
	case prev.Active:
		err = saveKillSwitchState(prev)
	case blocked:
		// Filters from a process whose state file is lost, or part of this build. The new state stands.
	default:
		err = removeKillSwitchState()
	}
	if err != nil {
		KillSwitchWarn("kill switch enable: the saved state could not be put right after a failure: %v", err)
	}
}

// lockFilterIds are the per-arm permits installWindowsLock added.
type lockFilterIds struct {
	endpoint, lan, splitEgress, splitCIDR, daemonEgress []uint64
	// hush is 0 if BFE refused it.
	hush uint64
	// guestCards are the filters for single adapters, some of them if not guestCardsKnown.
	guestCards      []uint64
	guestCardsKnown bool
}

// windowsSplitSpec is what a fresh arm re-adds inside its transaction; the app ids
// are resolved beforehand, outside it. A nil appID means no egress permit.
type windowsSplitSpec struct {
	appID      *wtFwpByteBlob
	tunnelLUID uint64
	cidrs      []string
	// daemonAppID is nil when daemonIPs is empty or the image could not be named.
	daemonAppID *wtFwpByteBlob
	daemonIPs   []string
}

func (s windowsSplitSpec) applied() splitPermits {
	out := splitPermits{Egress: s.appID != nil, CIDRs: slices.Clone(s.cidrs)}
	if s.daemonAppID != nil {
		out.DaemonIPs = slices.Clone(s.daemonIPs)
	}
	return out
}

// splitInstallError marks a fresh arm that failed only on a split permit, so the
// lock can be retried without them instead of leaving the host unlocked.
type splitInstallError struct{ err error }

func (e *splitInstallError) Error() string { return "split-tunnel permits: " + e.err.Error() }
func (e *splitInstallError) Unwrap() error { return e.err }

// installWindowsLock builds the whole lock in one transaction: stale permits
// out, the persistent set replaced by this build's, this arm's permits in.
func installWindowsLock(engine *wfpEngine, ips []string, allowLAN bool, split windowsSplitSpec, cards *guestCards) (lockFilterIds, error) {
	var ids lockFilterIds
	err := engine.transact(func(unit func(func() error) error) error {
		ids = lockFilterIds{}
		if err := engine.addSublayer(); err != nil {
			return err
		}
		// A restarted daemon inherits the engine-keyed permits of the process
		// before it (old nodes, old tunnel LUID); retire them in this transaction.
		if _, err := engine.deleteFiltersInSublayer(pangeaVPNSublayerKey, isEphemeralFilter); err != nil {
			return fmt.Errorf("sweep stale permits: %w", err)
		}
		// Delete-then-add under the same key, so an older build's weights and
		// filter set are replaced without the lock ever being down.
		for _, step := range persistentLockFilters {
			if err := unit(func() error {
				if err := engine.deleteFilterByKey(step.key); err != nil {
					return fmt.Errorf("retire persistent filter %v: %w", step.key, err)
				}
				if _, err := step.add(engine); err != nil {
					return fmt.Errorf("%s: %w", step.name, err)
				}
				return nil
			}); err != nil {
				return err
			}
		}

		ids.endpoint = make([]uint64, 0, 2*len(ips))
		for _, ip := range ips {
			added, err := engine.addPermitEndpointIP(ip)
			ids.endpoint = append(ids.endpoint, added...)
			if err != nil {
				return fmt.Errorf("permit %s: %w", ip, err)
			}
		}

		// Only when the user opted into LAN access. Carries DHCP renewals to the server itself too.
		ids.lan = make([]uint64, 0, len(LANAllowPrefixes))
		if allowLAN {
			for _, cidr := range LANAllowPrefixes {
				id, err := engine.addPermitIPv4Subnet(cidr)
				if err != nil {
					return fmt.Errorf("permit LAN %s: %w", cidr, err)
				}
				ids.lan = append(ids.lan, id)
			}
		}

		// The sweep above took the split permits too; whatever is still wanted goes back in.
		if split.appID != nil {
			added, err := engine.addPermitSplitEgress(split.appID, split.tunnelLUID)
			if err != nil {
				return &splitInstallError{fmt.Errorf("permit split egress: %w", err)}
			}
			ids.splitEgress = added
		}
		for _, cidr := range split.cidrs {
			added, err := engine.addPermitSplitCIDR(cidr)
			ids.splitCIDR = append(ids.splitCIDR, added...)
			if err != nil {
				return &splitInstallError{fmt.Errorf("permit split range %s: %w", cidr, err)}
			}
		}
		if split.daemonAppID != nil {
			for _, ip := range split.daemonIPs {
				added, err := engine.addPermitDaemonEgress(split.daemonAppID, ip)
				ids.daemonEgress = append(ids.daemonEgress, added...)
				if err != nil {
					return &splitInstallError{fmt.Errorf("permit daemon egress %s: %w", ip, err)}
				}
			}
		}
		ids.hush, _ = engine.addHush() // the lock holds without it
		// Here, so that a rebuild doesn't let the devices on a shared connection out for a moment.
		if cards != nil {
			added, err := engine.addGuestCards(*cards)
			ids.guestCards, ids.guestCardsKnown = added, err == nil
		}
		return nil
	})
	if err != nil {
		return lockFilterIds{}, err
	}
	return ids, nil
}

// persistentLockFilters is the lock that outlives the process. Permits come
// first, so a lock applied piece by piece never blocks loopback on the way up.
var persistentLockFilters = []struct {
	name string
	key  windows.GUID
	add  func(*wfpEngine) (uint64, error)
}{
	{"permit loopback v4", pangeaPermitLoopbackV4FilterKey, (*wfpEngine).addPermitLoopback},
	{"permit loopback inbound v4", pangeaPermitLoopbackInboundV4FilterKey, (*wfpEngine).addPermitLoopbackInboundV4},
	{"permit loopback subnet v4", pangeaPermitLoopbackNetV4FilterKey, (*wfpEngine).addPermitLoopbackSubnet},
	{"permit loopback subnet inbound v4", pangeaPermitLoopbackNetInV4FilterKey, (*wfpEngine).addPermitLoopbackSubnetInboundV4},
	{"permit loopback v6", pangeaPermitLoopbackV6FilterKey, (*wfpEngine).addPermitLoopbackV6},
	{"permit loopback inbound v6", pangeaPermitLoopbackInboundV6FilterKey, (*wfpEngine).addPermitLoopbackInboundV6},
	{"permit loopback subnet v6", pangeaPermitLoopbackNetV6FilterKey, func(e *wfpEngine) (uint64, error) {
		return e.addPermitLoopbackSubnetV6(cFWPM_LAYER_ALE_AUTH_CONNECT_V6, pangeaPermitLoopbackNetV6FilterKey, "PangeaVPN Allow Loopback Subnet IPv6")
	}},
	{"permit loopback subnet inbound v6", pangeaPermitLoopbackNetInV6FilterKey, func(e *wfpEngine) (uint64, error) {
		return e.addPermitLoopbackSubnetV6(cFWPM_LAYER_ALE_AUTH_RECV_ACCEPT_V6, pangeaPermitLoopbackNetInV6FilterKey, "PangeaVPN Allow Loopback Subnet Inbound IPv6")
	}},
	{"permit DHCP broadcast", pangeaPermitDHCPOutV4FilterKey, (*wfpEngine).addPermitDHCPBroadcast},
	{"permit DHCP reply", pangeaPermitDHCPInV4FilterKey, (*wfpEngine).addPermitDHCPInbound},
	{"block outbound v4", pangeaBlockAllOutboundV4FilterKey, (*wfpEngine).addBlockAllOutbound},
	{"block inbound v4", pangeaBlockAllInboundV4FilterKey, (*wfpEngine).addBlockAllInbound},
	{"block outbound v6", pangeaBlockAllOutboundV6FilterKey, (*wfpEngine).addBlockAllOutboundV6},
	{"block inbound v6", pangeaBlockAllInboundV6FilterKey, (*wfpEngine).addBlockAllInboundV6},
	{"block forward v4", pangeaBlockForwardV4FilterKey, (*wfpEngine).addBlockAllForwardV4},
	{"block forward v6", pangeaBlockForwardV6FilterKey, (*wfpEngine).addBlockAllForwardV6},
	{"block DNS udp", pangeaBlockDNSUDPV4FilterKey, (*wfpEngine).addBlockDNSUDP},
	{"block DNS tcp", pangeaBlockDNSTCPV4FilterKey, (*wfpEngine).addBlockDNSTCP},
	{"block DoT udp", pangeaBlockDoTUDPV4FilterKey, (*wfpEngine).addBlockDoTUDP},
	{"block DoT tcp", pangeaBlockDoTTCPV4FilterKey, (*wfpEngine).addBlockDoTTCP},
}

// v4Permits drops addresses the IPv4-only permit builders cannot express. IPv6
// stays blocked outright, so a transport with a v6 endpoint falls back to v4.
func v4Permits(ips []string) []string {
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		if parsed := net.ParseIP(ip); parsed != nil && parsed.To4() != nil {
			out = append(out, ip)
			continue
		}
		KillSwitchWarn("kill switch: skipping non-IPv4 permit %s (IPv6 is blocked outright)", ip)
	}
	return out
}

func (ks *windowsKillSwitch) Update(ctx context.Context, tunnel TunnelRef) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()

	if !ks.active || ks.engine == nil {
		return fmt.Errorf("kill switch not active")
	}

	luid, err := resolveTunnelLUID(tunnel)
	if err != nil {
		return fmt.Errorf("kill switch update: %w", err)
	}

	// Retire the previous tunnel's permits (e.g. reconnect): a reassigned LUID could inherit them.
	ks.retire(ks.takeTunnelIds())
	if err := ks.retireStale(); err != nil {
		KillSwitchWarn("kill switch update could not retire the previous permits yet: %v", err)
	}

	ks.tunnelLUID = luid
	if err := ks.permitTunnel(luid); err != nil {
		return fmt.Errorf("kill switch update: permit tunnel interface: %w", err)
	}
	ks.reconcileForward()
	ks.followTailscale()
	ks.followGuests()

	// A failed reload must not clobber Active/Locked with the zero value, so
	// skip the save rather than risk reporting a live lock as cleared.
	if _, err := updateTunnelInterfaceState(strings.TrimSpace(tunnel.Name)); err != nil {
		KillSwitchWarn("kill switch update: state reload failed, leaving persisted state untouched: %v", err)
	}

	return nil
}

// permitTunnel lets apps use the tunnel's interface: without it block-all-outbound drops
// every app socket at the ALE_AUTH_CONNECT layer despite a live handshake. ks.mu held.
func (ks *windowsKillSwitch) permitTunnel(luid uint64) error {
	ids, err := ks.engine.addPermitTunnelInterface(luid)
	if err != nil {
		ks.retire(ids)
		return err
	}
	ks.tunnelFilterIds = ids
	return nil
}

// restoreTunnelPermit permits the tunnel that is up if a rebuilt lock lost its permit. On failure
// the lock just holds the tunnel's traffic too, and Reassert tries again. ks.mu held.
func (ks *windowsKillSwitch) restoreTunnelPermit() (ok bool) {
	if ks.tunnelLUID == 0 || len(ks.tunnelFilterIds) > 0 {
		return true
	}
	if err := ks.permitTunnel(ks.tunnelLUID); err != nil {
		KillSwitchWarn("kill switch: the tunnel could not be permitted again: %v", err)
		return false
	}
	return true
}

// takeTunnelIds gives up the tunnel's permits, for the caller to delete, and Tailscale's, which
// followTailscale gives only while there is a tunnel. Guests are held back from here on. ks.mu held.
func (ks *windowsKillSwitch) takeTunnelIds() []uint64 {
	ks.gate.set(0, nil)
	ids := slices.Concat(ks.tunnelFilterIds, ks.tailscaleFilterIds)
	if ks.forwardTunnelFilterId != 0 {
		ids = append(ids, ks.forwardTunnelFilterId)
	}
	ks.tunnelFilterIds, ks.forwardTunnelFilterId = nil, 0
	ks.tailscaleFilterIds, ks.tailscaleLUID = nil, 0
	return ids
}

// retire deletes permits; those that would not go are kept as stale. ks.mu held.
func (ks *windowsKillSwitch) retire(ids []uint64) {
	for _, id := range ids {
		if err := ks.engine.deleteFilter(id); err != nil {
			ks.staleFilterIds = append(ks.staleFilterIds, id)
		}
	}
}

// retireStale tries the stale permits again. Never within a transaction: an abort would bring them
// back after they were forgotten. ks.mu held.
func (ks *windowsKillSwitch) retireStale() error {
	var left []uint64
	var errs []error
	for _, id := range ks.staleFilterIds {
		if err := ks.engine.deleteFilter(id); err != nil {
			left = append(left, id)
			errs = append(errs, fmt.Errorf("%d: %w", id, err))
		}
	}
	ks.staleFilterIds = left
	return errors.Join(errs...)
}

// resolveTunnelLUID prefers the LUID the caller already holds for the live
// device: after a rebuild, a name lookup can still return the dying adapter's index.
func resolveTunnelLUID(tunnel TunnelRef) (uint64, error) {
	if tunnel.WindowsLUID != 0 {
		return tunnel.WindowsLUID, nil
	}

	name := strings.TrimSpace(tunnel.Name)
	if name == "" {
		return 0, fmt.Errorf("tunnel has neither a LUID nor an interface name")
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return 0, fmt.Errorf("resolve interface %q: %w", name, err)
	}
	luid, err := winipcfg.LUIDFromIndex(uint32(iface.Index))
	if err != nil {
		return 0, fmt.Errorf("LUID for %q: %w", name, err)
	}
	return uint64(luid), nil
}

// pangeaPersistentFilterKeys are the well-known keys of every filter that
// outlives the process. Blocks come first so no window drops loopback.
var pangeaPersistentFilterKeys = []windows.GUID{
	pangeaBlockAllOutboundV4FilterKey,
	pangeaBlockAllInboundV4FilterKey,
	pangeaBlockAllOutboundV6FilterKey,
	pangeaBlockAllInboundV6FilterKey,
	pangeaBlockForwardV4FilterKey,
	pangeaBlockForwardV6FilterKey,
	pangeaBlockDNSUDPV4FilterKey,
	pangeaBlockDNSTCPV4FilterKey,
	pangeaBlockDoTUDPV4FilterKey,
	pangeaBlockDoTTCPV4FilterKey,
	pangeaPermitDHCPOutV4FilterKey,
	pangeaPermitDHCPInV4FilterKey,
	pangeaPermitLoopbackV4FilterKey,
	pangeaPermitLoopbackInboundV4FilterKey,
	pangeaPermitLoopbackNetV4FilterKey,
	pangeaPermitLoopbackNetInV4FilterKey,
	pangeaPermitLoopbackV6FilterKey,
	pangeaPermitLoopbackInboundV6FilterKey,
	pangeaPermitLoopbackNetV6FilterKey,
	pangeaPermitLoopbackNetInV6FilterKey,
}

func (ks *windowsKillSwitch) Clear(ctx context.Context) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	return afterLockCleared(ks.disarm())
}

// disarm is Clear's body, run with ks.mu held.
func (ks *windowsKillSwitch) disarm() error {
	// Dropped first: a re-arm after a failed Clear must not bring the permits back.
	ks.split, ks.shared, ks.tunnelLUID = splitPermits{}, nil, 0
	ks.clearing = true
	ks.gate.set(0, nil)
	var errs []string

	// None is held after a restart of the daemon or a failed rebuild, and one from before the filter
	// engine restarted is dead: with it, every Clear would fail.
	engine := ks.engine
	if engine != nil {
		if _, err := engine.filterExistsByKey(pangeaBlockAllOutboundV4FilterKey); err != nil {
			_ = engine.close()
			engine = nil
		}
	}
	held := engine != nil
	if !held {
		ks.engine = nil
		opened, err := openWFPEngine()
		if err != nil {
			return fmt.Errorf("kill switch clear: %w", err)
		}
		engine = opened
	}

	// Sweep the whole sublayer first: engine-keyed permits from a dead daemon
	// are only reachable by enumeration, and the sublayer delete fails while any survive.
	if _, err := engine.deleteFiltersInSublayer(pangeaVPNSublayerKey, anyFilter); err != nil {
		errs = append(errs, fmt.Sprintf("sublayer sweep: %v", err))
	}

	if held { // over another handle the numbers may have become somebody else's
		for name, ids := range map[string][]uint64{
			"endpoint":  ks.endpointFilterIds,
			"lan":       ks.lanFilterIds,
			"tunnel":    ks.tunnelFilterIds,
			"stale":     ks.staleFilterIds,
			"forward":   append(ks.forwardLANFilterIds, ks.forwardTunnelFilterId),
			"Tailscale": ks.tailscaleFilterIds,
			"adapter":   ks.guestCardFilterIds,
			"split":     slices.Concat(ks.splitEgressFilterIds, ks.splitCIDRFilterIds, ks.daemonEgressFilterIds, ks.forwardSplitFilterIds),
		} {
			for _, id := range ids {
				if id == 0 {
					continue
				}
				if err := engine.deleteFilter(id); err != nil {
					errs = append(errs, fmt.Sprintf("%s permit %d: %v", name, id, err))
				}
			}
		}
	}
	for _, key := range append(slices.Clone(pangeaPersistentFilterKeys), pangeaBlockGuestsFilterKey) {
		if err := engine.deleteFilterByKey(key); err != nil {
			errs = append(errs, fmt.Sprintf("filter %v: %v", key, err))
		}
		// Boot-time twins only ever act before BFE is up, so a leftover costs a
		// few seconds at the next boot; it must not strand a user's Disconnect.
		bootKey, _ := bootTimeVariant(key, 0)
		if err := engine.deleteFilterByKey(bootKey); err != nil {
			KillSwitchWarn("kill switch clear: boot-time filter %v: %v", bootKey, err)
		}
	}
	if err := engine.deleteSublayerByKey(pangeaVPNSublayerKey); err != nil {
		errs = append(errs, fmt.Sprintf("sublayer: %v", err))
	}

	if err := engine.close(); err != nil {
		errs = append(errs, fmt.Sprintf("engine close: %v", err))
	}
	ks.engine = nil
	if ks.probe != nil {
		_ = ks.probe.close()
		ks.probe = nil
	}

	// A partial teardown must not report the lock as cleared: leave Active
	// alone so a retry, or reconciliation after a crash here, still locks.
	if len(errs) > 0 {
		return fmt.Errorf("kill switch clear: %s", strings.Join(errs, "; "))
	}

	ks.active = false
	ks.endpointFilterIds = nil
	ks.lanFilterIds = nil
	ks.lastEndpointIPs = nil
	ks.lastAllowLAN = false
	ks.tunnelFilterIds = nil
	ks.staleFilterIds = nil
	ks.forwardTunnelFilterId = 0
	ks.forwardLANFilterIds, ks.forwardLAN = nil, false
	ks.forwardWarned = ""
	ks.appliedSplit = splitPermits{}
	ks.splitEgressFilterIds = nil
	ks.splitCIDRFilterIds = nil
	ks.daemonEgressFilterIds = nil
	ks.forwardSplitFilterIds, ks.forwardSplitCIDRs = nil, nil
	ks.tailscaleFilterIds, ks.tailscaleLUID, ks.tailscaleRetry = nil, 0, tickBackoff{}
	ks.guestsBlocked, ks.guestCards, ks.guestCardFilterIds, ks.guestCardsKnown = false, guestCards{}, nil, false
	ks.guestsRetry, ks.guestCardsWarned = tickBackoff{}, ""

	if err := removeKillSwitchState(); err != nil {
		return fmt.Errorf("kill switch clear: remove state: %w", err)
	}
	return nil
}

// FollowTailscale moves the lock's Tailscale permits to the adapter there is now. The health loop
// calls it on every tick, so after a failure it waits longer each time.
func (ks *windowsKillSwitch) FollowTailscale() {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	if !ks.clearing && ks.tailscaleRetry.due() {
		ks.followTailscale()
	}
}

// followTailscale is FollowTailscale's body, run with ks.mu held. A failure leaves Tailscale
// blocked and the lock as it was. Without a tunnel it stays blocked too: Allow LAN lets Tailscale's
// own packets out to a peer on the LAN, and in some tailnets every lookup goes that way.
func (ks *windowsKillSwitch) followTailscale() {
	if !ks.active || ks.engine == nil {
		return
	}
	var luid uint64
	if len(ks.tunnelFilterIds) > 0 {
		luid = tailscaleAdapter()
	}
	if luid == ks.tailscaleLUID {
		return
	}
	ids, err := ks.swapFilters(ks.tailscaleFilterIds, func() ([]uint64, error) {
		if luid == 0 {
			return nil, nil
		}
		return ks.engine.addPermitTailscale(luid)
	})
	ks.tailscaleRetry.done(err == nil)
	if err != nil {
		if note := err.Error(); note != ks.tailscaleWarned {
			ks.tailscaleWarned = note
			KillSwitchWarn("kill switch: Tailscale's adapter could not be permitted: %v", err)
		}
		return
	}
	ks.tailscaleFilterIds, ks.tailscaleLUID, ks.tailscaleWarned = ids, luid, ""
}

// Active also counts a lock left by a previous process, but only a whole one: with one filter
// missing, all IPv6 may be open, say.
func (ks *windowsKillSwitch) Active() bool {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	if ks.active {
		return true
	}
	missing, err := ks.hasFilter(false, pangeaPersistentFilterKeys...)
	return err == nil && !missing
}

// HasRemnants goes by the saved state while BFE can't be asked: the filters come back with it.
func (ks *windowsKillSwitch) HasRemnants() bool {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	if ks.active {
		return true
	}
	found, err := ks.hasFilter(true, append(slices.Clone(pangeaPersistentFilterKeys), pangeaBlockGuestsFilterKey)...)
	if err != nil {
		st, stateErr := loadKillSwitchState()
		return stateErr == nil && st.Active
	}
	return found
}

// hasFilter asks BFE whether any of keys is installed or, with live false, missing. ks.mu held.
func (ks *windowsKillSwitch) hasFilter(live bool, keys ...windows.GUID) (bool, error) {
	if ks.probe == nil {
		engine, err := openWFPEngine()
		if err != nil {
			return false, err
		}
		ks.probe = engine
	}
	for _, key := range keys {
		got, err := ks.probe.filterExistsByKey(key)
		if err != nil {
			_ = ks.probe.close()
			ks.probe = nil
			return false, err
		}
		if got == live {
			return true, nil
		}
	}
	return false, nil
}

// reconcileForward brings the forward permits in line with the host's: the tunnel, the LAN ranges
// and the split ranges. What fails stays blocked for guests, as the forward blocks never come
// down for it, and is tried again on the next arm, Update or Reassert.
func (ks *windowsKillSwitch) reconcileForward() (ok bool) {
	var errs []error
	if ks.tunnelLUID != 0 && ks.forwardTunnelFilterId == 0 {
		errs = append(errs, ks.permitForwardingToTunnel(ks.tunnelLUID))
	}
	if ks.forwardLAN != ks.lastAllowLAN {
		errs = append(errs, ks.swapForwardLANPermits(ks.lastAllowLAN))
	}
	if !slices.Equal(ks.forwardSplitCIDRs, ks.appliedSplit.CIDRs) {
		errs = append(errs, ks.swapForwardSplitPermits(ks.appliedSplit.CIDRs))
	}
	note := ""
	if err := errors.Join(errs...); err != nil {
		note = err.Error()
	}
	if note != "" && note != ks.forwardWarned {
		KillSwitchWarn("kill switch: WSL2/Hyper-V guests cannot follow the host's permits (%s); what they forward stays blocked there", note)
	}
	ks.forwardWarned = note
	return note == ""
}

// permitForwardingToTunnel lets guest traffic the host forwards leave through the tunnel.
func (ks *windowsKillSwitch) permitForwardingToTunnel(luid uint64) error {
	index, err := interfaceIndexForLUID(luid)
	if err != nil {
		return fmt.Errorf("interface index for LUID %d: %w", luid, err)
	}
	id, err := ks.engine.addPermitForwardToInterface(index)
	if err != nil {
		return fmt.Errorf("permit forwarding to tunnel: %w", err)
	}
	ks.forwardTunnelFilterId = id
	return nil
}

// swapForwardLANPermits mirrors the ALE LAN permits at the forward layer in a
// transaction of their own, so a failure there cannot take the main lock down.
func (ks *windowsKillSwitch) swapForwardLANPermits(allowLAN bool) error {
	ids, err := ks.swapFilters(ks.forwardLANFilterIds, func() ([]uint64, error) {
		ids := make([]uint64, 0, len(LANAllowPrefixes))
		if !allowLAN {
			return ids, nil
		}
		for _, cidr := range LANAllowPrefixes {
			id, err := ks.engine.addPermitForwardIPv4Subnet(cidr)
			if err != nil {
				return ids, fmt.Errorf("permit forwarding to LAN %s: %w", cidr, err)
			}
			ids = append(ids, id)
		}
		return ids, nil
	})
	if err != nil {
		return err
	}
	ks.forwardLANFilterIds, ks.forwardLAN = ids, allowLAN
	return nil
}

// installBootTimeLock adds boot-time twins of the persistent set so the lock
// also holds between stack start and BFE start. Best-effort, warned once.
func (ks *windowsKillSwitch) installBootTimeLock() {
	if ks.bootTimeFailed {
		return
	}
	if err := installBootTimeTwins(ks.engine); err != nil {
		ks.bootTimeFailed = true
		KillSwitchWarn("kill switch: boot-time filters not installed (%v); the lock starts when BFE does", err)
	}
}

// installBootTimeTwins replaces the previous build's boot-time set by key in
// one transaction, the same way installWindowsLock treats the persistent set.
func installBootTimeTwins(engine *wfpEngine) error {
	view := engine.bootTimeView()
	return engine.transact(func(unit func(func() error) error) error {
		for _, step := range persistentLockFilters {
			if err := unit(func() error {
				bootKey, _ := bootTimeVariant(step.key, 0)
				if err := engine.deleteFilterByKey(bootKey); err != nil {
					return fmt.Errorf("retire boot-time filter %v: %w", bootKey, err)
				}
				if _, err := step.add(view); err != nil {
					return fmt.Errorf("%s (boot-time): %w", step.name, err)
				}
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	})
}

// DropTunnelPermit retires the tunnel permits while the lock stays armed, so a
// reassigned LUID cannot inherit them from a session that is over.
func (ks *windowsKillSwitch) DropTunnelPermit(_ context.Context) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()

	// Also with the lock down for now, or its rebuild would permit the LUID again.
	ks.tunnelLUID = 0
	if ks.engine == nil {
		return ks.dropTunnelPermitUnheld()
	}
	ks.retire(ks.takeTunnelIds())
	if err := ks.retireStale(); err != nil {
		return fmt.Errorf("kill switch drop tunnel: %w", err)
	}
	if _, err := updateTunnelInterfaceState(""); err != nil {
		KillSwitchWarn("kill switch drop tunnel: state reload failed, leaving persisted state untouched: %v", err)
	}
	return nil
}

// dropTunnelPermitUnheld is DropTunnelPermit while a failed rebuild has left this process without a
// handle: the permits outlive that, and it is the adapter that is about to go. ks.mu held.
func (ks *windowsKillSwitch) dropTunnelPermitUnheld() error {
	ids := ks.takeTunnelIds()
	if len(ids) == 0 {
		return nil
	}
	engine, err := openWFPEngine()
	if err == nil {
		// Only what is ours: an engine that has restarted may have given the numbers to others.
		_, err = engine.deleteFiltersInSublayer(pangeaVPNSublayerKey, func(f *wtFwpmFilter0) bool {
			return isEphemeralFilter(f) && slices.Contains(ids, f.filterID)
		})
		_ = engine.close()
	}
	if err != nil {
		ks.tunnelFilterIds = ids // for the next try; a rebuild sweeps them anyway
		return fmt.Errorf("kill switch drop tunnel: %w", err)
	}
	return nil
}

// SetSplitEgress permits the daemon image's off-tunnel sockets for bypassed flows.
func (ks *windowsKillSwitch) SetSplitEgress(_ context.Context, on bool) error {
	ks.mu.Lock()
	defer ks.mu.Unlock()
	next := ks.split.clone()
	next.Egress = on
	return ks.setSplit(next)
}

// SetSplitCIDRs permits the excluded destination ranges, resolvers excepted.
func (ks *windowsKillSwitch) SetSplitCIDRs(_ context.Context, cidrs []string) error {
	normalized, err := normalizeSplitCIDRs(cidrs)
	if err != nil {
		return fmt.Errorf("kill switch split permits: %w", err)
	}
	ks.mu.Lock()
	defer ks.mu.Unlock()
	next := ks.split.clone()
	next.CIDRs = normalized
	return ks.setSplit(next)
}

// setSplit swaps the split filters on an armed lock; an idle switch, or one that is being
// cleared, only records next for the next fresh arm. Run with ks.mu held.
func (ks *windowsKillSwitch) setSplit(next splitPermits) error {
	if !ks.active || ks.engine == nil || ks.clearing {
		ks.split = next
		return nil
	}
	if err := ks.applySplit(next); err != nil {
		ks.split = narrowedSplit(ks.appliedSplit, next)
		return err
	}
	ks.split = next
	return nil
}

// reconcileSplit brings the split filters back to what is wanted after a re-arm,
// so a failed narrowing (a Lockdown disconnect, say) is retried here.
func (ks *windowsKillSwitch) reconcileSplit() {
	if err := ks.applySplit(ks.split); err != nil {
		KillSwitchWarn("kill switch re-arm: split-tunnel permits could not be brought in line: %v", err)
	}
}

// applySplit swaps whichever half of the split filters differs from want.
func (ks *windowsKillSwitch) applySplit(want splitPermits) error {
	var errs []error
	if want.Egress != ks.appliedSplit.Egress {
		if err := ks.swapSplitEgress(want.Egress); err != nil {
			errs = append(errs, err)
		}
	}
	cidrs := renderableSplitCIDRs(want.CIDRs)
	if !slices.Equal(cidrs, ks.appliedSplit.CIDRs) {
		if err := ks.swapSplitCIDRs(cidrs); err != nil {
			errs = append(errs, err)
		}
	}
	daemonIPs := renderableDaemonIPs(want.DaemonIPs, true)
	if !slices.Equal(daemonIPs, ks.appliedSplit.DaemonIPs) {
		if err := ks.swapDaemonEgress(daemonIPs); err != nil {
			errs = append(errs, err)
		}
	}
	// Mirrors what the host lock permits, never more.
	ks.reconcileForward()
	ks.followGuests()
	return errors.Join(errs...)
}

func (ks *windowsKillSwitch) swapSplitEgress(on bool) error {
	var appID *wtFwpByteBlob
	if on {
		blob, free, err := daemonAppID()
		if err != nil {
			return fmt.Errorf("kill switch split egress: %w", err)
		}
		defer free()
		appID = blob
	}
	ids, err := ks.swapFilters(ks.splitEgressFilterIds, func() ([]uint64, error) {
		if !on {
			return nil, nil
		}
		return ks.engine.addPermitSplitEgress(appID, ks.tunnelLUID)
	})
	if err != nil {
		return fmt.Errorf("kill switch split egress: %w", err)
	}
	ks.splitEgressFilterIds = ids
	ks.appliedSplit.Egress = on
	return nil
}

func (ks *windowsKillSwitch) swapDaemonEgress(ips []string) error {
	var appID *wtFwpByteBlob
	if len(ips) > 0 {
		blob, free, err := daemonAppID()
		if err != nil {
			return fmt.Errorf("kill switch daemon egress: %w", err)
		}
		defer free()
		appID = blob
	}
	ids, err := ks.swapFilters(ks.daemonEgressFilterIds, func() ([]uint64, error) {
		var ids []uint64
		for _, ip := range ips {
			added, err := ks.engine.addPermitDaemonEgress(appID, ip)
			ids = append(ids, added...)
			if err != nil {
				return ids, fmt.Errorf("permit daemon egress %s: %w", ip, err)
			}
		}
		return ids, nil
	})
	if err != nil {
		return fmt.Errorf("kill switch daemon egress: %w", err)
	}
	ks.daemonEgressFilterIds = ids
	ks.appliedSplit.DaemonIPs = slices.Clone(ips)
	return nil
}

// SetDaemonEgress permits hosts' addresses to the daemon image's sockets only, and
// retires any all-app endpoint permit an earlier arm gave the same address.
func (ks *windowsKillSwitch) SetDaemonEgress(ctx context.Context, hosts, dedicated []string) error {
	ips := resolveDaemonEgressHosts(ctx, hosts, dedicated)
	ks.mu.Lock()
	defer ks.mu.Unlock()
	ks.shared = unionSorted(ks.shared, ips)
	next := ks.split.clone()
	next.DaemonIPs = ips
	err := ks.setSplit(next)
	if ks.active && ks.engine != nil && !ks.clearing && len(withoutDaemonIPs(ks.lastEndpointIPs, ks.shared)) != len(ks.lastEndpointIPs) {
		err = errors.Join(err, ks.arm(ctx, ks.lastEndpointIPs, ks.lastAllowLAN, false))
	}
	return err
}

func (ks *windowsKillSwitch) swapSplitCIDRs(cidrs []string) error {
	ids, err := ks.swapFilters(ks.splitCIDRFilterIds, func() ([]uint64, error) {
		var ids []uint64
		for _, cidr := range cidrs {
			added, err := ks.engine.addPermitSplitCIDR(cidr)
			ids = append(ids, added...)
			if err != nil {
				return ids, fmt.Errorf("permit split range %s: %w", cidr, err)
			}
		}
		return ids, nil
	})
	if err != nil {
		return fmt.Errorf("kill switch split ranges: %w", err)
	}
	ks.splitCIDRFilterIds = ids
	ks.appliedSplit.CIDRs = slices.Clone(cidrs)
	return nil
}

// swapForwardSplitPermits mirrors the split ranges at the forward layer in their
// own transaction: on failure guests just can't reach them.
func (ks *windowsKillSwitch) swapForwardSplitPermits(cidrs []string) error {
	ids, err := ks.swapFilters(ks.forwardSplitFilterIds, func() ([]uint64, error) {
		ids := make([]uint64, 0, len(cidrs))
		for _, cidr := range cidrs {
			id, err := ks.engine.addPermitForwardSplitCIDR(cidr)
			if err != nil {
				return ids, fmt.Errorf("permit forwarding to split range %s: %w", cidr, err)
			}
			ids = append(ids, id)
		}
		return ids, nil
	})
	if err != nil {
		return err
	}
	ks.forwardSplitFilterIds = ids
	ks.forwardSplitCIDRs = slices.Clone(cidrs)
	return nil
}

// swapFilters adds the new filters and retires old in one transaction, new in
// before old out; after any failure none of the new ones is left. It takes them
// back itself, as a change applied piece by piece has no transaction to do so.
func (ks *windowsKillSwitch) swapFilters(old []uint64, add func() ([]uint64, error)) ([]uint64, error) {
	var ids []uint64
	err := ks.engine.transact(func(func(func() error) error) error {
		var err error
		if ids, err = add(); err != nil {
			ks.retire(ids)
			return err
		}
		for _, id := range old {
			if err := ks.engine.deleteFilter(id); err != nil {
				ks.retire(ids)
				return fmt.Errorf("retire permit %d: %w", id, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// splitSpec resolves what a fresh arm re-adds for want, the app id outside the
// transaction; release frees that BFE-allocated id once the arm is done.
func (ks *windowsKillSwitch) splitSpec(want splitPermits) (windowsSplitSpec, func()) {
	spec := windowsSplitSpec{tunnelLUID: ks.tunnelLUID, cidrs: renderableSplitCIDRs(want.CIDRs)}
	var frees []func()
	release := func() {
		for _, free := range frees {
			free()
		}
	}
	if want.Egress {
		appID, free, err := daemonAppID()
		if err != nil {
			KillSwitchWarn("kill switch enable: split-tunnel egress permit unavailable: %v", err)
		} else {
			spec.appID = appID
			frees = append(frees, free)
		}
	}
	if ips := renderableDaemonIPs(want.DaemonIPs, true); len(ips) > 0 {
		appID, free, err := daemonAppID()
		if err != nil {
			KillSwitchWarn("kill switch enable: daemon-only egress permits unavailable: %v", err)
		} else {
			spec.daemonAppID, spec.daemonIPs = appID, ips
			frees = append(frees, free)
		}
	}
	return spec, release
}

func daemonAppID() (*wtFwpByteBlob, func(), error) {
	image, err := splitEgressImage()
	if err != nil {
		return nil, nil, fmt.Errorf("daemon image: %w", err)
	}
	return wfpAppID(image)
}
