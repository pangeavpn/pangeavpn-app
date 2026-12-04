//go:build windows

package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestDPAPIKeychainReadsRawBlobsAndV10(t *testing.T) {
	blob, err := dpapiProtect([]byte("legacy-secret"))
	if err != nil {
		t.Skipf("DPAPI unavailable: %v", err)
	}
	if !looksSafeStorageEncrypted(blob) {
		t.Fatalf("a DPAPI blob must look like safeStorage: %x", blob[:4])
	}
	k := DPAPIKeychain{}
	if v, ok := k.Decrypt(blob); !ok || v != "legacy-secret" {
		t.Fatalf("raw blob: %q %v", v, ok)
	}

	// "v10": AES-256-GCM under the DPAPI-wrapped key in Local State.
	key := make([]byte, 32)
	rand.Read(key)
	wrapped, err := dpapiProtect(key)
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "Local State")
	os.WriteFile(state, []byte(`{"os_crypt":{"encrypted_key":"`+base64.StdEncoding.EncodeToString(append([]byte("DPAPI"), wrapped...))+`"}}`), 0o600)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	rand.Read(nonce)
	data := append(append([]byte("v10"), nonce...), gcm.Seal(nil, nonce, []byte("chromium-secret"), nil)...)
	k.LocalStatePath = state
	if v, ok := k.Decrypt(data); !ok || v != "chromium-secret" {
		t.Fatalf("v10: %q %v", v, ok)
	}
	if _, ok := (DPAPIKeychain{}).Decrypt(data); ok {
		t.Fatal("v10 decrypted without Local State")
	}
	if _, ok := k.Decrypt([]byte("v10opaque")); ok {
		t.Fatal("garbage decrypted")
	}
}
