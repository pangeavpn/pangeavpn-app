package auth

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Every behaviour here was also diffed against auth.ts run under Node with
// the real secureStore.ts (109 scenarios: session, key and wrap-key file
// variants, the legacy identity migration, sign-in and sign-out); these pin
// the ones an existing install depends on.

func newTestStore(t *testing.T) (*Store, string) {
	t.Helper()
	appData := t.TempDir()
	host := platform.Host{GOOS: "linux", AppData: appData, Exists: func(string) bool { return false }}
	return New(host, store.NewSecureStore(nil)), filepath.Join(appData, "pangeavpn-desktop")
}

// plantLegacy writes a pre-encryption plaintext file, which the secure store
// trusts (and encrypts) the first time it reads it.
func plantLegacy(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func stateJSON(t *testing.T, s AuthState) string {
	t.Helper()
	b, err := s.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func user(t *testing.T, raw string) any {
	t.Helper()
	v, err := clientkit.DecodeOrderedJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestASavedSignInLoadsInANewProcessWithTheSameBytes(t *testing.T) {
	s, dir := newTestStore(t)
	st, err := s.LoginWithToken("tok", user(t, `{"email":"a@b.c","name":"Ann"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := stateJSON(t, st); got != `{"authenticated":true,"user":{"email":"a@b.c","name":"Ann"}}` {
		t.Fatalf("login state = %s", got)
	}
	// The file holds JSON.stringify({ user, vpnAccessToken }), as Electron wrote it.
	raw, ok := store.NewSecureStore(nil).ReadSecret(filepath.Join(dir, store.AuthSessionFile))
	if !ok || raw != `{"user":{"email":"a@b.c","name":"Ann"},"vpnAccessToken":"tok"}` {
		t.Fatalf("session file = %q %v", raw, ok)
	}
	again := New(platform.Host{GOOS: "linux", AppData: filepath.Dir(dir), Exists: func(string) bool { return false }}, store.NewSecureStore(nil))
	if got := stateJSON(t, again.GetAuthState()); got != `{"authenticated":true,"user":{"email":"a@b.c","name":"Ann"}}` {
		t.Fatalf("reloaded state = %s", got)
	}
}

func TestSessionFilesAreTakenAsJSONParseLeavesThem(t *testing.T) {
	cases := []struct{ file, want string }{
		{`{"user":{"name":"x","email":"y","extra":1},"vpnAccessToken":"t"}`, `{"authenticated":true,"user":{"name":"x","email":"y","extra":1}}`},
		{`null`, `{"authenticated":false,"user":null}`},
		{`0`, `{"authenticated":false,"user":null}`},
		{`""`, `{"authenticated":false,"user":null}`},
		{`not json`, `{"authenticated":false,"user":null}`},
		{``, `{"authenticated":false,"user":null}`},
		// Truthy but shapeless: signed in, with no user (undefined, so absent).
		{`5`, `{"authenticated":true}`},
		{`[]`, `{"authenticated":true}`},
		{`{}`, `{"authenticated":true}`},
		{`{"user":null}`, `{"authenticated":true,"user":null}`},
	}
	for _, tc := range cases {
		s, dir := newTestStore(t)
		plantLegacy(t, dir, store.AuthSessionFile, tc.file)
		if got := stateJSON(t, s.GetAuthState()); got != tc.want {
			t.Errorf("session %q: got %s, want %s", tc.file, got, tc.want)
		}
	}
}

func TestALoadedSessionIsCachedUntilSignOut(t *testing.T) {
	s, dir := newTestStore(t)
	plantLegacy(t, dir, store.AuthSessionFile, `{"user":{"email":"e","name":"n"},"vpnAccessToken":"t"}`)
	if !s.GetAuthState().Authenticated {
		t.Fatal("not signed in")
	}
	// Gone from disk behind the module's back: the cached session still answers.
	if err := os.Remove(filepath.Join(dir, store.AuthSessionFile)); err != nil {
		t.Fatal(err)
	}
	if !s.GetAuthState().Authenticated {
		t.Fatal("cache not used")
	}
	s.Logout()
	if s.GetAuthState().Authenticated {
		t.Fatal("still signed in after logout")
	}
}

func TestLicenseKeyIsTrimmedAndBlankIsNone(t *testing.T) {
	s, dir := newTestStore(t)
	if _, ok := s.LoadLicenseKey(); ok {
		t.Fatal("a key with no file")
	}
	plantLegacy(t, dir, store.AuthLicenseKeyFile, string(rune(0xfeff))+" KEY"+string(rune(0xa0))+string(rune(0x0a)))
	if k, ok := s.LoadLicenseKey(); !ok || k != "KEY" {
		t.Fatalf("key = %q %v", k, ok)
	}
	if err := s.SaveLicenseKey("   "); err != nil {
		t.Fatal(err)
	}
	if k, ok := s.LoadLicenseKey(); ok {
		t.Fatalf("blank key = %q", k)
	}
	s.ClearLicenseKey()
	if _, err := os.Stat(filepath.Join(dir, store.AuthLicenseKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("license key file left: %v", err)
	}
}

func TestTheLegacyWgKeyIsMigratedWithEveryField(t *testing.T) {
	s, dir := newTestStore(t)
	plantLegacy(t, dir, store.AuthLegacyWgKeyFile, `{"publicKey":"B","privateKey":"A","x":[1]}`)
	pair, ok := s.LoadIdentityKeyPair()
	if !ok || pair != (IdentityKeyPair{PrivateKey: "A", PublicKey: "B"}) {
		t.Fatalf("pair = %+v %v", pair, ok)
	}
	if _, err := os.Stat(filepath.Join(dir, store.AuthLegacyWgKeyFile)); !os.IsNotExist(err) {
		t.Fatalf("legacy file left: %v", err)
	}
	raw, ok := store.NewSecureStore(nil).ReadSecret(filepath.Join(dir, store.AuthIdentityKeyFile))
	if !ok || raw != `{"publicKey":"B","privateKey":"A","x":[1]}` {
		t.Fatalf("migrated file = %q %v", raw, ok)
	}
}

func TestAnIncompleteIdentityKeyDoesNotFallBackToTheLegacyOne(t *testing.T) {
	s, dir := newTestStore(t)
	plantLegacy(t, dir, store.AuthIdentityKeyFile, `{"privateKey":"","publicKey":"q"}`)
	plantLegacy(t, dir, store.AuthLegacyWgKeyFile, `{"privateKey":"A","publicKey":"B"}`)
	if pair, ok := s.LoadIdentityKeyPair(); ok {
		t.Fatalf("pair = %+v", pair)
	}
	if _, err := os.Stat(filepath.Join(dir, store.AuthLegacyWgKeyFile)); err != nil {
		t.Fatalf("legacy file touched: %v", err)
	}
	// An unparsable or null one does.
	plantLegacy(t, dir, store.AuthIdentityKeyFile, `null`)
	s2, _ := newTestStore(t)
	s2.dirs = s.dirs
	if pair, ok := s2.LoadIdentityKeyPair(); !ok || pair.PrivateKey != "A" {
		t.Fatalf("null identity file: %+v %v", pair, ok)
	}
}

func TestSaveIdentityKeyPairWritesTheTSShape(t *testing.T) {
	s, dir := newTestStore(t)
	if err := s.SaveIdentityKeyPair(IdentityKeyPair{PrivateKey: "pr", PublicKey: "pu"}); err != nil {
		t.Fatal(err)
	}
	raw, _ := store.NewSecureStore(nil).ReadSecret(filepath.Join(dir, store.AuthIdentityKeyFile))
	if raw != `{"privateKey":"pr","publicKey":"pu"}` {
		t.Fatalf("file = %q", raw)
	}
}

func TestNamesWrapKeyIsUnpaddedBase64urlAndDecodedLikeNode(t *testing.T) {
	s, dir := newTestStore(t)
	key := bytes.Repeat([]byte{0xfb}, 32)
	if err := s.SaveNamesWrapKey(key[:31]); !errors.Is(err, ErrNamesWrapKeySize) || err.Error() != "names wrap key must be 32 bytes" {
		t.Fatalf("31 bytes: %v", err)
	}
	if err := s.SaveNamesWrapKey(key); err != nil {
		t.Fatal(err)
	}
	raw, _ := store.NewSecureStore(nil).ReadSecret(filepath.Join(dir, store.AuthNamesWrapFile))
	if raw != base64.RawURLEncoding.EncodeToString(key) || bytes.ContainsRune([]byte(raw), '=') {
		t.Fatalf("file = %q", raw)
	}
	if got, ok := s.LoadNamesWrapKey(); !ok || !bytes.Equal(got, key) {
		t.Fatalf("load = %x %v", got, ok)
	}
	// Buffer.from(_, "base64url") also takes standard base64, padding and noise.
	for _, stored := range []string{
		" " + base64.StdEncoding.EncodeToString(key) + "\n",
		base64.RawURLEncoding.EncodeToString(key)[:10] + "!*" + base64.RawURLEncoding.EncodeToString(key)[10:],
	} {
		plantLegacy(t, dir, store.AuthNamesWrapFile, stored)
		_ = os.Remove(filepath.Join(dir, ".secure-manifest.json"))
		if got, ok := s.LoadNamesWrapKey(); !ok || !bytes.Equal(got, key) {
			t.Errorf("%q: load = %x %v", stored, got, ok)
		}
	}
	plantLegacy(t, dir, store.AuthNamesWrapFile, base64.RawURLEncoding.EncodeToString(key[:31]))
	_ = os.Remove(filepath.Join(dir, ".secure-manifest.json"))
	if _, ok := s.LoadNamesWrapKey(); ok {
		t.Error("a 31-byte key loaded")
	}
}

func TestLogoutRemovesEveryCredentialButNoDirectory(t *testing.T) {
	s, dir := newTestStore(t)
	if _, err := s.LoginWithToken("t", user(t, `{"email":"e","name":"n"}`)); err != nil {
		t.Fatal(err)
	}
	_ = s.SaveLicenseKey("k")
	_ = s.SaveIdentityKeyPair(IdentityKeyPair{PrivateKey: "a", PublicKey: "b"})
	_ = s.SaveNamesWrapKey(make([]byte, 32))
	plantLegacy(t, dir, store.AuthLegacyWgKeyFile, "{}")
	plantLegacy(t, dir, legacyAuthTokensFile, "x")
	// fs.rm without recursive refuses a directory; so does the port.
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	s.Logout()
	for _, name := range []string{store.AuthSessionFile, store.AuthLicenseKeyFile, store.AuthIdentityKeyFile, store.AuthLegacyWgKeyFile, store.AuthNamesWrapFile, legacyAuthTokensFile} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s left: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "sub")); err != nil {
		t.Errorf("directory removed: %v", err)
	}
	if got := stateJSON(t, s.GetAuthState()); got != `{"authenticated":false,"user":null}` {
		t.Errorf("after logout: %s", got)
	}
}

type failingDirs struct{ platform.Host }

func (failingDirs) EnsureUserStateDir() (string, error) { return "", errors.New("mkdir refused") }

func TestASaveThatCannotCreateTheDirFails(t *testing.T) {
	s, _ := newTestStore(t)
	s.dirs = failingDirs{s.dirs.(platform.Host)}
	if _, err := s.LoginWithToken("t", nil); err == nil || err.Error() != "mkdir refused" {
		t.Fatalf("login: %v", err)
	}
	if s.GetAuthState().Authenticated {
		t.Fatal("a failed save was cached")
	}
	if err := s.SaveLicenseKey("k"); err == nil {
		t.Fatal("license key saved")
	}
}
