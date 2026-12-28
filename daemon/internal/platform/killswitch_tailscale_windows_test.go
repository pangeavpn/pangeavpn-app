//go:build windows && (amd64 || arm64)

package platform

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

const tailscalePermitName = "PangeaVPN Allow Tailscale"

// assertTailscalePermits checks the engine holds exactly the five permits for luid, or none for 0.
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
		case cFWPM_LAYER_ALE_AUTH_CONNECT_V6, cFWPM_LAYER_ALE_AUTH_RECV_ACCEPT_V6, cFWPM_LAYER_OUTBOUND_TRANSPORT_V6:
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
	if len(filters) != 5 || len(layers) != 5 {
		h.t.Fatalf("%d permits on %d layers, want one each way for IPv4 and IPv6, and one for IPv6 packets", len(filters), len(layers))
	}
}

// tunnelUp has the service bring a tunnel up under the lock.
func (h *windowsSplitHarness) tunnelUp() {
	h.t.Helper()
	if err := h.ks.Update(h.t.Context(), TunnelRef{Name: "wg0", WindowsLUID: 0x5001}); err != nil {
		h.t.Fatal(err)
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
	h.tunnelUp()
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

// With no tunnel, what goes into Tailscale's adapter can come out of the network card: under Allow
// LAN, to a peer that is on the LAN too. The lookups of a tailnet with its own resolver did.
func TestWindowsTailscaleIsBlockedWithoutATunnel(t *testing.T) {
	h := newReassertHarness(t)
	h.tailscale = 77
	stays := func(after string, luid uint64) {
		t.Helper()
		h.ks.FollowTailscale()
		if _, err := h.ks.Reassert(t.Context()); err != nil {
			t.Fatalf("%s: %v", after, err)
		}
		if h.ks.tailscaleLUID != luid {
			t.Fatalf("%s: adapter %d permitted, want %d", after, h.ks.tailscaleLUID, luid)
		}
		h.assertTailscalePermits(luid)
	}
	h.arm([]string{"203.0.113.5"}, true)
	stays("a lock before the first tunnel", 0)
	h.tunnelUp()
	h.assertTailscalePermits(77) // at once, not a tick later
	stays("a tunnel", 77)

	if err := h.ks.DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.assertTailscalePermits(0)
	stays("its end", 0)
	h.arm([]string{"203.0.113.9"}, true)
	stays("a re-arm", 0)
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV6FilterKey)
	stays("a rebuild", 0)
	h.tunnelUp()
	stays("the next tunnel", 77)

	h.bfe.failAdd = func(name string) bool { return name == tunnelName }
	if err := h.ks.Update(t.Context(), TunnelRef{Name: "wg0", WindowsLUID: 0x5002}); err == nil {
		t.Fatal("Update reported success with the tunnel's permit refused")
	}
	h.assertTailscalePermits(0)
	stays("a tunnel that could not be permitted", 0)

	h.bfe.failAdd = nil
	h.tunnelUp()
	stays("another tunnel", 77)
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV6FilterKey)
	h.bfe.failAdd = func(name string) bool { return name == blockIPv6 }
	if _, err := h.ks.Reassert(t.Context()); err == nil || len(h.bfe.withPrefix(tailscalePermitName)) != 5 {
		t.Fatalf("Reassert = %v with a block refused; the rest of the test would prove nothing", err)
	}
	if err := h.ks.DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.assertTailscalePermits(0)
}

// A rebuilt lock sweeps every permit, so the one tracked for the same adapter is no longer there.
func TestWindowsFreshArmPutsTheTailscalePermitsBack(t *testing.T) {
	h := newWindowsSplitHarness(t)
	h.tailscale = 77
	h.arm([]string{"203.0.113.5"}, false)
	h.tunnelUp()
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
	h.tunnelUp()
	if !h.ks.active || h.bfe.byKey(pangeaBlockAllOutboundV4FilterKey) == nil {
		t.Fatal("the lock is not armed")
	}
	h.assertTailscalePermits(0)
	h.bfe.ops = nil
	for range 100 {
		h.ks.FollowTailscale()
	}
	if tries := len(transactions(h.bfe.ops)); tries < 5 || tries > 10 {
		t.Fatalf("%d tries in 100 ticks", tries)
	}
	if len(h.warnings) != 1 {
		t.Fatalf("warnings = %q, want the failure told once", h.warnings)
	}
	refuse = false
	for range maxTicksOut + 1 {
		h.ks.FollowTailscale()
	}
	h.assertTailscalePermits(77)
}

// A BFE that takes changes only piece by piece keeps what came before the piece it refuses. That
// used to add three permits every three seconds, and none of them was ever taken out again.
func TestWindowsRefusedTailscalePermitLeavesNothingBehind(t *testing.T) {
	h := newWindowsSplitHarness(t)
	h.arm([]string{"203.0.113.5"}, false)
	h.tunnelUp()
	before := len(h.bfe.installed)
	h.bfe.commitLimit = 2
	refused := tailscalePermitName + " IPv6 Inbound"
	h.bfe.failAdd = func(name string) bool { return !h.bfe.inTxn && name == refused }
	h.tailscale = 77
	for range 20 {
		h.ks.FollowTailscale()
		h.assertTailscalePermits(0)
	}
	if len(h.bfe.installed) != before {
		t.Fatalf("%d filters installed, want the %d from before", len(h.bfe.installed), before)
	}
	refused = ""
	for range maxTicksOut + 1 {
		h.ks.FollowTailscale()
	}
	h.assertTailscalePermits(77)
}

func TestWindowsReassertPutsTheTailscalePermitsBack(t *testing.T) {
	h := newReassertHarness(t)
	h.tailscale = 77
	h.connect()
	h.bfe.unreachable = true
	if _, err := h.ks.Reassert(t.Context()); err == nil {
		t.Fatal("Reassert reported success with no filter engine")
	}
	clear(h.bfe.installed)
	h.bfe.unreachable, h.tailscale = false, 88
	h.reassert(true)
	h.assertConnected()
	h.assertTailscalePermits(88)

	h.bfe.failDelete = func(f *fakeFilter) bool { return f.key == pangeaBlockAllOutboundV4FilterKey }
	if err := h.ks.Clear(t.Context()); err == nil {
		t.Fatal("Clear reported success with a block left")
	}
	h.tailscale = 99
	h.ks.FollowTailscale()
	if n := len(h.bfe.withPrefix(tailscalePermitName)); n != 0 {
		t.Fatalf("%d Tailscale permits came in after a Clear", n)
	}
}
