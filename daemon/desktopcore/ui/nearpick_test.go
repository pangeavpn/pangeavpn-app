package ui

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
)

// The mock's servers stand in New Jersey, London, Amsterdam and Frankfurt.
func TestConnectWithNothingPickedChoosesAServerNearTheDevice(t *testing.T) {
	for _, tc := range []struct {
		zone *time.Location
		roll float64
		want string
	}{
		{time.UTC, 0, "us-east-1"},
		{time.FixedZone("CET", 3600), 0, "eu-west-1"},
		{time.FixedZone("CET", 3600), 0.99, "eu-central-2"},
		{time.FixedZone("EST", -5*3600), 0.99, "us-east-1"},
	} {
		r := startParity(t, parityScenario{Name: "near", Query: "state=DISCONNECTED"}, "")
		var got string
		r.l.Post(func() {
			r.p.opts.TimeZone = tc.zone
			r.p.opts.Random = func() float64 { return tc.roll }
			r.p.serverSelect.SetValue("")
			r.p.async(r.p.serverConnectClick)
			got = r.p.serverSelect.Value()
		})
		r.l.RunPending()
		if len(r.err) > 0 {
			t.Fatal(r.err)
		}
		if got != tc.want {
			t.Errorf("in %v with a roll of %v, picked %q, want %q", tc.zone, tc.roll, got, tc.want)
		}
	}
}

// A pinned transport tries one server per attempt, so what auto-connect draws
// after a failure is the only way off a blocked server.
func TestAutoConnectLooksBeyondTheNearServersAfterAFailure(t *testing.T) {
	r := startParity(t, parityScenario{Name: "retry", Query: "state=DISCONNECTED"}, "")
	var tried []string
	r.p.bus.RemoveHandler(bridge.ChProvisionAndConnect)
	r.p.bus.MustHandle(bridge.ChProvisionAndConnect, func(_ context.Context, args []json.RawMessage) (any, error) {
		var ids []string
		if err := json.Unmarshal(args[0], &ids); err != nil {
			return nil, err
		}
		tried = append(tried, ids...)
		return ConnectResult{Error: "handshake timeout"}, nil
	})
	attempt := func() {
		r.l.Post(func() { r.p.ac.AttemptInitialAutoConnect(nil) })
		r.l.RunPending()
	}
	r.l.Post(func() {
		r.p.opts.TimeZone = time.FixedZone("EST", -5*3600)
		r.p.opts.Random = rand.New(rand.NewPCG(1, 1)).Float64
		r.p.preferredTransportSelect.SetValue("cloak")
		r.p.lastServerIdLocal = ""
		r.p.autoConnectLocal = true
	})
	attempt()
	r.l.Advance(30 * time.Minute)
	if len(r.err) > 0 {
		t.Fatal(r.err)
	}
	if len(tried) == 0 || tried[0] != "us-east-1" {
		t.Fatalf("tried %v, want the near server first", tried)
	}
	all := slices.Clone(tried)
	slices.Sort(all)
	if all = slices.Compact(all); len(all) != 4 {
		t.Errorf("in 30 minutes tried only %v", all)
	}

	tried = nil
	attempt()
	if len(tried) == 0 || tried[0] != "us-east-1" {
		t.Errorf("a fresh start tried %v, want the near server first", tried)
	}
}
