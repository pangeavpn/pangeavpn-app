package platform

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

type fakeRunKey struct {
	run      map[string]string
	approved map[string]bool
	calls    []string
	writeErr error
}

func newFakeRunKey() *fakeRunKey {
	return &fakeRunKey{run: map[string]string{}, approved: map[string]bool{}}
}

func (f *fakeRunKey) ReadRun(name string) (string, error) {
	f.calls = append(f.calls, "read "+name)
	v, ok := f.run[name]
	if !ok {
		return "", os.ErrNotExist
	}
	return v, nil
}

func (f *fakeRunKey) WriteRun(name, command string) error {
	f.calls = append(f.calls, "write "+name+" = "+command)
	if f.writeErr != nil {
		return f.writeErr
	}
	f.run[name] = command
	return nil
}

func (f *fakeRunKey) DeleteRun(name string) error {
	f.calls = append(f.calls, "delete run "+name)
	delete(f.run, name)
	return nil
}

func (f *fakeRunKey) DeleteStartupApproved(name string) error {
	f.calls = append(f.calls, "delete approved "+name)
	delete(f.approved, name)
	return nil
}

const winExe = `C:\Program Files\PangeaVPN\PangeaVPN.exe`

// What Electron 45 wrote and read, observed by running it: the value is
// named after the AUMID, holds "<exe>" --hidden, and reads back as enabled
// only on an exact, case-sensitive match.
func TestWindowsLoginItemIsElectronsRunValue(t *testing.T) {
	key := newFakeRunKey()
	key.approved[WindowsAppUserModelID] = true
	li := &LoginItem{Host: Host{GOOS: "windows", IsPackaged: true, ExecPath: winExe}, RunKey: key}

	if err := li.SetEnabled(true); err != nil {
		t.Fatal(err)
	}
	want := `"C:\Program Files\PangeaVPN\PangeaVPN.exe" --hidden`
	if got := key.run[WindowsAppUserModelID]; got != want {
		t.Fatalf("Run value = %q, want %q", got, want)
	}
	if key.approved[WindowsAppUserModelID] {
		t.Fatal("enabling left the StartupApproved 'disabled' mark")
	}
	if !li.IsEnabled() {
		t.Fatal("not enabled after enabling")
	}

	for _, other := range []string{
		`"c:\program files\pangeavpn\pangeavpn.exe" --hidden`, // case
		`C:\Program Files\PangeaVPN\PangeaVPN.exe --hidden`,   // unquoted
		`"C:\Program Files\PangeaVPN\PangeaVPN.exe"`,          // no --hidden (an older entry)
	} {
		key.run[WindowsAppUserModelID] = other
		if li.IsEnabled() {
			t.Errorf("%q reads as enabled", other)
		}
	}

	key.run[WindowsAppUserModelID] = want
	key.approved[WindowsAppUserModelID] = true
	if err := li.SetEnabled(false); err != nil {
		t.Fatal(err)
	}
	if _, ok := key.run[WindowsAppUserModelID]; ok || key.approved[WindowsAppUserModelID] {
		t.Fatalf("disabling left %v / %v", key.run, key.approved)
	}
	if li.IsEnabled() {
		t.Fatal("enabled after disabling")
	}
}

func TestWindowsLoginItemIgnoresRegistryErrorsLikeElectron(t *testing.T) {
	key := newFakeRunKey()
	key.writeErr = errors.New("access denied")
	var warned []string
	li := &LoginItem{Host: Host{GOOS: "windows", IsPackaged: true, ExecPath: winExe}, RunKey: key,
		Warnf: func(f string, a ...any) { warned = append(warned, f) }}
	if err := li.SetEnabled(true); err != nil {
		t.Fatalf("SetEnabled = %v, want nil", err)
	}
	want := []string{"write com.pangea.pangeavpn = \"" + winExe + "\" --hidden", "delete approved com.pangea.pangeavpn"}
	if !reflect.DeepEqual(key.calls, want) || len(warned) != 1 {
		t.Fatalf("calls = %q, warned = %q", key.calls, warned)
	}
}

func TestADevelopmentBuildNeverRegisters(t *testing.T) {
	for _, goos := range []string{"windows", "darwin", "linux"} {
		key := newFakeRunKey()
		key.run[WindowsAppUserModelID] = WindowsLoginCommand(winExe, []string{HiddenLaunchArg})
		mac := &fakeMac{on: true}
		var warned []string
		li := &LoginItem{Host: Host{GOOS: goos, IsPackaged: false, ExecPath: winExe, Home: t.TempDir()}, RunKey: key, Mac: mac,
			Warnf: func(f string, a ...any) { warned = append(warned, f) }}
		if err := li.SetEnabled(true); err != nil {
			t.Fatal(err)
		}
		if err := li.SetEnabled(false); err != nil {
			t.Fatal(err)
		}
		if li.IsEnabled() {
			t.Errorf("%s: a dev build reads as enabled", goos)
		}
		if len(key.calls) != 0 || mac.sets != nil {
			t.Errorf("%s: touched the OS: %q %v", goos, key.calls, mac.sets)
		}
		// Only enabling warns.
		if !reflect.DeepEqual(warned, []string{"loginItem: skipping setLoginItemEnabled in dev (app not packaged)"}) {
			t.Errorf("%s: warned %q", goos, warned)
		}
	}
}

type fakeMac struct {
	on   bool
	sets []bool
	err  error
}

