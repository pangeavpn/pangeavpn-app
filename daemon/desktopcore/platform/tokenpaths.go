package platform

import "runtime"

// A port of apps/desktop/src/main/daemonTokenPaths.ts. The old TS test runs
// against it through apps/desktop/conformance.

// pathSep is Node's path.sep on the machine running the code.
func pathSep() string {
	if runtime.GOOS == "windows" {
		return `\`
	}
	return "/"
}

// TokenCandidatePaths is daemonTokenCandidatePaths: the configured token
// path first, then where a daemon started without PANGEA_APP_SUPPORT_DIR — a
// dev `go run`, or any manual launch — writes its token under the
// compiled-in default instead. goos is process.platform in GOOS spelling;
// userAppDataDir is app.getPath("appData") (Host.AppData).
func TokenCandidatePaths(goos, tokenPath, userAppDataDir string) []string {
	var candidates []string
	seen := map[string]bool{}
	add := func(candidate string) {
		normalized := NormalizePath(candidate)
		if seen[normalized] {
			return
		}
		seen[normalized] = true
		candidates = append(candidates, normalized)
	}

	add(tokenPath)

	if goos == "darwin" {
		add(JoinPath("/Library/Application Support", macSystemFolder, tokenFileName))
		add(JoinPath("/Library/Application Support", appFolder, tokenFileName))
		add(JoinPath(userAppDataDir, appFolder, tokenFileName))
	}

	if goos == "linux" {
		add(JoinPath("/etc/pangeavpn", tokenFileName))
		add(JoinPath("/var/lib", appFolder, tokenFileName))
		// Last, so a systemd-managed install authenticates with the root daemon's
		// token before ever trying a stale one left in the user's own directory.
		add(JoinPath(userAppDataDir, appFolder, tokenFileName))
	}

	return candidates
}
