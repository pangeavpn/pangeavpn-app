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
