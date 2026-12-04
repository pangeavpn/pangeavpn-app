package platform

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
)

const goodToken = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func none(string) bool { return false }

func only(want ...string) func(string) bool {
	return func(p string) bool {
		for _, w := range want {
			if p == w {
				return true
			}
		}
		return false
	}
}

// The candidate list itself is checked by the unchanged daemonTokenPaths.test.ts
// (apps/desktop/conformance), and every function here was diffed against the
// TS on a matrix of hosts. These pin the platformPaths.ts decisions.
func TestTheTokenPathFollowsWhoOwnsTheDaemon(t *testing.T) {
	const installed = "/Applications/PangeaVPN.app/Contents/MacOS/PangeaVPN"
	macData := "/Users/u/Library/Application Support"
	cases := []struct {
		name string
		host Host
		want string
	}{
		{"windows uses SystemDrive, never %ProgramData%", Host{GOOS: "windows", Getenv: env(map[string]string{"SystemDrive": "D:", "ProgramData": `X:\evil`}), Exists: none}, JoinPath("D:", "ProgramData", "PangeaVPN", "daemon-token.txt")},
		{"windows trims SystemDrive", Host{GOOS: "windows", Getenv: env(map[string]string{"SystemDrive": " E: "}), Exists: none}, JoinPath("E:", "ProgramData", "PangeaVPN", "daemon-token.txt")},
		{"windows defaults to C:", Host{GOOS: "windows", Exists: none}, JoinPath("C:", "ProgramData", "PangeaVPN", "daemon-token.txt")},
		{"windows: a blank SystemDrive is C:", Host{GOOS: "windows", Getenv: env(map[string]string{"SystemDrive": "  "}), Exists: none}, JoinPath("C:", "ProgramData", "PangeaVPN", "daemon-token.txt")},
		{"an installed mac app uses the system daemon", Host{GOOS: "darwin", IsPackaged: true, ExecPath: installed, AppData: macData, Exists: only(macLaunchDaemonPlist)}, JoinPath("/Library/Application Support/PangeaVPN", "daemon-token.txt")},
		{"an unpackaged mac build uses the user dir", Host{GOOS: "darwin", IsPackaged: false, ExecPath: installed, AppData: macData, Exists: only(macLaunchDaemonPlist)}, JoinPath(macData, "pangeavpn-desktop", "daemon-token.txt")},
		{"a mac app outside /Applications uses the user dir", Host{GOOS: "darwin", IsPackaged: true, ExecPath: "/Users/u/Downloads/PangeaVPN.app/Contents/MacOS/PangeaVPN", AppData: macData, Exists: only(macLaunchDaemonPlist)}, JoinPath(macData, "pangeavpn-desktop", "daemon-token.txt")},
		{"/Applications/.. is not /Applications", Host{GOOS: "darwin", IsPackaged: true, ExecPath: "/Applications/../Users/PangeaVPN", AppData: macData, Exists: only(macLaunchDaemonPlist)}, JoinPath(macData, "pangeavpn-desktop", "daemon-token.txt")},
		{"a mac app without the launch daemon uses the user dir", Host{GOOS: "darwin", IsPackaged: true, ExecPath: installed, AppData: macData, Exists: none}, JoinPath(macData, "pangeavpn-desktop", "daemon-token.txt")},
		{"a managed linux service owns /etc/pangeavpn", Host{GOOS: "linux", AppData: "/home/u/.config", Exists: only("/lib/systemd/system/pangea-daemon.service")}, JoinPath("/etc/pangeavpn", "daemon-token.txt")},
		{"an unmanaged linux install uses the user dir", Host{GOOS: "linux", AppData: "/home/u/.config", Exists: none}, JoinPath("/home/u/.config", "pangeavpn-desktop", "daemon-token.txt")},
		{"a systemd unit means nothing off Linux", Host{GOOS: "freebsd", AppData: "/home/u/.config", Exists: only("/etc/systemd/system/pangea-daemon.service")}, JoinPath("/home/u/.config", "pangeavpn-desktop", "daemon-token.txt")},
	}
	for _, tc := range cases {
		if got := tc.host.TokenPath(); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestEveryLinuxUnitPathMarksAManagedService(t *testing.T) {
	for _, unit := range linuxDaemonServiceUnitPaths {
		if !(Host{GOOS: "linux", Exists: only(unit)}).HasManagedLinuxDaemonService() {
			t.Errorf("%s not recognised", unit)
		}
	}
	if (Host{GOOS: "linux", Exists: none}).HasManagedLinuxDaemonService() {
		t.Error("no unit, yet managed")
	}
}

func TestUserStateIsAlwaysTheUsersOwnDir(t *testing.T) {
	h := Host{GOOS: "windows", AppData: `C:\Users\u\AppData\Roaming`, Exists: none}
	if got, want := h.UserStateDir(), JoinPath(`C:\Users\u\AppData\Roaming`, "pangeavpn-desktop"); got != want {
		t.Errorf("user state dir = %q, want %q", got, want)
	}
	legacy, ok := h.LegacyStateFilePath("settings.json")
	if want := JoinPath(h.AppSupportDir(), "settings.json"); !ok || legacy != want {
		t.Errorf("legacy = %q %v, want %q", legacy, ok, want)
	}
	// Where both dirs are the same there is nothing to migrate from.
	unmanaged := Host{GOOS: "linux", AppData: "/home/u/.config", Exists: none}
	if p, ok := unmanaged.LegacyStateFilePath("settings.json"); ok {
		t.Errorf("unmanaged linux has a legacy path %q", p)
	}
}

func TestEnsureUserStateDirTightensAnExistingDir(t *testing.T) {
	appData := t.TempDir()
	h := Host{GOOS: runtime.GOOS, AppData: appData, Exists: none}
	if err := os.MkdirAll(filepath.Join(appData, "pangeavpn-desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := h.EnsureUserStateDir()
	if err != nil {
		t.Fatal(err)
	}
	if dir != h.UserStateDir() {
		t.Fatalf("dir = %q", dir)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != 0o700 {
			t.Errorf("mode = %o, want 700", fi.Mode().Perm())
		}
	}
}

func writeToken(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestReadDaemonTokensTrimsAndDeduplicates(t *testing.T) {
	appData := t.TempDir()
	// linux, unmanaged: the user's own dir is the token path, and the system
	// defaults (/etc/pangeavpn, /var/lib) are candidates this test cannot
	// write, so it relies on them being absent or unreadable.
	h := Host{GOOS: "linux", AppData: appData, Exists: none}
	if runtime.GOOS != "linux" {
		h.GOOS = "darwin"
	}
	// JS trim() also strips a BOM and non-breaking spaces.
	writeToken(t, h.TokenPath(), "\ufeff "+goodToken+"\u00a0\n", 0o600)
	tokens, err := h.ReadDaemonTokens()
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, tok := range tokens {
		if tok == goodToken {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("tokens = %q", tokens)
	}

	writeToken(t, h.TokenPath(), " \n", 0o600)
	tokens, err = h.ReadDaemonTokens()
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range tokens {
		if tok == "" {
			t.Fatalf("an empty token was returned: %q", tokens)
		}
	}
}

func TestAnUnreadableDaemonTokenIsReportedOnlyWhereTheDaemonOwnsIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod cannot make a file unreadable on Windows")
	}
	dir := t.TempDir()
	tok := filepath.Join(dir, "pangeavpn-desktop", "daemon-token.txt")
	writeToken(t, tok, goodToken, 0o000)
	if _, err := os.ReadFile(tok); err == nil {
		t.Skip("running as root: every file is readable")
	}
	// Unmanaged: the user dir is the app's own, so an unreadable token is skipped.
	h := Host{GOOS: "linux", AppData: dir, Exists: none}
	if _, err := h.ReadDaemonTokens(); err != nil {
		t.Fatalf("unmanaged install: %v", err)
	}
}

func TestTheTokenPermissionErrorIsTheTSError(t *testing.T) {
	err := error(tokenPermissionError{&store.DaemonNotReadyError{Message: store.TokenPermissionMessageFor("linux")}})
	var notReady *store.DaemonNotReadyError
	if !errors.As(err, &notReady) || !errors.Is(err, ErrTokenPermission) {
		t.Fatalf("err = %#v", err)
	}
	if err.Error() != store.TokenPermissionMessageFor("linux") {
		t.Errorf("message = %q", err.Error())
	}
}

func TestEnsureUserRuntimeFilesWritesOnlyTheUsersOwnDir(t *testing.T) {
	appData := t.TempDir()
	h := Host{GOOS: "linux", AppData: appData, Exists: none}
	if err := h.EnsureUserRuntimeFiles(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"daemon-token.txt", "config.json"} {
		if _, err := os.Stat(filepath.Join(h.AppSupportDir(), name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// A daemon-owned dir is only checked: a missing token is "not ready".
	owned := Host{GOOS: "linux", AppData: appData, Exists: only("/etc/systemd/system/pangea-daemon.service")}
	var notReady *store.DaemonNotReadyError
	if runtime.GOOS != "linux" || !pathExists("/etc/pangeavpn/daemon-token.txt") {
		if err := owned.EnsureUserRuntimeFiles(); !errors.As(err, &notReady) {
			t.Errorf("daemon-owned dir: err = %v", err)
		}
	}
}
