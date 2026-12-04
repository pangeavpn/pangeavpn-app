package daemonproc

import (
	"strings"
)

// A port of apps/desktop/src/main/macLaunchDaemon.ts: the shell for the
// elevated restart of the installed macOS LaunchDaemon. The old TS test runs
// against it through apps/desktop/conformance.

// MacLaunchDaemonRestartCommand is macLaunchDaemonRestartCommand.
//
// kickstart fails with "Could not find service (113)" once launchd drops the job, so
// re-register it first; enable precedes bootstrap, which a disabled service refuses.
func MacLaunchDaemonRestartCommand(label, plistPath string) string {
	service := "system/" + label
	return strings.Join([]string{
		"/bin/launchctl print " + service + " >/dev/null 2>&1 || { /bin/launchctl enable " + service + "; /bin/launchctl bootstrap system " + plistPath + "; }",
		"/bin/launchctl kickstart -k " + service,
	}, "; ")
}

// MacAccessGroupJoinCommand is macAccessGroupJoinCommand.
//
// Lets the account that asked read the daemon's token. Only joins a group the pkg
// created, so an install without one keeps its admin-only token.
func MacAccessGroupJoinCommand(user string) string {
	quotedUser := "'" + strings.ReplaceAll(user, "'", `'\''`) + "'"
	return strings.Join([]string{
		"/usr/sbin/dseditgroup -o edit -a " + quotedUser + " -t user pangeavpn >/dev/null 2>&1 || true",
		"/usr/bin/dsmemberutil flushcache >/dev/null 2>&1 || true",
	}, "; ")
}
