package app

import (
	"math"
	"testing"
)

func TestShouldRecoverFromNetworkChange(t *testing.T) {
	id := "p1"
	base := NetworkRecoveryDecision{AutoConnectEnabled: true, LastConnectedProfileID: &id, NowMs: 10_000_000}
	if !ShouldRecoverFromNetworkChange(base) {
		t.Fatal("base should recover")
	}
	check := func(name string, d NetworkRecoveryDecision, want bool) {
		if got := ShouldRecoverFromNetworkChange(d); got != want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	d := base
	d.UserDisconnected = true
	check("user disconnected", d, false)
	d = base
	d.LastConnectedProfileID = nil
	check("no session", d, false)
	d = base
	d.LastRecoverAtMs = d.NowMs - NetworkRecoverCooldownMs + 1
	check("inside cooldown", d, false)
	d.LastRecoverAtMs = d.NowMs - NetworkRecoverCooldownMs
	check("cooldown over", d, true)
	d.NowMs = math.NaN()
	check("NaN gap is not under the cooldown", d, true)
}
