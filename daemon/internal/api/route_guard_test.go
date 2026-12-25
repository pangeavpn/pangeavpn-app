package api

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// connectedRouteGuardService is a connected naive session, ready to have its
// health checked tick by tick.
func connectedRouteGuardService(t *testing.T) (*Service, *fakeWGManager, *fakeNaiveManager) {
	t.Helper()
	naive := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	svc := newTestService(t, &fakeCloakManager{}, naive, wgMgr, &fakeKillSwitch{}, silentTunnelProfile())

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	return svc, wgMgr, naive
}

// TestHealthCheck_EndpointRoutesCheckedEveryTick proves the route carrying
// WireGuard to its node is verified continuously, not only at bring-up.
func TestHealthCheck_EndpointRoutesCheckedEveryTick(t *testing.T) {
	svc, wgMgr, _ := connectedRouteGuardService(t)

	wgMgr.mu.Lock()
	callsAfterConnect := wgMgr.routeGuardCalls
	wgMgr.mu.Unlock()

	for range 4 {
		svc.runHealthCheck(context.Background())
	}

	wgMgr.mu.Lock()
	calls := wgMgr.routeGuardCalls - callsAfterConnect
	wgMgr.mu.Unlock()
	if calls != 4 {
		t.Errorf("endpoint route guard calls = %d across 4 health checks, want 4", calls)
	}
}

// TestHealthCheck_RepairedEndpointRouteIsPreferredOverARebuild proves a silent
// tunnel whose bypass route was lost gets the route back instead of a rebuild.
func TestHealthCheck_RepairedEndpointRouteIsPreferredOverARebuild(t *testing.T) {
	svc, wgMgr, naive := connectedRouteGuardService(t)

	wgMgr.mu.Lock()
	startsAfterConnect := wgMgr.startCount
	wgMgr.routeGuardRepaired = true
	wgMgr.mu.Unlock()

	goSilent(wgMgr)
	svc.runHealthCheck(context.Background())

	wgMgr.mu.Lock()
	restarts := wgMgr.startCount - startsAfterConnect
	wgMgr.mu.Unlock()
	if restarts != 0 {
		t.Errorf("wireguard restarts = %d, want 0 — a re-pinned route is given the tick to handshake on", restarts)
	}
	naive.mu.Lock()
	stopped := naive.stopCalled
	naive.mu.Unlock()
	if stopped {
		t.Error("transport was restarted; re-pinning the route should not disturb the session")
	}
	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Errorf("state = %q, want CONNECTED", st)
	}

	var repairs int
	for _, entry := range svc.Logs(0) {
		if strings.Contains(entry.Msg, "re-pinned it") {
			repairs++
		}
	}
	if repairs != 1 {
		t.Errorf("logged route repairs = %d, want 1", repairs)
	}
}

// TestHealthCheck_StillRebuildsWhenTheRouteWasFine proves a tunnel silent for
// some other reason, with nothing to re-pin, still gets rebuilt.
func TestHealthCheck_StillRebuildsWhenTheRouteWasFine(t *testing.T) {
	svc, wgMgr, _ := connectedRouteGuardService(t)

	wgMgr.mu.Lock()
	startsAfterConnect := wgMgr.startCount
	wgMgr.mu.Unlock()

	goSilent(wgMgr)
	svc.runHealthCheck(context.Background())

	wgMgr.mu.Lock()
	restarts := wgMgr.startCount - startsAfterConnect
	wgMgr.mu.Unlock()
	if restarts != 1 {
		t.Errorf("wireguard restarts = %d, want 1 — nothing was repaired, so the tunnel is still silent", restarts)
	}
}

// TestHealthCheck_EndlessRouteRepairsStopDeferringTheRebuild proves a route
// that never settles cannot suppress recovery forever.
func TestHealthCheck_EndlessRouteRepairsStopDeferringTheRebuild(t *testing.T) {
	svc, wgMgr, _ := connectedRouteGuardService(t)

	wgMgr.mu.Lock()
	startsAfterConnect := wgMgr.startCount
	wgMgr.routeGuardRepaired = true
	wgMgr.mu.Unlock()

	goSilent(wgMgr)
	for range maxEndpointRouteRepairDeferrals + 1 {
		svc.runHealthCheck(context.Background())
	}

	wgMgr.mu.Lock()
	restarts := wgMgr.startCount - startsAfterConnect
	wgMgr.mu.Unlock()
	if restarts != 1 {
		t.Errorf("wireguard restarts = %d, want 1 — the rebuild runs once the repairs stop looking like progress", restarts)
	}
}

// TestHealthCheck_RouteGuardErrorDoesNotDropTheSession proves a guard that
// cannot read the routing table is reported and moved past, not a reason to tear down.
func TestHealthCheck_RouteGuardErrorDoesNotDropTheSession(t *testing.T) {
	svc, wgMgr, _ := connectedRouteGuardService(t)

	wgMgr.mu.Lock()
	wgMgr.routeGuardErr = errors.New("read default routes: access denied")
	wgMgr.mu.Unlock()

	svc.runHealthCheck(context.Background())

	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED — a guard error is not a dead tunnel", st)
	}
	var warned bool
	for _, entry := range svc.Logs(0) {
		if strings.Contains(entry.Msg, "could not verify the tunnel's endpoint routes") {
			warned = true
		}
	}
	if !warned {
		t.Error("expected the guard error to be logged")
	}
}

