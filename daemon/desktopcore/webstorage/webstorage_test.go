package webstorage

import (
	"os"
	"path/filepath"
	"testing"
	"unicode/utf16"

	"github.com/syndtr/goleveldb/leveldb"
)

func latin1(s string) []byte {
	b := []byte{1}
	for _, r := range s {
		b = append(b, byte(r))
	}
	return b
}

func utf16le(s string) []byte {
	b := []byte{0}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return b
}

// chromiumDB writes a LevelDB laid out as Chromium's localStorage backend does.
func chromiumDB(t *testing.T, dir string, rows map[string][2][]byte) {
	t.Helper()
	db, err := leveldb.OpenFile(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Put([]byte("VERSION"), []byte("1"), nil); err != nil {
		t.Fatal(err)
	}
	if err := db.Put([]byte("META:file://"), []byte{0x08, 0x01}, nil); err != nil {
		t.Fatal(err)
	}
	put := func(origin string, k, v []byte) {
		key := append(append([]byte("_"+origin), 0), k...)
		if err := db.Put(key, v, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, kv := range rows {
		put(ElectronOrigin, kv[0], kv[1])
	}
	put("http://localhost:5173", latin1("pangea-vpn-theme"), latin1("light"))
}

func TestReadElectron(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "leveldb")
	chromiumDB(t, dir, map[string][2][]byte{
		"theme":  {latin1("pangea-vpn-theme"), latin1("dark")},
		"accent": {latin1("pangea-vpn-accent"), latin1("violet")},
		"device": {latin1("pangea:myDeviceName"), utf16le("Zoë’s laptop ✈")},
		"recent": {utf16le("pangea:recentRegions"), latin1(`["eu","us"]`)},
		"broken": {latin1("bad"), {0x00, 0x41}},
	})
	got, err := ReadElectron(dir, ElectronOrigin)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"pangea-vpn-theme":     "dark",
		"pangea-vpn-accent":    "violet",
		"pangea:myDeviceName":  "Zoë’s laptop ✈",
		"pangea:recentRegions": `["eu","us"]`,
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
}

func TestReadElectronLeavesTheOriginalAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "leveldb")
	chromiumDB(t, dir, map[string][2][]byte{"theme": {latin1("pangea-vpn-theme"), latin1("dark")}})
	before := listing(t, dir)
	if _, err := ReadElectron(dir, ElectronOrigin); err != nil {
		t.Fatal(err)
	}
	after := listing(t, dir)
	if len(after) != len(before) {
		t.Errorf("files changed: %v -> %v", before, after)
	}
	for name, content := range before {
		if after[name] != content {
			t.Errorf("%s changed", name)
		}
	}
}

func TestReadElectronWhileElectronRuns(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "leveldb")
	chromiumDB(t, dir, map[string][2][]byte{"theme": {latin1("pangea-vpn-theme"), latin1("dark")}})
	// A running Electron app holds the lock; the copy must not care.
	db, err := leveldb.OpenFile(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	got, err := ReadElectron(dir, ElectronOrigin)
	if err != nil {
		t.Fatal(err)
	}
	if got["pangea-vpn-theme"] != "dark" {
		t.Fatalf("got %v", got)
	}
}

func listing(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = string(raw)
	}
	return out
}

func TestOpenMigratesOnceThenPersists(t *testing.T) {
	userData := t.TempDir()
	chromiumDB(t, filepath.Join(userData, "Local Storage", "leveldb"), map[string][2][]byte{
		"theme": {latin1("pangea-vpn-theme"), latin1("light")},
	})
	s, err := Open(userData)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Snapshot()["pangea-vpn-theme"]; got != "light" {
		t.Fatalf("migrated theme = %q", got)
	}
	dark := "dark"
	if err := s.Set("pangea-vpn-theme", &dark); err != nil {
		t.Fatal(err)
	}
	name := "Desk"
	if err := s.Set("pangea:myDeviceName", &name); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("pangea:myDeviceName", nil); err != nil {
		t.Fatal(err)
	}
	// Reopening reads the JSON file, not the LevelDB again.
	again, err := Open(userData)
	if err != nil {
		t.Fatal(err)
	}
	snap := again.Snapshot()
	if snap["pangea-vpn-theme"] != "dark" {
		t.Errorf("theme after reopen = %q", snap["pangea-vpn-theme"])
	}
	if _, ok := snap["pangea:myDeviceName"]; ok {
		t.Error("removed key came back")
	}
}

func TestOpenWithoutElectron(t *testing.T) {
	userData := t.TempDir()
	s, err := Open(userData)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Snapshot()) != 0 {
		t.Fatal("expected an empty store")
	}
	if _, err := os.Stat(filepath.Join(userData, FileName)); err != nil {
		t.Fatalf("store file not written: %v", err)
	}
}

func TestOpenDamagedFile(t *testing.T) {
	userData := t.TempDir()
	if err := os.WriteFile(filepath.Join(userData, FileName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(userData)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Snapshot()) != 0 {
		t.Fatal("expected an empty store")
	}
}
