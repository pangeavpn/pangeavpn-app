package ui

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

// The chip is there while Tailscale answers DNS; the toast comes once a session and goes with it.
func TestTailscaleDNSNoticeComesOnceASessionAndGoesByItself(t *testing.T) {
	status := map[string]any{"state": "DISCONNECTED"}
	r := startParity(t, parityScenario{Name: t.Name(), Query: "state=CONNECTED"}, "")
	r.p.bus.RemoveHandler(bridge.ChGetStatus)
	r.p.bus.MustHandle(bridge.ChGetStatus, func(context.Context, []json.RawMessage) (any, error) { return status, nil })
	step := func(when, state string, override, chip, toast bool) {
		t.Helper()
		status = map[string]any{"state": state}
		if override {
			status["tailscaleDns"] = true
		}
		r.l.Advance(4 * time.Second)
		if got := !r.p.heroTailscaleDns.Hidden(); got != chip {
			t.Errorf("%s: chip %t, want %t", when, got, chip)
		}
		if got := r.p.byID("toastContainer").QuerySelector(".toast-info") != nil; got != toast {
			t.Errorf("%s: toast %t, want %t", when, got, toast)
		}
	}
	step("not connected", "DISCONNECTED", false, false, false)
	step("connected", "CONNECTED", false, false, false)
	step("override turned on", "CONNECTED", true, true, true)
	step("override turned off again", "CONNECTED", false, false, false)
	step("and on, in the same session", "CONNECTED", true, true, false)
	step("connection lost", "ERROR", false, false, false)
	step("and back", "CONNECTED", true, true, false)
	step("disconnected", "DISCONNECTED", false, false, false)
	step("a new session", "CONNECTED", true, true, true)
	r.l.Advance(12 * time.Second)
	step("some time later", "CONNECTED", true, true, false)
	if len(r.err) > 0 {
		t.Fatal(r.err)
	}
}
