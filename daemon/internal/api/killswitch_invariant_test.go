package api

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// Once Connect has armed the lock, nothing but a user Disconnect may lower it:
// not a failed bring-up, not a daemon exit, not a restart with no session.

func TestConnect_FailedBringUpKeepsSessionForRecovery(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{}
	wgMgr := &fakeWGManager{startErr: errors.New("wg failed")}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, ks, profile)
	stub := stubSessionRecordStore(t)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{AllowLAN: true, PreferredTransport: "cloak"}); err == nil {
		t.Fatal("connect succeeded with a failing wireguard start")
	}

	if !ks.Active() || ks.clearCount != 0 {
		t.Fatalf("kill switch active=%v clears=%d, want armed and never cleared", ks.Active(), ks.clearCount)
	}
	current, ok := svc.getCurrentProfile()
	if !ok || current.ID != profile.ID {
		t.Fatalf("current profile = %q (ok=%v), want %q held for the retry loop", current.ID, ok, profile.ID)
	}
	rec, has := stub.get()
	if !has || rec.ProfileID != profile.ID || !rec.AllowLAN || rec.PreferredTransport != "cloak" {
		t.Fatalf("session record = %+v (has=%v), want the requested session persisted before bring-up", rec, has)
	}
	if currentState, _ := svc.machine.Get(); currentState != state.StateError {
		t.Fatalf("state = %v, want StateError so healthLoop keeps rebuilding", currentState)
	}
}

func TestShutdown_KeepsKillSwitchAndSessionRecordWhileConnected(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)
	stub := stubSessionRecordStore(t)
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, EndpointIPs: []string{"198.51.100.9"}})

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	enablesAfterConnect := ks.enableCount

	if err := svc.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}

	if ks.clearCount != 0 {
		t.Errorf("Clear() called %d times on shutdown, want 0: the user never pressed Disconnect", ks.clearCount)
	}
	if ks.enableCount != enablesAfterConnect {
		t.Errorf("Enable() called %d extra times on shutdown, want the permit set left for the reconnect", ks.enableCount-enablesAfterConnect)
	}
	if _, has := stub.get(); !has {
		t.Error("session record removed on shutdown, want it kept so the next start reconnects")
	}
}

func TestShutdown_KeepsLeftoverLockWithoutSession(t *testing.T) {
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubSessionRecordStore(t)
	stubKillSwitchState(t, platform.KillSwitchState{Active: true})

	if err := svc.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}
	if ks.clearCount != 0 {
		t.Errorf("Clear() called %d times, want 0: only a user Disconnect lowers the lock", ks.clearCount)
	}
}

func TestReconcileStartup_CrashWithoutSessionRecordHoldsKillSwitch(t *testing.T) {
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubSessionRecordStore(t)
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, EndpointIPs: []string{"198.51.100.9"}})

	svc.reconcileStartup(context.Background())

	if ks.clearCount != 0 {
		t.Errorf("Clear() called %d times, want 0", ks.clearCount)
	}
	if ks.enableCount != 1 || !slices.Contains(ks.enableEndpoints, "198.51.100.9") {
		t.Errorf("Enable() calls=%d endpoints=%v, want one re-arm from persisted IPs", ks.enableCount, ks.enableEndpoints)
	}
	if currentState, _ := svc.machine.Get(); currentState != state.StateError {
		t.Errorf("state = %v, want StateError so the UI offers Connect or Disconnect", currentState)
	}
	if _, ok := svc.getCurrentProfile(); ok {
		t.Error("current profile set with no recorded session; nothing should be redialled")
	}
}

func TestReconcileStartup_CrashWithUnknownProfileHoldsKillSwitch(t *testing.T) {
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stub := stubSessionRecordStore(t)
	stub.set(sessionRecord{ProfileID: "gone-profile"})
	stubKillSwitchState(t, platform.KillSwitchState{Active: true})

	svc.reconcileStartup(context.Background())

	if ks.clearCount != 0 {
		t.Errorf("Clear() called %d times, want 0", ks.clearCount)
	}
	if !ks.Active() {
		t.Error("kill switch not re-armed after a crash")
	}
	if currentState, _ := svc.machine.Get(); currentState != state.StateError {
		t.Errorf("state = %v, want StateError", currentState)
	}
}

