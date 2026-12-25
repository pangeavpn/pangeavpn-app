package api

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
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
	networks    []string
	lost, slept int
}

func (f *networkRecordingTectonic) NetworkLost() { f.lost++ }
func (f *networkRecordingTectonic) HostSlept()   { f.slept++ }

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
	if rec.lost != 1 {
		t.Fatalf("Tectonic was told %d times that the network went, want once", rec.lost)
	}
}

// After a sleep Tectonic hears that its lanes are dead, and of the network at once if there is one:
// a wired host may wake with its link up and no event to come.
func TestResumeTellsTectonicItsLanesAreDead(t *testing.T) {
	notified := func(svc *Service) { svc.onSystemResume(context.Background(), "test resume") }
	for _, tc := range []struct {
		name     string
		wake     func(*Service)
		routeErr error
		want     []string
	}{
		{"network up", notified, nil, []string{"wired"}},
		{"no route yet", notified, platform.ErrNoDefaultRoute, nil},
		{"late health tick", func(svc *Service) { svc.onHealthGap(context.Background(), time.Hour, false) }, nil, []string{"wired"}},
		{"network event first", func(svc *Service) { svc.onHealthGap(context.Background(), time.Hour, true) }, nil, []string{"wired"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, _ := newSysEventsTestService(t)
			svc.physicalRoute = func() (string, string, error) { return "Ethernet", "10.0.0.5", tc.routeErr }
			svc.networkKey = func() string { return "wired" }
			rec := &networkRecordingTectonic{tectonicManager: svc.tectonic}
			svc.tectonic = rec

			tc.wake(svc)

			if rec.slept != 1 || !slices.Equal(rec.networks, tc.want) {
				t.Fatalf("Tectonic was told %d times that the host slept and of %q, want once and %q", rec.slept, rec.networks, tc.want)
			}
		})
	}
}
