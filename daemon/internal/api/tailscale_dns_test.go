package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

func TestTailscaleDNSIsReportedOnlyWhileConnected(t *testing.T) {
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{})
	asked, overrides := 0, true
	svc.tailscaleDNS = func() bool { asked++; return overrides }
	reported := func() bool { return svc.Status(context.Background()).TailscaleDNS }
	now := time.Now()

	svc.tailscaleDNSTick(now)
	if asked != 0 || reported() {
		t.Fatalf("without a session: asked %d times, reported %t", asked, reported())
	}

	svc.machine.Set(state.StateConnected, "tunnel active")
	svc.tailscaleDNSTick(now)
	if asked != 1 || !reported() {
		t.Fatalf("connected: asked %d times, reported %t", asked, reported())
	}
	overrides = false
	svc.tailscaleDNSTick(now.Add(healthTickInterval))
	if asked != 1 || !reported() {
		t.Fatalf("a tick later: asked %d times, reported %t", asked, reported())
	}
	svc.tailscaleDNSTick(now.Add(tailscaleDNSInterval))
	if asked != 2 || reported() {
		t.Fatalf("the user turned it off: asked %d times, reported %t", asked, reported())
	}

	overrides = true
	svc.tailscaleDNSTick(now.Add(2 * tailscaleDNSInterval))
	svc.machine.Set(state.StateError, "connection lost")
	if reported() {
		t.Fatal("reported for a session that is lost")
	}
	svc.tailscaleDNSTick(now.Add(2*tailscaleDNSInterval + time.Second))
	svc.machine.Set(state.StateConnected, "tunnel active")
	if reported() {
		t.Fatal("a new session starts with what the last one found")
	}
	svc.tailscaleDNSTick(now.Add(2*tailscaleDNSInterval + 2*time.Second))
	if asked != 4 || !reported() {
		t.Fatalf("a new session has to ask at once: asked %d times, reported %t", asked, reported())
	}
	svc.tailscaleDNS = nil
	svc.tailscaleDNSTick(now.Add(time.Hour))
	if reported() {
		t.Fatal("reported with the check off")
	}
}

// Apps that predate the field, and every session it doesn't concern, see the status they always saw.
func TestTailscaleDNSIsAbsentFromTheStatusUnlessSet(t *testing.T) {
	for on, want := range map[bool]bool{true: true, false: false} {
		data, err := json.Marshal(state.StatusResponse{TailscaleDNS: on})
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(data), `"tailscaleDns":true`); got != want || strings.Contains(string(data), "tailscaleDns") != want {
			t.Errorf("%t: %s", on, data)
		}
	}
}
