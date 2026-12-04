package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/daemonproc"

// src/main/macLaunchDaemon.ts -> daemon/desktopcore/daemonproc/maclaunchdaemon.go
func init() {
	registerPure("main/macLaunchDaemon.macLaunchDaemonRestartCommand", func(a []any) (any, error) {
		return daemonproc.MacLaunchDaemonRestartCommand(str(a, 0), str(a, 1)), nil
	})
	registerPure("main/macLaunchDaemon.macAccessGroupJoinCommand", func(a []any) (any, error) {
		return daemonproc.MacAccessGroupJoinCommand(str(a, 0)), nil
	})
}
