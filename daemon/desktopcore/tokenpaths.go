package desktopcore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Ports of apps/desktop/src/main/daemonTokenPaths.ts and the token half of
// platformPaths.ts. Behaviour must stay identical: the old TS tests run
// against these through apps/desktop/conformance (see docs/native-desktop.md).

const (
	tokenFileName         = "daemon-token.txt"
	appFolder             = "pangeavpn-desktop"
	macSystemFolder       = "PangeaVPN"
	windowsServiceFolder  = "PangeaVPN"
	macLaunchDaemonPlist  = "/Library/LaunchDaemons/com.pangea.pangeavpn.daemon.plist"
	linuxSystemSupportDir = "/etc/pangeavpn"
)

// install-linux.sh installs pangea-daemon as a root-owned systemd service whose
// unit pins PANGEA_APP_SUPPORT_DIR=/etc/pangeavpn. Its presence means that
// service — not this process — owns the daemon's state directory.
var linuxDaemonServiceUnitPaths = []string{
	"/etc/systemd/system/pangea-daemon.service",
	"/lib/systemd/system/pangea-daemon.service",
	"/usr/lib/systemd/system/pangea-daemon.service",
}

// ErrTokenPermission means the daemon's own token exists but this user may
// not read it (a Linux group membership not yet picked up by the session).
var ErrTokenPermission = errors.New("daemon token not readable")

// normalize matches Node's path.normalize: Clean, with "" becoming ".".
func normalize(p string) string { return filepath.Clean(p) }

// TokenCandidatePaths is daemonTokenCandidatePaths: the configured token path
// first, then where a daemon started without PANGEA_APP_SUPPORT_DIR — a dev
// `go run`, or any manual launch — writes its token under the compiled-in
// default instead. userAppDataDir is Electron's app.getPath("appData"),
// which os.UserConfigDir matches on every platform.
func TokenCandidatePaths(goos, tokenPath, userAppDataDir string) []string {
	var candidates []string
	seen := map[string]bool{}
	add := func(candidate string) {
		normalized := normalize(candidate)
		if seen[normalized] {
			return
		}
		seen[normalized] = true
		candidates = append(candidates, normalized)
	}

	add(tokenPath)

	if goos == "darwin" {
		add(filepath.Join("/Library/Application Support", macSystemFolder, tokenFileName))
		add(filepath.Join("/Library/Application Support", appFolder, tokenFileName))
		add(filepath.Join(userAppDataDir, appFolder, tokenFileName))
	}

	if goos == "linux" {
		add(filepath.Join("/etc/pangeavpn", tokenFileName))
		add(filepath.Join("/var/lib", appFolder, tokenFileName))
		// Last, so a systemd-managed install authenticates with the root daemon's
		// token before ever trying a stale one left in the user's own directory.
		add(filepath.Join(userAppDataDir, appFolder, tokenFileName))
	}

	return candidates
}

// hostPaths is what platformPaths.ts reads from the running system; a struct
// so tests can stand in for it.
type hostPaths struct {
	goos           string
	userAppDataDir string
	execPath       string
	systemDrive    string
	exists         func(string) bool
}

func currentHost() hostPaths {
	cfg, _ := os.UserConfigDir()
	exe, _ := os.Executable()
	return hostPaths{
		goos:           goosName,
		userAppDataDir: cfg,
		execPath:       exe,
		systemDrive:    os.Getenv("SystemDrive"),
		exists: func(p string) bool {
			_, err := os.Stat(p)
			return err == nil
		},
	}
}

func (h hostPaths) hasManagedLinuxDaemonService() bool {
	if h.goos != "linux" {
		return false
	}
	for _, unit := range linuxDaemonServiceUnitPaths {
		if h.exists(unit) {
			return true
		}
	}
	return false
}

// shouldUseMacSystemSupportDir: an installed app (under /Applications, with
// the launchd daemon present) talks to the system daemon. Electron also
// required app.isPackaged; a dev build never runs from /Applications.
func (h hostPaths) shouldUseMacSystemSupportDir() bool {
	if h.goos != "darwin" || !h.exists(macLaunchDaemonPlist) {
		return false
	}
	return strings.HasPrefix(normalize(h.execPath), normalize("/Applications")+string(filepath.Separator))
}

func (h hostPaths) appSupportDir() string {
	switch {
	case h.goos == "windows":
		// %ProgramData% is user-settable via HKCU\Environment with no admin
		// rights; SystemDrive plus the fixed folder name is not. Built by hand:
		// filepath.Join("C:", ...) would make a drive-relative path, where
		// Node's path.join gives C:\ProgramData\PangeaVPN.
		drive := strings.TrimSpace(h.systemDrive)
		if drive == "" {
			drive = "C:"
		}
		return normalize(drive + `\ProgramData\` + windowsServiceFolder)
	case h.shouldUseMacSystemSupportDir():
		return filepath.Join("/Library/Application Support", macSystemFolder)
	case h.hasManagedLinuxDaemonService():
		return linuxSystemSupportDir
	}
	return filepath.Join(h.userAppDataDir, appFolder)
}

func (h hostPaths) daemonOwnsStateDir() bool {
	return h.goos == "windows" || h.shouldUseMacSystemSupportDir() || h.hasManagedLinuxDaemonService()
}

func (h hostPaths) tokenPath() string {
	return filepath.Join(h.appSupportDir(), tokenFileName)
}

// readDaemonTokens is platformPaths.readDaemonTokens: every distinct token
// among the candidates, in order.
func (h hostPaths) readDaemonTokens() ([]string, error) {
	var tokens []string
	seen := map[string]bool{}
	primary := normalize(h.tokenPath())
	primaryDenied := false

	for _, p := range TokenCandidatePaths(h.goos, h.tokenPath(), h.userAppDataDir) {
		raw, err := os.ReadFile(p)
		if err != nil {
			if normalize(p) == primary && errors.Is(err, fs.ErrPermission) {
				primaryDenied = true
			}
			continue
		}
		token := strings.TrimSpace(string(raw))
		if token == "" || seen[token] {
			continue
		}
		seen[token] = true
		tokens = append(tokens, token)
	}

	// The daemon's own token is unreadable, so nothing else can authenticate
	// against it. Any token left over from an earlier install would only earn
	// a 401 and report itself as a mismatch, burying the real cause.
	if primaryDenied && h.daemonOwnsStateDir() {
		return nil, ErrTokenPermission
	}
	return tokens, nil
}
