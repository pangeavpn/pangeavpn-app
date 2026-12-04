//go:build windows

package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// DPAPIKeychain decrypts what Electron's safeStorage wrote on Windows:
// either a raw DPAPI blob (older Chromium), or "v10" | 12-byte nonce |
// AES-256-GCM ciphertext and tag, under the key Chromium keeps
// DPAPI-protected in the app's "Local State" file. DPAPI is bound to the
// user's logon and never prompts, which is why the TS reads it at all.
type DPAPIKeychain struct {
	// LocalStatePath is the Electron build's userData\Local State.
	LocalStatePath string
}

// DefaultLegacyKeychain reads the Electron build's userData
// (%APPDATA%\PangeaVPN, its productName).
func DefaultLegacyKeychain() LegacyKeychain {
	dir, err := os.UserConfigDir()
	if err != nil {
		return DPAPIKeychain{}
	}
	return DPAPIKeychain{LocalStatePath: filepath.Join(dir, "PangeaVPN", "Local State")}
}

// Decrypt implements LegacyKeychain.
func (k DPAPIKeychain) Decrypt(data []byte) (string, bool) {
	if bytes.HasPrefix(data, []byte("v10")) {
		key, err := k.masterKey()
		if err != nil || len(data) < 3+12+16 {
			return "", false
		}
		block, err := aes.NewCipher(key)
		if err != nil {
			return "", false
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return "", false
		}
		plain, err := gcm.Open(nil, data[3:15], data[15:], nil)
		if err != nil {
			return "", false
		}
		return clientkit.DecodeUTF8Lossy(plain), true
	}
	plain, err := dpapiUnprotect(data)
	if err != nil {
		return "", false
	}
	return clientkit.DecodeUTF8Lossy(plain), true
}

func (k DPAPIKeychain) masterKey() ([]byte, error) {
	if k.LocalStatePath == "" {
		return nil, errors.New("no Local State")
	}
	raw, err := os.ReadFile(k.LocalStatePath)
	if err != nil {
		return nil, err
	}
	var state struct {
		OSCrypt struct {
			EncryptedKey string `json:"encrypted_key"`
		} `json:"os_crypt"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, err
	}
	wrapped, err := base64.StdEncoding.DecodeString(state.OSCrypt.EncryptedKey)
	if err != nil || !bytes.HasPrefix(wrapped, []byte("DPAPI")) {
		return nil, errors.New("no DPAPI-wrapped key in Local State")
	}
	key, err := dpapiUnprotect(wrapped[len("DPAPI"):])
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, errors.New("Local State key is not 256 bits")
	}
	return key, nil
}

// dpapiUnprotect is CryptUnprotectData for this user, never showing UI.
func dpapiUnprotect(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty DPAPI blob")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}

// dpapiProtect is CryptProtectData, for tests.
func dpapiProtect(data []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return bytes.Clone(unsafe.Slice(out.Data, out.Size)), nil
}
