package store

import (
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"
)

func winCtx() PanicWipeContext {
	return PanicWipeContext{
		Platform:     "win32",
		IsPackaged:   true,
		AppPID:       4242,
		HomeDir:      `C:\Users\alice`,
		AppDataDir:   `C:\Users\alice\AppData\Roaming`,
		UserDataDir:  `C:\Users\alice\AppData\Roaming\PangeaVPN`,
		LogsDir:      `C:\Users\alice\AppData\Roaming\PangeaVPN\logs`,
		UserStateDir: `C:\Users\alice\AppData\Roaming\pangeavpn-desktop`,
	}
}

func TestUserStatePathsDedupeAndCoverAuthFiles(t *testing.T) {
	got := UserStatePathsToRemove(winCtx())
	want := []string{
		`C:\Users\alice\AppData\Roaming\pangeavpn-desktop`,
		`C:\Users\alice\AppData\Roaming\PangeaVPN`,
		`C:\Users\alice\AppData\Roaming\PangeaVPN\logs`,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	mac := winCtx()
	mac.Platform, mac.HomeDir, mac.UserStateDir = "darwin", "/Users/alice", ""
	paths := UserStatePathsToRemove(mac)
	if paths[len(paths)-1] != "/Users/alice/Library/Preferences/com.pangea.pangeavpn.plist" {
		t.Fatalf("mac paths %q", paths)
	}
	for _, p := range paths {
		if p == "" {
			t.Fatal("empty path kept")
		}
	}
}

func TestDeferredCleanupCommands(t *testing.T) {
	c := DeferredUserCleanupCommand(winCtx())
	raw, _ := base64.StdEncoding.DecodeString(c.Args[len(c.Args)-1])
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	script := string(utf16.Decode(units))
	if c.File != "powershell.exe" || !strings.Contains(script, "Wait-Process -Id 4242 -Timeout 30") || strings.Contains(script, "RunAs") {
		t.Fatalf("script %q", script)
	}

	posix := winCtx()
	posix.Platform, posix.HomeDir, posix.AppPID = "linux", "/home/a'b", 12.7
	c = DeferredUserCleanupCommand(posix)
	if c.File != "/bin/sh" || !strings.Contains(c.Args[1], "kill -0 12 ") || !strings.Contains(c.Args[1], `rm -rf '/home/a'"'"'b/.cache/PangeaVPN'`) {
		t.Fatalf("sh %q", c.Args)
	}
}

func TestPerformPanicWipeOrderAndFailures(t *testing.T) {
	var calls []string
	var phases []PanicPhase
	rec := func(name string) func() error {
		return func() error { calls = append(calls, name); return nil }
	}
	actions := PanicWipeActions{
		LowerLock:              rec("lowerLock"),
		RequestDaemonUninstall: func(float64) error { calls = append(calls, "uninstall"); return errors.New("daemon unreachable") },
		StopDaemonProcess:      rec("stop"),
		RemoveLoginItem:        rec("loginItem"),
		RemovePath:             func(p string) error { calls = append(calls, "rm:"+p); return errors.New("EBUSY") },
		SpawnDetached:          func(string, []string) error { calls = append(calls, "spawn"); return nil },
		Notify:                 func(p PanicPhase) error { phases = append(phases, p); return nil },
		Quit:                   rec("quit"),
		Logf:                   func(string) error { return nil },
	}
	if err := PerformPanicWipe(winCtx(), actions); err != nil {
		t.Fatal(err)
	}
	if calls[0] != "lowerLock" || calls[1] != "uninstall" || calls[len(calls)-1] != "quit" {
		t.Fatalf("calls %q", calls)
	}
	if !reflect.DeepEqual(phases, []PanicPhase{PanicStart, PanicError}) {
		t.Fatalf("phases %q", phases)
	}

	actions.Notify = func(PanicPhase) error { return errors.New("notify threw") }
	calls = nil
	if err := PerformPanicWipe(winCtx(), actions); err == nil || len(calls) != 0 {
		t.Fatalf("a throwing notify must end the wipe: %v %q", err, calls)
	}
}
