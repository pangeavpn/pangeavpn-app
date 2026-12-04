package app

import "slices"

// Port of src/main/serverRotation.ts (not the renderer's).

// ServerRotationCooldownMs is how long recovery waits before rotating
// servers again. A network that blocks every transport everywhere would
// otherwise reconnect in a loop.
const ServerRotationCooldownMs = 60_000

// RotationDecision is what the rotation check knows.
type RotationDecision struct {
	// TransportsExhausted: the daemon ran out of transports on the current server.
	TransportsExhausted      bool
	ConnectionAttemptRunning bool
	RotationInFlight         bool
	LastRotationAtMs         float64
	NowMs                    float64
}

// ShouldRotateServers reports whether to reconnect on a different server;
// the daemon cannot, since each server is a profile the app has to provision.
func ShouldRotateServers(d RotationDecision) bool {
	if !d.TransportsExhausted {
		return false
	}
	if d.ConnectionAttemptRunning || d.RotationInFlight {
		return false
	}
	return d.NowMs-d.LastRotationAtMs > ServerRotationCooldownMs
}

// PlanAfterServerExhausted lists the servers to try after failedServerID
// ran out of transports: retry it first (a fresh peer revives one the hub
// dropped), then the rest in retry order. A nil or empty failedServerID
// (falsy in the TS) leaves only the rest.
func PlanAfterServerExhausted(retryOrder []string, failedServerID *string) []string {
	rest := []string{}
	for _, id := range retryOrder {
		if failedServerID == nil || id != *failedServerID {
			rest = append(rest, id)
		}
	}
	if failedServerID != nil && *failedServerID != "" && slices.Contains(retryOrder, *failedServerID) {
		return append([]string{*failedServerID}, rest...)
	}
	return rest
}
