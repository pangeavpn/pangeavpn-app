package api

import (
	"context"
	"strings"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// withKey is a profile as the hub's registration left it. Registering again keeps the ID and changes the key.
func withKey(p state.Profile, key string) state.Profile {
	p.WireGuard.ConfigText = "[Interface]\nPrivateKey=" + key + "\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n"
	return p
}

func (f *fakeWGManager) runsKey(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.running && strings.Contains(f.lastStartConfig, "PrivateKey="+key+"\n")
}

// A node answers only the key registered last. A session left on the one before it is CONNECTED and carries
// nothing, so the server's name alone does not make it "already connected".
func TestReplacedKey_IsTakenOverByALiveSession(t *testing.T) {
	ctx := context.Background()
	opts := ConnectOptions{PreferredTransport: "cloak"}
	for name, again := range map[string]func(*Service, string) error{
		"connect": func(s *Service, id string) error { return s.Connect(ctx, id, opts) },
		"switch":  func(s *Service, id string) error { return s.Switch(ctx, id, opts) },
	} {
		for _, inPlace := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				a, b := switchProfilePair()
				a = withKey(a, "first")
				ks := &fakeKillSwitch{}
				var svc *Service
				wgMgr := &fakeWGManager{}
				if inPlace {
					m := &fakeInPlaceWGManager{}
					svc, wgMgr = newInPlaceTestService(t, m, ks, a, b), &m.fakeWGManager
				} else {
					svc = newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, ks, a, b)
				}
				if err := svc.Connect(ctx, a.ID, opts); err != nil {
					t.Fatalf("Connect: %v", err)
				}

				starts := wgMgr.startCount
				if err := again(svc, a.ID); err != nil {
					t.Fatalf("%s with the same key: %v", name, err)
				}
				if wgMgr.startCount != starts {
					t.Error("a session on the right key was built again")
				}

				if err := svc.UpdateConfig(state.Config{Profiles: []state.Profile{withKey(a, "second"), b}}); err != nil {
					t.Fatalf("UpdateConfig: %v", err)
				}
				if err := again(svc, a.ID); err != nil {
					t.Fatalf("%s with a new key: %v", name, err)
				}
				if !wgMgr.runsKey("second") {
					t.Error("the tunnel still runs on the key the hub replaced")
				}
				if status := svc.Status(ctx); status.State != state.StateConnected || status.ProfileID != a.ID {
					t.Errorf("state = %s on %s (%s)", status.State, status.ProfileID, status.Detail)
				}
				if ks.clearCount > 0 {
					t.Error("the kill switch was lowered on the way")
				}
			})
		}
	}
}

// Every profile's device has the same name. A connect refused beside a live session leaves ERROR over it, and
// the next one took the old server's device for its own: CONNECTED to the new server, with nobody at the other end.
func TestConnect_NeverAdoptsAnotherServersDevice(t *testing.T) {
	ctx := context.Background()
	opts := ConnectOptions{PreferredTransport: "cloak"}
	a, b := switchProfilePair()
	a, b = withKey(a, "keyA"), withKey(b, "keyB")
	cloakMgr, naiveMgr, wgMgr, ks := &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, a, b)
	if err := svc.Connect(ctx, a.ID, opts); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := svc.Connect(ctx, b.ID, opts); err == nil {
		t.Fatal("Connect over a live session of another server succeeded, want it refused")
	}
	if err := svc.Connect(ctx, b.ID, ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("Connect over the error: %v", err)
	}
	if !wgMgr.runsKey("keyB") {
		t.Error("the tunnel still runs on the other server's key")
	}
	if cloakMgr.Status().Running || !naiveMgr.Status().Running {
		t.Error("the other server's transport was left running")
	}
	if status := svc.Status(ctx); status.State != state.StateConnected || status.ProfileID != b.ID {
		t.Errorf("state = %s on %s (%s)", status.State, status.ProfileID, status.Detail)
	}
	if ks.clearCount > 0 {
		t.Error("the kill switch was lowered on the way")
	}
}

