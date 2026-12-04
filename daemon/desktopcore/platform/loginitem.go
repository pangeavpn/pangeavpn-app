package platform

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// A port of apps/desktop/src/main/loginItem.ts. Where the TS called
// Electron's app.setLoginItemSettings / getLoginItemSettings, this does what
// Electron 45 did on that OS (checked by running it): on Windows the
// HKCU ...\CurrentVersion\Run value named after the AppUserModelID, so
// turning the item off here removes the entry the Electron app wrote; on
// macOS SMAppService, which only the Swift app can reach (MacLoginService).
// Linux never went through Electron: the TS wrote its own XDG autostart file.

const (
	// HiddenLaunchArg is the argument a login launch carries, so the app
	// starts in the tray instead of opening its window.
	HiddenLaunchArg = "--hidden"
	// WindowsAppUserModelID is the AUMID main.ts set on a packaged app,
	// which Electron used as the Run value's name. The native Windows app
	// must keep it, for its toasts too.
	WindowsAppUserModelID = "com.pangea.pangeavpn"

	linuxAutostartFilename = "pangeavpn.desktop"
)

// WindowsRunKey is the registry Electron's login item touched on Windows:
// HKCU\Software\Microsoft\Windows\CurrentVersion\Run and the Explorer's
// StartupApproved\Run beside it. Nil in LoginItem means the real registry.
type WindowsRunKey interface {
	// ReadRun returns the Run value's string (REG_EXPAND_SZ expanded).
	ReadRun(name string) (string, error)
	// WriteRun sets the Run value as REG_SZ, creating the key if needed.
	WriteRun(name, command string) error
	// DeleteRun removes the Run value.
	DeleteRun(name string) error
	// DeleteStartupApproved removes the StartupApproved\Run value, which is
	// where Task Manager records a user's "disabled".
	DeleteStartupApproved(name string) error
}

// MacLoginService is what the Swift app implements over
// SMAppService.mainApp (or SMLoginItemSetEnabled before macOS 13), as
// Electron's setLoginItemSettings did. Electron's args never reached macOS:
// the hidden start there is the app noticing it was opened at login.
type MacLoginService interface {
	// SetOpenAtLogin registers (true) or unregisters (false) the app.
	SetOpenAtLogin(enabled bool) error
	// OpenAtLogin reports whether the app is registered and enabled
	// (SMAppService.Status.enabled; requiresApproval is not enabled).
	OpenAtLogin() (bool, error)
}

// ErrNoMacLoginService means a macOS front end did not wire MacLoginService.
var ErrNoMacLoginService = errors.New("loginItem: no macOS login item service")

// LoginItem is the module: its functions over a Host and the OS hooks.
type LoginItem struct {
	Host Host
	// AppUserModelID names the Windows Run value; "" is WindowsAppUserModelID.
	AppUserModelID string
	// RunKey overrides the Windows registry (tests).
	RunKey WindowsRunKey
	// Mac is the macOS login item; required on macOS.
	Mac MacLoginService
	// Warnf is console.warn; nil drops the message.
	Warnf func(format string, args ...any)
}

// IsHiddenLaunchArg is isHiddenLaunchArg.
func IsHiddenLaunchArg(arg string) bool {
	return arg == HiddenLaunchArg || arg == "--start-minimized"
}

func (l *LoginItem) warnf(format string, args ...any) {
	if l.Warnf != nil {
		l.Warnf(format, args...)
	}
}

func (l *LoginItem) aumid() string {
	if l.AppUserModelID != "" {
		return l.AppUserModelID
	}
	return WindowsAppUserModelID
}

func (l *LoginItem) runKey() WindowsRunKey {
	if l.RunKey != nil {
		return l.RunKey
	}
	return systemRunKey()
}

// WindowsLoginCommand is the Run value Electron wrote for
// setLoginItemSettings({ openAtLogin: true, args }): the executable in
// double quotes, then the args joined by spaces, unquoted.
func WindowsLoginCommand(execPath string, args []string) string {
	exe := `"` + execPath + `"`
	if len(args) > 0 {
		exe += " " + strings.Join(args, " ")
	}
	return exe
}

func (l *LoginItem) linuxAutostartDir() string {
	xdg, _ := l.Host.getenv("XDG_CONFIG_HOME")
	base := JoinPath(l.Host.Home, ".config")
	if len(clientkit.JSTrim(xdg)) > 0 {
		base = xdg
	}
	return JoinPath(base, "autostart")
}

