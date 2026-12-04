package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/desktopLink.ts: browser sign-in ("desktop link",
// protocol v1). The website seals the account credential to a key that only
// this process holds, so the code that travels through the browser, the hub
// and the website's database is useless on its own.

const (
	DesktopLinkOrigin      = "https://pangeavpn.org"
	DesktopLinkPath        = "/app/link-desktop"
	DesktopLinkRedeemRoute = "/api/client/desktop-link/redeem"
)

var (
	sealInfo = []byte("pangea-desktop-link v1")
	pairInfo = []byte("pangea-desktop-link pair v1")
)

const (
	sealPrefix          = "pdl1"
	maxCredentialLength = 64
)

var (
	crockfordCode  = clientkit.MustCompileJS(`^[0-9A-HJKMNP-TV-Z]{10}$`, "")
	codeSeparators = clientkit.MustCompileJS(`[\s-]`, "g")
	notCrockford   = clientkit.MustCompileJS(`[^0-9A-HJKMNP-TV-Z]`, "g")
	base64URLPart  = clientkit.MustCompileJS(`^[A-Za-z0-9_-]+$`, "")
	namesWrapText  = clientkit.MustCompileJS(`^[A-Za-z0-9_-]{43}$`, "")
)

// DesktopLinkKeys is this sign-in's X25519 keypair.
type DesktopLinkKeys struct {
	Private *ecdh.PrivateKey
	// PublicKey is the raw 32-byte X25519 public key.
	PublicKey []byte
	// K is PublicKey as unpadded base64url: the `k` URL parameter.
	K string
}

func keysFrom(private *ecdh.PrivateKey) DesktopLinkKeys {
	pub := private.PublicKey().Bytes()
	return DesktopLinkKeys{Private: private, PublicKey: pub, K: base64.RawURLEncoding.EncodeToString(pub)}
}

// GenerateDesktopLinkKeys makes a fresh keypair.
func GenerateDesktopLinkKeys() (DesktopLinkKeys, error) {
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return DesktopLinkKeys{}, err
	}
	return keysFrom(private), nil
}

// DesktopLinkKeysFromRaw rebuilds the keypair from a raw 32-byte private
// key, for test vectors.
func DesktopLinkKeysFromRaw(rawPrivateKey []byte) (DesktopLinkKeys, error) {
	if len(rawPrivateKey) != 32 {
		return DesktopLinkKeys{}, fmt.Errorf("X25519 private key must be 32 bytes")
	}
	private, err := ecdh.X25519().NewPrivateKey(rawPrivateKey)
	if err != nil {
		return DesktopLinkKeys{}, err
	}
	return keysFrom(private), nil
}

// NewDesktopLinkState is 32 random bytes, unpadded base64url: the `s` URL
// parameter.
func NewDesktopLinkState() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// BuildDesktopLinkURL is the website page that approves this sign-in; port
// is the loopback port as decimal text (String(port) in the TS).
func BuildDesktopLinkURL(k, state, port string) string {
	return DesktopLinkOrigin + DesktopLinkPath + "?k=" + formEncode(k) + "&s=" + formEncode(state) + "&p=" + formEncode(port)
}

// formEncode is URLSearchParams' application/x-www-form-urlencoded byte
// serializer: alphanumerics and *-._ stay, space is +, the rest is %XX.
func formEncode(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '*', c == '-', c == '.', c == '_':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// DesktopLinkPairingCode is six digits shown both here and on the website,
// so the user can check the browser is approving *this* app and not one an
// attacker started.
func DesktopLinkPairingCode(publicKey []byte) string {
	h := sha256.New()
	h.Write(pairInfo)
	h.Write(publicKey)
	digits := fmt.Sprintf("%06d", binary.BigEndian.Uint32(h.Sum(nil))%1_000_000)
	return digits[:3] + " " + digits[3:]
}

// cleanCode is the normalisation both code functions share: no whitespace
// or dashes, JS toUpperCase, then the O/I/L lookalikes.
func cleanCode(input string) string {
	code := clientkit.JSToUpperCase(codeSeparators.Replace(input, ""))
	code = strings.ReplaceAll(code, "O", "0")
	code = strings.ReplaceAll(code, "I", "1")
	return strings.ReplaceAll(code, "L", "1")
}

// NormalizeDesktopLinkCode normalises a typed or redirected code the way
// account numbers are (spaces, dashes, case, O/I/L lookalikes); ok is false
// when it isn't one.
func NormalizeDesktopLinkCode(input string) (string, bool) {
	if clientkit.JSLength(input) > 32 {
		return "", false
	}
	code := cleanCode(input)
	if !crockfordCode.Test(code) {
		return "", false
	}
	return code, true
}

// FormatDesktopLinkCodeInput is `XXXXX-XXXXX` as the user types it;
// tolerant of partial input.
func FormatDesktopLinkCodeInput(input string) string {
	raw := notCrockford.Replace(cleanCode(input), "")
	if len(raw) > 10 { // only ASCII is left, so bytes are UTF-16 units
		raw = raw[:10]
	}
	if len(raw) > 5 {
		return raw[:5] + "-" + raw[5:]
	}
	return raw
}

// DesktopLinkCodeError: the hub/website said no to this code: unknown,
// used, or expired (one answer for all three, by design).
type DesktopLinkCodeError struct{ Message string }

func (e *DesktopLinkCodeError) Error() string { return e.Message }

// NewDesktopLinkCodeError has the TS's default message.
func NewDesktopLinkCodeError() *DesktopLinkCodeError {
	return &DesktopLinkCodeError{Message: "browser sign-in code was not accepted"}
}

// DesktopLinkSealError is a sealed blob that is malformed or will not open.
type DesktopLinkSealError struct{ Message string }

func (e *DesktopLinkSealError) Error() string { return e.Message }

func sealError(message string) error { return &DesktopLinkSealError{Message: message} }

// nodeBase64URL is Buffer.from(value, "base64url") for text that is
// already only base64url characters: a trailing lone character is dropped
// and leftover bits are ignored, as Node does.
func nodeBase64URL(value string) []byte {
	if len(value)%4 == 1 {
		value = value[:len(value)-1]
	}
	out, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil
	}
	return out
}

