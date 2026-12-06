package store

import (
	"encoding/base64"
	"fmt"
	"math"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// A port of apps/desktop/src/main/panicWipe.ts.

// PanicWipeAccelerator is hardcoded, not user-configurable. Three modifiers
// plus a function key: global, OS-registrable on all platforms, and
// effectively impossible to hit by accident.
const PanicWipeAccelerator = "CommandOrControl+Alt+Shift+F12"

// PanicDoublePressWindowMS: the second press must land within this window
// of the first to fire.
const PanicDoublePressWindowMS = 2000

// PanicPhase is what notify reports: "start", "done" or "error".
type PanicPhase string

const (
	PanicStart PanicPhase = "start"
	PanicDone  PanicPhase = "done"
	PanicError PanicPhase = "error"
)

// PanicWipeContext describes the host. Platform takes Node's names
// ("win32", "darwin", "linux"); AppPID is a float64 because the TS treats a
// non-finite pid as "none".
type PanicWipeContext struct {
	Platform     string
	IsPackaged   bool
	AppPID       float64
	HomeDir      string
	AppDataDir   string
	UserDataDir  string
	LogsDir      string
	UserStateDir string
}

// PanicWipeActions are the wipe's effects. Each returns the error its TS
// counterpart would throw (or reject with). Errors from LowerLock,
// RequestDaemonUninstall, RemoveLoginItem, RemovePath, SpawnDetached and
// StopDaemonProcess are logged and the wipe goes on; one from Notify, Quit
// or Logf ends it, as a throw from those does in TS.
type PanicWipeActions struct {
	// LowerLock disconnects and lowers the kill switch so the network returns to normal first.
	LowerLock func() error
	// RequestDaemonUninstall asks the already-privileged daemon to uninstall itself — no OS prompt.
	RequestDaemonUninstall func(appPID float64) error
	StopDaemonProcess      func() error
	RemoveLoginItem        func() error
	RemovePath             func(target string) error
	SpawnDetached          func(file string, args []string) error
	Notify                 func(phase PanicPhase) error
	Quit                   func() error
	Logf                   func(message string) error
}

// CleanupCommand is a detached command line.
type CleanupCommand struct {
	File string   `json:"file"`
	Args []string `json:"args"`
}

// UserStatePathsToRemove lists user-owned app data we can delete without
// elevation: our own state plus the previous Electron build's per-user
// caches, logs, and preferences.
func UserStatePathsToRemove(ctx PanicWipeContext) []string {
	// The host running the wipe is the target platform, but keep the join
	// separator explicit so the paths are correct (and tests deterministic) anywhere.
	join := clientkit.NodePathPosixJoin
	if ctx.Platform == "win32" {
		join = clientkit.NodePathWin32Join
	}
	paths := []string{ctx.UserStateDir, ctx.UserDataDir, ctx.LogsDir}
	switch ctx.Platform {
	case "win32":
		paths = append(paths, join(ctx.AppDataDir, "PangeaVPN"))
	case "darwin":
		lib := join(ctx.HomeDir, "Library")
		paths = append(paths,
			join(lib, "Logs", "PangeaVPN"),
			join(lib, "Caches", "PangeaVPN"),
			join(lib, "Caches", "com.pangea.pangeavpn"),
			join(lib, "HTTPStorages", "com.pangea.pangeavpn"),
			join(lib, "Containers", "com.pangea.pangeavpn"),
			join(lib, "Saved Application State", "com.pangea.pangeavpn.savedState"),
			join(lib, "Preferences", "com.pangea.pangeavpn.plist"),
		)
	default:
		paths = append(paths, join(ctx.HomeDir, ".cache", "PangeaVPN"))
	}
	seen := map[string]bool{}
	out := []string{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// DeferredUserCleanupCommand is the unprivileged detached cleanup of
// user-owned paths that stay file-locked until the GUI exits (chiefly
// Chromium's state on Windows). No elevation needed. Nil when there is
// nothing to remove.
func DeferredUserCleanupCommand(ctx PanicWipeContext) *CleanupCommand {
	targets := UserStatePathsToRemove(ctx)
	if len(targets) == 0 {
		return nil
	}
	pid := 0.0
	if !math.IsNaN(ctx.AppPID) && !math.IsInf(ctx.AppPID, 0) {
		pid = math.Trunc(ctx.AppPID)
	}
	pidText := clientkit.JSNumberToString(pid)

	if ctx.Platform == "win32" {
		lines := []string{"$ErrorActionPreference='SilentlyContinue'"}
		if pid > 0 {
			lines = append(lines, fmt.Sprintf("try { Wait-Process -Id %s -Timeout 30 } catch {}", pidText))
		}
		for _, p := range targets {
			lines = append(lines, fmt.Sprintf("Remove-Item -LiteralPath %s -Recurse -Force -ErrorAction SilentlyContinue", psQuote(p)))
		}
		script := strings.Join(nonEmpty(lines), "\n")
		return &CleanupCommand{
			File: "powershell.exe",
			Args: []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-WindowStyle", "Hidden", "-EncodedCommand", psEncode(script)},
		}
	}

	var lines []string
	if pid > 0 {
		lines = append(lines, fmt.Sprintf("n=0; while kill -0 %s 2>/dev/null && [ $n -lt 60 ]; do sleep 0.5; n=$((n+1)); done", pidText))
	}
	for _, p := range targets {
		lines = append(lines, fmt.Sprintf("rm -rf %s >/dev/null 2>&1 || true", shQuote(p)))
	}
	return &CleanupCommand{File: "/bin/sh", Args: []string{"-c", strings.Join(nonEmpty(lines), "; ")}}
}

func nonEmpty(lines []string) []string {
	out := lines[:0:0]
	for _, l := range lines {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// PerformPanicWipe lowers the lock, asks the daemon to uninstall itself,
// removes the user's state and quits, logging and carrying on past any
// step that fails.
func PerformPanicWipe(ctx PanicWipeContext, actions PanicWipeActions) error {
	if err := actions.Notify(PanicStart); err != nil {
		return err
	}
	if err := actions.Logf("panic wipe: lowering kill switch and disconnecting"); err != nil {
		return err
	}
	if err := actions.LowerLock(); err != nil {
		if err := actions.Logf("panic wipe: lowerLock failed: " + err.Error()); err != nil {
			return err
		}
	}

	// Before the user dirs go: without a system service, the daemon token lives in them.
	uninstalled := true
	if ctx.IsPackaged {
		if err := actions.RequestDaemonUninstall(ctx.AppPID); err != nil {
			uninstalled = false
			if err := actions.Logf("panic wipe: daemon uninstall request failed: " + err.Error()); err != nil {
				return err
			}
		}
	}

	if err := actions.RemoveLoginItem(); err != nil {
		if err := actions.Logf("panic wipe: could not remove the login item: " + err.Error()); err != nil {
			return err
		}
	}

	for _, target := range UserStatePathsToRemove(ctx) {
		if err := actions.RemovePath(target); err != nil {
			if err := actions.Logf(fmt.Sprintf("panic wipe: could not remove %s: %s", target, err.Error())); err != nil {
				return err
			}
		}
	}

	if ctx.IsPackaged {
		if cleanup := DeferredUserCleanupCommand(ctx); cleanup != nil {
			if err := actions.SpawnDetached(cleanup.File, cleanup.Args); err != nil {
				if err := actions.Logf("panic wipe: deferred cleanup failed to launch: " + err.Error()); err != nil {
					return err
				}
			}
		}
	}

	if err := actions.StopDaemonProcess(); err != nil {
		if err := actions.Logf("panic wipe: stopDaemonProcess failed: " + err.Error()); err != nil {
			return err
		}
	}

	phase := PanicDone
	if !uninstalled {
		phase = PanicError
	}
	if err := actions.Notify(phase); err != nil {
		return err
	}
	return actions.Quit()
}

// psEncode is PowerShell's -EncodedCommand: base64 of UTF-16LE.
func psEncode(value string) string {
	return base64.StdEncoding.EncodeToString(clientkit.EncodeUTF16LE(value))
}

func psQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func shQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}
