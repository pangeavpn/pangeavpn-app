package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

func TestSettingsPrimaryWinsOverLegacy(t *testing.T) {
	dir := t.TempDir()
	primary, legacy := filepath.Join(dir, "settings.json"), filepath.Join(dir, "legacy.json")
	os.WriteFile(primary, []byte(`{"lockdown":true,"locale":"fr"}`), 0o600)
	os.WriteFile(legacy, []byte(`{"lockdown":false}`), 0o600)
	got, err := ReadSettings(SettingsPaths{primary, legacy})
	if err != nil || string(got) != `{"lockdown":true,"locale":"fr"}` {
		t.Fatalf("got %s, %v", got, err)
	}
	os.Remove(primary)
	if got, _ := ReadSettings(SettingsPaths{primary, legacy}); string(got) != `{"lockdown":false}` {
		t.Fatalf("legacy not migrated: %s", got)
	}
	if got, _ := ReadSettings(SettingsPaths{Primary: primary}); string(got) != `{}` {
		t.Fatalf("fresh install: %s", got)
	}
}

func TestSettingsUnreadableIsAnError(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "settings.json")
	os.Mkdir(primary, 0o700)
	if _, err := ReadSettings(SettingsPaths{Primary: primary}); err == nil {
		t.Fatal("a directory read as settings")
	}
}

func TestSettingsCorruptIsPreserved(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "settings.json")
	os.WriteFile(primary, []byte("{ not json"), 0o600)
	got, err := ReadSettings(SettingsPaths{Primary: primary})
	if err != nil || string(got) != "{}" {
		t.Fatalf("got %s, %v", got, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "settings.json.corrupt-") {
		t.Fatalf("entries %v", entries)
	}
}

func TestWriteSettingsIndentsLikeJSONStringify(t *testing.T) {
	dir := t.TempDir()
	primary := filepath.Join(dir, "nested", "settings.json")
	obj := clientkit.NewOrderedJSObject()
	obj.Set("z", "<b>")
	obj.Set("a", []any{})
	obj.Set("skip", clientkit.Undefined)
	if err := WriteSettings(primary, obj); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(primary)
	if want := "{\n  \"z\": \"<b>\",\n  \"a\": []\n}"; string(raw) != want {
		t.Fatalf("got %q", raw)
	}
	entries, _ := os.ReadDir(filepath.Dir(primary))
	if len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}
