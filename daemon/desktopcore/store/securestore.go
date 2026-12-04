package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// A port of apps/desktop/src/main/secureStore.ts. The file format is
// unchanged, so the secrets an Electron install wrote still decrypt:
//
//	"PGV1" | 12-byte IV | 16-byte GCM tag | AES-256-GCM ciphertext
//
// under a 32-byte key kept beside them in storage-key.bin (mode 0600), plus
// .secure-manifest.json, a JSON array of the file names known to be
// encrypted. The at-rest key was never Electron's safeStorage key: the
// OS keychain is only ever read, through LegacyKeychain, to migrate files an
// older build wrote with safeStorage.

const (
	secureMagic        = "PGV1"
	secureKeyFile      = "storage-key.bin"
	secureKeyBytes     = 32
	secureIVBytes      = 12
	secureTagBytes     = 16
	secureManifestFile = ".secure-manifest.json"
)

// LegacyKeychain decrypts a secret an older build wrote through Electron's
// safeStorage (DPAPI on Windows, libsecret on Linux). ok is false when it
// cannot do so without asking the user.
type LegacyKeychain interface {
	Decrypt(data []byte) (value string, ok bool)
}

// SecureStore reads and writes secrets encrypted at rest. Writes to one
// path are serialized; reads are not, and never see a torn file because
// every write is a rename.
type SecureStore struct {
	keychain LegacyKeychain

	mu     sync.Mutex
	queues map[string]chan struct{} // per-path tail of the write queue
}

// NewSecureStore returns a store migrating safeStorage files through
// keychain; nil means no keychain (they are kept, but not read).
func NewSecureStore(keychain LegacyKeychain) *SecureStore {
	return &SecureStore{keychain: keychain, queues: map[string]chan struct{}{}}
}

var (
	defaultSecureStoreOnce sync.Once
	defaultSecureStore     *SecureStore
)

// DefaultSecureStore is the process-wide store, as the TS module's state is
// per process, using this platform's LegacyKeychain.
func DefaultSecureStore() *SecureStore {
	defaultSecureStoreOnce.Do(func() { defaultSecureStore = NewSecureStore(DefaultLegacyKeychain()) })
	return defaultSecureStore
}

// WriteSecret writes value encrypted at rest with the default store.
func WriteSecret(filePath, value string) error {
	return DefaultSecureStore().WriteSecret(filePath, value)
}

// ReadSecret reads a secret with the default store.
func ReadSecret(filePath string) (string, bool) { return DefaultSecureStore().ReadSecret(filePath) }

// looksSafeStorageEncrypted: Chromium's "v10"/"v11" prefixes, or a raw
// DPAPI blob (version 1, little-endian). Never call safeStorage itself to
// find out: on macOS every entry point to it, reads included, prompts for
// the keychain password on each launch.
func looksSafeStorageEncrypted(data []byte) bool {
	if bytes.HasPrefix(data, []byte("v10")) || bytes.HasPrefix(data, []byte("v11")) {
		return true
	}
	return len(data) > 4 && data[0] == 0x01 && data[1] == 0x00 && data[2] == 0x00 && data[3] == 0x00
}

// enqueueWrite: per-path write queues so concurrent writeSecret calls on the
// same file (e.g. saveSession racing a re-login) serialize instead of
// interleaving, in the order they were made.
func (s *SecureStore) enqueueWrite(filePath string, task func() error) error {
	s.mu.Lock()
	prior := s.queues[filePath]
	done := make(chan struct{})
	s.queues[filePath] = done
	s.mu.Unlock()

	if prior != nil {
		<-prior
	}
	err := task()
	close(done)

	s.mu.Lock()
	if s.queues[filePath] == done {
		delete(s.queues, filePath)
	}
	s.mu.Unlock()
	return err
}

func writeFileAtomic(filePath string, data []byte, mode os.FileMode) error {
	tmpPath := filepath.Join(filepath.Dir(filePath),
		fmt.Sprintf(".%s.%d.%d.tmp", filepath.Base(filePath), os.Getpid(), time.Now().UnixMilli()))
	if err := os.WriteFile(tmpPath, data, mode); err != nil {
		return err
	}
	return os.Rename(tmpPath, filePath)
}

// loadManifest returns the managed names in their stored order; anything
// unreadable reads as none.
func loadManifest(dir string) []string {
	raw, err := os.ReadFile(filepath.Join(dir, secureManifestFile))
	if err != nil {
		return nil
	}
	parsed, err := clientkit.DecodeOrderedJSON([]byte(clientkit.DecodeUTF8Lossy(raw)))
	if err != nil {
		return nil
	}
	list, ok := parsed.([]any)
	if !ok {
		return nil
	}
	var names []string
	seen := map[string]bool{}
	for _, n := range list {
		if s, ok := n.(string); ok && !seen[s] {
			seen[s] = true
			names = append(names, s)
		}
	}
	return names
}

