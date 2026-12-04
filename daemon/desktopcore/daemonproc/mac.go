package daemonproc

import (
	"context"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// outcome is the TS { ok, message }.
type outcome struct {
	ok      bool
	message string
}

var okOutcome = outcome{ok: true}

type macDaemonContext struct {
	user          string
	home          string
	appSupportDir string
}

func (m *Manager) resolveMacUserContext(_ string) (macDaemonContext, error) {
	// String(process.env.USER ?? os.userInfo().username ?? "").trim() || "root"
	user, ok := m.deps.getenv("USER")
	if !ok {
		name, err := m.deps.Username()
		if err != nil {
			return macDaemonContext{}, err
		}
		user = name
	}
	user = clientkit.JSTrim(user)
	if user == "" {
		user = "root"
	}
	// String(process.env.HOME ?? os.homedir()).trim() || os.homedir()
	home, ok := m.deps.getenv("HOME")
	if !ok {
		home = m.deps.Host.Home
	}
	home = clientkit.JSTrim(home)
	if home == "" {
		home = m.deps.Host.Home
	}
	return macDaemonContext{
		user:          user,
		home:          home,
		appSupportDir: m.deps.Paths.AppSupportDir(),
	}, nil
}

func (m *Manager) stripMacQuarantine(ctx context.Context, daemonPath string) {
	if m.deps.Host.GOOS != "darwin" {
		return
	}

	// Downloaded zip archives propagate com.apple.quarantine to extracted files,
	// and Gatekeeper silently kills a quarantined unsigned binary.
	resourcesDir := platform.ResolvePath(filepath.Dir(daemonPath), "..")
	for _, target := range []string{filepath.Dir(daemonPath), platform.JoinPath(resourcesDir, "bin")} {
		if !m.deps.exists(target) {
			continue
		}
		m.deps.Runner.Run(ctx, Command{Name: "/usr/bin/xattr", Args: []string{"-dr", "com.apple.quarantine", target}})
	}
}

var teamIdentifierPattern = regexp.MustCompile(`TeamIdentifier=([A-Za-z0-9]+)`)

func (m *Manager) macTeamIdentifier(ctx context.Context, target string) (string, bool) {
	result := m.deps.Runner.Run(ctx, Command{Name: "/usr/bin/codesign", Args: []string{"-dv", "--verbose=4", target}})
	match := teamIdentifierPattern.FindStringSubmatch(combineOutput(result))
	if match == nil {
		return "", false
	}
	return match[1], true
}

// verifyMacDaemonBinaryForElevation refuses to elevate a binary whose
// signature, signer, or location we can't trust.
func (m *Manager) verifyMacDaemonBinaryForElevation(ctx context.Context, daemonPath string) outcome {
	stat, err := m.deps.Lstat(daemonPath)
	if err != nil {
		return outcome{message: "Daemon binary could not be inspected. Reinstall PangeaVPN."}
	}
	if stat.Mode()&fs.ModeSymlink != 0 || stat.Mode().Perm()&0o022 != 0 {
		return outcome{message: "Daemon binary location is not secure. Reinstall PangeaVPN."}
	}

	verify := m.deps.Runner.Run(ctx, Command{Name: "/usr/bin/codesign", Args: []string{"--verify", "--strict", daemonPath}})
	if verify.Status == nil || *verify.Status != 0 {
		return outcome{message: "Daemon binary failed code signature verification. Reinstall PangeaVPN."}
	}

	daemonTeam, daemonOK := m.macTeamIdentifier(ctx, daemonPath)
	appTeam, appOK := m.macTeamIdentifier(ctx, m.deps.Host.ExecPath)
	if !daemonOK || !appOK || daemonTeam != appTeam {
		return outcome{message: "Daemon binary signing identity does not match the app. Reinstall PangeaVPN."}
	}

	return okOutcome
}

// restartProcessElevatedMac starts the bundled daemon as root through an
// admin prompt. The error is os.userInfo() failing, which the TS threw.
func (m *Manager) restartProcessElevatedMac(ctx context.Context, filePath string, macCtx macDaemonContext) (outcome, error) {
	verification := m.verifyMacDaemonBinaryForElevation(ctx, filePath)
	if !verification.ok {
		return verification, nil
	}

	daemonPath := shSingleQuoteMac(filePath)
	resourcesDir := shSingleQuoteMac(platform.ResolvePath(filepath.Dir(filePath), ".."))
	// The root daemon gets the system dir (its own default, where the app looks
	// for the token) — chowning the user's state dir to root broke desktop writes.
	appSupportDir := shSingleQuoteMac(macSystemSupportDir)
	configPath := shSingleQuoteMac(platform.JoinPath(macSystemSupportDir, "config.json"))
	targetUser := shSingleQuoteMac(macCtx.user)
	targetHome := shSingleQuoteMac(macCtx.home)
	username, err := m.deps.Username()
	if err != nil {
		return outcome{}, err
	}
	shellCommand := strings.Join([]string{
		"set -e",
		"RESOURCES_DIR=" + resourcesDir,
		`/usr/bin/xattr -dr com.apple.quarantine "$RESOURCES_DIR/daemon" "$RESOURCES_DIR/bin" >/dev/null 2>&1 || true`,
		"APP_SUPPORT_DIR=" + appSupportDir,
		"CONFIG_PATH=" + configPath,
		"TARGET_USER=" + targetUser,
		"TARGET_HOME=" + targetHome,
		`LOG_PATH="$APP_SUPPORT_DIR/daemon-elevated.log"`,
		`/bin/mkdir -p "$APP_SUPPORT_DIR"`,
		// rm -f unlinks any pre-planted symlink; the redirect below then creates a fresh root-owned file.
		`/bin/rm -f "$LOG_PATH"`,
		// The state dir stays traversable, so the log needs its own mode: it
		// carries daemon stderr and must not be world-readable.
		`/usr/bin/touch "$LOG_PATH" && /bin/chmod 600 "$LOG_PATH" >/dev/null 2>&1 || true`,
		// The daemon runs as root and mints its own token root:admin 0640, so the
		// dir stays root-owned and traversable rather than being handed to the user.
		`if [ ! -s "$CONFIG_PATH" ]; then /usr/bin/printf '{\n  "profiles": []\n}\n' > "$CONFIG_PATH"; fi`,
		`/usr/sbin/chown root "$APP_SUPPORT_DIR" "$CONFIG_PATH" >/dev/null 2>&1 || true`,
		`/bin/chmod 755 "$APP_SUPPORT_DIR" >/dev/null 2>&1 || true`,
		`/bin/chmod 600 "$CONFIG_PATH" >/dev/null 2>&1 || true`,
		MacAccessGroupJoinCommand(username),
		`for daemon_pid in $(/usr/sbin/lsof -tiTCP:8787 -sTCP:LISTEN 2>/dev/null); do /bin/kill -TERM "$daemon_pid" >/dev/null 2>&1 || true; done`,
		"/bin/sleep 0.2",
		`/usr/bin/nohup /usr/bin/env HOME="$TARGET_HOME" USER="$TARGET_USER" LOGNAME="$TARGET_USER" PANGEA_APP_SUPPORT_DIR="$APP_SUPPORT_DIR" ` + daemonPath + ` >"$LOG_PATH" 2>&1 &`,
	}, "; ")

	appleScript := "do shell script " + appleScriptString(shellCommand) + " with administrator privileges"
	result := m.deps.Runner.Run(ctx, Command{Name: "osascript", Args: []string{"-e", appleScript}})
	output := clientkit.JSTrim(combineOutput(result))

	if result.Err != nil {
		return outcome{message: "Failed to request daemon elevation: " + result.Err.Error()}, nil
	}
	if result.Status == nil || *result.Status != 0 {
		if output != "" {
			return outcome{message: "Daemon elevation failed: " + output}, nil
		}
		return outcome{message: "Daemon elevation was cancelled or failed. Approve the macOS admin prompt to continue."}, nil
	}
	return okOutcome, nil
}

func (m *Manager) hasManagedMacLaunchDaemon() bool {
	return m.deps.exists(macLaunchDaemonPlist)
}

func (m *Manager) shouldUseManagedMacLaunchDaemon(daemonPath string) bool {
	host := m.deps.Host
	if !host.IsPackaged || host.GOOS != "darwin" {
		return false
	}

	normalizedDaemonPath := platform.NormalizePath(daemonPath)
	applicationsPrefix := platform.NormalizePath("/Applications") + string(filepath.Separator)
	if !strings.HasPrefix(normalizedDaemonPath, applicationsPrefix) {
		return false
	}

	expectedSuffix := platform.NormalizePath(platform.JoinPath("Contents", "Resources", "daemon", "daemon"))
	return strings.HasSuffix(normalizedDaemonPath, expectedSuffix)
}

func (m *Manager) shouldUseUnelevatedMacFallback(daemonPath string) bool {
	return m.deps.Host.IsPackaged && m.deps.Host.GOOS == "darwin" && !m.shouldUseManagedMacLaunchDaemon(daemonPath)
}

func (m *Manager) kickstartManagedMacLaunchDaemon(ctx context.Context) bool {
	result := m.deps.Runner.Run(ctx, Command{Name: "/bin/launchctl", Args: []string{"kickstart", "-k", "system/" + macLaunchDaemonLabel}})
	return result.Err == nil && result.Status != nil && *result.Status == 0
}

func (m *Manager) describeUnreachableManagedMacLaunchDaemon(ctx context.Context) string {
	probe := m.deps.Runner.Run(ctx, Command{Name: "/bin/launchctl", Args: []string{"print", "system/" + macLaunchDaemonLabel}})
	details := clientkit.JSToLower(combineOutput(probe))
	if strings.Contains(details, "could not find service") || strings.Contains(details, "service does not exist") {
		// Plist present but unloaded: the elevated restart re-registers it, so point there first.
		return "The VPN service isn't registered with macOS. Restart it to repair; if that fails, reinstall PangeaVPN.pkg."
	}
	return "PangeaVPN's background service isn't responding. Use Restart service; if that fails, reinstall PangeaVPN.pkg."
}

func (m *Manager) restartManagedMacLaunchDaemonElevated(ctx context.Context) (outcome, error) {
	username, err := m.deps.Username()
	if err != nil {
		return outcome{}, err
	}
	shellCommand := strings.Join([]string{
		MacAccessGroupJoinCommand(username),
		MacLaunchDaemonRestartCommand(macLaunchDaemonLabel, macLaunchDaemonPlist),
	}, "; ")
	appleScript := "do shell script " + appleScriptString(shellCommand) + " with administrator privileges"
	result := m.deps.Runner.Run(ctx, Command{Name: "osascript", Args: []string{"-e", appleScript}})
	output := clientkit.JSTrim(combineOutput(result))

	if result.Err != nil {
		return outcome{message: "Failed to request daemon elevation: " + result.Err.Error()}, nil
	}
	if result.Status == nil || *result.Status != 0 {
		if output != "" {
			return outcome{message: "Daemon service restart failed: " + output}, nil
		}
		return outcome{message: "Daemon service restart was cancelled or failed."}, nil
	}
	return okOutcome, nil
}
