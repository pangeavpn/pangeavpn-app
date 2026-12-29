package api

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

func newInPlaceTestService(t *testing.T, wgMgr *fakeInPlaceWGManager, ks *fakeKillSwitch, profiles ...state.Profile) *Service {
	t.Helper()
	svc := NewService(state.NewMachine(), state.NewLogStore(100), testConfigStore(t, profiles...), &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{}, &fakeHysteria2Manager{}, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, wgMgr, ks)
	stubSessionRecordStore(t)
	svc.handshakeTimeout = 200 * time.Millisecond
	svc.networkRepair = func(context.Context, []string) ([]string, error) { return nil, nil }
	svc.networkKey = func() string { return "eth0:192.0.2.10" }
	svc.hostInternet = func() (bool, bool) { return false, false }
	return svc
}

// blockFirstStart parks the fake's next Start until its context ends; later
// starts behave normally. The channel closes once the parked start is reached.
func blockFirstStart(mgr *fakeCloakManager) <-chan struct{} {
	entered := make(chan struct{})
	var taken atomic.Bool
	mgr.mu.Lock()
	mgr.startHook = func(ctx context.Context) error {
		if !taken.CompareAndSwap(false, true) {
			return nil
		}
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	mgr.mu.Unlock()
	return entered
}

func awaitOrFail(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// A switch provisions through the hub while the old tunnel still owns routing;
// with the hub inside that tunnel, a dead tunnel stranded every switch.
func TestPermitHosts_RoutesHubAroundLiveTunnel(t *testing.T) {
	a, _ := switchProfilePair()
	a.WireGuard.BypassHosts = []string{"203.0.113.7"}
	a.WireGuard.HubInTunnel = true
	wgMgr := &fakeInPlaceWGManager{}
	ks := &fakeKillSwitch{}
	svc := newInPlaceTestService(t, wgMgr, ks, a)

	if err := svc.Connect(context.Background(), a.ID, ConnectOptions{PreferredTransport: "cloak"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, EndpointIPs: []string{"10.0.0.1", "203.0.113.7"}})

	if err := svc.PermitHosts(context.Background(), []string{"203.0.113.7"}); err != nil {
		t.Fatalf("PermitHosts: %v", err)
	}

	wgMgr.mu.Lock()
	defer wgMgr.mu.Unlock()
	if len(wgMgr.pinnedHosts) != 1 || !slices.Equal(wgMgr.pinnedHosts[0], []string{"203.0.113.7"}) {
		t.Fatalf("pinned routes = %v, want exactly one pin for the hub IP", wgMgr.pinnedHosts)
	}
	if ks.enableCount != 1 {
		t.Errorf("Enable() called %d times, want 1 — the route must be pinned even when the permit already exists", ks.enableCount)
	}
}

func TestPermitHosts_NoRouteWithoutSession(t *testing.T) {
	a := testProfile()
	a.WireGuard.BypassHosts = []string{"203.0.113.7"}
	wgMgr := &fakeInPlaceWGManager{}
	ks := &fakeKillSwitch{active: true}
	svc := newInPlaceTestService(t, wgMgr, ks, a)
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true})

	if err := svc.PermitHosts(context.Background(), []string{"203.0.113.7"}); err != nil {
		t.Fatalf("PermitHosts: %v", err)
	}
	wgMgr.mu.Lock()
	defer wgMgr.mu.Unlock()
	if wgMgr.pinCount != 0 {
		t.Errorf("PinEndpointRoutes called %d times with no session, want 0", wgMgr.pinCount)
	}
}

// A failed switch used to leave recovery due on the next tick, and that rebuild
// then held opMu for a whole cascade against the app's own next attempt.
func TestSwitch_FailureDefersRecovery(t *testing.T) {
	a, b := switchProfilePair()
	wgMgr := &fakeWGManager{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, &fakeKillSwitch{}, a, b)
	opts := ConnectOptions{PreferredTransport: "cloak"}
	if err := svc.Connect(context.Background(), a.ID, opts); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	wgMgr.mu.Lock()
	wgMgr.noHandshake = true
	wgMgr.mu.Unlock()
	if err := svc.Switch(context.Background(), b.ID, opts); err == nil {
		t.Fatal("Switch succeeded over a tunnel that never handshakes")
	}
	if svc.recoveryDue() {
		t.Error("recovery due immediately after a failed switch; it must get the same grace as a failed connect")
	}
}