func (f *fakeMac) SetOpenAtLogin(enabled bool) error {
	f.sets = append(f.sets, enabled)
	if f.err != nil {
		return f.err
	}
	f.on = enabled
	return nil
}

func (f *fakeMac) OpenAtLogin() (bool, error) { return f.on, f.err }

func TestMacLoginItemGoesThroughTheSwiftService(t *testing.T) {
	mac := &fakeMac{}
	li := &LoginItem{Host: Host{GOOS: "darwin", IsPackaged: true}, Mac: mac}
	if err := li.SetEnabled(true); err != nil || !li.IsEnabled() {
		t.Fatalf("enable: %v, enabled %v", err, li.IsEnabled())
	}
	if err := li.SetEnabled(false); err != nil || li.IsEnabled() {
		t.Fatalf("disable: %v", err)
	}
	mac.err = errors.New("SMAppService refused")
	if err := li.SetEnabled(true); err != nil {
		t.Fatalf("a refusal must not fail the call, as Electron's never did: %v", err)
	}
	if li.IsEnabled() {
		t.Fatal("an erroring service reads as enabled")
	}
	unwired := &LoginItem{Host: Host{GOOS: "darwin", IsPackaged: true}}
	if err := unwired.SetEnabled(true); !errors.Is(err, ErrNoMacLoginService) {
		t.Fatalf("unwired: %v", err)
	}
	if unwired.IsEnabled() {
		t.Fatal("unwired reads as enabled")
	}
}

func TestLinuxAutostartFile(t *testing.T) {
	home := t.TempDir()
	xdg := t.TempDir()
	cases := []struct {
		name     string
		env      map[string]string
		exec     string
		wantDir  string
		wantExec string
	}{
		{"home .config", nil, "/opt/PangeaVPN/pangeavpn", JoinPath(home, ".config", "autostart"), "Exec=/opt/PangeaVPN/pangeavpn --hidden"},
		{"blank XDG is ignored", map[string]string{"XDG_CONFIG_HOME": "  "}, "/opt/PangeaVPN/pangeavpn", JoinPath(home, ".config", "autostart"), "Exec=/opt/PangeaVPN/pangeavpn --hidden"},
		{"XDG", map[string]string{"XDG_CONFIG_HOME": xdg}, "/opt/Pangea VPN/pangeavpn", JoinPath(xdg, "autostart"), `Exec="/opt/Pangea VPN/pangeavpn" --hidden`},
		{"AppImage path wins", map[string]string{"APPIMAGE": "/home/u/Apps/PangeaVPN.AppImage"}, "/tmp/.mount_x/pangeavpn", JoinPath(home, ".config", "autostart"), "Exec=/home/u/Apps/PangeaVPN.AppImage --hidden"},
		{"blank APPIMAGE is ignored", map[string]string{"APPIMAGE": " "}, "/opt/x", JoinPath(home, ".config", "autostart"), "Exec=/opt/x --hidden"},
	}
	for _, tc := range cases {
		li := &LoginItem{Host: Host{GOOS: "linux", IsPackaged: true, ExecPath: tc.exec, Home: home, Getenv: env(tc.env)}}
		path := li.LinuxAutostartPath()
		if path != JoinPath(tc.wantDir, "pangeavpn.desktop") {
			t.Errorf("%s: path = %q", tc.name, path)
		}
		if err := li.SetEnabled(true); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		want := "[Desktop Entry]\nType=Application\nName=PangeaVPN\n" + tc.wantExec +
			"\nX-GNOME-Autostart-enabled=true\nHidden=false\nTerminal=false\nComment=PangeaVPN tray client\n"
		if string(raw) != want {
			t.Errorf("%s: file =\n%s\nwant\n%s", tc.name, raw, want)
		}
		if runtime.GOOS != "windows" {
			if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
				t.Errorf("%s: mode %o", tc.name, fi.Mode().Perm())
			}
		}
		if !li.IsEnabled() {
			t.Errorf("%s: not enabled", tc.name)
		}
		if err := li.SetEnabled(false); err != nil {
			t.Fatal(err)
		}
		if li.IsEnabled() {
			t.Errorf("%s: still enabled", tc.name)
		}
		// Disabling twice is fine (fs.rm force).
		if err := li.SetEnabled(false); err != nil {
			t.Errorf("%s: second disable: %v", tc.name, err)
		}
	}

	// A directory where the file should be is refused, as fs.rm refuses it.
	li := &LoginItem{Host: Host{GOOS: "linux", IsPackaged: true, Home: home}}
	if err := os.MkdirAll(li.LinuxAutostartPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := li.SetEnabled(false); err == nil {
		t.Error("removing a directory succeeded")
	}
	if _, err := os.Stat(filepath.Join(li.LinuxAutostartPath())); err != nil {
		t.Error("directory removed")
	}
}

func TestOtherOSesHaveNoLoginItem(t *testing.T) {
	li := &LoginItem{Host: Host{GOOS: "freebsd", IsPackaged: true}}
	if err := li.SetEnabled(true); err != nil || li.IsEnabled() {
		t.Fatalf("freebsd: %v %v", err, li.IsEnabled())
	}
}

func TestHiddenLaunchArgs(t *testing.T) {
	for arg, want := range map[string]bool{"--hidden": true, "--start-minimized": true, "--Hidden": false, "hidden": false, "": false} {
		if IsHiddenLaunchArg(arg) != want {
			t.Errorf("%q", arg)
		}
	}
}
