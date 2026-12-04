package platform

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
)

// ElectronAppName is what app.getName() returned in the Electron app: the
// "name" of apps/desktop/package.json. Electron prefers a top-level
// "productName", which that package.json never had; electron-builder's
// build.productName names the installer and the executable but does not
// reach app.getName(). Electron derived userData and logs from this name, so
// the native app must keep it to find what the Electron app left there.
const ElectronAppName = "@pangeavpn/desktop"

// Host is every fact the TS read from Electron and Node about the running
// app. DetectHost fills it for this process; tests build it by hand.
type Host struct {
	// GOOS is process.platform in GOOS spelling ("windows", not "win32").
	GOOS string
	// AppData is app.getPath("appData"): %APPDATA% (the roaming known
	// folder) on Windows, ~/Library/Application Support on macOS,
	// $XDG_CONFIG_HOME or ~/.config on Linux.
	AppData string
	// Name is app.getName(); see ElectronAppName.
	Name string
	// IsPackaged is app.isPackaged: false for a development build. Electron
	// worked it out from the executable's name; a native front end knows it
	// from its build configuration and must say so (DetectHost assumes a
	// release build).
	IsPackaged bool
	// ExecPath is process.execPath: the app's own executable.
	ExecPath string
	// ResourcesPath is process.resourcesPath: <exe dir>\resources on Windows
	// and Linux, <bundle>.app/Contents/Resources on macOS.
	ResourcesPath string
	// AppPath is app.getAppPath(), only consulted by a Windows development
	// build looking for the daemon in the repo (see daemonproc).
	AppPath string
	// Home is os.homedir().
	Home string
	// Temp is app.getPath("temp").
	Temp string
	// Getenv is process.env[name]; ok is false when the variable is unset.
	Getenv func(name string) (value string, ok bool)
	// Exists is fs.existsSync.
	Exists func(path string) bool
}

// DetectHost fills a Host for the running process the way Electron did, so
// the native app resolves the same directories the Electron app used.
func DetectHost() Host {
	exe, _ := os.Executable()
	home := detectHome()
	h := Host{
		GOOS:       runtime.GOOS,
		Name:       ElectronAppName,
		IsPackaged: true,
		ExecPath:   exe,
		Home:       home,
		Temp:       os.TempDir(),
		Getenv:     os.LookupEnv,
		Exists:     pathExists,
	}
	h.AppData = detectAppData(runtime.GOOS, home, os.LookupEnv)
	h.ResourcesPath = defaultResourcesPath(runtime.GOOS, exe)
	h.AppPath = filepath.Dir(exe)
	return h
}

// pathExists is fs.existsSync: true when stat succeeds.
func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// detectHome is os.homedir(): $HOME (%USERPROFILE% on Windows) when set,
// else the account's home directory.
func detectHome() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

// detectAppData is Chromium's DIR_APP_DATA, which app.getPath("appData")
// returns.
func detectAppData(goos, home string, getenv func(string) (string, bool)) string {
	switch goos {
	case "windows":
		if dir := windowsRoamingAppData(); dir != "" {
			return dir
		}
		v, _ := getenv("APPDATA")
		return v
	case "darwin":
		return filepath.Join(home, "Library", "Application Support")
	}
	return xdgConfigHome(home, getenv)
}

// xdgConfigHome is base::nix::GetXDGDirectory(env, "XDG_CONFIG_HOME",
// ".config"): the variable as it is when set and non-empty (relative or
// not), else ~/.config, without a trailing separator.
func xdgConfigHome(home string, getenv func(string) (string, bool)) string {
	dir := filepath.Join(home, ".config")
	if v, ok := getenv("XDG_CONFIG_HOME"); ok && v != "" {
		dir = v
	}
	if trimmed := strings.TrimRight(dir, "/"); trimmed != "" {
		return trimmed
	}
	return dir
}

// defaultResourcesPath is process.resourcesPath for an app laid out the way
// electron-builder laid out the Electron one.
func defaultResourcesPath(goos, exe string) string {
	dir := filepath.Dir(exe)
	if goos == "darwin" {
		// <bundle>.app/Contents/MacOS/<exe> -> <bundle>.app/Contents/Resources
		return filepath.Join(filepath.Dir(dir), "Resources")
	}
	return filepath.Join(dir, "resources")
}

// appendPath is Chromium's FilePath::Append, which Electron used to derive
// userData from appData and the app name: no normalization, so on Windows
// the scoped name keeps its forward slash (...\Roaming\@pangeavpn/desktop).
func (h Host) appendPath(dir, name string) string {
	sep := "/"
	if h.GOOS == "windows" {
		sep = `\`
	}
	if dir == "" || strings.HasSuffix(dir, sep) || strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + sep + name
}

// UserData is app.getPath("userData"): appData joined with the app name.
// Electron kept its own browser state there; the desktop's state never was
// (see UserStateDir).
func (h Host) UserData() string { return h.appendPath(h.AppData, h.Name) }

// Logs is app.getPath("logs"): ~/Library/Logs/<name> on macOS, userData's
// "logs" elsewhere.
func (h Host) Logs() string {
	if h.GOOS == "darwin" {
		return h.appendPath(h.appendPath(h.appendPath(h.Home, "Library"), "Logs"), h.Name)
	}
	return h.appendPath(h.UserData(), "logs")
}

// CrashDumps is app.getPath("crashDumps"): userData's "Crashpad".
func (h Host) CrashDumps() string { return h.appendPath(h.UserData(), "Crashpad") }

func (h Host) getenv(name string) (string, bool) {
	if h.Getenv == nil {
		return "", false
	}
	return h.Getenv(name)
}

func (h Host) exists(p string) bool {
	if h.Exists == nil {
		return pathExists(p)
	}
	return h.Exists(p)
}
