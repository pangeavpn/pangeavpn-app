package diag

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestMain doubles as the child process runSnapshot starts in these tests.
func TestMain(m *testing.M) {
	if mode := os.Getenv("HOSTSNAPSHOT_CHILD"); mode != "" {
		switch mode {
		case "partial":
			fmt.Print("  ## os\nversion 1\n\n")
			fmt.Fprint(os.Stderr, "grep: no match")
			os.Exit(1)
		case "silent-fail":
			fmt.Fprint(os.Stderr, "boom\n")
			os.Exit(2)
		case "empty":
			fmt.Fprint(os.Stderr, "  warning \n")
		case "nothing":
		case "flood":
			fmt.Print(strings.Repeat("x", hostSnapshotMaxBytes+10))
			os.Exit(0)
		case "errflood":
			fmt.Fprint(os.Stderr, strings.Repeat("y", hostSnapshotMaxBytes+10))
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runChild(t *testing.T, mode string) (string, error) {
	t.Setenv("HOSTSNAPSHOT_CHILD", mode)
	return runSnapshot(context.Background(), os.Args[0], []string{"-test.run=^$"}, true)
}

func TestRunSnapshotTrustsStdout(t *testing.T) {
	cases := []struct{ mode, want string }{
		// Exit 1, but the sections printed: stdout wins, trimmed.
		{"partial", "## os\nversion 1"},
		{"empty", "<empty>\nwarning"},
		{"nothing", "<empty>"},
	}
	for _, c := range cases {
		got, err := runChild(t, c.mode)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.mode, got, err, c.want)
		}
	}
}

func TestRunSnapshotFailsOnlyWithoutOutput(t *testing.T) {
	_, err := runChild(t, "silent-fail")
	if err == nil || !strings.HasPrefix(err.Error(), "Command failed: "+os.Args[0]+" -test.run=^$\n") || !strings.HasSuffix(err.Error(), "boom\n") {
		t.Fatalf("got %v", err)
	}
}

func TestRunSnapshotMaxBuffer(t *testing.T) {
	// Overflow kills the child; what fit is still reported, as execFile's
	// callback receives it with the error.
	got, err := runChild(t, "flood")
	if err != nil || len(got) != hostSnapshotMaxBytes {
		t.Fatalf("got %d bytes, %v", len(got), err)
	}
	// With no stdout the overflow is the failure, named for its stream.
	_, err = runChild(t, "errflood")
	var mb *MaxBufferError
	if !errors.As(err, &mb) || err.Error() != "stderr maxBuffer length exceeded" {
		t.Fatalf("got %v", err)
	}
}

func TestRunSnapshotSpawnFailure(t *testing.T) {
	_, err := runSnapshot(context.Background(), "/definitely/not/here", nil, false)
	if err == nil || err.Error() != "spawn /definitely/not/here ENOENT" {
		t.Fatalf("got %v", err)
	}
}

func TestEncodedCommand(t *testing.T) {
	// Buffer.from("'## é'", "utf16le").toString("base64")
	if got := encodedCommand("'## é'"); got != "JwAjACMAIADpACcA" {
		t.Fatalf("got %q", got)
	}
}

func TestDarwinSoftwarePattern(t *testing.T) {
	re := regexp.MustCompile("(?i)" + DarwinSoftwarePattern)
	for _, s := range []string{"/Applications/Zscaler/Zscaler.app/Contents/MacOS/Zscaler", "com.cisco.anyconnect.gui", "WireGuardNetworkExtension"} {
		if !re.MatchString(s) {
			t.Errorf("should match %q", s)
		}
	}
	for _, s := range []string{"/usr/sbin/cfprefsd", "Finder", "node"} {
		if re.MatchString(s) {
			t.Errorf("should not match %q", s)
		}
	}
	if !strings.Contains(darwinScript, "grep -Ei '"+DarwinSoftwarePattern+"'") || !strings.Contains(windowsScript, "-match '"+softwarePattern+"'") {
		t.Fatal("scripts lost their patterns")
	}
}

func TestDarwinSnapshotJoinsProbes(t *testing.T) {
	probe := func(s string, err error) func(context.Context) (string, error) {
		return func(context.Context) (string, error) { return s, err }
	}
	// On this host /bin/sh may be absent; only the joining is under test, so
	// a failing probe must fail the whole snapshot (Promise.all).
	boom := errors.New("probe failed")
	if _, err := CollectDarwinHostSnapshot(context.Background(), []func(context.Context) (string, error){probe("", boom)}); err == nil {
		t.Fatal("a failed probe must fail the snapshot")
	}
}

// The macOS script runs here against stand-ins for the tools it reads, with
// made-up values in the shapes they print.
func TestDarwinScriptLeavesOutIdentifiers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs /bin/sh")
	}
	dir := t.TempDir()
	for name, out := range map[string]string{
		"ifconfig": "en0: flags=8863<UP> mtu 1500\n\tether 3c:22:fb:0a:9b:01\n\tinet 192.168.1.4 netmask 0xffffff00",
		"netstat":  "Destination Gateway Flags Netif Expire\ndefault 0:1b:2:3c:4:5 UGScg en0\n203.0.113 link#14 UCS en0",
		"scutil": "nameserver[0] : 192.168.1.1\n  search domain[0] : corp.example\n  domain : campus.example\n" +
			"  HTTPEnable : 1\n  HTTPPort : 8080\n  HTTPProxy : proxy.corp.example\n  ProxyAutoConfigURLString : http://pac.corp.example/p",
		"curl": "", "dig": "", "ps": "", "security": "", "sw_vers": "", "route": "", "networksetup": "",
	} {
		script := "#!/bin/sh\ncat <<'END'\n" + out + "\nEND\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, err := runSnapshot(context.Background(), "/bin/sh", []string{"-c", darwinScript}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"3c:22:fb", "0:1b:2", "link#14", "corp.example", "campus.example"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q survived:\n%s", gone, out)
		}
	}
	for _, kept := range []string{"inet 192.168.1.4", "default UGScg en0", "203.0.113/24 UCS en0", "search domains: 1", "HTTPPort : 8080"} {
		if !strings.Contains(out, kept) {
			t.Errorf("lost %q:\n%s", kept, out)
		}
	}
}
