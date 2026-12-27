package wg

import (
	"context"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn/bindtest"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// The shipped stall: guards held the manager lock across networksetup/route
// execs, so every /status blocked behind a ~6s repair on each health tick.
func TestEnsureDNS_DoesNotHoldManagerLockDuringRepair(t *testing.T) {
	prev := ensureSessionDNSFn
	block := make(chan struct{})
	started := make(chan struct{})
	ensureSessionDNSFn = func(_ *tunnelSession, _ []string) (bool, error) {
		close(started)
		<-block
		return false, nil
	}
	defer func() { ensureSessionDNSFn = prev }()

	m := &wireGuardGoManager{logs: state.NewLogStore(16), sessions: map[string]*tunnelSession{}}
	key := sanitizeTunnelName("pangea0")
	m.storeSession(key, &tunnelSession{interfaceName: "utun7"})

	profile := state.WireGuardProfile{TunnelName: "pangea0", DNS: []string{"1.1.1.1"}}
	go func() { _, _ = m.EnsureDNS(context.Background(), profile) }()
	<-started
	defer close(block)

	done := make(chan struct{})
	go func() { m.session(key); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("manager lock held across the DNS repair; /status would stall")
	}
}

func TestEnsureEndpointRoutes_DoesNotHoldManagerLockDuringRepair(t *testing.T) {
	prev := ensureSessionEndpointRoutesFn
	block := make(chan struct{})
	started := make(chan struct{})
	ensureSessionEndpointRoutesFn = func(_ context.Context, _ *tunnelSession, _ map[uint64]struct{}) (bool, error) {
		close(started)
		<-block
		return false, nil
	}
	defer func() { ensureSessionEndpointRoutesFn = prev }()

	m := &wireGuardGoManager{logs: state.NewLogStore(16), sessions: map[string]*tunnelSession{}}
	key := sanitizeTunnelName("pangea0")
	m.storeSession(key, &tunnelSession{interfaceName: "utun7"})

	profile := state.WireGuardProfile{TunnelName: "pangea0"}
	go func() { _, _ = m.EnsureEndpointRoutes(context.Background(), profile) }()
	<-started
	defer close(block)

	done := make(chan struct{})
	go func() { m.session(key); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("manager lock held across the route repair; /status would stall")
	}
}

// The lock's permit is for the adapter: it has to go first, or it lets out whatever gets its number next.
func TestCloseSession_SaysSoWhileTheAdapterIsStillThere(t *testing.T) {
	dev := device.NewDevice(tuntest.NewChannelTUN().TUN(), bindtest.NewChannelBinds()[0], device.NewLogger(device.LogLevelSilent, ""))
	t.Cleanup(dev.Close)
	m := &wireGuardGoManager{logs: state.NewLogStore(16), sessions: map[string]*tunnelSession{}}
	calls := 0
	m.SetBeforeClose(func() {
		calls++
		select {
		case <-dev.Wait():
			t.Error("told only after the device had closed")
		default:
		}
	})

	m.closeSession(&tunnelSession{interfaceName: "utun7", device: dev})
	if calls != 1 {
		t.Errorf("told %d times, want once", calls)
	}
	select {
	case <-dev.Wait():
	default:
		t.Error("the device is still open")
	}
}
