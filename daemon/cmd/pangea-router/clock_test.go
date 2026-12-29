package main

import (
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

// After a restart the daemon gets one try of its own. While nothing vouches for the clock it gets no more.
func TestUnknownClockShortensTheWait(t *testing.T) {
	st := broken("lon1")
	st.Reconnecting = true
	off := 20 * time.Hour
	for name, c := range map[string]struct {
		clock clock
		known bool
		want  time.Duration
	}{
		"nobody vouches":    {&fakeClock{}, false, clockPatience},
		"a time service":    {&fakeClock{ntp: true}, false, rebuildPatience},
		"the hub said so":   {&fakeClock{}, true, rebuildPatience},
		"no clock to speak": {nil, false, rebuildPatience},
	} {
		s := &service{core: &fakeCore{st: st, hubAhead: &off}, want: wanted{On: true, Server: "lon1"}, clock: c.clock}
		if c.known {
			s.setClock()
		}
		start := time.Now()
		s.due(st, start)
		if s.due(st, start.Add(c.want-time.Second)) || !s.due(st, start.Add(c.want)) {
			t.Errorf("%s: not after %v", name, c.want)
		}
	}
}
