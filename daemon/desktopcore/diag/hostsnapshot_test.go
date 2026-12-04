package diag

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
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
