//go:build windows && (amd64 || arm64)

package platform

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

const (
	tunnelName       = "PangeaVPN Allow Tunnel Interface"
	guestsToTunnel   = "PangeaVPN Allow Forwarding To Tunnel"
	guestsToLANStart = "PangeaVPN Allow Forwarding To LAN "
)

// newReassertHarness is the split harness without the registry behind afterLockArmed.
func newReassertHarness(t *testing.T) *windowsSplitHarness {
	h := newWindowsSplitHarness(t)
	prev := wcmBadStateStore
	t.Cleanup(func() { wcmBadStateStore = prev })
	wcmBadStateStore = &fakeBadStatePolicy{}
	return h
}

func (h *windowsSplitHarness) reassert(wantRestored bool) {
	h.t.Helper()
	restored, err := h.ks.Reassert(h.t.Context())
	if err != nil || restored != wantRestored {
		h.t.Fatalf("Reassert = %v, %v; want %v", restored, err, wantRestored)
	}
}

// connect arms a Lockdown lock with everything on it: Allow LAN, a tunnel, split permits.
func (h *windowsSplitHarness) connect() {
	h.t.Helper()
	if err := h.ks.Enable(h.t.Context(), []string{"203.0.113.5"}, true, true); err != nil {
		h.t.Fatal(err)
	}
	if err := h.ks.Update(h.t.Context(), TunnelRef{Name: "wg0", WindowsLUID: 0x5001}); err != nil {
		h.t.Fatal(err)
	}
	if err := errors.Join(h.setEgress(true), h.setCIDRs("198.51.100.0/24")); err != nil {
		h.t.Fatal(err)
	}
}

// assertConnected checks that the lock connect made is there whole, each filter once.
func (h *windowsSplitHarness) assertConnected() {
	h.t.Helper()
	for _, step := range persistentLockFilters {
		if h.bfe.byKey(step.key) == nil {
			h.t.Fatalf("%q is missing", step.name)
		}
	}
	tunnel := h.bfe.named(tunnelName)
	if len(tunnel) != 2 || tunnel[0].conditions[0].value != 0x5001 || !slices.Equal(filterIDs(tunnel), sortedIDs(h.ks.tunnelFilterIds)) {
		h.t.Fatalf("tunnel permits %+v, tracked %v", tunnel, h.ks.tunnelFilterIds)
	}
	if n := h.endpointPermits("203.0.113.5"); n != 2 {
		h.t.Fatalf("%d endpoint permits, want 2", n)
	}
	if n := len(h.bfe.withPrefix("PangeaVPN Allow LAN ")); n != len(LANAllowPrefixes) {
		h.t.Fatalf("%d LAN permits, want %d", n, len(LANAllowPrefixes))
	}
	if n, m := len(h.bfe.named(guestsToTunnel)), len(h.bfe.withPrefix(guestsToLANStart)); n != 1 || m != len(LANAllowPrefixes) {
		h.t.Fatalf("guests have %d tunnel and %d LAN permits", n, m)
	}
	h.assertGate(true)
	h.assertSplitInstalled(true, 0x5001, "198.51.100.0/24")
	st, err := loadKillSwitchState()
	if err != nil || !st.Active || !st.Locked || !st.AllowLAN || !slices.Equal(st.EndpointIPs, []string{"203.0.113.5"}) {
		h.t.Fatalf("saved state = %+v, %v", st, err)
	}
}

func TestWindowsReassertLeavesAWholeLockAlone(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	ops, opened := len(h.bfe.ops), h.opened
	h.reassert(false)
	if len(h.bfe.ops) != ops || h.opened != opened {
		t.Fatalf("a whole lock was touched: %v", h.bfe.ops[ops:])
	}
}

// Any one of the filters is a hole or cuts off loopback, so each has to be missed.
func TestWindowsReassertRebuildsTheLockWhenOneFilterIsGone(t *testing.T) {
	for _, step := range persistentLockFilters {
		t.Run(step.name, func(t *testing.T) {
			h := newReassertHarness(t)
			h.connect()
			h.bfe.filterDeleteByKey(0, &step.key)
			h.reassert(true)
			h.assertConnected()
			h.reassert(false)
		})
	}
}

func TestWindowsReassertAfterTheWholeSublayerWasCleared(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	clear(h.bfe.installed)
	h.bfe.sublayer = false
	h.reassert(true)
	h.assertConnected()
}

// A stopped filter engine takes the handle with it. The lock counts as gone, and comes back
// tunnel and all once there is an engine again.
func TestWindowsReassertOutlivesTheFilterEngine(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	h.bfe.unreachable = true
	for range 2 {
		if restored, err := h.ks.Reassert(t.Context()); err == nil || restored {
			t.Fatalf("Reassert = %v, %v with no filter engine", restored, err)
		}
	}
	if st, err := loadKillSwitchState(); err != nil || !st.Active || !st.Locked {
		t.Fatalf("saved state = %+v, %v; the lock was given up", st, err)
	}
	h.bfe.unreachable = false
	h.reassert(true)
	h.assertConnected()
}

