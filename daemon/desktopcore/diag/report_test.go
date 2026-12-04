package diag

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The full behaviour is pinned by src/main/diagnosticsReport.test.ts through
// the conformance run; these are spot checks against the TS module's output.
func TestCollectDiagnostics(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "app.log"), []byte("connect failed for 8.8.8.8\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := 1757757600000.0
	note := "  mail me at dana@example.com "
	payload, err := CollectDiagnostics(context.Background(), Sources{
		AppVersion: "0.7.1", LogDir: root, AppSupportDir: root, CrashDumpsDir: filepath.Join(root, "Crashpad"),
		LogFileName: "app.log", NowMs: &now, Note: &note,
		DaemonStatus: func(context.Context) (any, error) { return json.RawMessage(`{"b":1,"a":{"2":1,"1":[1.0]}}`), nil },
		DaemonRing: func(context.Context) ([]RingEntry, error) {
			return nil, errors.New("daemon request timeout (GET /logs)")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"daemon-status": "{\n  \"b\": 1,\n  \"a\": {\n    \"1\": [\n      1\n    ],\n    \"2\": 1\n  }\n}",
		"host":          "<host not collected on this platform>",
		"daemon-ring":   "<daemon-ring unavailable: daemon request timeout (GET /logs)>",
		"daemon.log":    "<daemon.log not present>",
		"app.log":       "connect failed for [redacted:ipv4]\n",
		"crash-dumps":   "<crash-dumps not present>",
	}
	for _, s := range payload.Sections {
		if w, ok := want[s.Name]; ok && s.Text != w {
			t.Errorf("section %s = %q, want %q", s.Name, s.Text, w)
		}
		if s.Bytes != len(s.Text) {
			t.Errorf("section %s bytes %d for %d", s.Name, s.Bytes, len(s.Text))
		}
	}
	if payload.CreatedAt != "2025-09-13T10:00:00.000Z" || payload.Note != "mail me at [redacted:email]" {
		t.Errorf("payload %+v", payload)
	}
}

func TestNormalizeNoteCutsWholeMarkers(t *testing.T) {
	account := "K7M2-Q9X4-C8V1-B6N3-R5T0-W2Y7"
	for pad := 470; pad <= 500; pad++ {
		got, _ := NormalizeNote(strings.Repeat("a", pad-1) + " " + account + " thanks")
		if strings.Contains(got, "K7") || len([]rune(got)) > 500 {
			t.Fatalf("pad %d: %q", pad, got)
		}
		if open := strings.LastIndex(got, "["); open >= 0 && !strings.Contains(got[open:], "]") {
			t.Fatalf("pad %d ends in a partial marker", pad)
		}
	}
	if _, ok := NormalizeNote("   "); ok {
		t.Error("a blank note survived")
	}
}
