package daemonproc

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
)

// Every branch here was also diffed against daemonProcess.ts run under Node
// with child_process, fs, os, the clock and the daemon client scripted (268
// scenarios across Windows, macOS and Linux, packaged and not): the same
// commands with the same arguments, the same children, warnings, outcomes
// and daemon.log. These tests pin the behaviour without Node.

func decodePS(t *testing.T, encoded string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	u := make([]uint16, len(raw)/2)
	for i := range u {
		u[i] = uint16(raw[2*i]) | uint16(raw[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

// --- Windows ---

func winRig(t *testing.T, replies ...reply) *rig {
	r := newRig(t, "windows", true, nil)
	r.runner.replies = replies
	return r
}

// The service path main.ts expected on Windows, wherever the test runs.
var winDaemon = `C:\ProgramData\PangeaVPN\PangeaDaemon.exe`

func regReply(imagePath string) reply {
	return reply{prefix: "reg.exe|", status: exit(0), stdout: "\r\nHKEY_LOCAL_MACHINE\\SYSTEM\\CurrentControlSet\\Services\\PangeaDaemon\r\n    ImagePath    " + imagePath + "\r\n\r\n"}
}

func TestWindowsEnsureChecksTheServiceThenStartsIt(t *testing.T) {
	cases := []struct {
		name    string
		replies []reply
		up      []bool
		wantErr string
		ran     []string
	}{
		{"not installed (reg exit 1)", []reply{{prefix: "reg.exe|", status: exit(1)}}, nil,
			"PangeaDaemon service is not installed. Run the installer Repair option as administrator.", nil},
		{"reg failed otherwise", []reply{{prefix: "reg.exe|", status: exit(2)}}, nil,
			"PangeaDaemon service configuration could not be verified. Run installer repair as administrator.", nil},
		{"reg missing", []reply{{prefix: "reg.exe|", err: errors.New("spawn reg.exe ENOENT")}}, nil,
			"PangeaDaemon service configuration could not be verified. Run installer repair as administrator.", nil},
		{"no ImagePath", []reply{{prefix: "reg.exe|", status: exit(0), stdout: "nothing"}}, nil,
			"PangeaDaemon service path could not be verified. Run installer repair as administrator.", nil},
		{"elsewhere", []reply{regReply(`REG_SZ    "C:\Evil\PangeaDaemon.exe"`)}, nil,
			"PangeaDaemon service path is C:\\Evil\\PangeaDaemon.exe, expected " + winDaemon + ". Run installer repair as administrator.", nil},
		{"running", []reply{regReply(`REG_EXPAND_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0), stdout: "STATE : 4  RUNNING"}}, []bool{true}, "",
			[]string{"run reg.exe query HKLM\\SYSTEM\\CurrentControlSet\\Services\\PangeaDaemon /v ImagePath", "run sc.exe query PangeaDaemon"}},
		{"query says not installed", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(1060)}}, nil,
			"PangeaDaemon service is not installed. Run the installer Repair option as administrator.", nil},
		{"query access denied", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(5)}}, nil,
			"Access denied while checking PangeaDaemon service. Run installer repair as administrator.", nil},
		{"started", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0), stdout: "STOPPED"}, {prefix: "sc.exe|start", status: exit(0)}}, []bool{false, true}, "",
			[]string{"run reg.exe query HKLM\\SYSTEM\\CurrentControlSet\\Services\\PangeaDaemon /v ImagePath", "run sc.exe query PangeaDaemon", "run sc.exe start PangeaDaemon"}},
		{"already running", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0)}, {prefix: "sc.exe|start", status: exit(1056)}}, []bool{true}, "", nil},
		{"start: missing", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0)}, {prefix: "sc.exe|start", status: exit(1060)}}, nil,
			"PangeaDaemon service is missing. Reinstall or run installer repair as administrator.", nil},
		{"start: denied", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0)}, {prefix: "sc.exe|start", status: exit(5)}}, nil,
			"PangeaDaemon exists but cannot be started without elevated repair permissions.", nil},
		{"start: disabled", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0)}, {prefix: "sc.exe|start", status: exit(1058)}}, nil,
			"PangeaDaemon service is disabled. Enable it in Services or run installer repair.", nil},
		{"start: other", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0)}, {prefix: "sc.exe|start", status: exit(2), stdout: " out ", stderr: "err \n"}}, nil,
			"Failed to start PangeaDaemon service. out \nerr", nil},
		{"never reachable", []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0), stdout: "running"}}, []bool{false},
			"daemon did not become reachable", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := winRig(t, tc.replies...)
			if tc.up != nil {
				r.statuses = tc.up
			}
			err := r.ensure(false)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else {
				wantErr(t, err, tc.wantErr)
			}
			if tc.ran != nil && !reflect.DeepEqual(r.runner.recorded(), tc.ran) {
				t.Errorf("ran %q", r.runner.recorded())
			}
			for _, c := range r.runner.calls {
				if !c.cmd.WindowsHide {
					t.Errorf("%s runs with a window", c)
				}
			}
		})
	}
}

// Each wait before the daemon is asked holds back a launch's first hub request.
func TestWindowsEnsureAsksARunningServiceBeforeItWaits(t *testing.T) {
	cases := []struct {
		name       string
		force      bool
		up         []bool
		wantProbes int
		wantSleeps int
	}{
		{"already up", false, []bool{true}, 1, 0},
		{"up a little later", false, []bool{false, false, true}, 3, 2},
		{"a forced restart waits first", true, []bool{true}, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sleeps := 0
			r := newRig(t, "windows", true, func(_ *rig, d *Deps) {
				d.Sleep = func(context.Context, time.Duration) error { sleeps++; return nil }
			})
			r.runner.replies = []reply{regReply(`REG_SZ    "` + winDaemon + `"`), {prefix: "sc.exe|query", status: exit(0), stdout: "RUNNING"}}
			r.statuses = tc.up
			if err := r.ensure(tc.force); err != nil {
				t.Fatal(err)
			}
			if r.probes != tc.wantProbes || sleeps != tc.wantSleeps {
				t.Errorf("%d probes and %d sleeps, want %d and %d", r.probes, sleeps, tc.wantProbes, tc.wantSleeps)
			}
		})
	}
}

func TestWindowsExpectedServicePathFollowsProgramData(t *testing.T) {
	r := winRig(t, regReply(`REG_SZ    "D:\PD\PangeaVPN\PangeaDaemon.exe"`), reply{prefix: "sc.exe|query", status: exit(0), stdout: "RUNNING"})
	r.statuses = []bool{true}
	r.env["ProgramData"] = "  D:\\PD  "
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
}

func TestParseServiceExecutablePathIsTheJSRegex(t *testing.T) {
	cases := []struct {
		out  string
		want string
		ok   bool
	}{
		{"    ImagePath    REG_SZ    \"C:\\a b\\d.exe\" --service\r\n", `C:\a b\d.exe`, true},
		{"ImagePath REG_EXPAND_SZ C:\\a b\\d.exe   \r\n", `C:\a b\d.exe`, true},
		{"imagepath\treg_expand_sz\tx", "x", true},
		{"x\rImagePath REG_SZ y\rz", "y", true},           // \r alone ends a line in JS
		{"x\u2028ImagePath REG_SZ y\u2029z", "y", true},   // so do U+2028 and U+2029
		{"\u00a0ImagePath\u00a0REG_SZ\u00a0y", "y", true}, // NBSP is \s
		{"ImagePath REG_ſZ y", "", false},                 // /i does not fold ſ to s
		{"ImagePath\nREG_SZ\n  y", "y", true},             // \s+ crosses lines
		{"ImagePath REG_SZ \"\"", "", false},
		{"ImagePath REG_SZ \"unterminated", "", false},
		{"ImagePath REG_DWORD 0x1", "", false},
		{"xImagePath REG_SZ y", "", false},
		{"ImagePath REG_SZ \"a\"b\"", "a", true},
	}
	for _, tc := range cases {
		got, ok := parseServiceExecutablePath(tc.out)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%q: got %q %v, want %q %v", tc.out, got, ok, tc.want, tc.ok)
		}
	}
}

func TestWindowsElevatedRestartScript(t *testing.T) {
	r := winRig(t, regReply(`REG_SZ    "`+winDaemon+`"`), reply{prefix: "powershell.exe|", status: exit(0)})
	r.statuses = []bool{true}
	err, elevated := r.restart()
	if err != nil || elevated != 1 {
		t.Fatalf("err %v, elevated %d", err, elevated)
	}
	ps, _ := r.runner.find("run", "powershell.exe")
	if !reflect.DeepEqual(ps.args[:4], []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-EncodedCommand"}) || !ps.cmd.WindowsHide {
		t.Fatalf("powershell args %q", ps.args)
	}
	outer := decodePS(t, ps.args[4])
	innerB64 := strings.TrimSuffix(strings.Split(outer, "'-EncodedCommand', '")[1], "'\n  )\n  exit $process.ExitCode\n} catch { exit 1 }")
	wantOuter := "$ErrorActionPreference = 'Stop'\ntry {\n  $process = Start-Process -FilePath 'powershell.exe' -Verb RunAs -WindowStyle Hidden -Wait -PassThru -ArgumentList @(\n    '-NoProfile',\n    '-ExecutionPolicy', 'Bypass',\n    '-EncodedCommand', '" + innerB64 + "'\n  )\n  exit $process.ExitCode\n} catch { exit 1 }"
	if outer != wantOuter {
		t.Fatalf("outer script:\n%s", outer)
	}
	wantInner := "$ErrorActionPreference = 'Stop'; $service = Get-Service -Name 'PangeaDaemon'; if ($service.Status -eq 'Stopped') { Start-Service -Name 'PangeaDaemon' } else { Restart-Service -Name 'PangeaDaemon' -Force }; $service.WaitForStatus('Running', [TimeSpan]::FromSeconds(15))"
	if got := decodePS(t, innerB64); got != wantInner {
		t.Fatalf("inner script:\n%s", got)
	}

	for _, tc := range []struct {
		rep  reply
		want string
	}{
		{reply{prefix: "powershell.exe|", status: exit(1)}, "Administrator approval was cancelled or the daemon service could not be restarted."},
		{reply{prefix: "powershell.exe|", err: errors.New("spawn powershell.exe ENOENT")}, "Failed to request daemon elevation: spawn powershell.exe ENOENT"},
	} {
		r := winRig(t, regReply(`REG_SZ    "`+winDaemon+`"`), tc.rep)
		err, elevated := r.restart()
		wantErr(t, err, tc.want)
		if elevated != 1 {
			t.Errorf("onElevationComplete ran %d times", elevated)
		}
	}
	// A broken install is refused before any prompt, but still reported as answered.
	r = winRig(t, reply{prefix: "reg.exe|", status: exit(1)})
	err, elevated = r.restart()
	wantErr(t, err, "PangeaDaemon service is not installed. Run the installer Repair option as administrator.")
	if _, prompted := r.runner.find("run", "powershell.exe"); prompted || elevated != 1 {
		t.Fatalf("prompted %v, elevated %d", prompted, elevated)
	}
}

func TestWindowsDevelopmentStartsTheRepoDaemonElevated(t *testing.T) {
	root := t.TempDir()
	appPath := filepath.Join(root, "repo", "apps", "desktop")
	repoDaemon := filepath.Join(root, "repo", "daemon", "bin", "PangeaDaemon.exe")
	outside := filepath.Join(root, "elsewhere")

	r := newRig(t, "windows", false, func(r *rig, d *Deps) {
		d.Host.AppPath = appPath
		d.Cwd = func() string { return outside }
	})
	r.statuses = []bool{false, true}
	// Only the trusted root's daemon is a candidate: one under a cwd outside it is ignored.
	r.exists[filepath.Join(outside, "daemon", "bin", "PangeaDaemon.exe")] = true
	wantErr(t, r.ensure(false), "daemon binary not found for this runtime")

	r.exists[repoDaemon] = true
	r.runner.replies = []reply{{prefix: "powershell.exe|", status: exit(0)}}
	r.probes = 0
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	ps, _ := r.runner.find("run", "powershell.exe")
	outer := decodePS(t, ps.args[4])
	inner := decodePS(t, strings.TrimSuffix(strings.Split(outer, "'-EncodedCommand', '")[1], "'\n  )\n  exit $process.ExitCode\n} catch { exit 1 }"))
	wantTail := "; Start-Process -FilePath '" + repoDaemon + "' -WorkingDirectory '" + filepath.Dir(repoDaemon) + "' -WindowStyle Hidden"
	if !strings.HasSuffix(inner, wantTail) || !strings.HasPrefix(inner, "$ErrorActionPreference = 'SilentlyContinue'; Remove-Item Env:PANGEA_APP_SUPPORT_DIR") {
		t.Fatalf("inner script:\n%s", inner)
	}

	// A reachable daemon is reused without a prompt.
	r2 := newRig(t, "windows", false, nil)
	r2.statuses = []bool{true}
	if err := r2.ensure(false); err != nil || len(r2.runner.calls) != 0 {
		t.Fatalf("err %v, calls %q", err, r2.runner.recorded())
	}
}

func TestStartProcessElevatedWindowsQuotesForPowerShell(t *testing.T) {
	r := winRig(t)
	if res := r.m.startProcessElevatedWindows(context.Background(), `C:\it's\d.exe`, []string{"a'b", "c"}); !res.ok {
		t.Fatal(res.message)
	}
	ps, _ := r.runner.find("run", "powershell.exe")
	outer := decodePS(t, ps.args[4])
	inner := decodePS(t, strings.TrimSuffix(strings.Split(outer, "'-EncodedCommand', '")[1], "'\n  )\n  exit $process.ExitCode\n} catch { exit 1 }"))
	want := "Start-Process -FilePath 'C:\\it''s\\d.exe' -WorkingDirectory '" + psSingleQuote(filepath.Dir(`C:\it's\d.exe`)) + "' -ArgumentList @('a''b', 'c') -WindowStyle Hidden"
	if !strings.HasSuffix(inner, want) {
		t.Fatalf("inner script:\n%s", inner)
	}
	if !strings.Contains(inner, `$stateDir = Join-Path $env:SystemDrive 'ProgramData\PangeaVPN'; if ((Test-Path -LiteralPath $stateDir) -and -not ((Get-Item -LiteralPath $stateDir -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) { takeown.exe /F $stateDir /A | Out-Null; icacls.exe $stateDir /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' | Out-Null }`) {
		t.Fatalf("inner script lost the ACL repair:\n%s", inner)
	}
}

// --- macOS ---

var (
	macDaemon = platform.JoinPath("/Applications/PangeaVPN.app/Contents/Resources", "daemon", "daemon")
	dlDaemon  = platform.JoinPath("/Users/alice/Downloads/PangeaVPN.app/Contents/Resources", "daemon", "daemon")
)

func macRig(t *testing.T, daemon string, plist bool, replies ...reply) *rig {
	r := newRig(t, "darwin", true, nil)
	r.paths.daemon, r.paths.daemonFound = daemon, true
	if plist {
		r.exists[macLaunchDaemonPlist] = true
	}
	r.runner.replies = replies
	return r
}

var signedOK = []reply{
	{prefix: "/usr/bin/codesign|--verify", status: exit(0)},
	{prefix: "/usr/bin/codesign|-dv", status: exit(0), stderr: "TeamIdentifier=ABCDE12345\n"},
}

func TestMacManagedLaunchDaemon(t *testing.T) {
	t.Run("online is left alone, after the quarantine strip", func(t *testing.T) {
		r := macRig(t, macDaemon, true)
		r.exists[filepath.Dir(macDaemon)] = true
		r.statuses = []bool{true}
		if err := r.ensure(false); err != nil {
			t.Fatal(err)
		}
		want := []string{"run /usr/bin/xattr -dr com.apple.quarantine " + filepath.Dir(macDaemon)}
		if got := r.runner.recorded(); !reflect.DeepEqual(got, want) {
			t.Fatalf("ran %q", got)
		}
	})
	t.Run("an unreadable token needs the admin's approval", func(t *testing.T) {
		r := macRig(t, macDaemon, true)
		r.m.deps.CanRead = func(string) error { return &fs.PathError{Op: "access", Err: syscall.EACCES} }
		err := r.ensure(false)
		var notReady *store.DaemonNotReadyError
		if !errors.As(err, &notReady) || err.Error() != store.TokenPermissionMessageFor("darwin") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("down: kickstart, then wait", func(t *testing.T) {
		r := macRig(t, macDaemon, true)
		r.statuses = []bool{false, false, true}
		if err := r.ensure(false); err != nil {
			t.Fatal(err)
		}
		if _, ok := r.runner.find("run", "/bin/launchctl"); !ok {
			t.Fatal("no kickstart")
		}
	})
	t.Run("a forced restart that kickstart cannot do", func(t *testing.T) {
		r := macRig(t, macDaemon, true, reply{prefix: "/bin/launchctl|kickstart", status: exit(1)})
		r.statuses = []bool{true}
		wantErr(t, r.ensure(true), "Restarting PangeaVPN's background service needs administrator approval. Use Restart service.")
	})
	t.Run("unregistered", func(t *testing.T) {
		r := macRig(t, macDaemon, true, reply{prefix: "/bin/launchctl|print", status: exit(113), stdout: "Could not find service"})
		wantErr(t, r.ensure(false), "The VPN service isn't registered with macOS. Restart it to repair; if that fails, reinstall PangeaVPN.pkg.")
	})
	t.Run("not responding", func(t *testing.T) {
		r := macRig(t, macDaemon, true, reply{prefix: "/bin/launchctl|print", status: exit(0), stdout: "state = running"})
		wantErr(t, r.ensure(false), "PangeaVPN's background service isn't responding. Use Restart service; if that fails, reinstall PangeaVPN.pkg.")
	})
	t.Run("the elevated restart re-registers it", func(t *testing.T) {
		r := macRig(t, macDaemon, true, reply{prefix: "osascript|", status: exit(0)})
		r.m.deps.Username = func() (string, error) { return "o'brien", nil }
		r.statuses = []bool{true}
		err, elevated := r.restart()
		if err != nil || elevated != 1 {
			t.Fatalf("err %v elevated %d", err, elevated)
		}
		osa, _ := r.runner.find("run", "osascript")
		want := `do shell script "/usr/sbin/dseditgroup -o edit -a 'o'\\''brien' -t user pangeavpn >/dev/null 2>&1 || true; /usr/bin/dsmemberutil flushcache >/dev/null 2>&1 || true; /bin/launchctl print system/com.pangea.pangeavpn.daemon >/dev/null 2>&1 || { /bin/launchctl enable system/com.pangea.pangeavpn.daemon; /bin/launchctl bootstrap system /Library/LaunchDaemons/com.pangea.pangeavpn.daemon.plist; }; /bin/launchctl kickstart -k system/com.pangea.pangeavpn.daemon" with administrator privileges`
		if !reflect.DeepEqual(osa.args, []string{"-e", want}) {
			t.Fatalf("osascript %q", osa.args)
		}
	})
	for _, tc := range []struct {
		rep  reply
		want string
	}{
		{reply{prefix: "osascript|", status: exit(1), stderr: "nope"}, "Daemon service restart failed: nope"},
		{reply{prefix: "osascript|", status: exit(1)}, "Daemon service restart was cancelled or failed."},
		{reply{prefix: "osascript|", err: errors.New("spawn osascript ENOENT")}, "Failed to request daemon elevation: spawn osascript ENOENT"},
	} {
		r := macRig(t, macDaemon, true, tc.rep)
		err, elevated := r.restart()
		wantErr(t, err, tc.want)
		if elevated != 1 {
			t.Errorf("elevated %d", elevated)
		}
	}
	r := macRig(t, macDaemon, true)
	r.m.deps.Username = func() (string, error) { return "", errors.New("no passwd entry") }
	err, elevated := r.restart()
	wantErr(t, err, "no passwd entry")
	if elevated != 0 {
		t.Error("onElevationComplete ran though no prompt was shown")
	}
}

func TestMacElevatedStartScript(t *testing.T) {
	r := macRig(t, dlDaemon, false, append(signedOK, reply{prefix: "osascript|", status: exit(0)})...)
	r.env["USER"] = " bob's "
	r.env["HOME"] = `/Users/b"o b`
	r.statuses = []bool{false, false, true}
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	if r.paths.ensureCalls != 1 {
		t.Errorf("runtime files ensured %d times", r.paths.ensureCalls)
	}
	osa, _ := r.runner.find("run", "osascript")
	resources := platform.ResolvePath(filepath.Dir(dlDaemon), "..")
	shell := "set -e; RESOURCES_DIR=" + shSingleQuoteMac(resources) +
		`; /usr/bin/xattr -dr com.apple.quarantine "$RESOURCES_DIR/daemon" "$RESOURCES_DIR/bin" >/dev/null 2>&1 || true; APP_SUPPORT_DIR='/Library/Application Support/PangeaVPN'; CONFIG_PATH=` +
		shSingleQuoteMac(platform.JoinPath("/Library/Application Support/PangeaVPN", "config.json")) +
		`; TARGET_USER='bob'"'"'s'; TARGET_HOME='/Users/b"o b'; LOG_PATH="$APP_SUPPORT_DIR/daemon-elevated.log"; /bin/mkdir -p "$APP_SUPPORT_DIR"; /bin/rm -f "$LOG_PATH"; /usr/bin/touch "$LOG_PATH" && /bin/chmod 600 "$LOG_PATH" >/dev/null 2>&1 || true; if [ ! -s "$CONFIG_PATH" ]; then /usr/bin/printf '{\n  "profiles": []\n}\n' > "$CONFIG_PATH"; fi; /usr/sbin/chown root "$APP_SUPPORT_DIR" "$CONFIG_PATH" >/dev/null 2>&1 || true; /bin/chmod 755 "$APP_SUPPORT_DIR" >/dev/null 2>&1 || true; /bin/chmod 600 "$CONFIG_PATH" >/dev/null 2>&1 || true; /usr/sbin/dseditgroup -o edit -a 'alice' -t user pangeavpn >/dev/null 2>&1 || true; /usr/bin/dsmemberutil flushcache >/dev/null 2>&1 || true; for daemon_pid in $(/usr/sbin/lsof -tiTCP:8787 -sTCP:LISTEN 2>/dev/null); do /bin/kill -TERM "$daemon_pid" >/dev/null 2>&1 || true; done; /bin/sleep 0.2; /usr/bin/nohup /usr/bin/env HOME="$TARGET_HOME" USER="$TARGET_USER" LOGNAME="$TARGET_USER" PANGEA_APP_SUPPORT_DIR="$APP_SUPPORT_DIR" ` +
		shSingleQuoteMac(dlDaemon) + ` >"$LOG_PATH" 2>&1 &`
	want := []string{"-e", "do shell script " + appleScriptString(shell) + " with administrator privileges"}
	if !reflect.DeepEqual(osa.args, want) {
		t.Fatalf("osascript args:\n%q\nwant\n%q", osa.args, want)
	}
	if !strings.Contains(osa.args[1], `\"$RESOURCES_DIR/daemon\"`) || !strings.Contains(osa.args[1], `printf '{\\n`) {
		t.Fatalf("AppleScript escaping lost: %s", osa.args[1])
	}
}

func TestMacUnelevatedFallbackAndBackoff(t *testing.T) {
	// Outside /Applications the unelevated fallback is allowed.
	r := macRig(t, dlDaemon, false, append(signedOK, reply{prefix: "osascript|", status: exit(1), stderr: "User canceled. (-128)"})...)
	r.statuses = []bool{false, true}
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	start, ok := r.runner.find("start", dlDaemon)
	if !ok {
		t.Fatalf("no fallback child: %q", r.runner.recorded())
	}
	env := map[string]string{}
	for _, kv := range start.cmd.Env {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v // later entries win, as os/exec applies them
	}
	if env["HOME"] != "/Users/alice" || env["USER"] != "alice" || env["LOGNAME"] != "alice" || env["PANGEA_APP_SUPPORT_DIR"] != r.paths.appSupport || env["PATH"] != "/usr/bin" {
		t.Fatalf("child env %v", env)
	}
	if !start.cmd.WindowsHide || start.cmd.Log == nil {
		t.Fatalf("child stdio %+v", start.cmd)
	}
	if len(r.warnings) != 1 || r.warnings[0] != "daemon elevation failed (Daemon elevation failed: User canceled. (-128)); starting non-root daemon fallback" {
		t.Fatalf("warnings %q", r.warnings)
	}
	// Within the back-off: no second prompt, straight to the fallback.
	r.statuses = []bool{false, true}
	r.probes = 0
	r.now += 9999
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	prompts := 0
	for _, c := range r.runner.recorded() {
		if strings.HasPrefix(c, "run osascript") {
			prompts++
		}
	}
	if prompts != 1 || !strings.HasPrefix(r.warnings[1], "skipping repeated admin prompt") {
		t.Fatalf("prompts %d, warnings %q", prompts, r.warnings)
	}
	// The second child replaced the first, which was killed.
	if got := r.runner.recorded(); !strings.HasPrefix(got[len(got)-2], "kill ") || !strings.HasPrefix(got[len(got)-1], "start ") {
		t.Fatalf("calls %q", got)
	}
}

func TestMacWithoutFallbackTheBackoffRefusesARetry(t *testing.T) {
	// An installed app whose LaunchDaemon plist is gone: elevate or nothing.
	r := macRig(t, macDaemon, false, append(signedOK, reply{prefix: "osascript|", status: exit(1), stderr: "denied"})...)
	wantErr(t, r.ensure(false), "Daemon elevation failed: denied")
	r.now += 9999
	wantErr(t, r.ensure(false), "Previous daemon elevation failed. Wait a few seconds and retry.")
	r.now += 1
	wantErr(t, r.ensure(false), "Daemon elevation failed: denied")
}

func TestMacVerificationRefusesAnUntrustedBinary(t *testing.T) {
	cases := []struct {
		name    string
		lstat   func(string) (fs.FileInfo, error)
		replies []reply
		want    string
	}{
		{"missing", func(string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }, nil, "Daemon binary could not be inspected. Reinstall PangeaVPN."},
		{"symlink", func(string) (fs.FileInfo, error) { return fileInfo{mode: fs.ModeSymlink | 0o755}, nil }, nil, "Daemon binary location is not secure. Reinstall PangeaVPN."},
		{"group-writable", func(string) (fs.FileInfo, error) { return fileInfo{mode: 0o775}, nil }, nil, "Daemon binary location is not secure. Reinstall PangeaVPN."},
		{"world-writable", func(string) (fs.FileInfo, error) { return fileInfo{mode: 0o757}, nil }, nil, "Daemon binary location is not secure. Reinstall PangeaVPN."},
		{"bad signature", nil, []reply{{prefix: "/usr/bin/codesign|--verify", status: exit(1)}}, "Daemon binary failed code signature verification. Reinstall PangeaVPN."},
		{"codesign killed", nil, []reply{{prefix: "/usr/bin/codesign|--verify"}}, "Daemon binary failed code signature verification. Reinstall PangeaVPN."},
		{"no team", nil, []reply{{prefix: "/usr/bin/codesign|--verify", status: exit(0)}, {prefix: "/usr/bin/codesign|-dv", status: exit(0), stderr: "adhoc"}}, "Daemon binary signing identity does not match the app. Reinstall PangeaVPN."},
		{"other team", nil, []reply{
			{prefix: "/usr/bin/codesign|--verify", status: exit(0)},
			{prefix: "/usr/bin/codesign|-dv|--verbose=4|/Applications/PangeaVPN.app/Contents/MacOS", status: exit(0), stderr: "TeamIdentifier=OTHER"},
			{prefix: "/usr/bin/codesign|-dv", status: exit(0), stderr: "TeamIdentifier=ABCDE12345"},
		}, "Daemon binary signing identity does not match the app. Reinstall PangeaVPN."},
	}
	for _, tc := range cases {
		r := macRig(t, macDaemon, false, tc.replies...)
		if tc.lstat != nil {
			r.m.deps.Lstat = tc.lstat
		}
		wantErr(t, r.ensure(false), tc.want)
		if _, prompted := r.runner.find("run", "osascript"); prompted {
			t.Errorf("%s: prompted for an untrusted binary", tc.name)
		}
	}
}

func TestMacRootStartsTheDaemonDirectly(t *testing.T) {
	r := macRig(t, dlDaemon, false)
	r.m.deps.Getuid = func() int { return 0 }
	r.statuses = []bool{false, true}
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.runner.find("start", dlDaemon); !ok {
		t.Fatalf("calls %q", r.runner.recorded())
	}
}

func TestMacRuntimeFilesNotReadyIsNotAFailure(t *testing.T) {
	r := macRig(t, dlDaemon, false)
	r.paths.ensureErr = &store.DaemonNotReadyError{Message: "starting"}
	r.statuses = []bool{true}
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	r.paths.ensureErr = errors.New("config is corrupt")
	wantErr(t, r.ensure(false), "config is corrupt")
}

func TestMacUserContext(t *testing.T) {
	cases := []struct {
		env        map[string]string
		username   func() (string, error)
		user, home string
		err        bool
	}{
		{map[string]string{}, func() (string, error) { return "alice", nil }, "alice", "/Users/alice", false},
		{map[string]string{"USER": "", "HOME": "  "}, nil, "root", "/Users/alice", false},
		{map[string]string{"USER": " bob ", "HOME": " /h "}, nil, "bob", "/h", false},
		{map[string]string{}, func() (string, error) { return "", errors.New("no passwd entry") }, "", "", true},
		{map[string]string{"USER": "carol"}, func() (string, error) { return "", errors.New("never asked") }, "carol", "/Users/alice", false},
	}
	for _, tc := range cases {
		r := macRig(t, dlDaemon, false)
		r.env = tc.env
		if tc.username != nil {
			r.m.deps.Username = tc.username
		}
		ctx, err := r.m.resolveMacUserContext(dlDaemon)
		if (err != nil) != tc.err || ctx.user != tc.user || ctx.home != tc.home {
			t.Errorf("%v: got %+v %v", tc.env, ctx, err)
		}
	}
}

func TestOnlyAnInstalledAppUsesTheManagedLaunchDaemon(t *testing.T) {
	r := macRig(t, macDaemon, true)
	for path, want := range map[string]bool{
		macDaemon: true,
		dlDaemon:  false,
		platform.JoinPath("/Applications/PangeaVPN.app/Contents/Resources", "daemon", "other"):         false,
		platform.JoinPath("/Applications", "..", "Users", "Contents", "Resources", "daemon", "daemon"): false,
	} {
		if got := r.m.shouldUseManagedMacLaunchDaemon(path); got != want {
			t.Errorf("%s: %v", path, got)
		}
	}
	dev := newRig(t, "darwin", false, nil)
	if dev.m.shouldUseManagedMacLaunchDaemon(macDaemon) || dev.m.shouldUseUnelevatedMacFallback(dlDaemon) {
		t.Error("a development build uses the managed daemon or its fallback")
	}
}

// --- Linux ---

func TestLinuxManagedService(t *testing.T) {
	r := newRig(t, "linux", true, nil)
	r.paths.managedLinux = true
	r.statuses = []bool{true}
	if err := r.ensure(false); err != nil || len(r.runner.calls) != 0 {
		t.Fatalf("err %v calls %q", err, r.runner.recorded())
	}
	r.statuses = []bool{false}
	wantErr(t, r.ensure(false), "PangeaVPN service is installed but not reachable. If you were just added to the pangeavpn group, log out and back in, then try again, or use Restart daemon.")
	if r.probes != 1+1+40 {
		t.Errorf("%d probes", r.probes)
	}

	for _, tc := range []struct {
		rep  reply
		want string
	}{
		{reply{prefix: "systemctl|", status: exit(0)}, ""},
		{reply{prefix: "systemctl|", status: exit(1), stderr: "Access denied\n"}, "Daemon service restart failed: Access denied"},
		{reply{prefix: "systemctl|", status: exit(1)}, "Daemon service restart was cancelled or failed."},
		{reply{prefix: "systemctl|", err: errors.New("spawn systemctl ENOENT")}, "Failed to request daemon elevation: spawn systemctl ENOENT"},
	} {
		r := newRig(t, "linux", true, nil)
		r.paths.managedLinux = true
		r.runner.replies = []reply{tc.rep}
		r.statuses = []bool{true}
		err, elevated := r.restart()
		if tc.want == "" {
			if err != nil {
				t.Fatal(err)
			}
		} else {
			wantErr(t, err, tc.want)
		}
		if got := r.runner.recorded(); !reflect.DeepEqual(got, []string{"run systemctl restart pangea-daemon"}) || elevated != 1 || r.paths.ensureCalls != 1 {
			t.Errorf("calls %q elevated %d ensures %d", got, elevated, r.paths.ensureCalls)
		}
	}

	r = newRig(t, "linux", true, nil)
	wantErr(t, func() error { err, _ := r.restart(); return err }(), "PangeaVPN's system service isn't installed. Install it with scripts/install-linux.sh, then reopen PangeaVPN.")
	r.paths.ensureErr = errors.New("disk full")
	wantErr(t, func() error { err, _ := r.restart(); return err }(), "disk full")
}

func TestLinuxUnmanagedRunsTheBundledDaemonAsAChild(t *testing.T) {
	r := newRig(t, "linux", true, nil)
	wantErr(t, r.ensure(false), "daemon binary not found for this runtime")

	r.paths.daemon, r.paths.daemonFound = "/opt/PangeaVPN/resources/daemon/daemon", true
	r.statuses = []bool{false, false, true}
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	start, ok := r.runner.find("start", r.paths.daemon)
	if !ok || start.cmd.Env != nil || len(start.args) != 0 || start.cmd.Log == nil {
		t.Fatalf("start %+v", start)
	}
	log, err := os.ReadFile(filepath.Join(r.paths.appSupport, "daemon.log"))
	if err != nil || string(log) != "\n--- daemon spawn 2027-01-15T08:00:00.000Z (pid parent 4242) ---\n" {
		t.Fatalf("daemon.log = %q, %v", log, err)
	}

	// The child is trusted while it runs, even if the API is down...
	r.statuses = []bool{false}
	r.probes = 0
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	// ...killed and replaced on a forced restart...
	r.statuses = []bool{false, true}
	r.probes = 0
	if err := r.ensure(true); err != nil {
		t.Fatal(err)
	}
	got := r.runner.recorded()
	if len(got) != 3 || !strings.HasPrefix(got[1], "kill ") || !strings.HasPrefix(got[2], "start ") {
		t.Fatalf("calls %q", got)
	}
	// ...and forgotten once it exits. The first child's late exit changes nothing.
	r.runner.exitChild(0, ExitInfo{Signal: "SIGTERM"})
	if r.m.child == nil {
		t.Fatal("an old child's exit forgot the new one")
	}
	code := 1
	r.runner.exitChild(1, ExitInfo{Code: &code})
	if r.m.child != nil {
		t.Fatal("exited child still trusted")
	}
	wantWarn := []string{"[daemon linux] exited code=null signal=SIGTERM", "[daemon linux] exited code=1 signal=null"}
	if !reflect.DeepEqual(r.warnings, wantWarn) {
		t.Fatalf("warnings %q", r.warnings)
	}
}

func TestStopKillsAndForgetsTheChild(t *testing.T) {
	r := newRig(t, "linux", true, nil)
	r.paths.daemon, r.paths.daemonFound = "/d", true
	r.statuses = []bool{false, true}
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	r.m.Stop()
	r.m.Stop()
	if got := r.runner.recorded(); !reflect.DeepEqual(got, []string{"start /d ", "kill /d "}) {
		t.Fatalf("calls %q", got)
	}
	// Its exit after Stop is from an old generation.
	r.runner.exitChild(0, ExitInfo{})
}

func TestASpawnErrorLeavesADeadChildTrusted(t *testing.T) {
	r := newRig(t, "linux", true, nil)
	r.paths.daemon, r.paths.daemonFound = "/d", true
	r.runner.startErr = errors.New("spawn /d EACCES")
	r.statuses = []bool{false}
	wantErr(t, r.ensure(false), "daemon did not become reachable")
	if r.warnings[0] != "[daemon linux] spawn error spawn /d EACCES" {
		t.Fatalf("warnings %q", r.warnings)
	}
	// As in Node, no exit follows a spawn error, so the dead child still counts.
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
}

func TestAnUnwritableLogFallsBackToIgnore(t *testing.T) {
	r := newRig(t, "linux", true, nil)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	r.paths.appSupport = filepath.Join(file, "sub")
	r.paths.daemon, r.paths.daemonFound = "/d", true
	r.statuses = []bool{false, true}
	if err := r.ensure(false); err != nil {
		t.Fatal(err)
	}
	start, _ := r.runner.find("start", "/d")
	if start.cmd.Log != nil || !strings.HasPrefix(r.warnings[0], "could not open daemon log; falling back to stdio:ignore") {
		t.Fatalf("log %v warnings %q", start.cmd.Log, r.warnings)
	}
}

func TestDevelopmentBuildsOffWindowsOnlyReuse(t *testing.T) {
	for _, goos := range []string{"darwin", "linux"} {
		r := newRig(t, goos, false, nil)
		if err := r.ensure(false); err != nil || len(r.runner.calls) != 0 {
			t.Fatalf("%s: err %v calls %q", goos, err, r.runner.recorded())
		}
		err, elevated := r.restart()
		if err != nil || elevated != 0 {
			t.Fatalf("%s restart: %v %d", goos, err, elevated)
		}
	}
}

// --- shared ---

func TestConcurrentEnsuresShareOneRun(t *testing.T) {
	r := newRig(t, "linux", true, nil)
	r.paths.managedLinux = true
	gate := make(chan struct{})
	var probes int
	var mu sync.Mutex
	r.m.deps.Status = func(context.Context) error {
		<-gate
		mu.Lock()
		probes++
		mu.Unlock()
		return nil
	}
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		wg.Add(1)
		go func() { defer wg.Done(); errs[i] = r.ensure(false) }()
	}
	// Let the goroutines join the first run before it finishes.
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	if probes != 1 {
		t.Fatalf("%d runs for 3 concurrent calls", probes)
	}
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestAForcedEnsureDoesNotSettleForAnUnforcedRun(t *testing.T) {
	r := newRig(t, "linux", true, nil)
	r.paths.managedLinux = true
	gate := make(chan struct{})
	var probes int
	var mu sync.Mutex
	r.m.deps.Status = func(context.Context) error {
		mu.Lock()
		probes++
		first := probes == 1
		mu.Unlock()
		if first {
			<-gate
		}
		return nil
	}
	done := make(chan error)
	go func() { done <- r.ensure(false) }()
	for {
		mu.Lock()
		started := probes == 1
		mu.Unlock()
		if started {
			break
		}
		time.Sleep(time.Millisecond)
	}
	forced := make(chan error)
	go func() { forced <- r.ensure(true) }()
	time.Sleep(20 * time.Millisecond)
	close(gate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-forced; err != nil {
		t.Fatal(err)
	}
	// unforced: 1 probe; forced (own run): 1 probe + 1 wait probe
	if probes != 3 {
		t.Fatalf("%d probes", probes)
	}
}

func TestACallerGivingUpDoesNotCancelTheSharedRun(t *testing.T) {
	r := newRig(t, "linux", true, nil)
	r.paths.managedLinux = true
	gate := make(chan struct{})
	r.m.deps.Status = func(context.Context) error { <-gate; return nil }
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error)
	go func() { errc <- r.m.EnsureRunning(ctx, EnsureOptions{}) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	second := make(chan error)
	go func() { second <- r.ensure(false) }()
	time.Sleep(20 * time.Millisecond)
	close(gate)
	if err := <-second; err != nil {
		t.Fatal(err)
	}
}

func TestDaemonTokenUnreadableIsOnlyAPermissionError(t *testing.T) {
	r := newRig(t, "darwin", true, nil)
	var asked string
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{&fs.PathError{Err: fs.ErrNotExist}, false},
		{&fs.PathError{Err: syscall.EACCES}, true},
		{&fs.PathError{Err: syscall.EPERM}, true},
	} {
		r.m.deps.CanRead = func(p string) error { asked = p; return tc.err }
		if got := r.m.DaemonTokenUnreadable(); got != tc.want {
			t.Errorf("%v: %v", tc.err, got)
		}
	}
	if asked != "/token" {
		t.Errorf("checked %q", asked)
	}
}

func TestAPackagedBuildOnAnotherOSTakesTheWindowsDevPath(t *testing.T) {
	// process.platform outside win32/darwin/linux: packaged, but nothing
	// returns early, so the TS fell through to the elevated Windows start.
	r := newRig(t, "freebsd", true, nil)
	wantErr(t, r.ensure(false), "daemon binary not found for this runtime")
}
