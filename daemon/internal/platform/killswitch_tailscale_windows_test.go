//go:build windows && (amd64 || arm64)

package platform

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

const tailscalePermitName = "PangeaVPN Allow Tailscale"

// assertTailscalePermits checks the engine holds exactly the four permits for luid, or none for 0.
func (h *windowsSplitHarness) assertTailscalePermits(luid uint64) {
	h.t.Helper()
	filters := h.bfe.withPrefix(tailscalePermitName)
	if !slices.Equal(filterIDs(filters), sortedIDs(h.ks.tailscaleFilterIds)) {
		h.t.Fatalf("tracked ids %v, installed %v", h.ks.tailscaleFilterIds, filterIDs(filters))
	}
	if luid == 0 {
		if len(filters) != 0 {
			h.t.Fatalf("%d Tailscale permits without an adapter", len(filters))
		}
		return
	}
	layers := map[windows.GUID]bool{}
	for _, f := range filters {
		layers[f.layer] = true
		if f.action != cFWP_ACTION_PERMIT || f.weight != weightTrustedPermit || !isEphemeralFilter(&wtFwpmFilter0{flags: f.flags}) {
			h.t.Errorf("%q: weight=%d action=%#x flags=%#x, want an ephemeral permit above the DNS block", f.name, f.weight, f.action, f.flags)
		}
		if c := f.conditions[0]; c.field != cFWPM_CONDITION_IP_LOCAL_INTERFACE || c.match != cFWP_MATCH_EQUAL || c.value != luid {
			h.t.Errorf("%q is not tied to adapter %d: %+v", f.name, luid, c)
		}
		remotes := f.conditions[1:]
		for _, c := range remotes {
			if c.field != cFWPM_CONDITION_IP_REMOTE_ADDRESS || c.match != cFWP_MATCH_EQUAL {
				h.t.Errorf("%q: condition %+v, want a remote address", f.name, c)
			}
		}
		switch f.layer {
		case cFWPM_LAYER_ALE_AUTH_CONNECT_V6, cFWPM_LAYER_ALE_AUTH_RECV_ACCEPT_V6:
			if len(remotes) != 1 || remotes[0].kind != cFWP_V6_ADDR_MASK || remotes[0].addr6.prefixLength != 48 ||
				remotes[0].addr6.addr != tailscaleDestinationV6.Addr().As16() {
				h.t.Errorf("%q: remotes %+v, want only the tailnet's /48", f.name, remotes)
			}
		default:
			if len(remotes) != len(tailscaleDestinations) {
				h.t.Fatalf("%q: %d remotes, want %d", f.name, len(remotes), len(tailscaleDestinations))
			}
			for i, dst := range tailscaleDestinations {
				want, err := parseV4CIDRAddrMask(dst.String())
				if err != nil {
					h.t.Fatal(err)
				}
				if remotes[i].kind != cFWP_V4_ADDR_MASK || remotes[i].addr != want {
					h.t.Errorf("%q: remote %d = %+v, want %s", f.name, i, remotes[i], dst)
				}
			}
		}
	}
	if len(filters) != 4 || len(layers) != 4 {
		h.t.Fatalf("%d permits on %d layers, want one each way for IPv4 and IPv6", len(filters), len(layers))
	}
}

func TestWindowsLockFollowsTheTailscaleAdapter(t *testing.T) {
	h := newWindowsSplitHarness(t)
	h.ks.FollowTailscale()
	if h.opened != 0 {
		t.Fatal("an idle lock opened the filter engine")
	}

	h.tailscale = 77
	h.arm([]string{"203.0.113.5"}, false)
	h.assertTailscalePermits(77)

	ops := len(h.bfe.ops)
	h.ks.FollowTailscale()
	h.arm([]string{"203.0.113.5"}, false)
	if got := h.bfe.ops[ops:]; len(got) != 0 {
		t.Fatalf("nothing changed, yet the engine saw %v", got)
	}

	// Its service restarted: same adapter to the user, another LUID.
	h.tailscale = 88
	h.ks.FollowTailscale()
	h.assertTailscalePermits(88)
	h.arm([]string{"203.0.113.9"}, true)
	h.assertTailscalePermits(88)

	h.tailscale = 0
	h.ks.FollowTailscale()
	h.assertTailscalePermits(0)

	h.tailscale = 99
	h.ks.FollowTailscale()
	h.assertTailscalePermits(99)
	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.assertTailscalePermits(0)
}

// A rebuilt lock sweeps every permit, so the one tracked for the same adapter is no longer there.
func TestWindowsFreshArmPutsTheTailscalePermitsBack(t *testing.T) {
	h := newWindowsSplitHarness(t)
	h.tailscale = 77
	h.arm([]string{"203.0.113.5"}, false)
	for id, f := range h.bfe.installed {
		if f.key == pangeaBlockAllOutboundV4FilterKey {
			delete(h.bfe.installed, id)
		}
	}
	h.arm([]string{"203.0.113.5"}, false)
	h.assertTailscalePermits(77)
}

func TestWindowsLockHoldsWhenTailscaleCannotBePermitted(t *testing.T) {
	h := newWindowsSplitHarness(t)
	h.tailscale = 77
	refuse := true
	h.bfe.failAdd = func(name string) bool { return refuse && strings.HasPrefix(name, tailscalePermitName+" IPv6") }
	h.arm([]string{"203.0.113.5"}, false)
	if !h.ks.active || h.bfe.byKey(pangeaBlockAllOutboundV4FilterKey) == nil {
		t.Fatal("the lock is not armed")
	}
	h.assertTailscalePermits(0)
	h.ks.FollowTailscale()
	h.ks.FollowTailscale()
	if len(h.warnings) != 1 {
		t.Fatalf("warnings = %q, want the failure told once", h.warnings)
	}
	refuse = false
	h.ks.FollowTailscale()
	h.assertTailscalePermits(77)
}