// A session that ended while the lock was down must not get its tunnel permit back: Windows may
// have given the LUID to another adapter.
func TestWindowsReassertForgetsATunnelThatIsOver(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	h.bfe.unreachable = true
	if _, err := h.ks.Reassert(t.Context()); err == nil {
		t.Fatal("Reassert reported success with no filter engine")
	}
	if err := h.ks.DropTunnelPermit(t.Context()); err == nil {
		t.Fatal("DropTunnelPermit reported success with no filter engine")
	}
	h.bfe.unreachable = false
	h.reassert(true)
	if n := len(h.bfe.named(tunnelName)) + len(h.bfe.named(guestsToTunnel)); n != 0 {
		t.Fatalf("%d permits for a tunnel that is over", n)
	}
}

func TestWindowsReassertTakesOverASavedLockOnly(t *testing.T) {
	h := newReassertHarness(t)
	h.reassert(false)
	if h.opened != 0 {
		t.Fatal("an idle switch opened the filter engine")
	}
	// Endpoints of an older version may be shared addresses, which no app but the daemon may reach.
	for version, permits := range map[int]int{KillSwitchStateVersion: 2, KillSwitchStateVersion - 1: 0} {
		h := newReassertHarness(t)
		if err := saveKillSwitchState(KillSwitchState{Active: true, Locked: true, AllowLAN: true, Version: version, EndpointIPs: []string{"203.0.113.5"}}); err != nil {
			t.Fatal(err)
		}
		h.reassert(true)
		if n := h.endpointPermits("203.0.113.5"); n != permits || !h.ks.lastAllowLAN {
			t.Fatalf("version %d: %d endpoint permits (want %d), allow LAN %v", version, n, permits, h.ks.lastAllowLAN)
		}
		if st, err := loadKillSwitchState(); err != nil || !st.Active || !st.Locked {
			t.Fatalf("saved state = %+v, %v", st, err)
		}
		h.reassert(false)
	}
}

// The user asked for the lock to go. What a failed Clear left must not grow back.
func TestWindowsReassertDoesNothingAfterAClear(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	h.bfe.failDelete = func(f *fakeFilter) bool { return f.key == pangeaBlockAllOutboundV6FilterKey }
	if err := h.ks.Clear(t.Context()); err == nil {
		t.Fatal("Clear reported success with a block left")
	}
	left := len(h.bfe.installed)
	h.reassert(false)
	if err := errors.Join(h.setCIDRs("10.20.0.0/16"), h.setEgress(true), h.setDaemonEgress(sharedEdgeA)); err != nil {
		t.Fatal(err)
	}
	if len(h.bfe.installed) != left {
		t.Fatalf("%d filters, %d right after the Clear", len(h.bfe.installed), left)
	}

	h.bfe.failDelete = nil
	if err := h.ks.Enable(t.Context(), []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	h.assertSplitInstalled(true, 0, "10.20.0.0/16")
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV6FilterKey)
	h.reassert(true)

	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.reassert(false)
	if len(h.bfe.installed) != 0 {
		t.Fatalf("%d filters after a Clear", len(h.bfe.installed))
	}
}

// Permits that failed are tried again, less and less often.
func TestWindowsReassertRetriesPermitsThatFailed(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	tries, refuse := 0, true
	h.bfe.failAdd = func(name string) bool {
		if refuse && name == tunnelName {
			tries++
		}
		return refuse && (name == tunnelName || strings.HasPrefix(name, guestsToLANStart))
	}
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV4FilterKey)
	h.reassert(true)
	h.assertGuestsBlocked()
	for range 100 {
		h.reassert(false)
	}
	if tries < 5 || tries > 10 {
		t.Fatalf("%d tries in 100 ticks", tries)
	}
	refuse = false
	for range maxTicksOut + 1 {
		h.reassert(false)
	}
	h.assertConnected()
}

// refuse has BFE take the next change only piece by piece, and no filter of that name.
func (h *windowsSplitHarness) refuse(name string) {
	h.bfe.commitLimit, h.bfe.pieces = 1, false
	h.bfe.failAdd = func(n string) bool { return h.bfe.pieces && n == name }
}

const blockIPv6 = "PangeaVPN Block All Outbound IPv6"

