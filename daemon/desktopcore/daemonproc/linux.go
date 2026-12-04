package daemonproc

import (
	"context"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

func (m *Manager) restartLinuxDaemonServiceElevated(ctx context.Context) outcome {
	// A root daemon needs the root-owned state dir and pangeavpn group that
	// install-linux.sh sets up; without them it refuses to start or locks the app out.
	if !m.deps.Paths.HasManagedLinuxDaemonService() {
		return outcome{message: "PangeaVPN's system service isn't installed. Install it with scripts/install-linux.sh, then reopen PangeaVPN."}
	}
	result := m.deps.Runner.Run(ctx, Command{Name: "systemctl", Args: []string{"restart", "pangea-daemon"}})
	output := clientkit.JSTrim(combineOutput(result))

	if result.Err != nil {
		return outcome{message: "Failed to request daemon elevation: " + result.Err.Error()}
	}
	if !statusIs(result, 0) {
		if output != "" {
			return outcome{message: "Daemon service restart failed: " + output}
		}
		return outcome{message: "Daemon service restart was cancelled or failed."}
	}
	return okOutcome
}
