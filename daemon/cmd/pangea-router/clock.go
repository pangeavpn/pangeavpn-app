package main

import (
	"encoding/json"
	"log"
	"time"
)

// A router has no clock that runs while it is off: it starts with the time it last wrote a file. The kill switch
// keeps it from every time server until the VPN is up, and the VPN servers refuse a login whose time is wrong,
// without saying so. The hub can be reached through the lock, so the time comes from there.

// clockTolerance is what the clock may be off. The strictest login allows 30 seconds.
const clockTolerance = 15 * time.Second

// clockRetry is how long after a first vain question the hub is asked again; each one after that doubles it, up to
// clockRetryMax.
const (
	clockRetry    = 3 * time.Second
	clockRetryMax = time.Minute
)

type clock interface {
	// kept: a time service has set the clock and looks after it.
	kept() bool
	set(time.Time) error
}

// clockPatience is how long a time service gets to set the clock, counted while there is a way out.
const clockPatience = 90 * time.Second

// awaitClock returns once a time service keeps the clock, which it can only do before the kill switch is up: until
// then the guard alone holds the LAN back. It gives up after clockPatience online, as time servers may be blocked;
// the hub is asked then. It also returns when the VPN is no longer wanted.
func awaitClock(c clock, wanted, online func() bool, pause func(time.Duration)) {
	const step = time.Second
	for waited := time.Duration(0); wanted() && !c.kept(); pause(step) {
		if !online() {
			continue
		}
		if waited >= clockPatience {
			log.Printf("clock: no time server in %v; going on without", clockPatience)
			return
		}
		waited += step
	}
}

// clockInDoubt says whether to ask the hub for the time, for a daemon in state st. The daemon goes on by itself
// after a restart, in vain while the clock is wrong. A connect asks on its own.
func (s *service) clockInDoubt(st status, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st.Offline {
		s.askAgain, s.askWait = time.Time{}, 0
	}
	if !s.want.On || s.connecting || s.askingTime || s.clockKnown || st.Offline || st.State == "CONNECTED" ||
		now.Before(s.askAgain) || s.clock == nil || s.clock.kept() {
		return false
	}
	s.askingTime = true
	return true
}

func (s *service) askTime() {
	if s.signedIn() {
		_, _ = s.servers() // any answer tells the time
		s.setClock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.askingTime = false
	s.askWait = min(max(2*s.askWait, clockRetry), clockRetryMax)
	s.askAgain = time.Now().Add(s.askWait)
}

// setClock puts the clock right by the hub's last answer, and says whether that moved it.
func (s *service) setClock() bool {
	if s.clock == nil || s.clock.kept() {
		return false
	}
	raw, err := s.call("hub.time", struct{}{})
	var hub struct {
		UnixMs int64 `json:"unixMs"`
	}
	if err != nil || json.Unmarshal(raw, &hub) != nil || hub.UnixMs == 0 {
		return false
	}
	s.mu.Lock()
	s.clockKnown = true
	s.mu.Unlock()
	now := time.UnixMilli(hub.UnixMs)
	off := time.Until(now)
	if off.Abs() < clockTolerance {
		return false
	}
	if err := s.clock.set(now); err != nil {
		log.Printf("clock: %v off, and it can't be set: %v", off.Round(time.Second), err)
		return false
	}
	log.Printf("clock: moved by %v to the hub's time", off.Round(time.Second))
	return true
}