// A lock can go in by halves. Until the rest is in it must not pass for a lock, whatever was asked
// of this process before, and Reassert has to finish it.
func TestWindowsLockThatWentInByHalvesIsFinished(t *testing.T) {
	for _, before := range []string{"nothing", "a connect and a disconnect"} {
		t.Run("after "+before, func(t *testing.T) {
			h := newReassertHarness(t)
			if before != "nothing" {
				h.connect()
				if err := h.ks.Clear(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			h.refuse(blockIPv6)
			if err := h.ks.Enable(t.Context(), []string{"203.0.113.5"}, false, true); err == nil {
				t.Fatal("Enable reported success with a block refused")
			}
			if h.bfe.byKey(pangeaBlockAllOutboundV4FilterKey) == nil || h.bfe.byKey(pangeaBlockAllOutboundV6FilterKey) != nil {
				t.Fatal("the lock is not half in; the rest of the test would prove nothing")
			}
			if h.ks.Active() || !h.ks.HasRemnants() {
				t.Fatalf("Active() = %v, HasRemnants() = %v with IPv6 open", h.ks.Active(), h.ks.HasRemnants())
			}
			if restored, err := h.ks.Reassert(t.Context()); restored || err == nil {
				t.Fatalf("Reassert = %v, %v with the block still refused", restored, err)
			}
			h.bfe.failAdd = nil
			h.reassert(true)
			if h.bfe.byKey(pangeaBlockAllOutboundV6FilterKey) == nil || !h.ks.Active() {
				t.Fatal("the lock is still not whole")
			}
			if st, err := loadKillSwitchState(); err != nil || !st.Active || !st.Locked {
				t.Fatalf("saved state = %+v, %v", st, err)
			}
		})
	}
}

// What is left of a lock is for Clear to take down, though it is no lock any more.
func TestWindowsRemnantsAreFoundAndCleared(t *testing.T) {
	h := newReassertHarness(t)
	if h.ks.Active() || h.ks.HasRemnants() {
		t.Fatal("a lock was found where there never was one")
	}
	h.connect()
	h.ks = &windowsKillSwitch{} // the next process
	if !h.ks.Active() || !h.ks.HasRemnants() {
		t.Fatal("the lock of the process before was not found")
	}
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV6FilterKey)
	if h.ks.Active() || !h.ks.HasRemnants() {
		t.Fatalf("Active() = %v, HasRemnants() = %v with IPv6 open", h.ks.Active(), h.ks.HasRemnants())
	}
	h.bfe.unreachable = true
	if h.ks.Active() || !h.ks.HasRemnants() {
		t.Fatal("a stopped engine hid the lock that comes back with it")
	}
	h.bfe.unreachable = false
	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h.ks.HasRemnants() || len(h.bfe.installed) != 0 {
		t.Fatalf("%d filters after a Clear", len(h.bfe.installed))
	}
}

// With no room for the state file, the lock that is on must still be put back; a new one can't be
// taken on, as nothing would know of it after a crash.
func TestWindowsFullDiskDoesNotKeepTheLockOut(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	path, err := killSwitchStatePath()
	if err != nil {
		t.Fatal(err)
	}
	prev := killSwitchStatePathFn
	t.Cleanup(func() { killSwitchStatePathFn = prev })
	full := func() { killSwitchStatePathFn = func() (string, error) { return "", errors.New("the disk is full") } }
	full()
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV6FilterKey)
	h.reassert(true)
	if h.bfe.byKey(pangeaBlockAllOutboundV6FilterKey) == nil {
		t.Fatal("IPv6 is still open")
	}
	killSwitchStatePathFn = prev
	h.assertConnected()

	if err := errors.Join(h.ks.Clear(t.Context()), os.RemoveAll(path)); err != nil {
		t.Fatal(err)
	}
	full()
	if err := h.ks.Enable(t.Context(), nil, false, false); err == nil || len(h.bfe.installed) != 0 {
		t.Fatalf("Enable = %v with %d filters in and no record of them", err, len(h.bfe.installed))
	}
}

// A server, or the LAN, that a change could not shut out must be shut out later, by the next tick
// or the next change; every app can reach it until then.
func TestWindowsPermitsThatWouldNotGoAreTriedAgain(t *testing.T) {
	old := func(name string) bool {
		return strings.HasPrefix(name, "PangeaVPN Allow LAN ") || strings.HasPrefix(name, endpointName) && strings.HasSuffix(name, "203.0.113.5")
	}
	left := func(h *windowsSplitHarness) (n int) {
		for _, f := range h.bfe.installed {
			if old(f.name) {
				n++
			}
		}
		return n
	}
	for name, next := range map[string]func(h *windowsSplitHarness){
		"by a tick":     func(h *windowsSplitHarness) { h.reassert(false) },
		"by an arm":     func(h *windowsSplitHarness) { h.arm([]string{"203.0.113.9"}, false) },
		"by a new list": func(h *windowsSplitHarness) { h.arm([]string{"203.0.113.10"}, false) },
	} {
		for _, commitLimit := range []int{0, 1} { // whole, or piece by piece
			t.Run(name, func(t *testing.T) {
				h := newReassertHarness(t)
				h.connect()
				before := left(h)
				h.bfe.commitLimit = commitLimit
				h.bfe.failDelete = func(f *fakeFilter) bool { return old(f.name) }
				if err := h.ks.Enable(t.Context(), []string{"203.0.113.9"}, false, true); err != nil {
					t.Fatal(err)
				}
				if before == 0 || left(h) != before {
					t.Fatalf("%d old permits, then %d; the rest of the test would prove nothing", before, left(h))
				}
				// A change that fails meanwhile must not forget them.
				h.refuse(endpointName + "Inbound 203.0.113.11")
				if err := h.ks.arm(t.Context(), []string{"203.0.113.11"}, false, false); err == nil {
					t.Fatal("arm reported success with its permit refused")
				}
				h.bfe.failAdd, h.bfe.failDelete, h.bfe.commitLimit = nil, nil, commitLimit
				next(h)
				if n := left(h); n != 0 {
					t.Fatalf("%d of the old permits are still there", n)
				}
			})
		}
	}
}

