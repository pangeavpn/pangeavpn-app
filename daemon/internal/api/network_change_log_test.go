package api

import (
	"slices"
	"strings"
	"testing"
)

// The network-change log is the diagnostic that tells us how fast a host's
// default route flaps (e.g. a Zscaler client shifting the local address): it must
// record a real move, stay quiet on a repeat, and name the new address.
func TestOnNetworkChanged_LogsRouteMoveOncePerChange(t *testing.T) {
	svc, _ := newSysEventsTestService(t)
	addr := "10.0.0.5"
	svc.physicalRoute = func() (string, string, error) { return "Wi-Fi", addr, nil }

	routeLogs := func() []string {
		var msgs []string
		for _, e := range svc.logs.Since(0) {
			if strings.Contains(e.Msg, "network changed: default route now via") {
				msgs = append(msgs, e.Msg)
			}
		}
		return msgs
	}

	svc.onNetworkChanged()
	if got := len(routeLogs()); got != 1 {
		t.Fatalf("after first change: route logs = %d, want 1", got)
	}

	// Same route again must not re-log, so the ring measures real flaps only.
	svc.onNetworkChanged()
	if got := len(routeLogs()); got != 1 {
		t.Fatalf("after an unchanged event: route logs = %d, want 1", got)
	}

	// A real move logs again and names the new address.
	addr = "10.0.0.9"
	svc.onNetworkChanged()
	logs := routeLogs()
	if len(logs) != 2 {
		t.Fatalf("after a route move: route logs = %d, want 2", len(logs))
	}
	if !strings.Contains(logs[len(logs)-1], "10.0.0.9") {
		t.Fatalf("latest route log = %q, want it to name 10.0.0.9", logs[len(logs)-1])
	}
}

// When the link drops, the change is logged once as a link-down, not as a route.
func TestOnNetworkChanged_LogsLinkDownOnce(t *testing.T) {
	svc, _ := newSysEventsTestService(t)
	// No usable network: force the early-return branch.
	svc.networkKey = func() string { return "" }

	downLogs := func() int {
		n := 0
		for _, e := range svc.logs.Since(0) {
			if strings.Contains(e.Msg, "no usable default route") {
				n++
			}
		}
		return n
	}

	svc.onNetworkChanged()
	svc.onNetworkChanged()
	if got := downLogs(); got != 1 {
		t.Fatalf("link-down logs = %d, want 1 (deduped)", got)
	}
}

// networkRecordingTectonic is the real manager, recording the networks it is told of.
type networkRecordingTectonic struct {
	tectonicManager
	networks []string
}

func (f *networkRecordingTectonic) SetNetwork(network string) {
	f.networks = append(f.networks, network)
}

// Tectonic outlives a network change, so each one with a network to dial
// from reaches it, keyed as the transport memory keys it.
func TestOnNetworkChanged_TellsTectonicTheNetwork(t *testing.T) {
	svc, _ := newSysEventsTestService(t)
	svc.physicalRoute = func() (string, string, error) { return "Wi-Fi", "10.0.0.5", nil }
	key := "wifi-home"
	svc.networkKey = func() string { return key }
	rec := &networkRecordingTectonic{tectonicManager: svc.tectonic}
	svc.tectonic = rec

	svc.onNetworkChanged()
	key = "wifi-cafe"
	svc.onNetworkChanged()
	key = ""
	svc.onNetworkChanged()

	if want := []string{"wifi-home", "wifi-cafe"}; !slices.Equal(rec.networks, want) {
		t.Fatalf("Tectonic was told %q, want %q", rec.networks, want)
	}
}
