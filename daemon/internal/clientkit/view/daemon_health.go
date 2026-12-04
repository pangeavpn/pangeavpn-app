package view

// Port of src/renderer/daemonHealth.ts.

// DaemonHealth tracks failed status polls of the daemon.
type DaemonHealth struct {
	ConsecutiveFailures int  `json:"consecutiveFailures"`
	RecoveryRequired    bool `json:"recoveryRequired"`
}

const recoveryFailureThreshold = 3

// InitialDaemonHealth is a healthy daemon.
func InitialDaemonHealth() DaemonHealth {
	return DaemonHealth{ConsecutiveFailures: 0, RecoveryRequired: false}
}

// DaemonHealthAfterFailure counts a failed poll. Recovery, once required,
// stays required until a success.
func DaemonHealthAfterFailure(health DaemonHealth) DaemonHealth {
	consecutiveFailures := health.ConsecutiveFailures + 1
	return DaemonHealth{
		ConsecutiveFailures: consecutiveFailures,
		RecoveryRequired:    health.RecoveryRequired || consecutiveFailures >= recoveryFailureThreshold,
	}
}

// DaemonHealthAfterSuccess clears transient failures and recovery.
func DaemonHealthAfterSuccess(_ DaemonHealth) DaemonHealth {
	return InitialDaemonHealth()
}
