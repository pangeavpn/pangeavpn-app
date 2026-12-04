package platform

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestBundledDaemonCandidatesKeepTheElectronPathFirst(t *testing.T) {
	winExe := filepath.FromSlash("/Program Files/PangeaVPN/PangeaVPN.exe")
	winDir := filepath.Dir(winExe)
	linExe := filepath.FromSlash("/opt/PangeaVPN/pangeavpn")
	linDir := filepath.Dir(linExe)
	cases := []struct {
		name string
		host Host
		want []string
	}{
		{
			"windows: resources/daemon, then beside the exe, then resources/",
			Host{GOOS: "windows", ExecPath: winExe, ResourcesPath: JoinPath(winDir, "resources")},
			[]string{
				JoinPath(winDir, "resources", "daemon", "PangeaDaemon.exe"),
				JoinPath(winDir, "PangeaDaemon.exe"),
				JoinPath(winDir, "resources", "PangeaDaemon.exe"),
			},
		},
		{
			"macos: only Contents/Resources/daemon/daemon",
			Host{GOOS: "darwin", ExecPath: "/Applications/PangeaVPN.app/Contents/MacOS/PangeaVPN", ResourcesPath: "/Applications/PangeaVPN.app/Contents/Resources"},
			[]string{JoinPath("/Applications/PangeaVPN.app/Contents/Resources", "daemon", "daemon")},
		},
		{
			"linux: resources/daemon, then beside the binary, then /usr/lib/pangeavpn",
			Host{GOOS: "linux", ExecPath: linExe, ResourcesPath: JoinPath(linDir, "resources")},
			[]string{
				JoinPath(linDir, "resources", "daemon", "daemon"),
				JoinPath(linDir, "daemon"),
				JoinPath("/usr/lib/pangeavpn", "daemon"),
			},
		},
	}
	for _, tc := range cases {
		if got := tc.host.BundledDaemonCandidates(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
		if got := tc.host.BundledDaemonPath(); got != tc.want[0] {
			t.Errorf("%s: BundledDaemonPath = %q", tc.name, got)
		}
		// Each candidate is found when it is the only one present, and the
		// first wins when all are.
		for _, c := range tc.want {
			tc.host.Exists = only(c)
			if got, ok := tc.host.ResolveBundledDaemonPath(); !ok || got != c {
				t.Errorf("%s: resolve with only %q = %q %v", tc.name, c, got, ok)
			}
		}
		tc.host.Exists = only(tc.want...)
		if got, _ := tc.host.ResolveBundledDaemonPath(); got != tc.want[0] {
			t.Errorf("%s: resolve with all present = %q", tc.name, got)
		}
		tc.host.Exists = none
		if got, ok := tc.host.ResolveBundledDaemonPath(); ok || got != tc.want[0] {
			t.Errorf("%s: resolve with none present = %q %v", tc.name, got, ok)
		}
	}
}

func TestTrayIconsPreferTheTemplateOnlyOnMacOS(t *testing.T) {
	res := "/R"
	template := JoinPath(res, "build", "PangeaVPNTemplate.png")
	png := JoinPath(res, "build", "PangeaVPN.png")
	both := only(template, png)

	mac := Host{GOOS: "darwin", IsPackaged: true, ResourcesPath: res, Exists: both}
	if got, _ := mac.TrayIconPath("/m"); got != template {
		t.Errorf("mac tray = %q, want the template", got)
	}
	linux := Host{GOOS: "linux", IsPackaged: true, ResourcesPath: res, Exists: both}
	if got, _ := linux.TrayIconPath("/m"); got != png {
		t.Errorf("linux tray = %q, want the coloured png", got)
	}
	// Linux's own PNG comes before anything shared with macOS.
	linuxPng := JoinPath(res, "build", "PangeaVPN_linux.png")
	linux.Exists = only(template, png, linuxPng)
	if got, _ := linux.TrayIconPath("/m"); got != linuxPng {
		t.Errorf("linux tray = %q, want %q", got, linuxPng)
	}
	if _, ok := (Host{GOOS: "freebsd", IsPackaged: true, ResourcesPath: res, Exists: both}).TrayIconPath("/m"); ok {
		t.Error("an unsupported OS has a tray icon")
	}
}

func TestDevelopmentIconsComeFromTheRepo(t *testing.T) {
	mainDir := filepath.FromSlash("/repo/apps/desktop/dist/main")
	want := ResolvePath(mainDir, "..", "..", "build", "PangeaVPN.ico")
	h := Host{GOOS: "windows", IsPackaged: false, ResourcesPath: "/R", Exists: only(want)}
	if got, ok := h.WindowsAppIconPath(mainDir); !ok || got != want {
		t.Errorf("windows dev icon = %q %v, want %q", got, ok, want)
	}
	dock := ResolvePath(mainDir, "..", "..", "build", "dock", "PangeaVPN-teal.png")
	mac := Host{GOOS: "darwin", IsPackaged: false, Exists: only(dock)}
	if got, ok := mac.DockIconPath(mainDir, "teal"); !ok || got != dock {
		t.Errorf("dock icon = %q %v, want %q", got, ok, dock)
	}
	if _, ok := (Host{GOOS: "linux", Exists: only(dock)}).DockIconPath(mainDir, "teal"); ok {
		t.Error("linux has a dock icon")
	}
}
