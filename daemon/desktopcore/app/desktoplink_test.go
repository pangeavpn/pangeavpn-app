package app

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

// Shared with PangeaWebsite's sealing tests (and desktopLink.test.ts).
const (
	vectorPrivateHex = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	vectorK          = "wwb7DvK_i3-TutmBVfo32ux02wxMvtpsbx26nTZVglI"
	vectorSealed     = "pdl1.20glfhI3l2p0rYz-3KACE0CP6JrGJR8bkwJF8kK1wxo.w8PDw8PDw8PDw8PD.YgANvB5ipYXZbVrZfu7PSkyZ5JMedQr9bmyXLknqso-07qQNS7BGMqjtpsDQdQLYHC_sb__O68Vu"
)

func vectorKeys(t *testing.T) DesktopLinkKeys {
	raw, _ := hex.DecodeString(vectorPrivateHex)
	keys, err := DesktopLinkKeysFromRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

// seal is the website's side, as desktopLink.test.ts does it.
func seal(t *testing.T, keys DesktopLinkKeys, payload string) string {
	eph, _ := ecdh.X25519().GenerateKey(rand.Reader)
	app, _ := ecdh.X25519().NewPublicKey(keys.PublicKey)
	shared, _ := eph.ECDH(app)
	ephPub := eph.PublicKey().Bytes()
	key, _ := hkdf.Key(sha256.New, shared, append(append([]byte{}, ephPub...), keys.PublicKey...), "pangea-desktop-link v1", 32)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	ct := gcm.Seal(nil, nonce, []byte(payload), []byte("pangea-desktop-link v1"))
	enc := base64.RawURLEncoding.EncodeToString
	return "pdl1." + enc(ephPub) + "." + enc(nonce) + "." + enc(ct)
}

func TestDesktopLinkVector(t *testing.T) {
	keys := vectorKeys(t)
	if keys.K != vectorK {
		t.Fatalf("k = %s", keys.K)
	}
	if got, err := OpenDesktopLinkSeal(vectorSealed, keys); err != nil || got != "ABCDEFGHJKMNPQRSTVWXYZ01" {
		t.Fatalf("got %q, %v", got, err)
	}
	if got := DesktopLinkPairingCode(keys.PublicKey); got != "297 264" {
		t.Fatalf("pairing code %q", got)
	}
}

func TestDesktopLinkSealRejects(t *testing.T) {
	keys := vectorKeys(t)
	parts := strings.Split(vectorSealed, ".")
	cases := map[string]any{
		"not a sealed credential":          42,
		"unknown seal format":              "pdl2." + parts[1] + "." + parts[2] + "." + parts[3],
		"bad ephemeral key length":         "pdl1." + parts[1][:40] + "." + parts[2] + "." + parts[3],
		"malformed ciphertext":             "pdl1." + parts[1] + "." + parts[2] + "." + parts[3] + "==",
		"ciphertext too short":             "pdl1." + parts[1] + "." + parts[2] + ".AAAA",
		"sealed credential did not open":   "pdl1." + parts[1] + "." + parts[2] + "." + "Z" + parts[3][1:],
		"sealed payload is not JSON":       seal(t, keys, "not json"),
		"sealed payload has no credential": seal(t, keys, `{"credential":"`+strings.Repeat("A", 65)+`"}`),
	}
	for want, sealed := range cases {
		_, err := OpenDesktopLinkSeal(sealed, keys)
		var se *DesktopLinkSealError
		if !errors.As(err, &se) || se.Message != want {
			t.Errorf("%s: got %v", want, err)
		}
	}
	// A lone trailing base64url character is dropped, as Node does: 44
	// characters decode to 33 bytes, and a 45th lone character is dropped.
	for _, extra := range []string{"A", "AB"} {
		if _, err := OpenDesktopLinkSeal("pdl1."+parts[1]+extra+"."+parts[2]+"."+parts[3], keys); err == nil || err.Error() != "bad ephemeral key length" {
			t.Errorf("key + %q: %v", extra, err)
		}
	}
	if got := nodeBase64URL("QUJD" + "R"); string(got) != "ABC" {
		t.Errorf("a lone trailing character is dropped: %q", got)
	}
	wrap := make([]byte, 32)
	_, _ = rand.Read(wrap)
	got, err := OpenDesktopLinkNamesWrap(seal(t, keys, `{"namesWrap":"`+base64.RawURLEncoding.EncodeToString(wrap)+`"}`), keys)
	if err != nil || !bytes.Equal(got, wrap) {
		t.Errorf("names wrap: %v", err)
	}
}

func TestDesktopLinkCodes(t *testing.T) {
	for in, want := range map[string]string{"7K3MQ-9XA2P": "7K3MQ9XA2P", " 7k3mq 9xa2p ": "7K3MQ9XA2P", "OIL00-11111": "0110011111", "7K3MQ9XA2U": ""} {
		got, ok := NormalizeDesktopLinkCode(in)
		if got != want || ok != (want != "") {
			t.Errorf("normalize %q = %q, %v", in, got, ok)
		}
	}
	for in, want := range map[string]string{"7k3m": "7K3M", "7k3mq9": "7K3MQ-9", "7K3MQ-9XA2P-EXTRA": "7K3MQ-9XA2P", "7K3MQ 9U!A": "7K3MQ-9A"} {
		if got := FormatDesktopLinkCodeInput(in); got != want {
			t.Errorf("format %q = %q", in, got)
		}
	}
	if got := BuildDesktopLinkURL("a b+/", "s~", "51234"); got != "https://pangeavpn.org/app/link-desktop?k=a+b%2B%2F&s=s%7E&p=51234" {
		t.Errorf("url %q", got)
	}
}
