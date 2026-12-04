package platform

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// A port of apps/desktop/src/main/platformPaths.ts.

const (
	appFolder             = "pangeavpn-desktop"
	windowsServiceFolder  = "PangeaVPN"
	macSystemFolder       = "PangeaVPN"
	macLaunchDaemonPlist  = "/Library/LaunchDaemons/com.pangea.pangeavpn.daemon.plist"
	linuxSystemSupportDir = "/etc/pangeavpn"
	tokenFileName         = "daemon-token.txt"
)

// install-linux.sh installs pangea-daemon as a root-owned systemd service whose
// unit pins PANGEA_APP_SUPPORT_DIR=/etc/pangeavpn. Its presence means that
// service — not this process — owns the daemon's state directory.
var linuxDaemonServiceUnitPaths = []string{
	"/etc/systemd/system/pangea-daemon.service",
	"/lib/systemd/system/pangea-daemon.service",
	"/usr/lib/systemd/system/pangea-daemon.service",
}

// ErrTokenPermission is matched (errors.Is) by the error ReadDaemonTokens
// returns when the daemon's own token exists but this user may not read it.
// That error is also a *store.DaemonNotReadyError carrying the TS message.
var ErrTokenPermission = errors.New("daemon token not readable")

type tokenPermissionError struct{ *store.DaemonNotReadyError }

func (e tokenPermissionError) Is(target error) bool { return target == ErrTokenPermission }
func (e tokenPermissionError) Unwrap() error        { return e.DaemonNotReadyError }

// HasManagedLinuxDaemonService is hasManagedLinuxDaemonService.
func (h Host) HasManagedLinuxDaemonService() bool {
	if h.GOOS != "linux" {
		return false
	}
	for _, servicePath := range linuxDaemonServiceUnitPaths {
		if h.exists(servicePath) {
			return true
		}
	}
	return false
}

// AppSupportDir is getAppSupportDir: the daemon's state directory.
func (h Host) AppSupportDir() string {
	if h.GOOS == "windows" {
		return h.windowsServiceSupportDir()
	}
	if h.GOOS == "darwin" && h.shouldUseMacSystemSupportDir() {
		return JoinPath("/Library/Application Support", macSystemFolder)
	}
	if h.HasManagedLinuxDaemonService() {
		return linuxSystemSupportDir
	}
	return JoinPath(h.AppData, appFolder)
}

// UserStateDir is getUserStateDir: desktop-owned state (settings, caches).
// Never AppSupportDir(): that one is the daemon's, and it is admin-only on
// Windows and root-owned on macOS.
func (h Host) UserStateDir() string {
	return JoinPath(h.AppData, appFolder)
}

// EnsureUserStateDir is ensureUserStateDir.
func (h Host) EnsureUserStateDir() (string, error) {
	dir := h.UserStateDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// mkdir's mode is a no-op on a dir that already existed with looser perms.
	_ = os.Chmod(dir, 0o700)
	return dir, nil
}

// LegacyStateFilePath is getLegacyStateFilePath: the path a desktop state
// file used to live at, back when it was written into the daemon's
// directory. Read-only fallback for a one-time migration; ok is false (TS
// null) where the two directories are the same.
func (h Host) LegacyStateFilePath(fileName string) (string, bool) {
	legacyDir := h.AppSupportDir()
	if legacyDir == h.UserStateDir() {
		return "", false
	}
	return JoinPath(legacyDir, fileName), true
}

// TokenPath is getTokenPath.
func (h Host) TokenPath() string {
	return JoinPath(h.AppSupportDir(), tokenFileName)
}

// ReadDaemonTokens is readDaemonTokens: every distinct non-empty token
// among the candidates, in order.
func (h Host) ReadDaemonTokens() ([]string, error) {
	var tokens []string
	seen := map[string]bool{}
	primaryTokenPath := NormalizePath(h.TokenPath())
	primaryDenied := false

	for _, tokenPath := range h.daemonTokenCandidates() {
		content, err := os.ReadFile(tokenPath)
		if err != nil {
			if NormalizePath(tokenPath) == primaryTokenPath && isPermissionDenied(err) {
				primaryDenied = true
			}
			// otherwise ignore a missing/unreadable token candidate
			continue
		}
		token := clientkit.JSTrim(clientkit.DecodeUTF8Lossy(content))
		if token == "" || seen[token] {
			continue
		}
		seen[token] = true
		tokens = append(tokens, token)
	}

	// The daemon's own token is unreadable, so nothing else can authenticate
	// against it. Any token left over from an earlier install would only earn a
	// 401 and report itself as a mismatch, burying the real cause.
	if primaryDenied && h.daemonOwnsStateDir() {
		return nil, tokenPermissionError{&store.DaemonNotReadyError{Message: store.TokenPermissionMessageFor(h.GOOS)}}
	}

	return tokens, nil
}

// isPermissionDenied is code === "EACCES" || code === "EPERM".
func isPermissionDenied(err error) bool {
	return errors.Is(err, fs.ErrPermission)
}

// EnsureUserRuntimeFiles is ensureUserRuntimeFiles.
func (h Host) EnsureUserRuntimeFiles() error {
	return store.EnsureRuntimeFiles(h.AppSupportDir(), store.RuntimeFileOptions{DaemonOwnsDir: h.daemonOwnsStateDir()})
}

// daemonOwnsStateDir: true where an elevated daemon owns the state directory.
// It is admin-only, so the desktop reads the token there and writes nothing.
func (h Host) daemonOwnsStateDir() bool {
	return h.GOOS == "windows" || h.shouldUseMacSystemSupportDir() || h.HasManagedLinuxDaemonService()
}

func (h Host) windowsServiceSupportDir() string {
	// process.env.ProgramData is user-settable via HKCU\Environment with no
	// admin rights; SystemDrive plus the fixed folder name is not.
	systemDrive, _ := h.getenv("SystemDrive")
	systemDrive = clientkit.JSTrim(systemDrive)
	if systemDrive == "" {
		systemDrive = "C:"
	}
	return JoinPath(systemDrive, "ProgramData", windowsServiceFolder)
}

func (h Host) shouldUseMacSystemSupportDir() bool {
	if h.GOOS != "darwin" {
		return false
	}
	if !h.IsPackaged {
		return false
	}
	if !h.exists(macLaunchDaemonPlist) {
		return false
	}

	normalizedExecPath := NormalizePath(h.ExecPath)
	applicationsPrefix := NormalizePath("/Applications") + pathSep()
	return strings.HasPrefix(normalizedExecPath, applicationsPrefix)
}

func (h Host) daemonTokenCandidates() []string {
	return TokenCandidatePaths(h.GOOS, h.TokenPath(), h.AppData)
}