func TestReconcileStartup_LiveLockWithoutStateFileIsHeld(t *testing.T) {
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubSessionRecordStore(t)
	stubKillSwitchState(t, platform.KillSwitchState{})

	svc.reconcileStartup(context.Background())

	if ks.clearCount != 0 {
		t.Errorf("Clear() called %d times, want 0: live rules with no state file are a lock, not litter", ks.clearCount)
	}
	if currentState, _ := svc.machine.Get(); currentState != state.StateError {
		t.Errorf("state = %v, want StateError", currentState)
	}
}

func TestReconcileStartup_LockdownCrashAlsoReconnectsRecordedSession(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)
	stub := stubSessionRecordStore(t)
	stub.set(sessionRecord{ProfileID: profile.ID, Lockdown: true})
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true, EndpointIPs: []string{"198.51.100.9"}})

	svc.reconcileStartup(context.Background())

	if ks.clearCount != 0 || !ks.enableLocked {
		t.Errorf("clears=%d locked=%v, want the lockdown lock re-armed untouched", ks.clearCount, ks.enableLocked)
	}
	current, ok := svc.getCurrentProfile()
	if !ok || current.ID != profile.ID {
		t.Fatalf("current profile = %q (ok=%v), want the recorded session redialled under lockdown too", current.ID, ok)
	}
	if currentState, _ := svc.machine.Get(); currentState != state.StateError {
		t.Errorf("state = %v, want StateError so the health loop redials", currentState)
	}
}

func TestClearKillSwitch_RefusedWhileSessionHeld(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{}
	wgMgr := &fakeWGManager{startErr: errors.New("wg failed")}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, ks, profile)
	stubSessionRecordStore(t)

	_ = svc.Connect(context.Background(), profile.ID, ConnectOptions{})

	if err := svc.ClearKillSwitch(context.Background()); err == nil {
		t.Fatal("ClearKillSwitch succeeded while a session is held; want a refusal pointing at Disconnect")
	}
	if ks.clearCount != 0 || !ks.Active() {
		t.Errorf("clears=%d active=%v, want the lock untouched", ks.clearCount, ks.Active())
	}
}

func TestClearKillSwitch_AllowedWhenIdle(t *testing.T) {
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubSessionRecordStore(t)

	if err := svc.ClearKillSwitch(context.Background()); err != nil {
		t.Fatalf("ClearKillSwitch() error = %v, want an idle lockdown lock cleared on request", err)
	}
	if ks.clearCount != 1 {
		t.Errorf("Clear() called %d times, want 1", ks.clearCount)
	}
}

// A lock that went away without a Clear leaves host settings behind that only
// a Clear restores, so a start with no lock live must release them itself.
func TestReconcileStartup_ReleasesOrphanedSettingsOnlyWithNoLock(t *testing.T) {
	for name, tc := range map[string]struct {
		persisted   platform.KillSwitchState
		liveRules   bool
		wantRelease int
	}{
		"no lock":                  {wantRelease: 1},
		"live rules with no state": {liveRules: true},
		"persisted lock":           {persisted: platform.KillSwitchState{Active: true, EndpointIPs: []string{"198.51.100.9"}}},
	} {
		t.Run(name, func(t *testing.T) {
			ks := &fakeKillSwitch{active: tc.liveRules}
			svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
			stubSessionRecordStore(t)
			stubKillSwitchState(t, tc.persisted)

			svc.reconcileStartup(context.Background())

			if ks.releaseCount != tc.wantRelease {
				t.Errorf("ReleaseOrphanedSettings() called %d times, want %d", ks.releaseCount, tc.wantRelease)
			}
		})
	}
}

func TestReconcileStartup_ReleaseFailureIsOnlyLogged(t *testing.T) {
	ks := &fakeKillSwitch{releaseErr: errors.New("access denied")}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubSessionRecordStore(t)
	stubKillSwitchState(t, platform.KillSwitchState{})

	svc.reconcileStartup(context.Background())

	if ks.enableCount != 0 || ks.clearCount != 0 {
		t.Errorf("enables=%d clears=%d, want a failed release to leave the lock alone", ks.enableCount, ks.clearCount)
	}
	if !logMentions(svc, "access denied") {
		t.Error("failed release not logged")
	}
}