func manifestHas(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// markManaged marks a file as "known encrypted" so a future plaintext
// replacement is rejected instead of trusted as an unmigrated legacy file.
func markManaged(dir, basename string) error {
	manifest := loadManifest(dir)
	if manifestHas(manifest, basename) {
		return nil
	}
	manifest = append(manifest, basename)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	list := make([]any, len(manifest))
	for i, n := range manifest {
		list[i] = n
	}
	text, _ := clientkit.StringifyJSON(list)
	return writeFileAtomic(filepath.Join(dir, secureManifestFile), []byte(text), 0o600)
}

// loadKey: only ENOENT is "no key yet". A key we merely failed to read must
// not reach loadOrCreateKey as missing, which would mint over it and orphan
// every .dat. A wrong-length key reads as none.
func loadKey(dir string) ([]byte, error) {
	existing, err := os.ReadFile(filepath.Join(dir, secureKeyFile))
	if err != nil {
		if isMissingFile(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(existing) != secureKeyBytes {
		return nil, nil
	}
	return existing, nil
}

// loadOrCreateKey is only called from the write path: it mints a key when
// missing, and self-heals a corrupt (wrong-length) key file instead of
// rejecting writes forever.
func loadOrCreateKey(dir string) ([]byte, error) {
	existing, err := loadKey(dir)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key := make([]byte, secureKeyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(filepath.Join(dir, secureKeyFile), key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func encryptLocal(key []byte, value string) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	iv := make([]byte, secureIVBytes)
	if _, err := rand.Read(iv); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nil, iv, []byte(value), nil) // body || tag
	body, tag := sealed[:len(sealed)-secureTagBytes], sealed[len(sealed)-secureTagBytes:]
	out := make([]byte, 0, len(secureMagic)+secureIVBytes+secureTagBytes+len(body))
	out = append(out, secureMagic...)
	out = append(out, iv...)
	out = append(out, tag...)
	return append(out, body...), nil
}

var errSecretTooShort = errors.New("secret is shorter than its header")

// decryptLocal requires the full 12-byte IV and 16-byte tag. Node would
// also try a file cut short inside the tag with the truncated tag; such a
// file is damaged either way, and refusing it is the stricter reading.
func decryptLocal(key, data []byte) (string, error) {
	header := len(secureMagic) + secureIVBytes + secureTagBytes
	if len(data) < header {
		return "", errSecretTooShort
	}
	iv := data[len(secureMagic) : len(secureMagic)+secureIVBytes]
	tag := data[len(secureMagic)+secureIVBytes : header]
	body := data[header:]
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, iv, append(append([]byte{}, body...), tag...), nil)
	if err != nil {
		return "", err
	}
	return clientkit.DecodeUTF8Lossy(plain), nil
}

func (s *SecureStore) writeSecretNow(filePath, value string) error {
	dir := filepath.Dir(filePath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	key, err := loadOrCreateKey(dir)
	if err != nil {
		return err
	}
	sealed, err := encryptLocal(key, value)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filePath, sealed, 0o600); err != nil {
		return err
	}
	return markManaged(dir, filepath.Base(filePath))
}

// WriteSecret writes value encrypted at rest, creating the directory if needed.
func (s *SecureStore) WriteSecret(filePath, value string) error {
	return s.enqueueWrite(filePath, func() error { return s.writeSecretNow(filePath, value) })
}

// ReadSecret reads a secret written by WriteSecret; ok is false when it is
// missing or unreadable.
func (s *SecureStore) ReadSecret(filePath string) (string, bool) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", false
	}

	dir := filepath.Dir(filePath)
	basename := filepath.Base(filePath)

	if bytes.HasPrefix(data, []byte(secureMagic)) {
		key, err := loadKey(dir)
		if err != nil || key == nil {
			return "", false
		}
		value, err := decryptLocal(key, data)
		if err != nil {
			return "", false
		}
		return value, true
	}

	// Written by an older build through the OS keychain. Migrated where that
	// decrypts silently, and otherwise left alone rather than destroyed.
	if looksSafeStorageEncrypted(data) {
		if s.keychain != nil {
			if recovered, ok := s.keychain.Decrypt(data); ok {
				_ = s.WriteSecret(filePath, recovered)
				return recovered, true
			}
		}
		_ = markManaged(dir, basename)
		return "", false
	}

	// Anything else is only trusted as pre-encryption legacy plaintext the
	// very first time we see it; once managed, a plaintext file is a forgery.
	if manifestHas(loadManifest(dir), basename) {
		return "", false
	}

	value := clientkit.DecodeUTF8Lossy(data)
	_ = s.WriteSecret(filePath, value)
	return value, true
}
