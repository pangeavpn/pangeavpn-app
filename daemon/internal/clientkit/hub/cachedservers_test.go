package hub

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

func cachedServer(overrides map[string]any) map[string]any {
	s := map[string]any{
		"id": "fra-1", "name": "Frankfurt", "region": "eu-central", "country": "DE",
		"cloak": map[string]any{"remoteHost": "1.2.3.4", "uid": "uid-1", "publicKey": "pk-1"},
	}
	for k, v := range overrides {
		s[k] = v
	}
	return s
}

func TestIsCachedServer(t *testing.T) {
	if !IsCachedServer(cachedServer(nil)) {
		t.Fatal("a well-formed server must pass")
	}
	// An explicit undefined is absent; an explicit null is an empty block.
	if !IsCachedServer(cachedServer(map[string]any{"naive": clientkit.Undefined, "reality": nil})) {
		t.Fatal("undefined and null optional blocks must pass")
	}
	for name, bad := range map[string]map[string]any{
		"blank id":    {"id": " \u00a0"},
		"array block": {"snowflake": []any{}},
		"string port": {"cloak": map[string]any{"remoteHost": "h", "uid": "u", "publicKey": "p", "remotePort": "8447"}},
		"null port":   {"cloak": map[string]any{"remoteHost": "h", "uid": "u", "publicKey": "p", "remotePort": nil}},
	} {
		if IsCachedServer(cachedServer(bad)) {
			t.Errorf("%s must be rejected", name)
		}
	}
	// A cloak remotePort of undefined is the same as none.
	if !IsCachedServer(cachedServer(map[string]any{"cloak": map[string]any{"remoteHost": "h", "uid": "u", "publicKey": "p", "remotePort": clientkit.Undefined}})) {
		t.Fatal("an undefined port must pass")
	}
}

func TestRestoreCachedServersKeepsTheStoredObjects(t *testing.T) {
	first := cachedServer(map[string]any{"id": "b", "extra": "kept"})
	restored := RestoreCachedServers([]any{first, "junk", cachedServer(map[string]any{"id": "b", "name": "Duplicate"})})
	if len(restored) != 1 || restored[0]["extra"] != "kept" || restored[0]["name"] != "Frankfurt" {
		t.Fatalf("restored = %v", restored)
	}
}
