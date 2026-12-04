package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"

// src/main/daemonTokenPaths.ts -> daemon/desktopcore/tokenpaths.go
func init() {
	registerPure("main/daemonTokenPaths.daemonTokenCandidatePaths", func(a []any) (any, error) {
		return desktopcore.TokenCandidatePaths(nodePlatformToGOOS(str(a, 0)), str(a, 1), str(a, 2)), nil
	})
}

func nodePlatformToGOOS(p string) string {
	if p == "win32" {
		return "windows"
	}
	return p
}
