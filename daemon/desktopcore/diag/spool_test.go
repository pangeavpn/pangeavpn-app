package diag

import (
	"os"
	"path/filepath"
	"testing"
)

// src/main/diagnosticsSpool.ts has no TS test; this pins the port to what
// the TS writes (JSON.stringify(payload, null, 2), newest five kept).
func TestSpoolDiagnostics(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	payload := &Payload{AppVersion: "0.7.1", Platform: "darwin", Arch: "arm64", OSRelease: "24.5.0",
		Sections: []Section{{Name: "app.log", Bytes: 4, Text: "<hi>\n"}}, Note: "n"}
	var last string
	for _, stamp := range []string{"01", "02", "03", "04", "05", "06", "07"} {
		payload.CreatedAt = "2026-09-13T10:00:" + stamp + ".000Z"
		file, err := SpoolDiagnostics(payload, dir)
		if err != nil {
			t.Fatal(err)
		}
		last = file
	}
	if filepath.Base(last) != "diagnostics-2026-09-13T10-00-07-000Z.json" {
		t.Errorf("file %s", last)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 5 || entries[0].Name() != "diagnostics-2026-09-13T10-00-03-000Z.json" {
		t.Errorf("kept %v", entries)
	}
	raw, _ := os.ReadFile(last)
	// What node writes for the same object, note last as collectDiagnostics adds it.
	want := "{\n  \"appVersion\": \"0.7.1\",\n  \"platform\": \"darwin\",\n  \"arch\": \"arm64\",\n  \"osRelease\": \"24.5.0\",\n  \"createdAt\": \"2026-09-13T10:00:07.000Z\",\n  \"sections\": [\n    {\n      \"name\": \"app.log\",\n      \"bytes\": 4,\n      \"text\": \"<hi>\\n\"\n    }\n  ],\n  \"note\": \"n\"\n}"
	if string(raw) != want {
		t.Errorf("spooled\n%s\nwant\n%s", raw, want)
	}
}
