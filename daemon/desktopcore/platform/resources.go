package platform

import "path/filepath"

// A port of apps/desktop/src/main/resourcePaths.ts, plus where the native
// apps put the bundled daemon.
//
// mainModuleDir is the TS __dirname of dist/main: development builds found
// their icons at <mainModuleDir>/../../build, resolved against the working
// directory like path.resolve when relative. Packaged builds never read it.

const (
	windowsIconName           = "PangeaVPN.ico"
	windowsConnectedIconName  = "PangeaVPN_connected.ico"
	linuxPngIconName          = "PangeaVPN_linux.png"
	linuxConnectedPngIconName = "PangeaVPN_connected_linux.png"
	macPngIconName            = "PangeaVPN.png"
	macConnectedPngIconName   = "PangeaVPN_connected.png"
	macIconName               = "PangeaVPN.icns"
	macConnectedIconName      = "PangeaVPN_connected.icns"
	// White logo template images (with @2x siblings) that macOS tints to suit the menu bar.
	macTemplateIconName          = "PangeaVPNTemplate.png"
	macConnectedTemplateIconName = "PangeaVPN_connectedTemplate.png"
	macIcoFallbackName           = "PangeaVPN.ico"
	macConnectedIcoFallbackName  = "PangeaVPN_connected.ico"

	// LinuxSystemDaemonDir is where a native Linux package installs the
	// daemon binary beside the app.
	LinuxSystemDaemonDir = "/usr/lib/pangeavpn"
)

func (h Host) bundledDaemonName() string {
	if h.GOOS == "windows" {
		return "PangeaDaemon.exe"
	}
	return "daemon"
}

// BundledDaemonPath is getBundledDaemonPath: <resources>/daemon/<name>, where
// electron-builder put it on every OS.
func (h Host) BundledDaemonPath() string {
	return JoinPath(h.ResourcesPath, "daemon", h.bundledDaemonName())
}

// BundledDaemonCandidates is every place a packaged daemon binary may be,
// in the order they are tried:
//
//  1. BundledDaemonPath, the Electron layout (unchanged, so an Electron
//     install upgraded in place keeps working). On macOS this is
//     <bundle>.app/Contents/Resources/daemon/daemon, the only location the
//     pkg's postinstall and the managed LaunchDaemon check accept, so the
//     native mac app must ship it there and nothing is added.
//  2. Windows: PangeaDaemon.exe beside the app executable, then in a
//     "resources" directory beside it.
//  3. Linux: daemon beside the app executable, then /usr/lib/pangeavpn/daemon.
func (h Host) BundledDaemonCandidates() []string {
	name := h.bundledDaemonName()
	exeDir := filepath.Dir(h.ExecPath)
	candidates := []string{h.BundledDaemonPath()}
	switch h.GOOS {
	case "windows":
		candidates = append(candidates, JoinPath(exeDir, name), JoinPath(exeDir, "resources", name))
	case "linux":
		candidates = append(candidates, JoinPath(exeDir, name), JoinPath(LinuxSystemDaemonDir, name))
	}
	return candidates
}

// ResolveBundledDaemonPath is the first existing BundledDaemonCandidates
// entry. When none exists it returns BundledDaemonPath and false, which is
// what the TS callers checked with fs.existsSync.
func (h Host) ResolveBundledDaemonPath() (string, bool) {
	for _, candidate := range h.BundledDaemonCandidates() {
		if h.exists(candidate) {
			return candidate, true
		}
	}
	return h.BundledDaemonPath(), false
}

// macTemplateFirst: on macOS the menu bar takes the template; Linux keeps
// the coloured PNG.
func (h Host) macTemplateFirst(template, png string) []string {
	if h.GOOS == "darwin" {
		return []string{template, png}
	}
	return []string{png, template}
}

func (h Host) firstExisting(candidates []string) (string, bool) {
	for _, candidate := range candidates {
		if h.exists(candidate) {
			return candidate, true
		}
	}
	return "", false
}

func devBuildPath(mainModuleDir string, rest ...string) string {
	return ResolvePath(append([]string{mainModuleDir, "..", ".."}, rest...)...)
}

func (h Host) windowsIconCandidates(mainModuleDir, iconName string) []string {
	if h.IsPackaged {
		return []string{JoinPath(h.ResourcesPath, "build", iconName), JoinPath(h.ResourcesPath, iconName)}
	}
	return []string{devBuildPath(mainModuleDir, "build", iconName)}
}