// A switch arriving while a background rebuild holds opMu must interrupt the
// rebuild and land on the new server, not queue behind the whole cascade.
func TestSwitch_PreemptsRunningRebuild(t *testing.T) {
	a, b := switchProfilePair()
	cloakMgr := &fakeCloakManager{}
	svc := newTestService(t, cloakMgr, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, a, b)
	opts := ConnectOptions{PreferredTransport: "cloak"}
	ctx := context.Background()
	if err := svc.Connect(ctx, a.ID, opts); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	entered := blockFirstStart(cloakMgr)
	rebuildDone := make(chan struct{})
	go func() {
		defer close(rebuildDone)
		svc.attemptSessionRebuild(ctx, a, "tunnel stopped carrying traffic")
	}()
	awaitOrFail(t, entered, "the rebuild to reach its transport start")

	switched := make(chan error, 1)
	go func() { switched <- svc.Switch(ctx, b.ID, opts) }()
	select {
	case err := <-switched:
		if err != nil {
			t.Fatalf("Switch during a rebuild: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Switch queued behind the rebuild instead of preempting it")
	}
	awaitOrFail(t, rebuildDone, "the preempted rebuild to unwind")

	if status := svc.Status(ctx); status.State != state.StateConnected {
		t.Fatalf("after switch: state = %s (%s)", status.State, status.Detail)
	}
	if active, _ := svc.getCurrentProfile(); active.ID != b.ID {
		t.Fatalf("current profile = %s, want %s", active.ID, b.ID)
	}
	if svc.recoveryPending() {
		t.Error("the preempted rebuild was booked as a failed attempt")
	}
}

// While the app looks for a way to the hub it starts a proxy on one node after another. That may only interrupt a
// rebuild where the lock has to open for it.
func TestPermitHosts_LeavesARebuildAlone(t *testing.T) {
	const (
		hubIP   = "203.0.113.7"
		otherIP = "203.0.113.50" // another server's node
	)
	for name, c := range map[string]struct {
		host      string
		inPlace   bool
		want      error
		interrupt bool
	}{
		"a node nobody knows":            {host: "203.0.113.99", want: ErrPermitUnvouched},
		"the lock is open to it":         {host: hubIP},
		"the lock is shut to it":         {host: otherIP, interrupt: true},
		"it needs a route of its own":    {host: hubIP, inPlace: true, interrupt: true},
		"unknown, with routes to be set": {host: "203.0.113.99", inPlace: true, want: ErrPermitUnvouched},
	} {
		t.Run(name, func(t *testing.T) {
			a, b := switchProfilePair()
			a.WireGuard.BypassHosts = []string{hubIP}
			b.WireGuard.BypassHosts = []string{otherIP}
			var svc *Service
			if c.inPlace {
				svc = newInPlaceTestService(t, &fakeInPlaceWGManager{}, &fakeKillSwitch{}, a, b)
			} else {
				svc = newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, a, b)
			}
			ctx := context.Background()
			if err := svc.Connect(ctx, a.ID, ConnectOptions{PreferredTransport: "cloak"}); err != nil {
				t.Fatalf("Connect: %v", err)
			}
			stubKillSwitchState(t, platform.KillSwitchState{Active: true, EndpointIPs: []string{"10.0.0.1", hubIP}})
			entered := blockFirstStart(svc.cloak.(*fakeCloakManager))
			rebuildCtx, stop := context.WithCancel(ctx)
			defer stop()
			rebuilt := make(chan struct{})
			go func() {
				defer close(rebuilt)
				svc.attemptSessionRebuild(rebuildCtx, a, "tunnel stopped carrying traffic")
			}()
			awaitOrFail(t, entered, "the rebuild to reach its transport start")

			permitted := make(chan error, 1)
			go func() { permitted <- svc.PermitHosts(ctx, []string{c.host}) }()
			select {
			case err := <-permitted:
				if !errors.Is(err, c.want) {
					t.Errorf("PermitHosts: %v, want %v", err, c.want)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("PermitHosts queued behind the rebuild")
			}
			select {
			case <-rebuilt:
				if !c.interrupt {
					t.Error("the rebuild was interrupted")
				}
			case <-time.After(100 * time.Millisecond):
				if c.interrupt {
					t.Error("the rebuild went on")
				}
			}
			stop()
			awaitOrFail(t, rebuilt, "the rebuild to end")
		})
	}
}

// A preempted rebuild used to release the device it kept, so the switch that
// preempted it found nothing to re-point and created a new adapter.
func TestSwitch_PreemptedRebuildLeavesDeviceToTheSwitch(t *testing.T) {
	a, b := switchProfilePair()
	wgMgr := &fakeInPlaceWGManager{}
	svc := newInPlaceTestService(t, wgMgr, &fakeKillSwitch{}, a, b)
	opts := ConnectOptions{PreferredTransport: "cloak"}
	ctx := context.Background()
	if err := svc.Connect(ctx, a.ID, opts); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	stops, starts, _ := deviceCounts(wgMgr)

	entered := blockFirstStart(svc.cloak.(*fakeCloakManager))
	rebuildDone := make(chan struct{})
	go func() {
		defer close(rebuildDone)
		svc.attemptSessionRebuild(ctx, a, "tunnel stopped carrying traffic")
	}()
	awaitOrFail(t, entered, "the rebuild to reach its transport start")

	switched := make(chan error, 1)
	go func() { switched <- svc.Switch(ctx, b.ID, opts) }()
	select {
	case err := <-switched:
		if err != nil {
			t.Fatalf("Switch during a rebuild: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Switch queued behind the rebuild instead of preempting it")
	}
	awaitOrFail(t, rebuildDone, "the preempted rebuild to unwind")

	gotStops, gotStarts, running := deviceCounts(wgMgr)
	if gotStops != stops {
		t.Errorf("device stopped %d times across the preemption, want 0: the switch should re-point it", gotStops-stops)
	}
	wgMgr.mu.Lock()
	pins := wgMgr.pinCount
	wgMgr.mu.Unlock()
	if pins != 1 {
		t.Errorf("PinEndpointRoutes called %d times, want 1: the switch must take the keep-device path", pins)
	}
	if !running || gotStarts != starts+1 {
		t.Errorf("running=%v, wireguard starts = %d, want the kept device re-pointed once", running, gotStarts-starts)
	}
	if status := svc.Status(ctx); status.State != state.StateConnected {
		t.Fatalf("after switch: state = %s (%s)", status.State, status.Detail)
	}
}

// A rebuild that lost TryLock used to wipe the in-flight switch's cancel, so
// Disconnect could not interrupt the switch and sat behind the whole cascade.
func TestRebuild_LeavesSwitchInterruptible(t *testing.T) {
	a, b := switchProfilePair()
	cloakMgr := &fakeCloakManager{}
	svc := newTestService(t, cloakMgr, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, a, b)
	opts := ConnectOptions{PreferredTransport: "cloak"}
	ctx := context.Background()
	if err := svc.Connect(ctx, a.ID, opts); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	entered := blockFirstStart(cloakMgr)
	switched := make(chan error, 1)
	go func() { switched <- svc.Switch(ctx, b.ID, opts) }()
	awaitOrFail(t, entered, "the switch to reach its transport start")

	if err := svc.rebuildSilentSession(ctx, a); !errors.Is(err, errRebuildBusy) {
		t.Fatalf("rebuild during a switch: %v, want errRebuildBusy", err)
	}

	disconnected := make(chan error, 1)
	go func() { disconnected <- svc.Disconnect(ctx, false) }()
	select {
	case err := <-disconnected:
		if err != nil {
			t.Fatalf("Disconnect: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Disconnect could not interrupt the switch: the rebuild clobbered its cancel")
	}
	if err := <-switched; !errors.Is(err, context.Canceled) {
		t.Errorf("Switch error = %v, want context.Canceled", err)
	}
}

// A switch that timed out client-side can still complete in the daemon; the
// client's snapshot restore must not take the running profile with it.
func TestUpdateConfig_KeepsLiveProfile(t *testing.T) {
	a, b := switchProfilePair()
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, a, b)
	ctx := context.Background()
	if err := svc.Connect(ctx, a.ID, ConnectOptions{PreferredTransport: "cloak"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := svc.UpdateConfig(state.Config{Profiles: []state.Profile{b}}); err != nil {
		t.Fatalf("UpdateConfig: %v", err)
	}
	if _, found := svc.config.FindProfile(a.ID); !found {
		t.Fatal("the live profile was dropped from the config")
	}
	if err := svc.Disconnect(ctx, false); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if err := svc.UpdateConfig(state.Config{Profiles: []state.Profile{b}}); err != nil {
		t.Fatalf("UpdateConfig after disconnect: %v", err)
	}
	if _, found := svc.config.FindProfile(a.ID); found {
		t.Fatal("an idle daemon must accept the client's config as sent")
	}
}

func TestStatus_ReportsLiveProfile(t *testing.T) {
	a, _ := switchProfilePair()
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, a)
	ctx := context.Background()
	if got := svc.Status(ctx).ProfileID; got != "" {
		t.Fatalf("idle ProfileID = %q, want empty", got)
	}
	if err := svc.Connect(ctx, a.ID, ConnectOptions{PreferredTransport: "cloak"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if got := svc.Status(ctx).ProfileID; got != a.ID {
		t.Fatalf("ProfileID = %q, want %q", got, a.ID)
	}
}

// With no device left to re-point there is nothing to keep: the switch must
// build a fresh device instead of pretending it pinned one.
func TestSwitch_NoDeviceMeansNoPin(t *testing.T) {
	a, b := switchProfilePair()
	wgMgr := &fakeInPlaceWGManager{}
	svc := newInPlaceTestService(t, wgMgr, &fakeKillSwitch{}, a, b)
	opts := ConnectOptions{PreferredTransport: "cloak"}
	ctx := context.Background()
	if err := svc.Connect(ctx, a.ID, opts); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	wgMgr.mu.Lock()
	wgMgr.running = false
	wgMgr.mu.Unlock()
	if err := svc.Switch(ctx, b.ID, opts); err != nil {
		t.Fatalf("Switch: %v", err)
	}
	wgMgr.mu.Lock()
	defer wgMgr.mu.Unlock()
	if wgMgr.pinCount != 0 {
		t.Errorf("PinEndpointRoutes called %d times with no running device, want 0", wgMgr.pinCount)
	}
}
