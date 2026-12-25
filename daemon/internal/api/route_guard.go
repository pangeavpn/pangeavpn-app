package api

import (
	"context"
	"fmt"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// maxEndpointRouteRepairDeferrals bounds how many ticks a repair may hold the
// recovery path off, so a route that never settles can't suppress it forever.
const maxEndpointRouteRepairDeferrals = 3

// endpointRouteSettle is how long a re-pinned route is new for: a check inside
// it treats the repair as its own, as Tectonic's may come just ahead of one.
const endpointRouteSettle = time.Second

// ensureEndpointRoutes re-pins the routes carrying WireGuard to its node (the
// OS can drop or move them), reporting whether to give the repair a tick.
func (s *Service) ensureEndpointRoutes(ctx context.Context, profile state.Profile) bool {
	guard, ok := s.wg.(wgRouteGuard)
	if !ok {
		return false
	}

	repaired, err := guard.EnsureEndpointRoutes(ctx, profile.WireGuard)
	// An error means the routes are unverified even if repaired=true; it
	// neither settles the counter nor earns the caller a skip tick.
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("could not verify the tunnel's endpoint routes: %v", err))
		if repairs := s.recordEndpointRouteRepair(); repairs > maxEndpointRouteRepairDeferrals {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf(
				"the tunnel's endpoint routes have failed verification %d health checks running; letting the usual recovery run", repairs))
		}
		return false
	}
	if !repaired {
		if repairs, fresh := s.freshEndpointRouteRepair(); fresh {
			return repairs <= maxEndpointRouteRepairDeferrals
		}
		s.recordEndpointRoutesSettled()
		return false
	}

	s.logs.Add(state.LogWarn, state.SourceDaemon, "the route carrying the tunnel to its node was missing or pointed at the wrong gateway; re-pinned it")
	s.markEndpointRouteRepinned()
	if repairs := s.recordEndpointRouteRepair(); repairs > maxEndpointRouteRepairDeferrals {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf(
			"the tunnel's endpoint route has needed re-pinning %d health checks running; letting the usual recovery run", repairs))
		return false
	}
	return true
}

// recordEndpointRouteRepair books a repair and reports how many have run back
// to back.
func (s *Service) recordEndpointRouteRepair() int {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.endpointRouteRepairs++
	return s.endpointRouteRepairs
}

func (s *Service) markEndpointRouteRepinned() {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.endpointRouteRepinnedAt = time.Now()
}

// freshEndpointRouteRepair reports whether a route was re-pinned within
// endpointRouteSettle, and how many repairs have run back to back.
func (s *Service) freshEndpointRouteRepair() (repairs int, fresh bool) {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return s.endpointRouteRepairs, time.Since(s.endpointRouteRepinnedAt) < endpointRouteSettle
}

func (s *Service) recordEndpointRoutesSettled() {
	s.resetEndpointRouteRepairs()
}

// resetEndpointRouteRepairs clears the deferral counter for a new session;
// callers include service.go's resetRecovery, Connect and Disconnect.
func (s *Service) resetEndpointRouteRepairs() {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.endpointRouteRepairs = 0
}
