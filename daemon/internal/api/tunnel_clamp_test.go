package api

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

type fakeTUICManager struct{ running atomic.Bool }

func (f *fakeTUICManager) Start(context.Context, state.TUICProfile) error {
	f.running.Store(true)
	return nil
}

func (f *fakeTUICManager) Stop(context.Context) error {
	f.running.Store(false)
	return nil
}

func (f *fakeTUICManager) Status() state.TransportStatus {
	return state.TransportStatus{Running: f.running.Load()}
}

func (f *fakeTUICManager) WaitForSession(context.Context, time.Duration) error { return nil }

func (f *fakeTUICManager) BoundLocalPort() int { return 51831 }

// clampTestService has two servers with every transport the clamp tests use, on a manager
// that re-points its live device.
func clampTestService(t *testing.T) (*Service, *fakeInPlaceWGManager) {
	t.Helper()
	a, b := switchProfilePair()
	for _, p := range []*state.Profile{&a, &b} {
		p.TUIC = &state.TUICProfile{RemoteHost: p.Cloak.RemoteHost, RemotePort: 443, UUID: "u", Password: "p"}
		p.Shadowsocks = &state.ShadowsocksProfile{RemoteHost: p.Cloak.RemoteHost, RemotePort: 8388, Method: "m", Password: "p"}
	}
	wgMgr := &fakeInPlaceWGManager{}
	svc := NewService(state.NewMachine(), state.NewLogStore(200), testConfigStore(t, a, b), &fakeCloakManager{}, &fakeNaiveManager{},
		&fakeRealityManager{}, &fakeHysteria2Manager{}, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, wgMgr, &fakeKillSwitch{})
	stubSessionRecordStore(t)
	svc.tuic = &fakeTUICManager{}
	svc.handshakeTimeout = 200 * time.Millisecond
	svc.networkRepair = func(context.Context, []string) ([]string, error) { return nil, nil }
	svc.networkKey = func() string { return "eth0:192.0.2.10" }
	svc.hostInternet = func() (bool, bool) { return false, false }
	svc.reachProbe = nil
	return svc, wgMgr
}

// Every switch re-points one live device, so each must set the clamp its transport needs, or
// lift the last one's, before WireGuard runs over it.
func TestSwitch_TheTCPClampFollowsTheTransport(t *testing.T) {
	svc, wgMgr := clampTestService(t)
	ctx := context.Background()
	if err := svc.Connect(ctx, "srv-a", ConnectOptions{PreferredTransport: "hysteria2"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	want := []int{1136}
	server := "srv-b"
	for _, step := range []struct {
		kind  string
		clamp int
	}{{"reality", 0}, {"tuic", 1136}, {"shadowsocks", 0}, {"hysteria2", 1136}, {"cloak", 0}} {
		if err := svc.Switch(ctx, server, ConnectOptions{PreferredTransport: step.kind}); err != nil {
			t.Fatalf("Switch to %s: %v", step.kind, err)
		}
		want = append(want, step.clamp)
		if server == "srv-b" {
			server = "srv-a"
		} else {
			server = "srv-b"
		}
	}
	if !slices.Equal(wgMgr.startClamps, want) {
		t.Fatalf("clamp at each WireGuard start = %v, want %v", wgMgr.startClamps, want)
	}
	if wgMgr.stopCount != 0 {
		t.Fatalf("the device was stopped %d times; these switches must be in place", wgMgr.stopCount)
	}
}

// A candidate that fails must not leave its clamp to the one after it.
func TestCascade_EachCandidateGetsItsOwnTCPClamp(t *testing.T) {
	for _, race := range []bool{false, true} {
		svc, wgMgr := clampTestService(t)
		svc.raceConfig.MaxInFlight = 1
		svc.raceConfig.Grace = 10 * time.Millisecond
		wgMgr.noHandshake = true
		if err := svc.Connect(context.Background(), "srv-a", ConnectOptions{DisableTransportRace: !race}); err == nil {
			t.Fatal("Connect succeeded without a handshake")
		}
		// reality, cloak, shadowsocks, hysteria2, tuic, naive
		if want := []int{0, 0, 0, 1136, 1136, 0}; !slices.Equal(wgMgr.startClamps, want) {
			t.Errorf("race=%t: clamp at each WireGuard start = %v, want %v", race, wgMgr.startClamps, want)
		}
	}
}

func TestAdoptedTunnelTakesItsTransportsTCPClamp(t *testing.T) {
	for _, tc := range []struct {
		preferred string
		stale     int
		want      int
	}{{"hysteria2", 0, 1136}, {"tuic", 0, 1136}, {"", 1136, 0}, {"reality", 1136, 0}, {transportKindWireGuard, 1136, 0}} {
		svc, wgMgr := clampTestService(t)
		wgMgr.running, wgMgr.clampMTU = true, tc.stale
		profile, _ := svc.config.FindProfile("srv-a")
		if adopted, err := svc.attachToRunningSession(context.Background(), profile, tc.preferred); !adopted || err != nil {
			t.Fatalf("%q: adopted=%t, %v", tc.preferred, adopted, err)
		}
		if wgMgr.clampMTU != tc.want {
			t.Errorf("adopting over %q left the clamp at %d, want %d", tc.preferred, wgMgr.clampMTU, tc.want)
		}
	}
}
