package app

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/serverFallback.ts.

// RetryServer is one hub server as the retry plan sees it. Load is nil when
// the hub sent none (or not a number); see loadOf.
type RetryServer struct {
	ID   string
	Load *float64
}

var regionSuffix = clientkit.MustCompileJS(`-(\d+)$`, "")

func regionKeyOf(serverID string) string { return regionSuffix.Replace(serverID, "") }

// loadOf ranks a server without a finite load as 100.
func loadOf(s RetryServer) float64 {
	if s.Load != nil && !math.IsNaN(*s.Load) && !math.IsInf(*s.Load, 0) {
		return *s.Load
	}
	return 100
}

// byLoad is the TS's stable sort by loadOf(a) - loadOf(b); with finite
// loads the difference has the comparison's sign.
func byLoad(nodes []RetryServer) []RetryServer {
	out := slices.Clone(nodes)
	slices.SortStableFunc(out, func(a, b RetryServer) int { return cmp.Compare(loadOf(a), loadOf(b)) })
	return out
}

func dedupe(ids []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// BuildServerRetryOrder is the main-process equivalent of the renderer
// plan, used by tray connects: the initial server, its region's siblings by
// load, then the other regions in hub order starting after it.
func BuildServerRetryOrder(servers []RetryServer, initialServerID string) []string {
	var regionKeys []string
	nodesByRegion := map[string][]RetryServer{}
	for _, server := range servers {
		key := regionKeyOf(server.ID)
		if _, ok := nodesByRegion[key]; !ok {
			regionKeys = append(regionKeys, key)
		}
		nodesByRegion[key] = append(nodesByRegion[key], server)
	}
	var ids []string
	initialRegion := regionKeyOf(initialServerID)
	initialRegionIndex := slices.Index(regionKeys, initialRegion)
	if initialRegionIndex < 0 {
		// The persisted server's region no longer exists (decommissioned):
		// fall back to every healthy server instead of a single dead-end
		// candidate.
		for _, key := range regionKeys {
			for _, node := range byLoad(nodesByRegion[key]) {
				ids = append(ids, node.ID)
			}
		}
		return dedupe(ids)
	}
	ordered := append([]string{initialRegion}, regionKeys[initialRegionIndex+1:]...)
	ordered = append(ordered, regionKeys[:initialRegionIndex]...)
	for regionIndex, key := range ordered {
		nodes := byLoad(nodesByRegion[key])
		if regionIndex == 0 {
			ids = append(ids, initialServerID)
		}
		for _, node := range nodes {
			if regionIndex != 0 || node.ID != initialServerID {
				ids = append(ids, node.ID)
			}
		}
	}
	return dedupe(ids)
}

// ServerFallbackResult is the server that worked and what its attempt returned.
type ServerFallbackResult[T any] struct {
	ServerID string
	Value    T
}

var (
	errEmptyPlan = errors.New("A connection attempt requires at least one server")
	errPlanEnded = errors.New("Server retry plan ended unexpectedly")
)

// RunServerFallback runs a finite server plan, advancing only for failures
// isRetryable accepts; the last server's failure, or the first one not
// retryable, is returned as is. An error from isRetryable itself ends the
// run with that error, as a throw from it did in the TS.
func RunServerFallback[T any](
	ctx context.Context,
	serverIDs []string,
	attempt func(ctx context.Context, serverID string, index int) (T, error),
	isRetryable func(ctx context.Context, err error) (bool, error),
) (ServerFallbackResult[T], error) {
	var zero ServerFallbackResult[T]
	if len(serverIDs) == 0 {
		return zero, errEmptyPlan
	}
	for index, serverID := range serverIDs {
		value, err := attempt(ctx, serverID, index)
		if err == nil {
			return ServerFallbackResult[T]{ServerID: serverID, Value: value}, nil
		}
		retry, rerr := isRetryable(ctx, err)
		if rerr != nil {
			return zero, rerr
		}
		if !retry || index == len(serverIDs)-1 {
			return zero, err
		}
	}
	return zero, errPlanEnded
}
