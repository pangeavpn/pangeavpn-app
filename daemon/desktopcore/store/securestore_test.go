package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

type fakeKeychain map[string]string

func (f fakeKeychain) Decrypt(data []byte) (string, bool) {
	v, ok := f[string(data)]
	return v, ok
}

func TestSecureStoreFormatIsTheElectronOne(t *testing.T) {
	dir := t.TempDir()
	s := NewSecureStore(nil)
	file := filepath.Join(dir, "session.dat")
	if err := s.WriteSecret(file, "PANGEA-SECRET"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(file)
	key, _ := os.ReadFile(filepath.Join(dir, secureKeyFile))
	if !bytes.HasPrefix(raw, []byte("PGV1")) || len(key) != 32 || bytes.Contains(raw, []byte("PANGEA-SECRET")) {
		t.Fatalf("file %x", raw)
	}
	// Decrypt by hand: MAGIC | iv(12) | tag(16) | body, AES-256-GCM.
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, raw[4:16], append(append([]byte{}, raw[32:]...), raw[16:32]...), nil)
	if err != nil || string(plain) != "PANGEA-SECRET" {
		t.Fatalf("layout: %q %v", plain, err)
	}
	manifest, _ := os.ReadFile(filepath.Join(dir, secureManifestFile))
	if string(manifest) != `["session.dat"]` {
		t.Fatalf("manifest %q", manifest)
	}
}

func TestSecureStoreLegacyPlaintextMigratesOnce(t *testing.T) {
	dir := t.TempDir()
	s := NewSecureStore(nil)
	file := filepath.Join(dir, "legacy.dat")
	os.WriteFile(file, []byte("plain-token"), 0o600)
	if v, ok := s.ReadSecret(file); !ok || v != "plain-token" {
		t.Fatalf("got %q %v", v, ok)
	}
	if raw, _ := os.ReadFile(file); !bytes.HasPrefix(raw, []byte("PGV1")) {
		t.Fatal("not migrated")
	}
	os.WriteFile(file, []byte("forged"), 0o600)
	if _, ok := s.ReadSecret(file); ok {
		t.Fatal("plaintext trusted after migration")
	}
}

func TestSecureStoreKeychainMigrationAndRefusal(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "session.dat")
	os.WriteFile(file, []byte("v10secret"), 0o600)
	s := NewSecureStore(fakeKeychain{"v10secret": "recovered"})
	if v, ok := s.ReadSecret(file); !ok || v != "recovered" {
		t.Fatalf("got %q %v", v, ok)
	}
	if v, ok := s.ReadSecret(file); !ok || v != "recovered" {
		t.Fatalf("re-read after migration: %q %v", v, ok)
	}

	other := filepath.Join(dir, "license.dat")
	stored := []byte("v11opaque")
	os.WriteFile(other, stored, 0o600)
	if _, ok := NewSecureStore(nil).ReadSecret(other); ok {
		t.Fatal("undecryptable keychain file read")
	}
	if raw, _ := os.ReadFile(other); !bytes.Equal(raw, stored) {
		t.Fatal("undecryptable keychain file destroyed")
	}
	os.WriteFile(other, []byte("forged"), 0o600)
	if _, ok := NewSecureStore(nil).ReadSecret(other); ok {
		t.Fatal("a discarded keychain file was replaced with plaintext")
	}
}

func TestSecureStoreNeverMintsOverAnUnreadableKey(t *testing.T) {
	dir := t.TempDir()
	s := NewSecureStore(nil)
	file := filepath.Join(dir, "session.dat")
	s.WriteSecret(file, "still-signed-in")
	keyFile := filepath.Join(dir, secureKeyFile)
	key, _ := os.ReadFile(keyFile)
	os.Remove(keyFile)
	os.Mkdir(keyFile, 0o700)
	if err := s.WriteSecret(filepath.Join(dir, "license.dat"), "x"); err == nil {
		t.Fatal("wrote over an unreadable key")
	}
	os.Remove(keyFile)
	os.WriteFile(keyFile, key, 0o600)
	if v, ok := s.ReadSecret(file); !ok || v != "still-signed-in" {
		t.Fatalf("got %q %v", v, ok)
	}
}

func TestSecureStoreSerializesWritesPerPath(t *testing.T) {
	dir := t.TempDir()
	s := NewSecureStore(nil)
	file := filepath.Join(dir, "race.dat")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.WriteSecret(file, "v"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if v, ok := s.ReadSecret(file); !ok || v != "v" {
		t.Fatalf("got %q %v", v, ok)
	}
}
