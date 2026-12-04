package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"

// src/main/macLaunchDaemon.ts -> daemon/desktopcore/app/maclaunchdaemon.go
func init() {
	registerPure("main/macLaunchDaemon.macLaunchDaemonRestartCommand", func(a []any) (any, error) {
		return app.MacLaunchDaemonRestartCommand(str(a, 0), str(a, 1)), nil
	})
	registerPure("main/macLaunchDaemon.macAccessGroupJoinCommand", func(a []any) (any, error) {
		return app.MacAccessGroupJoinCommand(str(a, 0)), nil
	})
}