// Every permit for the LAN goes when Allow LAN does, and with a disconnect under Lockdown.
func TestWindowsNothingForTheLANOutlivesAllowLAN(t *testing.T) {
	h := newReassertHarness(t)
	permits := func() map[string]int {
		out := map[string]int{}
		for _, f := range h.bfe.installed {
			if f.action == cFWP_ACTION_PERMIT {
				out[f.name]++
			}
		}
		return out
	}
	h.arm([]string{"203.0.113.5"}, false)
	want := permits()
	for _, on := range []bool{true, false} {
		h.arm([]string{"203.0.113.5"}, on)
	}
	if got := permits(); !maps.Equal(got, want) {
		t.Fatalf("permits %v after Allow LAN was on, want %v", got, want)
	}
	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.arm([]string{"203.0.113.5"}, true)
	h.arm([]string{"203.0.113.5"}, false)
	if got := permits(); !maps.Equal(got, want) {
		t.Fatalf("permits %v after a lock that began with Allow LAN, want %v", got, want)
	}
}

// Windows can hand the dead adapter's number to another one, so its permits have to go before it
// does, also while the lock could not be rebuilt and this process holds no handle.
func TestWindowsTunnelPermitIsDroppedBetweenFailedRebuilds(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV6FilterKey)
	h.bfe.failAdd = func(name string) bool { return name == blockIPv6 }
	if _, err := h.ks.Reassert(t.Context()); err == nil {
		t.Fatal("Reassert reported success with a block refused")
	}
	tunnel := func() int { return len(h.bfe.named(tunnelName)) + len(h.bfe.named(guestsToTunnel)) }
	if h.ks.engine != nil || tunnel() != 3 {
		t.Fatalf("%d tunnel permits, handle %v; the rest of the test would prove nothing", tunnel(), h.ks.engine)
	}
	others := len(h.bfe.installed) - tunnel()

	h.bfe.unreachable = true
	if err := h.ks.DropTunnelPermit(t.Context()); err == nil {
		t.Fatal("DropTunnelPermit reported success with no filter engine")
	}
	h.bfe.unreachable = false
	if err := h.ks.DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := tunnel(); n != 0 || len(h.bfe.installed) != others {
		t.Fatalf("%d tunnel permits left, %d other filters, %d before", n, len(h.bfe.installed)-n, others)
	}
	h.bfe.failAdd = nil
	h.reassert(true)
	if n := tunnel(); n != 0 {
		t.Fatalf("the rebuild brought back %d tunnel permits", n)
	}
}

// When Windows' filter engine restarts, every handle to it dies and only the lasting filters return.
func TestWindowsRestartOfTheFilterEngine(t *testing.T) {
	t.Run("connected", func(t *testing.T) {
		h := newReassertHarness(t)
		h.connect()
		h.bfe.restart()
		if len(h.bfe.named(tunnelName)) != 0 {
			t.Fatal("the restart kept the tunnel's permit; the rest of the test would prove nothing")
		}
		h.reassert(true)
		h.assertConnected()
		h.reassert(false)
	})
	t.Run("disconnect right after it", func(t *testing.T) {
		h := newReassertHarness(t)
		h.connect()
		h.bfe.restart()
		// A number of ours that is now another program's.
		theirs := &fakeFilter{id: h.ks.tunnelFilterIds[0], name: "theirs"}
		h.bfe.installed[theirs.id] = theirs
		if err := h.ks.Clear(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(h.bfe.installed) != 1 || h.bfe.installed[theirs.id] != theirs {
			t.Fatalf("filters %v, want only the other program's", h.bfe.installed)
		}
		if h.ks.Active() || h.ks.HasRemnants() {
			t.Fatal("the lock is still there")
		}
	})
}