// LinuxAutostartPath is the XDG autostart file the app writes on Linux.
func (l *LoginItem) LinuxAutostartPath() string {
	return JoinPath(l.linuxAutostartDir(), linuxAutostartFilename)
}

// linuxExecPath: AppImage runs process.execPath from a run-scoped squashfs
// mount that's gone after reboot; APPIMAGE is the stable path to the
// .AppImage file itself.
func (l *LoginItem) linuxExecPath() string {
	appImage, _ := l.Host.getenv("APPIMAGE")
	if len(clientkit.JSTrim(appImage)) > 0 {
		return appImage
	}
	return l.Host.ExecPath
}

// BuildDesktopFile is buildDesktopFile: the autostart entry's contents.
func BuildDesktopFile(execPath string) string {
	quoted := execPath
	if strings.Contains(execPath, " ") {
		quoted = `"` + execPath + `"`
	}
	return strings.Join([]string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=PangeaVPN",
		"Exec=" + quoted + " " + HiddenLaunchArg,
		"X-GNOME-Autostart-enabled=true",
		"Hidden=false",
		"Terminal=false",
		"Comment=PangeaVPN tray client",
		"",
	}, "\n")
}

// SetEnabled is setLoginItemEnabled.
func (l *LoginItem) SetEnabled(enabled bool) error {
	// Skip in dev: would point .desktop / login item at the dev binary.
	if !l.Host.IsPackaged {
		if enabled {
			l.warnf("loginItem: skipping setLoginItemEnabled in dev (app not packaged)")
		}
		return nil
	}

	switch l.Host.GOOS {
	case "darwin":
		if l.Mac == nil {
			return ErrNoMacLoginService
		}
		// app.setLoginItemSettings never threw; a refusal only shows when
		// the setting is read back.
		if err := l.Mac.SetOpenAtLogin(enabled); err != nil {
			l.warnf("loginItem: %v", err)
		}
		return nil
	case "windows":
		l.setWindowsLoginItem(enabled)
		return nil
	case "linux":
		filePath := l.LinuxAutostartPath()
		if enabled {
			if err := os.MkdirAll(l.linuxAutostartDir(), 0o777); err != nil {
				return err
			}
			return os.WriteFile(filePath, []byte(BuildDesktopFile(l.linuxExecPath())), 0o600)
		}
		return rmFileForce(filePath)
	}
	return nil
}

// setWindowsLoginItem is Electron's Browser::SetLoginItemSettings on
// Windows with the TS's settings: openAtLogin writes the Run value and
// clears a "disabled" mark in StartupApproved; off deletes both. Electron
// ignored every registry error, and so does this.
func (l *LoginItem) setWindowsLoginItem(enabled bool) {
	key := l.runKey()
	name := l.aumid()
	if enabled {
		if err := key.WriteRun(name, WindowsLoginCommand(l.Host.ExecPath, []string{HiddenLaunchArg})); err != nil {
			l.warnf("loginItem: %v", err)
		}
		_ = key.DeleteStartupApproved(name)
		return
	}
	_ = key.DeleteStartupApproved(name)
	_ = key.DeleteRun(name)
}

// IsEnabled is isLoginItemEnabled.
func (l *LoginItem) IsEnabled() bool {
	if !l.Host.IsPackaged {
		return false
	}

	switch l.Host.GOOS {
	case "darwin":
		if l.Mac == nil {
			return false
		}
		on, err := l.Mac.OpenAtLogin()
		return err == nil && on
	case "windows":
		// Windows matches the registry command line against execPath + args,
		// so the args used in setLoginItemSettings must be matched here too —
		// without them openAtLogin always reads false once the entry carries
		// --hidden. Electron compared exactly (case-sensitive) and ignored
		// StartupApproved.
		value, err := l.runKey().ReadRun(l.aumid())
		return err == nil && value == WindowsLoginCommand(l.Host.ExecPath, []string{HiddenLaunchArg})
	case "linux":
		_, err := os.Stat(l.LinuxAutostartPath())
		return err == nil
	}
	return false
}

// rmFileForce is fs.rm(p, { force: true }): a missing file is fine, and a
// directory is refused as Node refuses it without recursive.
func rmFileForce(p string) error {
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.IsDir() {
		return fmt.Errorf("Path is a directory: rm returned EISDIR (is a directory) %s", p)
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