// An unreadable state file with no live rules is still "no lock", so a pause the
// lost state file can no longer account for must be released too.
func TestReconcileStartup_UnreadableStateWithNoLockReleasesOrphanedSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		liveRules   bool
		wantRelease int
	}{
		"no live rules": {wantRelease: 1},
		"live rules":    {liveRules: true},
	} {
		t.Run(name, func(t *testing.T) {
			ks := &fakeKillSwitch{active: tc.liveRules}
			svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
			stubSessionRecordStore(t)
			original := loadKillSwitchState
			loadKillSwitchState = func() (platform.KillSwitchState, error) {
				return platform.KillSwitchState{}, platform.ErrKillSwitchStateUnreadable
			}
			t.Cleanup(func() { loadKillSwitchState = original })

			svc.reconcileStartup(context.Background())

			if ks.releaseCount != tc.wantRelease {
				t.Errorf("ReleaseOrphanedSettings() called %d times, want %d", ks.releaseCount, tc.wantRelease)
			}
		})
	}
}

func TestClearKillSwitch_NoLockReleasesOrphanedSettings(t *testing.T) {
	for name, tc := range map[string]struct {
		active      bool
		wantClear   int
		wantRelease int
	}{
		"no lock":   {wantRelease: 1},
		"idle lock": {active: true, wantClear: 1},
	} {
		t.Run(name, func(t *testing.T) {
			ks := &fakeKillSwitch{active: tc.active}
			svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
			stubSessionRecordStore(t)

			if err := svc.ClearKillSwitch(context.Background()); err != nil {
				t.Fatalf("ClearKillSwitch() error = %v", err)
			}
			if ks.clearCount != tc.wantClear || ks.releaseCount != tc.wantRelease {
				t.Errorf("clears=%d releases=%d, want %d and %d", ks.clearCount, ks.releaseCount, tc.wantClear, tc.wantRelease)
			}
		})
	}
}

// partialLock is a kill switch of which only part is there: no lock, but something to clear.
type partialLock struct{ *fakeKillSwitch }

func (partialLock) HasRemnants() bool { return true }

// Part of a lock still cuts the machine off, so both ways to take a lock down must reach it, and
// say so when they can't: the lock would come back after a disconnect that reported success.
func TestPartOfALockIsTakenDownOnRequest(t *testing.T) {
	for name, clear := range map[string]func(*Service) error{
		"disconnect":   func(s *Service) error { return s.Disconnect(context.Background(), false) },
		"lockdown off": func(s *Service) error { return s.ClearKillSwitch(context.Background()) },
	} {
		for _, clearErr := range []error{nil, errors.New("no filter engine")} {
			t.Run(fmt.Sprintf("%s, clear says %v", name, clearErr), func(t *testing.T) {
				ks := &fakeKillSwitch{clearErr: clearErr}
				svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
				svc.killSwitch = partialLock{ks}
				stubSessionRecordStore(t)

				if err := clear(svc); (err != nil) != (clearErr != nil) {
					t.Errorf("error = %v, want one only if Clear failed", err)
				}
				if ks.clearCount != 1 || ks.releaseCount != 0 {
					t.Errorf("clears=%d releases=%d, want 1 and 0", ks.clearCount, ks.releaseCount)
				}
			})
		}
	}
}

// Lockdown over part of a lock has to put in the rest, not record the part as the lock.
func TestEngageKillSwitch_CompletesPartOfALock(t *testing.T) {
	ks := &fakeKillSwitch{enableErr: errors.New("block refused")}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks)
	svc.killSwitch = partialLock{ks}
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true})

	if err := svc.EngageKillSwitch(context.Background(), "", false); err == nil {
		t.Error("EngageKillSwitch() reported success with the lock not whole")
	}
	ks.enableErr = nil
	if err := svc.EngageKillSwitch(context.Background(), "", false); err != nil {
		t.Errorf("EngageKillSwitch() error = %v", err)
	}
	if ks.enableCount != 2 || !ks.enableLocked {
		t.Errorf("enables=%d locked=%v, want 2 and true", ks.enableCount, ks.enableLocked)
	}
}

// A resolver the profile names is routed into the tunnel (Allow LAN re-includes
// it), so an interface-wide permit only ever lets queries out once the tunnel is down.
func TestKillSwitchPermits_NeverPermitsAResolverOutsideTheTunnel(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.DNS = []string{"192.168.1.2", "10.8.0.1", "1.1.1.1"}

	for _, allowLAN := range []bool{true, false} {
		permits := killSwitchPermitsFor(profile, allowLAN)
		for _, resolver := range profile.WireGuard.DNS {
			if slices.Contains(permits, resolver) {
				t.Errorf("allowLAN=%v: permits %v include resolver %s; with the tunnel down its queries would leave on the physical NIC", allowLAN, permits, resolver)
			}
		}
	}
}

