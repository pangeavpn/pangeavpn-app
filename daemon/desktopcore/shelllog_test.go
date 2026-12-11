package desktopcore

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
)

func TestTheShellLogStaysWithinItsCap(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", "logs")
	path := filepath.Join(dir, diag.ShellLogName)
	log := &cappedLog{path: path, max: 100}
	line := []byte(strings.Repeat("x", 39) + "\n")
	for i := 0; i < 5; i++ {
		if n, err := log.Write(line); n != len(line) || err != nil {
			t.Fatalf("write %d: %d %v", i, n, err)
		}
	}
	// Two lines fit; the third would pass the cap, so the file moves on.
	now, _ := os.ReadFile(path)
	before, _ := os.ReadFile(path + ".1")
	if !bytes.Equal(now, line) || !bytes.Equal(before, bytes.Repeat(line, 2)) {
		t.Errorf("after five lines: %d bytes now, %d kept", len(now), len(before))
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("only the log and the one before it are kept: %v", entries)
	}

	// A log that cannot be written is not the caller's problem.
	blocked := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	stuck := &cappedLog{path: filepath.Join(blocked, "logs", "ui.log"), max: 100}
	if n, err := stuck.Write(line); n != len(line) || err != nil {
		t.Errorf("a failed write must still report success: %d %v", n, err)
	}
}

func TestAReportCarriesTheShellLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, diag.ShellLogName)
	if err := os.WriteFile(path, []byte("app: starting\napp: unhandled System.NullReferenceException at 203.0.113.9\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	section := func(s diag.Sources) (string, bool) {
		payload, err := diag.CollectDiagnostics(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		for _, sec := range payload.Sections {
			if sec.Name == diag.ShellLogName {
				return sec.Text, true
			}
		}
		return "", false
	}
	text, ok := section(diag.Sources{ShellLogPath: path})
	if !ok || !strings.Contains(text, "NullReferenceException") || strings.Contains(text, "203.0.113.9") {
		t.Errorf("the shell log, redacted, should be in the report: %q", text)
	}
	if text, ok := section(diag.Sources{ShellLogPath: filepath.Join(dir, "missing.log")}); !ok || !strings.HasPrefix(text, "<ui.log ") {
		t.Errorf("a missing shell log still leaves a section that says so: %q", text)
	}
	if _, ok := section(diag.Sources{}); ok {
		t.Errorf("an unasked ui.log section")
	}
}
