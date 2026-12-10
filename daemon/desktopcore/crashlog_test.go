package desktopcore

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
)

// The process this test starts panics on a goroutine nothing recovers, as a
// bug anywhere in the core would. What the runtime printed must be in the
// file, and the next run must find it, move it aside and say when.
func TestACrashOfTheCoreIsWrittenBesideTheLog(t *testing.T) {
	if dir := os.Getenv("PANGEA_TEST_CRASH_DIR"); dir != "" {
		if _, err := setCrashOutput(dir); err != nil {
			os.Exit(3)
		}
		done := make(chan struct{})
		go func() { panic("the core fell over") }()
		<-done
		return
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestACrashOfTheCoreIsWrittenBesideTheLog$")
	cmd.Env = append(os.Environ(), "PANGEA_TEST_CRASH_DIR="+dir)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("the child was meant to crash:\n%s", out)
	}
	path := filepath.Join(dir, diag.CoreCrashLogName)
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("no crash file: %v\nchild output:\n%s", err, out)
	}
	for _, want := range []string{"panic: the core fell over", "goroutine ", "crashlog_test.go"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the crash file lacks %q:\n%s", want, text)
		}
	}

	// The next run: the crash is moved to .1, its time comes back, and the
	// run's own file starts empty.
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) })
	written, _ := os.Stat(path)
	lastCrash, err := setCrashOutput(dir)
	if err != nil {
		t.Fatal(err)
	}
	if lastCrash.IsZero() || !lastCrash.Equal(written.ModTime()) {
		t.Errorf("last crash %v, want the file's time %v", lastCrash, written.ModTime())
	}
	previous, err := os.ReadFile(path + ".1")
	if err != nil || string(previous) != string(text) {
		t.Errorf("the last run's crash was not kept: %v", err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != 0 {
		t.Errorf("this run's file should exist and be empty: %v %v", info, err)
	}

	// A run after one that did not crash keeps the older crash where it is.
	lastCrash, err = setCrashOutput(dir)
	if err != nil || !lastCrash.IsZero() {
		t.Errorf("no crash last run: %v %v", lastCrash, err)
	}
	if again, _ := os.ReadFile(path + ".1"); string(again) != string(text) {
		t.Errorf("the kept crash changed")
	}

	// The report carries it, with when.
	payload, err := diag.CollectDiagnostics(t.Context(), diag.Sources{LogDir: dir, CoreCrashLogs: true})
	if err != nil {
		t.Fatal(err)
	}
	var section string
	for _, s := range payload.Sections {
		if s.Name == "core-crash" {
			section = s.Text
		}
	}
	when := written.ModTime().UTC().Format("2006-01-02T15:04")
	if !strings.Contains(section, "core-crash.log.1, written "+when) || !strings.Contains(section, "panic: the core fell over") {
		t.Errorf("the report's core-crash section:\n%s", section)
	}
}

func TestAReportWithoutACrashSaysSo(t *testing.T) {
	dir := t.TempDir()
	payload, err := diag.CollectDiagnostics(t.Context(), diag.Sources{LogDir: dir, CoreCrashLogs: true})
	if err != nil {
		t.Fatal(err)
	}
	last := payload.Sections[len(payload.Sections)-1]
	if last.Name != "core-crash" || last.Text != "<no core crash recorded>" {
		t.Errorf("last section: %+v", last)
	}
	// The Electron report's shape is untouched unless the section is asked for.
	payload, err = diag.CollectDiagnostics(t.Context(), diag.Sources{LogDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range payload.Sections {
		if s.Name == "core-crash" {
			t.Errorf("an unasked core-crash section")
		}
	}
}

// A panic a loop recovers from is one line in the app's log, with its stack.
func TestARecoveredPanicReachesTheAppLog(t *testing.T) {
	dir := t.TempDir()
	t.Cleanup(func() { _ = debug.SetCrashOutput(nil, debug.CrashOptions{}) })
	sink := &consoleSink{}
	sink.install(dir)
	sink.panicked("main", "nil map", []byte("goroutine 1 [running]:\nmain.f()"))
	deadline := time.Now().Add(5 * time.Second)
	for {
		text, _ := os.ReadFile(filepath.Join(dir, store.LogFileName))
		if strings.Contains(string(text), "[main] uncaught panic: nil map") && strings.Contains(string(text), "goroutine 1 [running]") {
			return
		}
		if time.Now().After(deadline) {
			entries, _ := os.ReadDir(dir)
			t.Fatalf("the panic is not in the log (%v):\n%s", entries, text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
