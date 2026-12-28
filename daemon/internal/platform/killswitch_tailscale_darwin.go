package platform

import (
	"context"
	"fmt"
	"log"
	"net/netip"
	"os/exec"
	"slices"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/splittunnel/egress"
)

// Seams for tests: what finds Tailscale, loads its rules, lists the Mac's own addresses, ends the
// flows steered from some of them, and has the Mac ready for steering while that lasts.
var (
	findTailscale    = FindTailscale
	pfLoadTailscale  = loadPFTailscale
	pfLocalAddrs     = pfKillLocalAddrs
	pfEndSteered     = endPFSteeredStates
	readyForSteering = steeringNeeds(egress.ScopedDefaultKeeper(log.Printf), steeringOffload.allow)
)

// steeringNeeds is what the rules can't do alone. Without a scoped default route Tailscale's packets
// never get as far as them: with the tunnel's routes in, macOS finds a socket tied to the physical
// interface no way out of it. And with TCP offload on, its relayed traffic crawls (tcpOffload).
func steeringNeeds(scopedDefault, offload func(bool)) func(steering bool) {
	return func(steering bool) {
		scopedDefault(steering)
		offload(!steering)
	}
}

// FollowTailscale brings the lock's Tailscale rules in line with the client there is now.
func (ks *darwinKillSwitch) FollowTailscale() {
	ks.opMu.Lock()
	defer ks.opMu.Unlock()
	active, _ := ks.snapshotState()
	if !active {
		readyForSteering(false) // that can have failed when the lock went
	}
	if !active || ks.clearing {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), pfProbeTimeout)
	defer cancel()
	if want := tailscaleBeside(ks.tunnel); want != ks.tailscale {
		ks.applyTailscale(ctx, want)
	} else {
		ks.endLostSteered(ctx)
		readyForSteering(want.steers()) // the network may have changed
	}
}

func tailscaleBeside(tunnel string) pfTailscale {
	running, utun := findTailscale()
	return pfTailscale{Running: running, Interface: utun, Tunnel: tunnel}
}

// applyTailscale loads the rules for want, opMu held. A failure leaves the anchors empty: Tailscale
// stays blocked, and the lock is as it would be without it.
func (ks *darwinKillSwitch) applyTailscale(ctx context.Context, want pfTailscale) {
	had := ks.tailscale
	err := pfLoadTailscale(ctx, want)
	if err == nil {
		ks.tailscale, ks.tailscaleWarned = want, ""
	} else {
		ks.tailscale = pfTailscale{}
		if ferr := pfLoadTailscale(ctx, pfTailscale{}); ferr != nil {
			err = fmt.Errorf("%w; emptying its rules also failed: %v", err, ferr)
		}
		// The health loop tries again every few seconds; one line is enough.
		if note := err.Error(); note != ks.tailscaleWarned {
			ks.tailscaleWarned = note
			KillSwitchWarn("kill switch: Tailscale could not be let through: %v", err)
		}
	}
	if had.steers() && (!ks.tailscale.steers() || ks.tailscale.Tunnel != had.Tunnel) {
		ks.endSteered(ctx, had.Tunnel)
	}
	ks.endLostSteered(ctx)
	readyForSteering(ks.tailscale.steers())
}

// endSteered ends all that was steered into tunnel, opMu held. Those flows carry the address the
// tunnel had, and pf never drops one that is still in use.
func (ks *darwinKillSwitch) endSteered(ctx context.Context, tunnel string) {
	locals, err := pfLocalAddrs(tunnel)
	if err != nil {
		KillSwitchWarn("kill switch: could not list local addresses to end Tailscale's flows: %v", err)
		locals = ks.steeredFrom
	}
	pfEndSteered(ctx, tunnel, unionAddrs(ks.steeredFrom, locals))
	ks.steeredFrom = locals
}

// endLostSteered ends what was steered from an address the Mac no longer has, opMu held. Tailscale
// keeps its port on a new network, and pf refuses it that port in the tunnel while the old flow,
// which the other side's packets keep alive, has it.
func (ks *darwinKillSwitch) endLostSteered(ctx context.Context) {
	if !ks.tailscale.steers() {
		return
	}
	locals, err := pfLocalAddrs(ks.tailscale.Tunnel)
	if err != nil {
		return // the next round has another go
	}
	lost := slices.DeleteFunc(slices.Clone(ks.steeredFrom), func(a netip.Addr) bool { return slices.Contains(locals, a) })
	if len(lost) > 0 {
		pfEndSteered(ctx, ks.tailscale.Tunnel, lost)
	}
	ks.steeredFrom = locals
}

func unionAddrs(a, b []netip.Addr) []netip.Addr {
	out := slices.Concat(a, b)
	slices.SortFunc(out, netip.Addr.Compare)
	return slices.Compact(out)
}

// loadPFTailscale swaps t's rules into their anchors, straight from memory. Steering starts last
// and stops first, so nothing is sent into the tunnel without the rules that go with it there.
func loadPFTailscale(ctx context.Context, t pfTailscale) error {
	if err := t.valid(); err != nil {
		return err
	}
	steer := pfAnchorName + "/" + pfSteerAnchor
	for _, a := range []struct {
		name  string
		rules []string
	}{
		{steer, nil},
		{pfTranslationAnchor, pfTranslationRules(t)},
		{pfAnchorName + "/" + pfTailscaleAnchor, pfTailscaleRules(t)},
		{steer, pfSteerRules(t)},
	} {
		if err := loadPFAnchorRules(ctx, a.name, a.rules); err != nil {
			return err
		}
	}
	return nil
}

func endPFSteeredStates(ctx context.Context, tunnel string, from []netip.Addr) {
	for _, args := range pfEndSteeredArgs(tunnel, from) {
		if out, err := exec.CommandContext(ctx, "pfctl", args...).CombinedOutput(); err != nil {
			KillSwitchWarn("kill switch: could not end Tailscale's flows %v: %v (%s)", args, err, strings.TrimSpace(string(out)))
		}
	}
}