// TestHealthCheck_RouteGuardErrorsAccumulateAndEscalate proves repeated guard
// errors keep booking against the deferral counter until it escalates.
func TestHealthCheck_RouteGuardErrorsAccumulateAndEscalate(t *testing.T) {
	svc, wgMgr, _ := connectedRouteGuardService(t)

	wgMgr.mu.Lock()
	wgMgr.routeGuardErr = errors.New("read default routes: access denied")
	wgMgr.mu.Unlock()

	for range maxEndpointRouteRepairDeferrals + 1 {
		svc.runHealthCheck(context.Background())
	}

	var escalated bool
	for _, entry := range svc.Logs(0) {
		if strings.Contains(entry.Msg, "failed verification") {
			escalated = true
		}
	}
	if !escalated {
		t.Error("expected repeated guard errors to escalate instead of resetting the deferral counter each tick")
	}
}

// TestHealthCheck_PartialRepairDoesNotSkipTheRebuild proves a repair that
// only partly worked is not treated as a clean success and still rebuilds.
func TestHealthCheck_PartialRepairDoesNotSkipTheRebuild(t *testing.T) {
	svc, wgMgr, _ := connectedRouteGuardService(t)

	wgMgr.mu.Lock()
	startsAfterConnect := wgMgr.startCount
	wgMgr.routeGuardRepaired = true
	wgMgr.routeGuardErr = errors.New("add ipv6 endpoint route: operation not permitted")
	wgMgr.mu.Unlock()

	goSilent(wgMgr)
	svc.runHealthCheck(context.Background())

	wgMgr.mu.Lock()
	restarts := wgMgr.startCount - startsAfterConnect
	wgMgr.mu.Unlock()
	if restarts != 1 {
		t.Errorf("wireguard restarts = %d, want 1 — a repair reported alongside an error is not a clean repair", restarts)
	}
}

// orderedGuard and orderedTectonic record which of the two is called first.
type orderedGuard struct {
	*fakeWGManager
	calls *callLog
}

func (o orderedGuard) EnsureEndpointRoutes(ctx context.Context, profile state.WireGuardProfile) (bool, error) {
	o.calls.add("routes")
	return o.fakeWGManager.EnsureEndpointRoutes(ctx, profile)
}

type orderedTectonic struct {
	tectonicManager
	calls *callLog
}

func (o orderedTectonic) SetNetwork(string) { o.calls.add("dial") }

// Tectonic dials as soon as it hears of a network, by the route the OS may have dropped with the
// link, so the route is put back first, and after a sleep though health checks are held.
func TestEndpointRoutesAreBackBeforeTectonicDials(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		kind string
		tell func(*Service)
		want []string
	}{
		{"network event", "tectonic", func(svc *Service) { svc.onNetworkChanged() }, []string{"routes", "dial"}},
		{"resume", "tectonic", func(svc *Service) { svc.onSystemResume(ctx, "test resume") }, []string{"routes", "dial"}},
		{"sleep seen at a kick", "tectonic", func(svc *Service) { svc.onHealthGap(ctx, time.Hour, true) }, []string{"routes", "dial"}},
		{"another transport", "naive", func(svc *Service) { svc.onNetworkChanged() }, []string{"dial"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, wgMgr := newSysEventsTestService(t)
			calls := &callLog{}
			svc.wg = orderedGuard{wgMgr, calls}
			svc.tectonic = orderedTectonic{svc.tectonic, calls}
			svc.physicalRoute = func() (string, string, error) { return "Wi-Fi", "10.0.0.5", nil }
			svc.setCurrentProfile(silentTunnelProfile())
			svc.setActiveTransportKind(tc.kind)

			tc.tell(svc)

			if got := calls.list(); !slices.Equal(got, tc.want) {
				t.Fatalf("called %q, want %q", got, tc.want)
			}
		})
	}
}

// A route put back for Tectonic just ahead of a check is as new as one the check put back itself:
// the session is not judged yet on a path it has had no round trip on. Later it is.
func TestHealthCheck_WaitsOnARouteRepinnedJustBeforeIt(t *testing.T) {
	svc, wgMgr, _ := connectedRouteGuardService(t)
	profile, _ := svc.getCurrentProfile()
	ctx := context.Background()
	guard := func(repaired bool) {
		wgMgr.mu.Lock()
		defer wgMgr.mu.Unlock()
		wgMgr.routeGuardRepaired = repaired
	}

	guard(true)
	svc.ensureEndpointRoutes(ctx, profile)
	guard(false)
	if !svc.ensureEndpointRoutes(ctx, profile) {
		t.Fatal("a check right after a repair did not wait for it")
	}

	svc.recoveryMu.Lock()
	svc.endpointRouteRepinnedAt = time.Now().Add(-endpointRouteSettle)
	svc.recoveryMu.Unlock()
	if svc.ensureEndpointRoutes(ctx, profile) {
		t.Fatal("a check still waited on a route re-pinned a while ago")
	}

	// Nor may repairs that never settle hold recovery off this way.
	guard(true)
	for range maxEndpointRouteRepairDeferrals + 1 {
		svc.ensureEndpointRoutes(ctx, profile)
	}
	guard(false)
	if svc.ensureEndpointRoutes(ctx, profile) {
		t.Fatal("endless repairs held the check off")
	}
}