// The session permits also carry running hub-proxy nodes; a node that is also a
// named resolver must stay shut for the same reason.
func TestSessionKillSwitchPermits_NeverPermitsAResolverOutsideTheTunnel(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.DNS = []string{"10.8.0.1", "1.1.1.1"}
	vouching := testProfile()
	vouching.ID = "test-profile-2"
	vouching.TransportEndpointIPs = []string{"1.1.1.1"}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile, vouching)
	svc.SetRealityProxy(&fakeRealityProxy{port: 41000, remote: "1.1.1.1"})

	for _, allowLAN := range []bool{true, false} {
		permits := svc.sessionKillSwitchPermits(profile, allowLAN)
		for _, resolver := range profile.WireGuard.DNS {
			if slices.Contains(permits, resolver) {
				t.Errorf("allowLAN=%v: permits %v include resolver %s via a hub proxy node", allowLAN, permits, resolver)
			}
		}
	}
}

// Under Lockdown the lock outlives the session, but the tunnel permit must not:
// macOS hands the same utunN to the next creator, Windows can reuse a LUID index.
func TestDisconnect_LockdownDropsTheTunnelPermit(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{Lockdown: true}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	if ks.updateCount == 0 {
		t.Fatal("connect never permitted the tunnel; the test would prove nothing")
	}
	if err := svc.Disconnect(context.Background(), true); err != nil {
		t.Fatalf("lockdown disconnect failed: %v", err)
	}

	if ks.dropTunnelCount != 1 {
		t.Errorf("DropTunnelPermit() called %d times, want 1: the dead tunnel's permit stays in the idle lock", ks.dropTunnelCount)
	}
	if ks.clearCount != 0 || !ks.Active() {
		t.Errorf("clears=%d active=%v, want the lock itself kept", ks.clearCount, ks.Active())
	}
}

// While a session runs the hub is reachable through the tunnel, so a permit for
// an address no stored profile vouches for has no honest use: it is an exfil hole.
func TestPermitHosts_RefusesAnUnknownIPWhileASessionRuns(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.BypassHosts = []string{"198.51.100.1"}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)
	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{Lockdown: true}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true, EndpointIPs: []string{"198.51.100.1"}})
	enables := ks.enableCount

	if err := svc.PermitHosts(context.Background(), []string{"203.0.113.9"}); err == nil {
		t.Fatal("PermitHosts() accepted an address no profile vouches for while connected")
	}
	if ks.enableCount != enables {
		t.Errorf("Enable() called %d extra times, want the lock untouched", ks.enableCount-enables)
	}
}

// The hub's own address, as recorded at provisioning, stays permittable at any time.
func TestPermitHosts_AcceptsTheStoredHubIPWhileASessionRuns(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.BypassHosts = []string{"198.51.100.1"}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)
	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{Lockdown: true}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true, EndpointIPs: []string{"192.0.2.50"}})

	if err := svc.PermitHosts(context.Background(), []string{"198.51.100.1"}); err != nil {
		t.Fatalf("PermitHosts() refused the stored hub IP: %v", err)
	}
	if !slices.Contains(ks.enableEndpoints, "198.51.100.1") {
		t.Errorf("Enable() endpoints = %v, want the hub IP permitted", ks.enableEndpoints)
	}
}