// The way back after a refused connect: the hub has given the old server's profile a new key too.
func TestConnect_BackAfterARefusedOneTakesTheNewKey(t *testing.T) {
	ctx := context.Background()
	opts := ConnectOptions{PreferredTransport: "cloak"}
	a, b := switchProfilePair()
	a = withKey(a, "first")
	wgMgr := &fakeWGManager{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, &fakeKillSwitch{}, a, b)
	if err := svc.Connect(ctx, a.ID, opts); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := svc.Connect(ctx, b.ID, opts); err == nil {
		t.Fatal("Connect over a live session of another server succeeded, want it refused")
	}
	if err := svc.UpdateConfig(state.Config{Profiles: []state.Profile{withKey(a, "second"), b}}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if err := svc.Connect(ctx, a.ID, opts); err != nil {
		t.Fatalf("Connect back: %v", err)
	}
	if !wgMgr.runsKey("second") {
		t.Error("the tunnel still runs on the key the hub replaced")
	}
}

// The tunnel's config names the local port of the transport it was built on, so a session whose transport died
// is not up again because another one was started beside it.
func TestConnect_OverADeadTransportBuildsTheSessionAgain(t *testing.T) {
	ctx := context.Background()
	a, _ := switchProfilePair()
	cloakMgr, naiveMgr, wgMgr := &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, &fakeKillSwitch{}, a)
	if err := svc.Connect(ctx, a.ID, ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	_ = naiveMgr.Stop(ctx)
	svc.setError("naive stopped and could not be started again")
	starts := wgMgr.startCount
	if err := svc.Connect(ctx, a.ID, ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("Connect over the error: %v", err)
	}
	if wgMgr.startCount == starts || !naiveMgr.Status().Running {
		t.Errorf("device starts %d -> %d, transport running: %v", starts, wgMgr.startCount, naiveMgr.Status().Running)
	}
}

// Auto names no transport: a live session keeps the one it runs on, instead of being taken for a Cloak one.
func TestConnect_BackToALiveSessionKeepsItsTransport(t *testing.T) {
	ctx := context.Background()
	a, b := switchProfilePair()
	naiveMgr, wgMgr := &fakeNaiveManager{}, &fakeWGManager{}
	svc := newTestService(t, &fakeCloakManager{}, naiveMgr, wgMgr, &fakeKillSwitch{}, a, b)
	if err := svc.Connect(ctx, a.ID, ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := svc.Connect(ctx, b.ID, ConnectOptions{}); err == nil {
		t.Fatal("Connect over a live session of another server succeeded, want it refused")
	}
	starts := wgMgr.startCount
	if err := svc.Connect(ctx, a.ID, ConnectOptions{}); err != nil {
		t.Fatalf("Connect back: %v", err)
	}
	if status := svc.Status(ctx); status.State != state.StateConnected || status.ActiveTransport != "naive" || wgMgr.startCount != starts {
		t.Errorf("%s over %q, device starts %d -> %d", status.State, status.ActiveTransport, starts, wgMgr.startCount)
	}
	if err := svc.Disconnect(ctx, false); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if naiveMgr.Status().Running {
		t.Error("the transport outlived the session")
	}
}

// A switch that interrupts the rebuild of the very server it names finds ERROR and nothing up: that is no
// session to stay on.
func TestSwitch_ToTheServerBeingRebuiltFinishesIt(t *testing.T) {
	ctx := context.Background()
	opts := ConnectOptions{PreferredTransport: "cloak"}
	a, _ := switchProfilePair()
	cloakMgr, wgMgr := &fakeCloakManager{}, &fakeWGManager{}
	svc := newTestService(t, cloakMgr, &fakeNaiveManager{}, wgMgr, &fakeKillSwitch{}, a)
	if err := svc.Connect(ctx, a.ID, opts); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	entered := blockFirstStart(cloakMgr)
	rebuilt := make(chan struct{})
	go func() {
		defer close(rebuilt)
		svc.attemptSessionRebuild(ctx, a, "tunnel stopped carrying traffic")
	}()
	awaitOrFail(t, entered, "the rebuild to reach its transport start")
	if err := svc.Switch(ctx, a.ID, opts); err != nil {
		t.Fatalf("Switch: %v", err)
	}
	awaitOrFail(t, rebuilt, "the interrupted rebuild to unwind")
	if status := svc.Status(ctx); status.State != state.StateConnected || !status.WireGuard.Running {
		t.Errorf("switch said it was done: %s, tunnel running %v (%s)", status.State, status.WireGuard.Running, status.Detail)
	}
}
