package desktopcore

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"

// The daemon token's paths live in daemon/desktopcore/platform, the port of
// daemonTokenPaths.ts and platformPaths.ts.

// ErrTokenPermission means the daemon's own token exists but this user may
// not read it (a Linux group membership not yet picked up by the session).
var ErrTokenPermission = platform.ErrTokenPermission

// TokenCandidatePaths is daemonTokenCandidatePaths; see
// platform.TokenCandidatePaths.
func TokenCandidatePaths(goos, tokenPath, userAppDataDir string) []string {
	return platform.TokenCandidatePaths(goos, tokenPath, userAppDataDir)
}

// currentHost is the running process's platform facts.
func currentHost() platform.Host { return platform.DetectHost() }
