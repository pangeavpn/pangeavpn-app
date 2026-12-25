//go:build darwin || linux || windows

package wg

import (
	"slices"
	"testing"
)

func TestProcessPriorityIsRaisedOnlyWhileATunnelIsUp(t *testing.T) {
	var calls []bool
	prev := setTunnelPriorityFn
	setTunnelPriorityFn = func(up bool) error { calls = append(calls, up); return nil }
	t.Cleanup(func() { setTunnelPriorityFn = prev })
	expect := func(what string, want bool) {
		t.Helper()
		if len(calls) == 0 || calls[len(calls)-1] != want {
			t.Fatalf("%s: raised %v, want it to end in %v", what, calls, want)
		}
		calls = nil
	}

	m := newWireGuardGoManager(nil)
	for _, key := range []string{"one", "two"} {
		if err := m.reserveSession(key); err != nil {
			t.Fatal(err)
		}
	}
	if slices.Contains(calls, true) {
		t.Fatal("raised for a tunnel that has no device yet")
	}
	m.removeSession("two")
	expect("a start that failed", false)
	m.storeSession("one", &tunnelSession{device: newTestDevice(t, liveSplitConfig)})
	expect("tunnel up", true)
	m.takeSession("one")
	expect("tunnel down", false)
}
