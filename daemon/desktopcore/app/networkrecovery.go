package app

// Port of src/main/networkRecovery.ts.

// NetworkRecoverCooldownMs is the minimum gap between network-change reconnects.
const NetworkRecoverCooldownMs = 10_000

// NetworkRecoveryDecision is what the network-change handler knows.
type NetworkRecoveryDecision struct {
	AutoConnectEnabled bool
	// UserDisconnected: the user's last explicit action was Disconnect; no
	// reconnect is wanted.
	UserDisconnected bool
	// LastConnectedProfileID is nil when there is no session to bring back.
	LastConnectedProfileID   *string
	ConnectionAttemptRunning bool
	RecoverInProgress        bool
	LastRecoverAtMs          float64
	NowMs                    float64
}

// ShouldRecoverFromNetworkChange reports whether a network change should
// bring the last session back up.
func ShouldRecoverFromNetworkChange(d NetworkRecoveryDecision) bool {
	if d.RecoverInProgress || d.ConnectionAttemptRunning {
		return false
	}
	// A NaN gap is not under the cooldown, as in the TS.
	if d.NowMs-d.LastRecoverAtMs < NetworkRecoverCooldownMs {
		return false
	}
	if !d.AutoConnectEnabled || d.UserDisconnected {
		return false
	}
	return d.LastConnectedProfileID != nil
}
