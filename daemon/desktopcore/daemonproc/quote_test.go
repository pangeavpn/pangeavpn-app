package daemonproc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestQuotingHelpers(t *testing.T) {
	if got := psSingleQuote(`it's 'x'`); got != `it''s ''x''` {
		t.Errorf("psSingleQuote: %s", got)
	}
	if got := shSingleQuoteMac(`a'b`); got != `'a'"'"'b'` {
		t.Errorf("shSingleQuoteMac: %s", got)
	}
	if got := appleScriptString(`a\b"c`); got != `"a\\b\"c"` {
		t.Errorf("appleScriptString: %s", got)
	}
	// UTF-16LE, so a non-BMP rune is a surrogate pair: "a😀" is 61 00 3D D8 00 DE.
	if got := psEncodedCommand("a\U0001F600"); got != "YQA92ADe" {
		t.Errorf("psEncodedCommand: %s", got)
	}
	code := 0
	if got := combineOutput(Result{Status: &code, Stdout: []byte(" out\xff "), Stderr: []byte("\n err \n")}); got != "out� \n\n err" {
		t.Errorf("combineOutput: %q", got)
	}
}

func TestMacLaunchDaemonCommands(t *testing.T) {
	got := MacLaunchDaemonRestartCommand("com.pangea.pangeavpn.daemon", "/Library/LaunchDaemons/com.pangea.pangeavpn.daemon.plist")
	want := "/bin/launchctl print system/com.pangea.pangeavpn.daemon >/dev/null 2>&1 || " +
		"{ /bin/launchctl enable system/com.pangea.pangeavpn.daemon; " +
		"/bin/launchctl bootstrap system /Library/LaunchDaemons/com.pangea.pangeavpn.daemon.plist; }; " +
		"/bin/launchctl kickstart -k system/com.pangea.pangeavpn.daemon"
	if got != want {
		t.Errorf("restart command:\n%s", got)
	}
	got = MacAccessGroupJoinCommand("o'brien")
	want = `/usr/sbin/dseditgroup -o edit -a 'o'\''brien' -t user pangeavpn >/dev/null 2>&1 || true; /usr/bin/dsmemberutil flushcache >/dev/null 2>&1 || true`
	if got != want {
		t.Errorf("join command:\n%s", got)
	}
}

// The real ExecRunner, against this test binary re-run as a helper process.

func TestMain(m *testing.M) {
	switch os.Getenv("DAEMONPROC_HELPER") {
	case "":
		os.Exit(m.Run())
	case "echo":
		os.Stdout.WriteString("to stdout")
		os.Stderr.WriteString("to stderr")
		os.Exit(3)
	case "env":
		os.Stdout.WriteString(os.Getenv("PANGEA_X"))
	case "sleep":
		time.Sleep(time.Minute)
	}
	os.Exit(0)
}

func helper(t *testing.T, mode string) Command {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return Command{Name: exe, Args: []string{"-test.run=^$"}, WindowsHide: true, Env: append(os.Environ(), "DAEMONPROC_HELPER="+mode)}
}

func TestExecRunnerRun(t *testing.T) {
	res := ExecRunner{}.Run(context.Background(), helper(t, "echo"))
	if res.Err != nil || res.Status == nil || *res.Status != 3 || string(res.Stdout) != "to stdout" || string(res.Stderr) != "to stderr" {
		t.Fatalf("%+v", res)
	}
	cmd := helper(t, "env")
	cmd.Env = append(cmd.Env, "PANGEA_X=y")
	if res := (ExecRunner{}).Run(context.Background(), cmd); string(res.Stdout) != "y" || *res.Status != 0 {
		t.Fatalf("%+v", res)
	}
	res = ExecRunner{}.Run(context.Background(), Command{Name: "pangea-no-such-program"})
	if res.Status != nil || res.Err == nil || res.Err.Error() != "spawn pangea-no-such-program ENOENT" {
		t.Fatalf("%+v", res)
	}
}

func TestExecRunnerStartAndKill(t *testing.T) {
	log, err := os.Create(filepath.Join(t.TempDir(), "daemon.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	exited := make(chan ExitInfo, 1)
	cmd := helper(t, "sleep")
	cmd.Log = log
	child := ExecRunner{}.Start(cmd, func(info ExitInfo) { exited <- info }, func(err error) { t.Error(err) })
	child.Kill()
	select {
	case info := <-exited:
		if runtime.GOOS == "windows" {
			if info.Code == nil || info.Signal != "" {
				t.Fatalf("%+v", info)
			}
		} else if info.Code != nil || info.Signal != "SIGTERM" {
			t.Fatalf("code %v signal %q", info.Code, info.Signal)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no exit after kill")
	}
	child.Kill() // an exited child ignores it

	var spawnErr error
	missing := ExecRunner{}.Start(Command{Name: filepath.Join(t.TempDir(), "missing")}, func(ExitInfo) { t.Error("exit after a spawn error") }, func(err error) { spawnErr = err })
	missing.Kill()
	if spawnErr == nil || !strings.HasPrefix(spawnErr.Error(), "spawn ") || !strings.HasSuffix(spawnErr.Error(), " ENOENT") {
		t.Fatalf("spawn error %v", spawnErr)
	}
	if errors.Is(spawnErr, os.ErrNotExist) {
		t.Fatal("spawn error kept the Go error chain")
	}
}
