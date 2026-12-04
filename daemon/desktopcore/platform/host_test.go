package platform

import (
	"path/filepath"
	"runtime"
	"testing"
)

func env(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

// What Electron 45 reported for this app's name on Windows: userData keeps
// the scoped name's forward slash, because Chromium appends without
// normalizing.
func TestUserDataMatchesElectronsLayout(t *testing.T) {
	cases := []struct {
		name                     string
		host                     Host
		userData, logs, crashpad string
	}{
		{
			"windows",
			Host{GOOS: "windows", AppData: `C:\Users\hello\AppData\Roaming`, Name: ElectronAppName},
			`C:\Users\hello\AppData\Roaming\@pangeavpn/desktop`,
			`C:\Users\hello\AppData\Roaming\@pangeavpn/desktop\logs`,
			`C:\Users\hello\AppData\Roaming\@pangeavpn/desktop\Crashpad`,
		},
		{
			"macos logs live under ~/Library/Logs",
			Host{GOOS: "darwin", AppData: "/Users/u/Library/Application Support", Home: "/Users/u", Name: ElectronAppName},
			"/Users/u/Library/Application Support/@pangeavpn/desktop",
			"/Users/u/Library/Logs/@pangeavpn/desktop",
			"/Users/u/Library/Application Support/@pangeavpn/desktop/Crashpad",
		},
		{
			"linux",
			Host{GOOS: "linux", AppData: "/home/u/.config", Name: ElectronAppName},
			"/home/u/.config/@pangeavpn/desktop",
			"/home/u/.config/@pangeavpn/desktop/logs",
			"/home/u/.config/@pangeavpn/desktop/Crashpad",
		},
		{
			"a trailing separator is not doubled",
			Host{GOOS: "linux", AppData: "/home/u/.config/", Name: "x"},
			"/home/u/.config/x", "/home/u/.config/x/logs", "/home/u/.config/x/Crashpad",
		},
	}
	for _, tc := range cases {
		if got := tc.host.UserData(); got != tc.userData {
			t.Errorf("%s: userData = %q, want %q", tc.name, got, tc.userData)
		}
		if got := tc.host.Logs(); got != tc.logs {
			t.Errorf("%s: logs = %q, want %q", tc.name, got, tc.logs)
		}
		if got := tc.host.CrashDumps(); got != tc.crashpad {
			t.Errorf("%s: crashDumps = %q, want %q", tc.name, got, tc.crashpad)
		}
	}
}

func TestAppDataIsChromiumsDirAppData(t *testing.T) {
	home := filepath.FromSlash("/home/u")
	cases := []struct {
		name string
		goos string
		env  map[string]string
		want string
	}{
		{"linux default", "linux", nil, filepath.Join(home, ".config")},
		{"linux XDG", "linux", map[string]string{"XDG_CONFIG_HOME": "/xdg/"}, "/xdg"},
		{"linux relative XDG is kept", "linux", map[string]string{"XDG_CONFIG_HOME": "rel"}, "rel"},
		{"linux empty XDG falls back", "linux", map[string]string{"XDG_CONFIG_HOME": ""}, filepath.Join(home, ".config")},
		{"linux root XDG", "linux", map[string]string{"XDG_CONFIG_HOME": "/"}, "/"},
		{"darwin", "darwin", nil, filepath.Join(home, "Library", "Application Support")},
	}
	for _, tc := range cases {
		if got := detectAppData(tc.goos, home, env(tc.env)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if runtime.GOOS != "windows" {
		// Off Windows there is no known folder, so %APPDATA% stands in.
		if got := detectAppData("windows", home, env(map[string]string{"APPDATA": `C:\R`})); got != `C:\R` {
			t.Errorf("windows fallback: got %q", got)
		}
	}
}

func TestDetectHostOnThisMachine(t *testing.T) {
	h := DetectHost()
	if h.GOOS != runtime.GOOS || h.Name != ElectronAppName || !h.IsPackaged {
		t.Fatalf("host = %+v", h)
	}
	if h.AppData == "" || h.ExecPath == "" || h.Getenv == nil || h.Exists == nil {
		t.Fatalf("host facts missing: %+v", h)
	}
	if runtime.GOOS == "windows" {
		if want, ok := h.Getenv("APPDATA"); ok && want != h.AppData {
			t.Errorf("roaming known folder %q differs from %%APPDATA%% %q", h.AppData, want)
		}
	}
}

func TestResourcesPathIsElectronsLayout(t *testing.T) {
	exe := filepath.FromSlash("/opt/PangeaVPN/pangeavpn")
	if got, want := defaultResourcesPath("linux", exe), filepath.FromSlash("/opt/PangeaVPN/resources"); got != want {
		t.Errorf("linux: %q, want %q", got, want)
	}
	mac := filepath.FromSlash("/Applications/PangeaVPN.app/Contents/MacOS/PangeaVPN")
	if got, want := defaultResourcesPath("darwin", mac), filepath.FromSlash("/Applications/PangeaVPN.app/Contents/Resources"); got != want {
		t.Errorf("darwin: %q, want %q", got, want)
	}
}
