// Package auth is a port of apps/desktop/src/main/auth.ts: the saved
// sign-in (session, license key, device identity keys, device-names wrap
// key), encrypted at rest through the secure store.
//
// File names (store.Auth*File) and the JSON inside them are unchanged, so a
// sign-in the Electron app saved still loads: JSON.stringify of
// {user, vpnAccessToken} for the session and of {privateKey, publicKey} for
// the identity keys, the license key as is, and the names wrap key as
// unpadded base64url.
package auth

import (
	"encoding/base64"
	"errors"
	"os"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// legacyAuthTokensFile is the auth-tokens.dat the old Auth0 flow left in the
// daemon's directory.
const legacyAuthTokensFile = "auth-tokens.dat"

// Dirs is what auth.ts took from platformPaths.ts; platform.Host has it.
type Dirs interface {
	UserStateDir() string
	EnsureUserStateDir() (string, error)
	AppSupportDir() string
}

// Secrets is secureStore.ts readSecret/writeSecret; *store.SecureStore has it.
type Secrets interface {
	ReadSecret(filePath string) (string, bool)
	WriteSecret(filePath, value string) error
}

// Store is the module: one per process, as the TS module's state was.
type Store struct {
	dirs    Dirs
	secrets Secrets

	mu sync.Mutex
	// cachedSession is the parsed session file, kept once it is JS-truthy.
	cachedSession any
}

// New returns the auth store over dirs and secrets.
func New(dirs Dirs, secrets Secrets) *Store {
	return &Store{dirs: dirs, secrets: secrets}
}

// AuthState is the AuthState auth.ts returns: authenticated and user.
// User is the stored user value as parsed (an *clientkit.OrderedJSObject
// for an {email, name} object), nil for null, or clientkit.Undefined when
// the stored session has no user, which MarshalJSON leaves out as
// JSON.stringify does.
type AuthState struct {
	Authenticated bool
	User          any
}

// MarshalJSON writes the state as JSON.stringify would.
func (s AuthState) MarshalJSON() ([]byte, error) {
	obj := clientkit.NewOrderedJSObject()
	obj.Set("authenticated", s.Authenticated)
	obj.Set("user", s.User)
	text, ok := clientkit.StringifyJSON(obj)
	if !ok {
		return nil, errors.New("auth state is not JSON")
	}
	return []byte(text), nil
}

// Auth files (session, license key, identity keys) are written by the app
// as the user, so they live in the user directory, not the daemon's.
func (s *Store) userAuthDir() string { return s.dirs.UserStateDir() }

func (s *Store) ensureUserAuthDir() error {
	_, err := s.dirs.EnsureUserStateDir()
	return err
}

// --- Auth session persistence (stores user info from token login) ---

func (s *Store) sessionFilePath() string {
	return platformJoin(s.userAuthDir(), store.AuthSessionFile)
}

// saveSession writes JSON.stringify({ user, vpnAccessToken }).
func (s *Store) saveSession(user any, vpnAccessToken string) error {
	if err := s.ensureUserAuthDir(); err != nil {
		return err
	}
	session := clientkit.NewOrderedJSObject()
	session.Set("user", user)
	session.Set("vpnAccessToken", vpnAccessToken)
	text, _ := clientkit.StringifyJSON(session)
	if err := s.secrets.WriteSecret(s.sessionFilePath(), text); err != nil {
		return err
	}
	s.mu.Lock()
	s.cachedSession = session
	s.mu.Unlock()
	return nil
}

// loadSession returns the parsed session, or nil (TS null) when there is
// none. Like the TS, it does not check the parsed shape.
func (s *Store) loadSession() any {
	s.mu.Lock()
	cached := s.cachedSession
	s.mu.Unlock()
	if jsTruthy(cached) {
		return cached
	}

	text, ok := s.secrets.ReadSecret(s.sessionFilePath())
	if !ok || text == "" {
		return nil
	}
	session, err := clientkit.DecodeOrderedJSON([]byte(text))
	if err != nil {
		return nil
	}
	s.mu.Lock()
	s.cachedSession = session
	s.mu.Unlock()
	return session
}

func (s *Store) clearSession() {
	s.mu.Lock()
	s.cachedSession = nil
	s.mu.Unlock()
	rmForce(s.sessionFilePath()) // best-effort
}

// --- Public auth API ---

// LoginWithToken is loginWithToken: it saves the session and reports it.
// user is stored as given; pass what DecodeOrderedJSON produced from the
// hub's reply to keep its exact shape.
func (s *Store) LoginWithToken(vpnAccessToken string, user any) (AuthState, error) {
	if err := s.saveSession(user, vpnAccessToken); err != nil {
		return AuthState{}, err
	}
	return AuthState{Authenticated: true, User: user}, nil
}

// GetAuthState is getAuthState.
func (s *Store) GetAuthState() AuthState {
	session := s.loadSession()
	if !jsTruthy(session) {
		return AuthState{Authenticated: false, User: nil}
	}
	return AuthState{Authenticated: true, User: jsProperty(session, "user")}
}

// Logout is logout: every saved credential goes, best-effort.
func (s *Store) Logout() {
	s.clearSession()
	s.ClearLicenseKey()
	s.ClearIdentityKeyPair()
	s.ClearNamesWrapKey()
	// Clean up legacy auth-tokens.dat from old Auth0 flow
	rmForce(platformJoin(s.dirs.AppSupportDir(), legacyAuthTokensFile))
}

// --- License key persistence (encrypted at rest) ---

func (s *Store) licenseKeyPath() string {
	return platformJoin(s.userAuthDir(), store.AuthLicenseKeyFile)
}

// SaveLicenseKey is saveLicenseKey.
func (s *Store) SaveLicenseKey(key string) error {
	if err := s.ensureUserAuthDir(); err != nil {
		return err
	}
	return s.secrets.WriteSecret(s.licenseKeyPath(), key)
}

// LoadLicenseKey is loadLicenseKey: the trimmed key, ok false for none.
func (s *Store) LoadLicenseKey() (string, bool) {
	key, ok := s.secrets.ReadSecret(s.licenseKeyPath())
	if !ok {
		return "", false
	}
	key = clientkit.JSTrim(key)
	return key, key != ""
}

// ClearLicenseKey is clearLicenseKey.
func (s *Store) ClearLicenseKey() {
	rmForce(s.licenseKeyPath()) // best-effort
}

// --- Identity key pair persistence (device identity, X25519) ---

// IdentityKeyPair is the device identity key pair, base64 strings.
type IdentityKeyPair struct {
	PrivateKey string
	PublicKey  string
}

func (s *Store) identityKeyPath() string {
	return platformJoin(s.userAuthDir(), store.AuthIdentityKeyFile)
}

// legacyWgKeyPath is the path used before the rename to identity-key.dat.
func (s *Store) legacyWgKeyPath() string {
	return platformJoin(s.userAuthDir(), store.AuthLegacyWgKeyFile)
}

// SaveIdentityKeyPair is saveIdentityKeyPair.
func (s *Store) SaveIdentityKeyPair(keys IdentityKeyPair) error {
	obj := clientkit.NewOrderedJSObject()
	obj.Set("privateKey", keys.PrivateKey)
	obj.Set("publicKey", keys.PublicKey)
	return s.saveIdentityValue(obj)
}

// saveIdentityValue writes JSON.stringify(keys) of whatever object the
// caller holds: a migrated legacy file keeps every field it had.
func (s *Store) saveIdentityValue(keys any) error {
	if err := s.ensureUserAuthDir(); err != nil {
		return err
	}
	text, _ := clientkit.StringifyJSON(keys)
	return s.secrets.WriteSecret(s.identityKeyPath(), text)
}

// identityKeysFrom is `keys.privateKey && keys.publicKey`. threw reports
// where the TS property access would throw (keys is null), which sends
// the current file's reader on to the legacy file.
func identityKeysFrom(keys any) (pair IdentityKeyPair, ok, threw bool) {
	if keys == nil {
		return IdentityKeyPair{}, false, true
	}
	priv, pub := jsProperty(keys, "privateKey"), jsProperty(keys, "publicKey")
	if !jsTruthy(priv) || !jsTruthy(pub) {
		return IdentityKeyPair{}, false, false
	}
	return IdentityKeyPair{PrivateKey: clientkit.JSString(priv), PublicKey: clientkit.JSString(pub)}, true, false
}

// LoadIdentityKeyPair is loadIdentityKeyPair, migrating the legacy
// wg-device-key.dat when identity-key.dat is missing or unreadable.
func (s *Store) LoadIdentityKeyPair() (IdentityKeyPair, bool) {
	if text, ok := s.secrets.ReadSecret(s.identityKeyPath()); ok && text != "" {
		if keys, err := clientkit.DecodeOrderedJSON([]byte(text)); err == nil {
			pair, ok, threw := identityKeysFrom(keys)
			if !threw {
				return pair, ok
			}
		}
	}
	// identity-key.dat not found — try migrating from legacy wg-device-key.dat

	// Migration: load from old path, save to new path, delete old file
	legacyPath := s.legacyWgKeyPath()
	text, ok := s.secrets.ReadSecret(legacyPath)
	if !ok || text == "" {
		return IdentityKeyPair{}, false
	}
	keys, err := clientkit.DecodeOrderedJSON([]byte(text))
	if err != nil {
		return IdentityKeyPair{}, false
	}
	pair, ok, threw := identityKeysFrom(keys)
	if threw || !ok {
		return IdentityKeyPair{}, false
	}
	if err := s.saveIdentityValue(keys); err != nil {
		return IdentityKeyPair{}, false
	}
	rmForce(legacyPath)
	return pair, true
}

// ClearIdentityKeyPair is clearIdentityKeyPair, the legacy file included.
func (s *Store) ClearIdentityKeyPair() {
	rmForce(s.identityKeyPath()) // best-effort
	rmForce(s.legacyWgKeyPath()) // Also clean up legacy file if it still exists
}

// --- Device-names wrap key (browser sign-in only, encrypted at rest) ---
// An app token can't derive the key that unwraps the account's device-names
// key, so the browser hands it over sealed; it lives here like the identity key.

// ErrNamesWrapKeySize is the TS "names wrap key must be 32 bytes".
var ErrNamesWrapKeySize = errors.New("names wrap key must be 32 bytes")

func (s *Store) namesWrapKeyPath() string {
	return platformJoin(s.userAuthDir(), store.AuthNamesWrapFile)
}

// SaveNamesWrapKey is saveNamesWrapKey.
func (s *Store) SaveNamesWrapKey(key []byte) error {
	if len(key) != 32 {
		return ErrNamesWrapKeySize
	}
	if err := s.ensureUserAuthDir(); err != nil {
		return err
	}
	return s.secrets.WriteSecret(s.namesWrapKeyPath(), base64.RawURLEncoding.EncodeToString(key))
}

// LoadNamesWrapKey is loadNamesWrapKey: the 32-byte key, ok false otherwise.
func (s *Store) LoadNamesWrapKey() ([]byte, bool) {
	encoded, ok := s.secrets.ReadSecret(s.namesWrapKeyPath())
	if !ok {
		return nil, false
	}
	encoded = clientkit.JSTrim(encoded)
	if encoded == "" {
		return nil, false
	}
	key := nodeBase64Decode(encoded)
	if len(key) != 32 {
		return nil, false
	}
	return key, true
}

// ClearNamesWrapKey is clearNamesWrapKey.
func (s *Store) ClearNamesWrapKey() {
	rmForce(s.namesWrapKeyPath()) // best-effort
}

// rmForce is fs.rm(p, { force: true }) with its errors ignored, as every
// caller did: a missing file is fine, and a directory is left alone
// (fs.rm without recursive refuses one, where os.Remove would delete it
// when empty).
func rmForce(p string) {
	fi, err := os.Lstat(p)
	if err != nil || fi.IsDir() {
		return
	}
	_ = os.Remove(p)
}
