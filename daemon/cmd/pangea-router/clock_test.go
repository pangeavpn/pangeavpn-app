package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

type fakeClock struct {
	ntp  bool
	sets []time.Duration // how far each setting moved it
}

func (c *fakeClock) kept() bool { return c.ntp }
func (c *fakeClock) set(t time.Time) error {
	c.sets = append(c.sets, time.Until(t).Round(time.Second))
	return nil
}

func TestConnectSetsTheClockFirst(t *testing.T) {
	for name, c := range map[string]struct {
		off  time.Duration
		ntp  bool
		want []time.Duration
	}{
		"off since yesterday": {20 * time.Hour, false, []time.Duration{20 * time.Hour}},
		"ahead":               {-3 * time.Hour, false, []time.Duration{-3 * time.Hour}},
		"a little off":        {5 * time.Second, false, nil},
		"kept by a service":   {20 * time.Hour, true, nil},
	} {
		clock := &fakeClock{ntp: c.ntp}
		core := &fakeCore{st: status{State: "DISCONNECTED"}, hubAhead: &c.off}
		s := &service{core: core, clock: clock, want: wanted{On: true, Server: "lon1"}}
		core.onProvision = func() {
			if len(clock.sets) != len(c.want) {
				t.Errorf("%s: dialed before the clock was right", name)
			}
		}
		if _, err := s.connect(false); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if len(clock.sets) != len(c.want) || len(c.want) > 0 && clock.sets[0] != c.want[0] {
			t.Errorf("%s: moved by %v, want %v", name, clock.sets, c.want)
		}
	}
}

// Beyond a day the hub refuses the first request, but its refusal tells the time.
func TestHubIsAskedAgainWithTheRightTime(t *testing.T) {
	off, clock := 72*time.Hour, &fakeClock{}
	core := &fakeCore{st: status{State: "DISCONNECTED"}, hubAhead: &off}
	s := &service{core: core, clock: clock, want: wanted{On: true, Server: "lon1"}}
	asked := 0
	core.onServers = func() {
		asked++
		core.serversErr = ""
		if len(clock.sets) == 0 {
			core.serversErr = "Secure channel error (400)"
		}
	}
	if _, err := s.connect(false); err != nil || asked != 2 || core.st.ServerID != "lon1" {
		t.Errorf("asked %d times, on %q: %v", asked, core.st.ServerID, err)
	}
	// Without the time there is nothing to ask again for.
	core.hubAhead, asked, s.want.Server = nil, 0, "lon2"
	core.onServers = func() { asked++; core.serversErr = "Hub unreachable" }
	if _, err := s.connect(false); err == nil || !strings.Contains(err.Error(), "Hub unreachable") || asked != 1 {
		t.Errorf("asked %d times: %v", asked, err)
	}
}

// After a restart the daemon goes on by itself, and every try of it fails until the clock is right.
func TestTickerSetsTheClock(t *testing.T) {
	off := 20 * time.Hour
	connecting := status{State: "CONNECTING", ServerID: "lon1"}
	held := broken("lon1")
	held.Offline = true
	for name, c := range map[string]struct {
		st    status
		clock *fakeClock
		want  wanted
		ask   bool
	}{
		"while the daemon tries":   {connecting, &fakeClock{}, wanted{On: true}, true},
		"after a try of it failed": {broken("lon1"), &fakeClock{}, wanted{On: true}, true},
		"without a way out":        {held, &fakeClock{}, wanted{On: true}, false},
		"connected":                {on("lon1"), &fakeClock{}, wanted{On: true}, false},
		"kept by a service":        {connecting, &fakeClock{ntp: true}, wanted{On: true}, false},
		"not wanted":               {connecting, &fakeClock{}, wanted{}, false},
	} {
		s := &service{core: &fakeCore{st: c.st, hubAhead: &off}, want: c.want, clock: c.clock}
		if got := s.clockInDoubt(c.st, time.Now()); got != c.ask {
			t.Errorf("%s: %v", name, got)
		}
		if !c.ask {
			continue
		}
		if s.clockInDoubt(c.st, time.Now()) {
			t.Errorf("%s: asks twice at once", name)
		}
		s.askTime()
		if len(c.clock.sets) != 1 || c.clock.sets[0] != off {
			t.Errorf("%s: moved by %v", name, c.clock.sets)
		}
		if s.clockInDoubt(c.st, time.Now()) {
			t.Errorf("%s: asks again", name)
		}
	}
}

// A hub that can't be reached, or whose answer doesn't prove the time, is asked less and less often.
func TestTickerAsksForTheTimeAgain(t *testing.T) {
	connecting := status{State: "CONNECTING", ServerID: "lon1"}
	for name, core := range map[string]*fakeCore{
		"not reached": {st: connecting, serversErr: "Hub unreachable"},
		"not proven":  {st: connecting},
	} {
		s := &service{core: core, want: wanted{On: true}, clock: &fakeClock{}}
		var waits []time.Duration
		for range 7 {
			before := time.Now()
			if !s.clockInDoubt(connecting, before.Add(time.Hour)) {
				t.Fatalf("%s: gave up on the time", name)
			}
			s.askTime()
			waits = append(waits, s.askAgain.Sub(before).Round(time.Second))
			if s.clockInDoubt(connecting, s.askAgain.Add(-time.Millisecond)) {
				t.Errorf("%s: asked again before its time", name)
			}
		}
		if want := []time.Duration{3e9, 6e9, 12e9, 24e9, 48e9, 60e9, 60e9}; !slices.Equal(waits, want) {
			t.Errorf("%s: waited %v, want %v", name, waits, want)
		}
		// A line that comes back is worth a try at once.
		offline := connecting
		offline.Offline = true
		if s.clockInDoubt(offline, time.Now()) || !s.clockInDoubt(connecting, time.Now()) {
			t.Errorf("%s: not asked when the line came back", name)
		}
	}
}