// Wherever the lock outlives the device, the permit has to be gone before it: the system can give
// the dead tunnel's name or index to whatever creates an interface next.
func TestTunnelPermitNeverOutlivesTheDevice(t *testing.T) {
	ctx := context.Background()
	for name, scenario := range map[string]func(*testing.T, *Service, *gatedProbe, *fakeInPlaceWGManager){
		"a first connect that fails": func(t *testing.T, svc *Service, probe *gatedProbe, _ *fakeInPlaceWGManager) {
			probe.reset(map[string]bool{})
			if err := svc.Connect(ctx, "p1", ConnectOptions{}); err == nil {
				t.Fatal("connected with every transport blocked")
			}
		},
		"a rebuild that finds no transport": func(t *testing.T, svc *Service, probe *gatedProbe, wgMgr *fakeInPlaceWGManager) {
			connectOverReality(t, svc, probe, wgMgr)
			probe.reset(map[string]bool{})
			runProbedHealthChecks(svc, dnsProbeFailuresBeforeRebuild)
		},
		"a switch that finds no transport": func(t *testing.T, svc *Service, probe *gatedProbe, wgMgr *fakeInPlaceWGManager) {
			addProfile(t, svc, secondCascadeProfile())
			connectOverReality(t, svc, probe, wgMgr)
			probe.reset(map[string]bool{})
			if err := svc.Switch(ctx, "p2", ConnectOptions{}); err == nil {
				t.Fatal("switched with every transport blocked")
			}
		},
		"the daemon stopping": func(t *testing.T, svc *Service, probe *gatedProbe, wgMgr *fakeInPlaceWGManager) {
			connectOverReality(t, svc, probe, wgMgr)
			if err := svc.Shutdown(ctx); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, probe, wgMgr, _ := inPlaceCascadeService(t)
			ks := svc.killSwitch.(*fakeKillSwitch)
			var permitted []platform.TunnelRef
			wgMgr.onStop = func() {
				ks.mu.Lock()
				defer ks.mu.Unlock()
				permitted = append(permitted, ks.updateTunnel)
			}
			scenario(t, svc, probe, wgMgr)
			if _, _, running := deviceCounts(wgMgr); running || len(permitted) == 0 {
				t.Fatalf("device running %v after %d stops; the test would prove nothing", running, len(permitted))
			}
			for _, tunnel := range permitted {
				if tunnel != (platform.TunnelRef{}) {
					t.Errorf("the device went with its permit %+v still in the lock", tunnel)
				}
			}
			if ks.updateCount == 0 || !ks.Active() {
				t.Errorf("tunnel permitted %d times, lock active %v; the test would prove nothing", ks.updateCount, ks.Active())
			}
		})
	}
}

type tamperedKillSwitch struct {
	*fakeKillSwitch
	looks int
}

func (k *tamperedKillSwitch) Reassert(context.Context) (bool, error) {
	k.looks++
	return true, nil
}

// A rebuild keeps the health loop for as long as it takes, and the network change behind it is also
// when other programs reload the firewall.
func TestLockIsLookedAfterWhileTheHealthLoopIsBusy(t *testing.T) {
	svc, _, _, _ := inPlaceCascadeService(t)
	ks := &tamperedKillSwitch{fakeKillSwitch: svc.killSwitch.(*fakeKillSwitch)}
	svc.killSwitch = ks

	svc.lockTick(t.Context())
	if ks.looks != 0 {
		t.Fatal("looked while the health loop does so itself")
	}
	svc.healthBusy.Store(true)
	svc.lockTick(t.Context())
	if ks.looks != 1 {
		t.Fatalf("looked %d times during a rebuild, want once", ks.looks)
	}
}

type closeNotifyingWG struct {
	*fakeWGManager
	beforeClose func()
}

func (f *closeNotifyingWG) SetBeforeClose(fn func()) { f.beforeClose = fn }

// Start replaces an adapter it cannot switch in place. Its permit must go with it there too.
func TestReplacedAdapterTakesItsPermitAlong(t *testing.T) {
	wgMgr := &closeNotifyingWG{fakeWGManager: &fakeWGManager{}}
	ks := &fakeKillSwitch{}
	NewService(state.NewMachine(), state.NewLogStore(16), nil, nil, nil, nil, nil, nil, nil, nil, wgMgr, ks)
	if wgMgr.beforeClose == nil {
		t.Fatal("the service does not ask to be told")
	}
	wgMgr.beforeClose()
	if ks.dropTunnelCount != 1 || ks.clearCount != 0 {
		t.Fatalf("permit dropped %d times, lock cleared %d times; want 1 and 0", ks.dropTunnelCount, ks.clearCount)
	}
}

// After a Lockdown disconnect the server just left loses its permit too: only the hub keeps one.
func TestDisconnect_LockdownDropsTheServersPermit(t *testing.T) {
	profile := testProfile()
	profile.Cloak.RemoteHost = "192.0.2.50"
	profile.WireGuard.BypassHosts = []string{"203.0.113.7"}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)
	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{Lockdown: true}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(ks.enableEndpoints, "192.0.2.50") {
		t.Fatal("the server was never permitted")
	}
	if err := svc.Disconnect(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if want := []string{"203.0.113.7"}; !slices.Equal(ks.enableEndpoints, want) {
		t.Errorf("permitted afterwards: %v, want %v", ks.enableEndpoints, want)
	}
}