func sealPart(value string, size int, what string) ([]byte, error) {
	if !base64URLPart.Test(value) {
		return nil, sealError("malformed " + what)
	}
	buf := nodeBase64URL(value)
	if size >= 0 && len(buf) != size {
		return nil, sealError("bad " + what + " length")
	}
	return buf, nil
}

// openSealedJSON opens a `pdl1.` blob sealed to keys and parses the JSON
// inside. sealed is whatever the hub sent: only a string can be one.
func openSealedJSON(sealed any, keys DesktopLinkKeys) (any, error) {
	text, ok := sealed.(string)
	if !ok || clientkit.JSLength(text) > 4096 {
		return nil, sealError("not a sealed credential")
	}
	parts := strings.Split(text, ".")
	if len(parts) != 4 || parts[0] != sealPrefix {
		return nil, sealError("unknown seal format")
	}
	ephPub, err := sealPart(parts[1], 32, "ephemeral key")
	if err != nil {
		return nil, err
	}
	nonce, err := sealPart(parts[2], 12, "nonce")
	if err != nil {
		return nil, err
	}
	body, err := sealPart(parts[3], -1, "ciphertext")
	if err != nil {
		return nil, err
	}
	if len(body) < 17 {
		return nil, sealError("ciphertext too short")
	}
	plaintext, err := openSeal(keys, ephPub, nonce, body)
	if err != nil {
		return nil, sealError("sealed credential did not open")
	}
	parsed, err := clientkit.JSONParse([]byte(clientkit.NodeUTF8Decode(plaintext)))
	if err != nil {
		return nil, sealError("sealed payload is not JSON")
	}
	return parsed, nil
}

func openSeal(keys DesktopLinkKeys, ephPub, nonce, body []byte) ([]byte, error) {
	if keys.Private == nil {
		return nil, fmt.Errorf("no private key")
	}
	eph, err := ecdh.X25519().NewPublicKey(ephPub)
	if err != nil {
		return nil, err
	}
	shared, err := keys.Private.ECDH(eph)
	if err != nil {
		return nil, err
	}
	salt := append(append([]byte{}, ephPub...), keys.PublicKey...)
	key, err := hkdf.Key(sha256.New, shared, salt, string(sealInfo), 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, body, sealInfo)
}

// sealedField is `(parsed)?.name`: only an object can carry one.
func sealedField(parsed any, name string) any {
	obj, ok := parsed.(clientkit.JSObject)
	if !ok {
		return nil
	}
	for _, p := range obj {
		if p.Key == name {
			return p.Value
		}
	}
	return nil
}

// OpenDesktopLinkSeal opens a `pdl1.` blob sealed to keys and returns the
// credential inside.
func OpenDesktopLinkSeal(sealed any, keys DesktopLinkKeys) (string, error) {
	parsed, err := openSealedJSON(sealed, keys)
	if err != nil {
		return "", err
	}
	credential, ok := sealedField(parsed, "credential").(string)
	if !ok || credential == "" || clientkit.JSLength(credential) > maxCredentialLength {
		return "", sealError("sealed payload has no credential")
	}
	return credential, nil
}

// OpenDesktopLinkNamesWrap opens the browser's sealed
// `{"namesWrap": <base64url 32 bytes>}`: the key that unwraps the account's
// device-names key, which the server never sees.
func OpenDesktopLinkNamesWrap(sealed any, keys DesktopLinkKeys) ([]byte, error) {
	parsed, err := openSealedJSON(sealed, keys)
	if err != nil {
		return nil, err
	}
	encoded, ok := sealedField(parsed, "namesWrap").(string)
	if !ok || !namesWrapText.Test(encoded) {
		return nil, sealError("sealed payload has no names wrap key")
	}
	key := nodeBase64URL(encoded)
	if len(key) != 32 {
		return nil, sealError("names wrap key is not 32 bytes")
	}
	return key, nil
}
