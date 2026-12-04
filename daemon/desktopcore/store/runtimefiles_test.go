package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var validToken = strings.Repeat("a", 64)

func TestRuntimeFilesDaemonOwnedDirIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	token := filepath.Join(dir, "daemon-token.txt")
	os.WriteFile(token, []byte(validToken+"\n"), 0o600)
	if err := EnsureRuntimeFiles(dir, RuntimeFileOptions{DaemonOwnsDir: true}); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("wrote into the daemon's dir: %v", entries)
	}

	os.WriteFile(token, []byte("not-a-token\n"), 0o600)
	var notReady *DaemonNotReadyError
	if err := EnsureRuntimeFiles(dir, RuntimeFileOptions{DaemonOwnsDir: true}); !errors.As(err, &notReady) {
		t.Fatalf("malformed token: %v", err)
	}
	os.Remove(token)
	if err := EnsureRuntimeFiles(dir, RuntimeFileOptions{DaemonOwnsDir: true}); !errors.As(err, &notReady) {
		t.Fatalf("missing token: %v", err)
	}
	os.Mkdir(token, 0o700)
	if err := EnsureRuntimeFiles(dir, RuntimeFileOptions{DaemonOwnsDir: true}); err == nil || errors.As(err, &notReady) {
		t.Fatalf("a directory token must surface as itself: %v", err)
	}
}

func TestRuntimeFilesDesktopOwnedDirIsCreated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested")
	if err := EnsureRuntimeFiles(dir, RuntimeFileOptions{}); err != nil {
		t.Fatal(err)
	}
	token, _ := readTrimmed(filepath.Join(dir, "daemon-token.txt"))
	if !TokenShapePattern.MatchString(token) {
		t.Fatalf("token %q", token)
	}
	config, _ := os.ReadFile(filepath.Join(dir, "config.json"))
	if string(config) != "{\n  \"profiles\": []\n}\n" {
		t.Fatalf("config %q", config)
	}
	os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"profiles":[{"id":"keep"}]}`), 0o600)
	os.WriteFile(filepath.Join(dir, "daemon-token.txt"), []byte("garbage\n"), 0o600)
	if err := EnsureRuntimeFiles(dir, RuntimeFileOptions{}); err != nil {
		t.Fatal(err)
	}
	config, _ = os.ReadFile(filepath.Join(dir, "config.json"))
	if !strings.Contains(string(config), "keep") {
		t.Fatalf("valid config replaced: %q", config)
	}
	token, _ = readTrimmed(filepath.Join(dir, "daemon-token.txt"))
	if !TokenShapePattern.MatchString(token) {
		t.Fatalf("malformed token kept: %q", token)
	}
}

func TestTokenPermissionMessagePerPlatform(t *testing.T) {
	for goos, want := range map[string]string{"linux": "log out and back in", "darwin": "administrator", "windows": "Reinstall"} {
		if got := tokenPermissionMessageFor(goos); !strings.Contains(got, want) {
			t.Errorf("%s: %q", goos, got)
		}
	}
}
