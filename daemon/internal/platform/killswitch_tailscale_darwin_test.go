package platform

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"testing"
)

var homeAddr, cafeAddr = netip.MustParseAddr("192.168.1.5"), netip.MustParseAddr("10.20.0.7")

type darwinTailscaleHarness struct {
	*darwinSplitHarness
	running bool
	utun    string
	loads   []pfTailscale
	fail    bool
	locals  []netip.Addr
	ended   []string
	ready   bool
	warned  int
}

func newDarwinTailscaleHarness(t *testing.T) *darwinTailscaleHarness {
	h := &darwinTailscaleHarness{darwinSplitHarness: newDarwinSplitHarness(t), locals: []netip.Addr{homeAddr}}
	prevFind, prevLoad, prevLocals, prevEnd, prevReady, prevWarn := findTailscale, pfLoadTailscale, pfLocalAddrs, pfEndSteered, readyForSteering, KillSwitchWarnf
	t.Cleanup(func() {
		findTailscale, pfLoadTailscale, pfLocalAddrs, pfEndSteered, readyForSteering, KillSwitchWarnf = prevFind, prevLoad, prevLocals, prevEnd, prevReady, prevWarn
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
	pfLocalAddrs = func(string) ([]netip.Addr, error) { return h.locals, nil }
	pfEndSteered = func(_ context.Context, tunnel string, from []netip.Addr) {
		h.ended = append(h.ended, fmt.Sprint(tunnel, from))
	}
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
	h.ended = nil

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
	if len(h.ended) != 0 {
		t.Fatalf("steering never stopped, yet it ended flows of %v", h.ended)
	}

	h.running, h.utun = false, "" // quit
	h.ks.FollowTailscale()
	h.assertLive(pfTailscale{Tunnel: "utun9"})
	if !slices.Equal(h.ended, []string{"utun9[192.168.1.5]"}) {
		t.Fatalf("ended flows of %v, want what was steered into utun9", h.ended)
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
	h.ended = nil

	if err := h.ks.Update(t.Context(), TunnelRef{Name: "utun9"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.ended, []string{"utun9[192.168.1.5]"}) {
		t.Fatalf("a tunnel rebuilt under its old name: ended flows of %v", h.ended)
	}

	h.ended = nil
	if err := h.ks.DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.assertLive(pfTailscale{Running: true, Interface: "utun4"})
	if !slices.Equal(h.ended, []string{"utun9[192.168.1.5]"}) {
		t.Fatalf("a dropped tunnel: ended flows of %v", h.ended)
	}

	h.connect("utun9")
	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if h.ks.tailscale != (pfTailscale{}) || h.ks.tunnel != "" || h.ready {
		t.Fatalf("after Clear it still records %+v on %q, ready for steering: %v", h.ks.tailscale, h.ks.tunnel, h.ready)
	}
	loads := len(h.loads)
	h.ready = true // as when it failed to go off with the lock
	h.ks.FollowTailscale()
	if len(h.loads) != loads {
		t.Fatal("a cleared lock loaded Tailscale's rules")
	}
	if h.ready {
		t.Fatal("the lock is off, yet the Mac is left ready for steering")
	}
}

// On a new network Tailscale keeps its port, which the old flow would still hold in the tunnel.
func TestDarwinSteeredFlowsEndWithTheAddressTheyCameFrom(t *testing.T) {
	h := newDarwinTailscaleHarness(t)
	h.running = true
	h.connect("utun9")
	h.ended = nil

	h.locals = []netip.Addr{homeAddr, cafeAddr}
	h.ks.FollowTailscale()
	if len(h.ended) != 0 {
		t.Fatalf("every address is still there, yet it ended flows of %v", h.ended)
	}
	h.locals = []netip.Addr{cafeAddr}
	h.ks.FollowTailscale()
	h.ks.FollowTailscale()
	if !slices.Equal(h.ended, []string{"utun9[192.168.1.5]"}) {
		t.Fatalf("ended flows of %v, want once those of the address that went", h.ended)
	}

	// The network changes, and the tunnel is rebuilt before the next look.
	h.ended, h.locals = nil, []netip.Addr{homeAddr}
	if err := h.ks.Update(t.Context(), TunnelRef{Name: "utun9"}); err != nil {
		t.Fatal(err)
	}
	if last := h.ended[len(h.ended)-1]; !slices.Contains(h.ended, "utun9[10.20.0.7]") || last != "utun9[192.168.1.5]" {
		t.Fatalf("ended flows of %v, want those of both networks", h.ended)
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
