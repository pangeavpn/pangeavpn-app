//go:build linux

package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"errors"
	"testing"
)

func chromiumCBCEncrypt(t *testing.T, password, plain string) []byte {
	key, _ := pbkdf2.Key(sha1.New, password, []byte("saltysalt"), 1, 16)
	block, _ := aes.NewCipher(key)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	body := append([]byte(plain), bytes.Repeat([]byte{byte(pad)}, pad)...)
	out := make([]byte, len(body))
	cipher.NewCBCEncrypter(block, bytes.Repeat([]byte(" "), 16)).CryptBlocks(out, body)
	return out
}

func TestLibsecretKeychainV10AndV11(t *testing.T) {
	k := LibsecretKeychain{Application: "PangeaVPN", lookup: func(app string) ([]byte, error) {
		if app != "PangeaVPN" {
			return nil, errors.New("wrong item")
		}
		return []byte("from-libsecret"), nil
	}}
	v10 := append([]byte("v10"), chromiumCBCEncrypt(t, "peanuts", "old-secret")...)
	if v, ok := k.Decrypt(v10); !ok || v != "old-secret" {
		t.Fatalf("v10: %q %v", v, ok)
	}
	v11 := append([]byte("v11"), chromiumCBCEncrypt(t, "from-libsecret", "newer-secret")...)
	if v, ok := k.Decrypt(v11); !ok || v != "newer-secret" {
		t.Fatalf("v11: %q %v", v, ok)
	}
	locked := LibsecretKeychain{lookup: func(string) ([]byte, error) { return nil, errors.New("locked") }}
	if _, ok := locked.Decrypt(v11); ok {
		t.Fatal("decrypted without the password")
	}
	if _, ok := k.Decrypt([]byte("v11opaque")); ok {
		t.Fatal("garbage decrypted")
	}
}
