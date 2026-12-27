//go:build windows && (amd64 || arm64)

package platform

import (
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A closed port's reset or "port unreachable" comes from the real address, and no ALE filter sees it.
func TestWindowsLockKeepsClosedPortsQuiet(t *testing.T) {
	h := newWindowsSplitHarness(t)
	quiet := func() (n int) {
		for _, f := range h.bfe.withPrefix("PangeaVPN No ") {
			n++
			c := f.conditions[0]
			if c.field != cFWPM_CONDITION_FLAGS || c.match != cFWP_MATCH_FLAGS_NONE_SET || c.value != uint64(cFWP_CONDITION_FLAG_IS_LOOPBACK) {
				t.Errorf("%q also silences this machine's own programs: %+v", f.name, c)
			}
			if f.action != cFWP_ACTION_CALLOUT_TERMINATING && f.action != cFWP_ACTION_BLOCK {
				t.Errorf("%q does not drop: action %#x", f.name, f.action)
			}
		}
		return n
	}
	h.arm([]string{"203.0.113.7"}, false)
	if n := quiet(); n != 4 {
		t.Errorf("%d filters, want one per layer", n)
	}
	h.arm([]string{"203.0.113.8"}, true)
	if n := quiet(); n != 4 {
		t.Errorf("%d filters after a re-arm, want 4 still", n)
	}
	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := quiet(); n != 0 {
		t.Errorf("Clear left %d behind", n)
	}
}

func TestWindowsLockHoldsWithoutTheQuietFilters(t *testing.T) {
	h := newWindowsSplitHarness(t)
	h.bfe.failAdd = func(name string) bool { return strings.HasPrefix(name, "PangeaVPN No ") }
	h.arm([]string{"203.0.113.7"}, false)
	if !h.ks.Active() || h.bfe.byKey(pangeaBlockAllOutboundV4FilterKey) == nil {
		t.Error("the lock is not on")
	}
}

// Under the lock, local programs must still be refused by a closed port on loopback, not left waiting.
func TestLiveWFPLoopbackStillRefuses(t *testing.T) {
	requireLive(t)
	isolateStateDir(t)
	ks := NewKillSwitch()
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := ks.Clear(t.Context()); err != nil {
			t.Errorf("clear: %v", err)
		}
	}()
	engine, err := wfpOpen()
	if err != nil {
		t.Fatal(err)
	}
	defer engine.close()
	ids, err := engine.sublayerFilterIds(pangeaVPNSublayerKey, func(f *wtFwpmFilter0) bool { return f.action._type == cFWP_ACTION_CALLOUT_TERMINATING })
	if err != nil || len(ids) != 2 {
		t.Errorf("the filter engine holds %d silent-drop filters (%v), want 2", len(ids), err)
	}
	for _, addr := range []string{"127.0.0.1:9", "[::1]:9"} {
		if conn, err := net.DialTimeout("tcp", addr, 5*time.Second); err == nil {
			conn.Close()
			t.Errorf("something listens on %s", addr)
		} else if !errors.Is(err, windows.WSAECONNREFUSED) {
			t.Errorf("tcp to %s: %v, want a refusal", addr, err)
		}
		conn, err := net.Dial("udp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, windows.WSAECONNRESET) {
			t.Errorf("udp to %s: %v, want a refusal", addr, err)
		}
		conn.Close()
	}
}
