package platform

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/splittunnel/egress"
)

// Seams for tests: what finds Tailscale, loads its rules, ends the tunnel's own states, and has the
// Mac ready for steering while that lasts.
var (
	findTailscale     = FindTailscale
	pfLoadTailscale   = loadPFTailscale
	pfFlushIfaceState = flushPFInterfaceStates
	readyForSteering  = steeringNeeds(egress.ScopedDefaultKeeper(log.Printf), steeringOffload.allow)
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
	if active, _ := ks.snapshotState(); !active || ks.clearing {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), pfProbeTimeout)
	defer cancel()
	if want := tailscaleBeside(ks.tunnel); want != ks.tailscale {
		ks.applyTailscale(ctx, want)
	} else {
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
	// They carry the address the tunnel had, and pf never drops one that is still in use.
	if had.steers() && (!ks.tailscale.steers() || ks.tailscale.Tunnel != had.Tunnel) {
		pfFlushIfaceState(ctx, had.Tunnel)
	}
	readyForSteering(ks.tailscale.steers())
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

// flushPFInterfaceStates ends the states bound to iface alone, which only steered flows have.
func flushPFInterfaceStates(ctx context.Context, iface string) {
	if out, err := exec.CommandContext(ctx, "pfctl", "-i", iface, "-F", "states").CombinedOutput(); err != nil {
		KillSwitchWarn("kill switch: could not end the states on %s: %v (%s)", iface, err, strings.TrimSpace(string(out)))
	}
}
