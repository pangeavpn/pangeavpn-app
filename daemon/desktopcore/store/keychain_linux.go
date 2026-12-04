//go:build linux

package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1"
	"errors"

	"github.com/godbus/dbus/v5"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// LibsecretKeychain decrypts what Electron's safeStorage wrote on Linux:
// "v10" under Chromium's fixed "peanuts" password, "v11" under the password
// Chromium keeps in the Secret Service (libsecret). Both are AES-128-CBC
// with a PBKDF2-SHA1 key (salt "saltysalt", 1 iteration) and an IV of 16
// spaces. Only an unlocked keyring is read: unlocking would prompt, and the
// TS reads the keychain only where that is silent.
type LibsecretKeychain struct {
	// Application is the libsecret "application" attribute Electron stored
	// its password under: the app's productName.
	Application string
	// lookup returns the v11 password; nil uses the session bus.
	lookup func(application string) ([]byte, error)
}

// DefaultLegacyKeychain reads the Electron build's item ("PangeaVPN").
func DefaultLegacyKeychain() LegacyKeychain {
	return LibsecretKeychain{Application: "PangeaVPN"}
}

const libsecretSchema = "chrome_libsecret_os_crypt_password_v2"

// Decrypt implements LegacyKeychain.
func (k LibsecretKeychain) Decrypt(data []byte) (string, bool) {
	var password []byte
	switch {
	case bytes.HasPrefix(data, []byte("v10")):
		password = []byte("peanuts")
	case bytes.HasPrefix(data, []byte("v11")):
		lookup := k.lookup
		if lookup == nil {
			lookup = secretServicePassword
		}
		p, err := lookup(k.Application)
		if err != nil {
			return "", false
		}
		password = p
	default:
		return "", false
	}
	plain, err := chromiumCBCDecrypt(password, data[3:])
	if err != nil {
		return "", false
	}
	return clientkit.DecodeUTF8Lossy(plain), true
}

func chromiumCBCDecrypt(password, body []byte) ([]byte, error) {
	key, err := pbkdf2.Key(sha1.New, string(password), []byte("saltysalt"), 1, 16)
	if err != nil {
		return nil, err
	}
	if len(body) == 0 || len(body)%aes.BlockSize != 0 {
		return nil, errors.New("ciphertext is not whole blocks")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	plain := make([]byte, len(body))
	cipher.NewCBCDecrypter(block, bytes.Repeat([]byte(" "), aes.BlockSize)).CryptBlocks(plain, body)
	pad := int(plain[len(plain)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(plain) {
		return nil, errors.New("bad padding")
	}
	for _, b := range plain[len(plain)-pad:] {
		if int(b) != pad {
			return nil, errors.New("bad padding")
		}
	}
	return plain[:len(plain)-pad], nil
}

// secretServicePassword reads Chromium's safe-storage password from an
// unlocked collection over D-Bus (org.freedesktop.secrets).
func secretServicePassword(application string) ([]byte, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil, err
	}
	service := conn.Object("org.freedesktop.secrets", "/org/freedesktop/secrets")

	var output dbus.Variant
	var session dbus.ObjectPath
	if err := service.Call("org.freedesktop.Secret.Service.OpenSession", 0, "plain", dbus.MakeVariant("")).Store(&output, &session); err != nil {
		return nil, err
	}
	defer conn.Object("org.freedesktop.secrets", session).Call("org.freedesktop.Secret.Session.Close", 0)

	var unlocked, locked []dbus.ObjectPath
	attrs := map[string]string{"xdg:schema": libsecretSchema, "application": application}
	if err := service.Call("org.freedesktop.Secret.Service.SearchItems", 0, attrs).Store(&unlocked, &locked); err != nil {
		return nil, err
	}
	if len(unlocked) == 0 {
		return nil, errors.New("no unlocked safe-storage password")
	}

	type secret struct {
		Session     dbus.ObjectPath
		Parameters  []byte
		Value       []byte
		ContentType string
	}
	var secrets map[dbus.ObjectPath]secret
	if err := service.Call("org.freedesktop.Secret.Service.GetSecrets", 0, unlocked[:1], session).Store(&secrets); err != nil {
		return nil, err
	}
	s, ok := secrets[unlocked[0]]
	if !ok {
		return nil, errors.New("safe-storage password not returned")
	}
	return s.Value, nil
}
