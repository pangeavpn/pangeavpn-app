package platform

import (
	"context"
	"errors"
	"slices"
	"testing"
)

type darwinTailscaleHarness struct {
	*darwinSplitHarness
	running bool
	utun    string
	loads   []pfTailscale
	fail    bool
	flushed []string
	ready   bool
	warned  int
}

func newDarwinTailscaleHarness(t *testing.T) *darwinTailscaleHarness {
	h := &darwinTailscaleHarness{darwinSplitHarness: newDarwinSplitHarness(t)}
	prevFind, prevLoad, prevFlush, prevReady, prevWarn := findTailscale, pfLoadTailscale, pfFlushIfaceState, readyForSteering, KillSwitchWarnf
	t.Cleanup(func() {
		findTailscale, pfLoadTailscale, pfFlushIfaceState, readyForSteering, KillSwitchWarnf = prevFind, prevLoad, prevFlush, prevReady, prevWarn
	})
	readyForSteering = func(steering bool) { h.ready = steering }
	findTailscale = func() (bool, string) { return h.running || h.utun != "", h.utun }
	pfLoadTailscale = func(_ context.Context, r pfTailscale) error {
		h.loads = append(h.loads, r)
		if h.fail && r != (pfTailscale{}) {
			return errors.New("pfctl: syntax error")
		}
		return nil
	}
	pfFlushIfaceState = func(_ context.Context, iface string) { h.flushed = append(h.flushed, iface) }
	KillSwitchWarnf = func(string, ...any) { h.warned++ }
	return h
}

func (h *darwinTailscaleHarness) assertLive(want pfTailscale) {
	h.t.Helper()
	if len(h.loads) == 0 || h.loads[len(h.loads)-1] != want || h.ks.tailscale != want {
		h.t.Fatalf("loaded %+v, recorded %+v, want %+v", h.loads, h.ks.tailscale, want)
	}
	if h.ready != want.steers() {
		h.t.Fatalf("with %+v live, the Mac is ready for steering: %v", want, h.ready)
	}
}

func (h *darwinTailscaleHarness) connect(utun string) {
	h.t.Helper()
	if err := h.ks.Enable(h.t.Context(), []string{"203.0.113.5"}, true, false); err != nil {
		h.t.Fatal(err)
	}
	if err := h.ks.Update(h.t.Context(), TunnelRef{Name: utun}); err != nil {
		h.t.Fatal(err)
	}
}

func TestDarwinLockFollowsTailscale(t *testing.T) {
	h := newDarwinTailscaleHarness(t)
	h.utun = "utun4"
	h.ks.FollowTailscale()
	if len(h.loads) != 0 {
		t.Fatalf("an idle lock loaded %+v", h.loads)
	}

	h.connect("utun9")
	h.assertLive(pfTailscale{true, "utun4", "utun9"})
	h.flushed = nil

	loads := len(h.loads)
	h.ks.FollowTailscale()
	if len(h.loads) != loads {
		t.Fatalf("nothing changed, yet it loaded %+v", h.loads[loads:])
	}

	// Its app restarts. Flows opened while it signs in must outlive its address turning up.
	h.running, h.utun = true, ""
	h.ks.FollowTailscale()
	h.assertLive(pfTailscale{Running: true, Tunnel: "utun9"})
	h.utun = "utun6"
	h.ks.FollowTailscale()
	h.assertLive(pfTailscale{true, "utun6", "utun9"})
	if len(h.flushed) != 0 {
		t.Fatalf("steering never stopped, yet it ended the states of %v", h.flushed)
	}

	h.running, h.utun = false, "" // quit
	h.ks.FollowTailscale()
	h.assertLive(pfTailscale{Tunnel: "utun9"})
	if !slices.Equal(h.flushed, []string{"utun9"}) {
		t.Fatalf("ended the states of %v, want utun9's", h.flushed)
	}

	h.utun = "utun4"
	h.ks.FollowTailscale()
	h.assertLive(pfTailscale{true, "utun4", "utun9"})
}

// macOS hands a dead tunnel's name to the next one, whoever makes it, so steering must stop with
// the tunnel, and a rebuilt one must not inherit states that carry the old address.
func TestDarwinSteeringEndsWithTheTunnel(t *testing.T) {
	h := newDarwinTailscaleHarness(t)
	h.utun = "utun4"
	h.connect("utun9")
	h.flushed = nil

	if err := h.ks.Update(t.Context(), TunnelRef{Name: "utun9"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.flushed, []string{"utun9"}) {
		t.Fatalf("a tunnel rebuilt under its old name: ended the states of %v", h.flushed)
	}

	h.flushed = nil
	if err := h.ks.DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.assertLive(pfTailscale{Running: true, Interface: "utun4"})
	if !slices.Equal(h.flushed, []string{"utun9"}) {
		t.Fatalf("a dropped tunnel: ended the states of %v", h.flushed)
	}

	h.connect("utun9")
	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h.ks.tailscale != (pfTailscale{}) || h.ks.tunnel != "" || h.ready {
		t.Fatalf("after Clear it still records %+v on %q, ready for steering: %v", h.ks.tailscale, h.ks.tunnel, h.ready)
	}
	loads := len(h.loads)
	h.ks.FollowTailscale()
	if len(h.loads) != loads {
		t.Fatal("a cleared lock loaded Tailscale's rules")
	}
}

func TestDarwinTailscaleTroubleLeavesTheLockAlone(t *testing.T) {
	h := newDarwinTailscaleHarness(t)
	h.utun, h.fail = "utun4", true
	h.connect("utun9")
	if active, _ := h.ks.snapshotState(); !active {
		t.Fatal("the lock is not armed")
	}
	h.assertLive(pfTailscale{})
	h.ks.FollowTailscale()
	h.ks.FollowTailscale()
	if h.warned != 1 {
		t.Fatalf("%d warnings, want the failure told once", h.warned)
	}
	h.fail = false
	h.ks.FollowTailscale()
	h.assertLive(pfTailscale{true, "utun4", "utun9"})
}
