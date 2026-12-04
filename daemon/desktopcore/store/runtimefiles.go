package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// A port of apps/desktop/src/main/runtimeFiles.ts.

// TokenShapePattern is TOKEN_SHAPE_PATTERN: 32 random bytes in lowercase hex.
var TokenShapePattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// RuntimeFileOptions mirror the TS options.
type RuntimeFileOptions struct {
	// DaemonOwnsDir is true when an elevated daemon owns the directory. Then
	// nothing here may write to it: the dir is admin-only and the daemon owns
	// both files.
	DaemonOwnsDir bool
}

// DaemonNotReadyError is DaemonNotReadyError: the daemon's token is not
// there, not readable, or not well-formed yet.
type DaemonNotReadyError struct{ Message string }

func (e *DaemonNotReadyError) Error() string { return e.Message }

const defaultConfigJSON = "{\n  \"profiles\": []\n}\n" // JSON.stringify({ profiles: [] }, null, 2) + "\n"

// TokenPermissionMessage explains an unreadable daemon token.
//
// The daemon's token is deliberately readable only by its own group. Hitting a
// permission error on it means the install added the user to that group but
// their login session still carries the group list it was created with —
// something only they can clear, so say so rather than failing anonymously.
func TokenPermissionMessage() string {
	return tokenPermissionMessageFor(runtime.GOOS)
}

// TokenPermissionMessageFor is TokenPermissionMessage for the given
// process.platform (GOOS spelling), for callers that take the OS injected.
func TokenPermissionMessageFor(goos string) string { return tokenPermissionMessageFor(goos) }

func tokenPermissionMessageFor(goos string) string {
	if goos == "linux" {
		return "PangeaVPN cannot read the background service's access token. If you just installed or " +
			"updated PangeaVPN, log out and back in (or reboot) so your 'pangeavpn' group membership " +
			"takes effect, then reopen the app."
	}
	// The admin-approved restart adds this account to the pangeavpn group.
	if goos == "darwin" {
		return "PangeaVPN isn't set up for this Mac account yet. An administrator needs to approve it once."
	}
	return "PangeaVPN is not allowed to read the background service's access token. Reinstall " +
		"PangeaVPN to repair the service's permissions."
}

// EnsureRuntimeFiles checks (daemon-owned dir) or creates (desktop-owned
// dir) daemon-token.txt and config.json.
func EnsureRuntimeFiles(appDir string, options RuntimeFileOptions) error {
	tokenPath := filepath.Join(appDir, "daemon-token.txt")

	if options.DaemonOwnsDir {
		return verifyTokenFile(tokenPath)
	}

	if err := os.MkdirAll(appDir, 0o777); err != nil {
		return err
	}
	if err := ensureTokenFile(tokenPath); err != nil {
		return err
	}
	return ensureConfigFile(filepath.Join(appDir, "config.json"))
}

// readTrimmed is (await fs.readFile(p, "utf8")).trim().
func readTrimmed(p string) (string, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return clientkit.JSTrim(clientkit.DecodeUTF8Lossy(raw)), nil
}

// Confirms the daemon's token exists and is well-formed, never (re)creating it,
// so the desktop never hands the daemon a token it will refuse to trust.
func verifyTokenFile(tokenPath string) error {
	token, err := readTrimmed(tokenPath)
	if err != nil {
		if isMissingFile(err) {
			return &DaemonNotReadyError{
				"PangeaVPN's background service has not finished starting up yet. Please wait a moment and try again.",
			}
		}
		if isPermissionDenied(err) {
			return &DaemonNotReadyError{TokenPermissionMessage()}
		}
		return err
	}

	if !TokenShapePattern.MatchString(token) {
		return &DaemonNotReadyError{
			"PangeaVPN's background service access token is not ready yet. Please wait a moment and try again.",
		}
	}
	return nil
}

func ensureTokenFile(tokenPath string) error {
	token, err := readTrimmed(tokenPath)
	if err != nil {
		if !isMissingFile(err) {
			return err
		}
		token = ""
	}

	if token != "" && !TokenShapePattern.MatchString(token) {
		tryRemoveFile(tokenPath)
		token = ""
	}

	if token == "" {
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return err
		}
		token = hex.EncodeToString(raw[:])
		if err := os.WriteFile(tokenPath, []byte(token+"\n"), 0o600); err != nil {
			return err
		}
	}

	_ = os.Chmod(tokenPath, 0o600)
	return nil
}

func ensureConfigFile(configPath string) error {
	content := ""
	raw, err := os.ReadFile(configPath)
	if err != nil {
		if !isMissingFile(err) {
			return err
		}
	} else {
		content = clientkit.DecodeUTF8Lossy(raw)
	}

	if clientkit.JSTrim(content) != "" {
		if json.Valid([]byte(content)) {
			return nil
		}
		tryRemoveFile(configPath)
	}

	if err := os.WriteFile(configPath, []byte(defaultConfigJSON), 0o600); err != nil {
		return err
	}
	_ = os.Chmod(configPath, 0o600)
	return nil
}

// tryRemoveFile is fs.rm(p, { force: true }) with its error ignored: a
// best-effort cleanup before recreating runtime files. fs.rm without
// recursive refuses a directory, so this does too.
func tryRemoveFile(p string) {
	if info, err := os.Lstat(p); err == nil && info.IsDir() {
		return
	}
	_ = os.Remove(p)
}
