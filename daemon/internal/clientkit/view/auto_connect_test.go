package view

import (
	"errors"
	"testing"
)

// The old TS test runs against this type through the conformance replay;
// this drives it directly, as a front end would, to pin the backoff ladder
// the TS test does not reach.
func TestAutoConnectBacksOffAndCapsAtAMinute(t *testing.T) {
	now := 1_000_000.0
	attempts := 0
	var inFlight []bool
	deps := &AutoConnectDeps{
		GetEnabled:            func() bool { return true },
		GetAuthenticated:      func() bool { return true },
		GetDaemonState:        func() string { return "ERROR" },
		GetConnectionInFlight: func() bool { return false },
		SetConnectionInFlight: func(v bool) { inFlight = append(inFlight, v) },
		GetLastServerID:       func() string { return "srv-1" },
		GetFallbackServerID:   func() string { return "" },
		ProvisionAndSwitch: func(_ string, done func(*ConnectResult, error)) {
			attempts++
			done(nil, errors.New("network"))
		},
		Now: func() float64 { return now },
	}
	ac := NewAutoConnect()
	ac.Init(deps)

	settled := false
	ac.AttemptInitialAutoConnect(func() { settled = true })
	if !settled || attempts != 1 {
		t.Fatalf("settled %v after %d attempts, want one settled attempt", settled, attempts)
	}
	for i, wait := range []float64{2000, 5000, 15000, 30000, 60000, 60000} {
		ac.NotifyStatusTick()
		if attempts != i+1 {
			t.Fatalf("retried before the %vms backoff ran out", wait)
		}
		now += wait
		ac.NotifyStatusTick()
		if attempts != i+2 {
			t.Fatalf("no retry once the %vms backoff ran out", wait)
		}
	}
	if len(inFlight) != 2*attempts || inFlight[0] != true || inFlight[1] != false {
		t.Fatalf("in-flight reports %v for %d attempts", inFlight, attempts)
	}
}