func (h Host) packagedNamePairs(names []string) []string {
	var out []string
	for _, name := range names {
		out = append(out, JoinPath(h.ResourcesPath, "build", name), JoinPath(h.ResourcesPath, name))
	}
	return out
}

// WindowsAppIconPath is getWindowsAppIconPath; ok is false for undefined.
func (h Host) WindowsAppIconPath(mainModuleDir string) (string, bool) {
	if h.GOOS != "windows" {
		return "", false
	}
	return h.firstExisting(h.windowsIconCandidates(mainModuleDir, windowsIconName))
}

// TrayIconPath is getTrayIconPath.
func (h Host) TrayIconPath(mainModuleDir string) (string, bool) {
	if h.GOOS == "windows" {
		return h.WindowsAppIconPath(mainModuleDir)
	}
	if h.GOOS != "darwin" && h.GOOS != "linux" {
		return "", false
	}

	var candidates []string
	if h.GOOS == "linux" {
		candidates = append(candidates, h.windowsIconCandidates(mainModuleDir, linuxPngIconName)...)
	}
	if h.IsPackaged {
		candidates = append(candidates, h.packagedNamePairs(append(h.macTemplateFirst(macTemplateIconName, macPngIconName), macIconName, macIcoFallbackName))...)
	} else {
		for _, name := range h.macTemplateFirst(macTemplateIconName, macPngIconName) {
			candidates = append(candidates, devBuildPath(mainModuleDir, "build", name))
		}
		candidates = append(candidates,
			devBuildPath(mainModuleDir, "build", macIconName),
			devBuildPath(mainModuleDir, "built", "pangeavpn.icns"),
			devBuildPath(mainModuleDir, "build", macIcoFallbackName),
		)
	}

	return h.firstExisting(candidates)
}

// ConnectedTrayIconPath is getConnectedTrayIconPath.
func (h Host) ConnectedTrayIconPath(mainModuleDir string) (string, bool) {
	if h.GOOS == "windows" {
		return h.firstExisting(h.windowsIconCandidates(mainModuleDir, windowsConnectedIconName))
	}
	if h.GOOS != "darwin" && h.GOOS != "linux" {
		return "", false
	}

	var candidates []string
	if h.GOOS == "linux" {
		candidates = append(candidates, h.windowsIconCandidates(mainModuleDir, linuxConnectedPngIconName)...)
	}
	if h.IsPackaged {
		candidates = append(candidates, h.packagedNamePairs(append(
			h.macTemplateFirst(macConnectedTemplateIconName, macConnectedPngIconName),
			macConnectedIconName,
			macConnectedIcoFallbackName,
		))...)
	} else {
		for _, name := range h.macTemplateFirst(macConnectedTemplateIconName, macConnectedPngIconName) {
			candidates = append(candidates, devBuildPath(mainModuleDir, "build", name))
		}
		candidates = append(candidates,
			devBuildPath(mainModuleDir, "build", macConnectedIconName),
			devBuildPath(mainModuleDir, "built", "pangeavpn_connected.icns"),
			devBuildPath(mainModuleDir, "build", macConnectedIcoFallbackName),
		)
	}

	return h.firstExisting(candidates)
}

// MacAppIconPath is getMacAppIconPath: the app bundle's own icon, which the
// Dock shows when nothing overrides it.
func (h Host) MacAppIconPath(mainModuleDir string) (string, bool) {
	if h.GOOS != "darwin" {
		return "", false
	}
	if h.IsPackaged {
		return h.firstExisting(h.packagedNamePairs([]string{macIconName}))
	}
	return h.firstExisting([]string{devBuildPath(mainModuleDir, "build", macIconName)})
}

// DockIconPath is getDockIconPath: the iOS-style Dock icon for an accent,
// from build/dock.
func (h Host) DockIconPath(mainModuleDir, accent string) (string, bool) {
	if h.GOOS != "darwin" {
		return "", false
	}
	name := "PangeaVPN-" + accent + ".png"
	if h.IsPackaged {
		return h.firstExisting([]string{JoinPath(h.ResourcesPath, "build", "dock", name)})
	}
	return h.firstExisting([]string{devBuildPath(mainModuleDir, "build", "dock", name)})
}
