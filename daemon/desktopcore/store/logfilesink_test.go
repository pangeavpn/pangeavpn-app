package store

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func plain(part any) string { return strings.ReplaceAll(fmt.Sprint(part), "\n", " ") }

func TestFormatLogLine(t *testing.T) {
	at := time.UnixMilli(1_700_000_000_123)
	if got := FormatLogLine(LevelWarn, []any{"a", 1}, at, plain); got != "2023-11-14T22:13:20.123Z [warn] a 1\n" {
		t.Fatalf("got %q", got)
	}
}

func TestLogWriterCapsAndRollsOnce(t *testing.T) {
	dir := t.TempDir()
	w := NewLogWriter(dir, 200, plain)
	w.Write(LevelLog, []any{"first " + strings.Repeat("x", 120)})
	w.Write(LevelLog, []any{"second " + strings.Repeat("y", 120)})
	current, _ := os.ReadFile(filepath.Join(dir, LogFileName))
	rolled, _ := os.ReadFile(filepath.Join(dir, LogFileName+".1"))
	if !strings.Contains(string(rolled), "first") || strings.Contains(string(rolled), "second") ||
		!strings.Contains(string(current), "second") || strings.Contains(string(current), "first") {
		t.Fatalf("current %q rolled %q", current, rolled)
	}
	for i := 0; i < 40; i++ {
		w.Write(LevelLog, []any{fmt.Sprintf("line %d padding padding padding", i)})
	}
	current, _ = os.ReadFile(filepath.Join(dir, LogFileName))
	if len(current) > 200 {
		t.Fatalf("log grew to %d", len(current))
	}
	if _, err := os.Stat(filepath.Join(dir, LogFileName+".2")); err == nil {
		t.Fatal("a second rollover appeared")
	}
}

func TestLogWriterUnwritableRolloverKeepsTheLog(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, LogFileName+".1"), 0o700)
	w := NewLogWriter(dir, 200, plain)
	w.Write(LevelLog, []any{"first " + strings.Repeat("x", 120)})
	w.Write(LevelLog, []any{"second " + strings.Repeat("y", 120)})
	w.Write(LevelLog, []any{"third"})
	current, _ := os.ReadFile(filepath.Join(dir, LogFileName))
	if !strings.Contains(string(current), "second") || !strings.Contains(string(current), "third") || strings.Contains(string(current), "first") {
		t.Fatalf("current %q", current)
	}
}

func TestLogWriterRefusesSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no O_NOFOLLOW on Windows")
	}
	dir, other := t.TempDir(), t.TempDir()
	outside := filepath.Join(other, "outside.txt")
	os.WriteFile(outside, []byte("untouched"), 0o600)
	os.Symlink(outside, filepath.Join(dir, LogFileName))
	NewLogWriter(dir, DefaultLogMaxBytes, plain).Write(LevelLog, []any{"secret"})
	if got, _ := os.ReadFile(outside); string(got) != "untouched" {
		t.Fatalf("wrote through a symlink: %q", got)
	}
}

func TestInstallConsoleFileSinkTees(t *testing.T) {
	dir := t.TempDir()
	var seen strings.Builder
	log.SetOutput(&seen)
	defer log.SetOutput(os.Stderr)
	restore := InstallConsoleFileSink(dir, DefaultLogMaxBytes, plain)
	log.Print("tee'd")
	restore()
	log.Print("after")
	file, _ := os.ReadFile(filepath.Join(dir, LogFileName))
	if !strings.Contains(seen.String(), "tee'd") || !strings.Contains(string(file), "[log] ") || strings.Contains(string(file), "after") {
		t.Fatalf("seen %q file %q", seen.String(), file)
	}
}

func TestLogWriterNeverPanicsOnABadDir(t *testing.T) {
	NewLogWriter(filepath.Join(t.TempDir(), "nested\x00bad"), DefaultLogMaxBytes, plain).Write(LevelError, []any{"still alive"})
}
