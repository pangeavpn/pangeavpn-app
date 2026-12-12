package mobile

// Browser sign-in, the app's half of the website's "desktop link" (protocol
// v1). The website seals this app's own sign-in token to a key only this
// process holds, so the code that travels through the browser, the hub and the
// website's database is useless on its own. The byte formats are shared with
// the website, the hub and the desktop app: change them together.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	browserLinkPage        = "https://pangeavpn.org/app/link-desktop"
	browserLinkRedeemRoute = "/api/client/desktop-link/redeem"
	appTokenRevokeRoute    = "/api/client/app-token/revoke"
	// browserLinkScheme is where the website sends the browser back; the host's
	// web sign-in sheet claims it, so it is registered nowhere.
	browserLinkScheme = "pangeavpn"
	browserLinkHost   = "signin"
	// The website's code lasts five minutes; the page can sit open longer before Continue.
	browserLinkTTL  = 10 * time.Minute
	maxSealedLength = 4096
	maxCallbackSize = 2048
)

var (
	browserSealInfo = []byte("pangea-desktop-link v1")
	browserPairInfo = []byte("pangea-desktop-link pair v1")

	appTokenPattern    = regexp.MustCompile(`^pgt1_[A-Za-z0-9_-]{43}$`)
	linkCodePattern    = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{10}$`)
	namesWrapPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	base64URLPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	linkCodeSeparators = strings.NewReplacer(" ", "", "-", "")

	// The host maps these markers; none carries the code, the state or the token.
	errBrowserLinkNone     = errors.New("BROWSER_SIGNIN_EXPIRED: no browser sign-in is waiting")
	errBrowserLinkExpired  = errors.New("BROWSER_SIGNIN_EXPIRED: the browser sign-in took too long")
	errBrowserLinkCallback = errors.New("BROWSER_SIGNIN_INVALID: the browser did not return this sign-in")
	errBrowserLinkCode     = errors.New("BROWSER_SIGNIN_INVALID: the sign-in code was not accepted")
	errBrowserLinkSeal     = errors.New("BROWSER_SIGNIN_INVALID: the sealed sign-in did not open")
)

// isAppToken is true for a per-app sign-in token, which stands in for the
// account number on every hub route. Tokens are case-sensitive: never normalize.
func isAppToken(credential string) bool {
	return appTokenPattern.MatchString(credential)
}

// browserLink is one sign-in waiting on the browser.
type browserLink struct {
	private  *ecdh.PrivateKey
	public   []byte
	state    string
	returnTo string
	started  time.Time
}

func newBrowserLink(returnTo string, now time.Time) (*browserLink, error) {
	private, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	state := make([]byte, 32)
	if _, err := rand.Read(state); err != nil {
		return nil, err
	}
	return browserLinkFrom(private, base64.RawURLEncoding.EncodeToString(state), returnTo, now), nil
}

func browserLinkFrom(private *ecdh.PrivateKey, state, returnTo string, now time.Time) *browserLink {
	return &browserLink{
		private:  private,
		public:   private.PublicKey().Bytes(),
		state:    state,
		returnTo: returnTo,
		started:  now,
	}
}

// pageURL is the website page that approves this sign-in. r names where the
// page sends the browser afterwards; the website holds the list, not this URL.
func (l *browserLink) pageURL() string {
	query := url.Values{}
	query.Set("k", base64.RawURLEncoding.EncodeToString(l.public))
	query.Set("s", l.state)
	query.Set("r", l.returnTo)
	return browserLinkPage + "?" + query.Encode()
}

// pairingCode is six digits shown here and on the website, so the user can see
// the browser is approving this app and not one somebody else started.
func (l *browserLink) pairingCode() string {
	h := sha256.New()
	h.Write(browserPairInfo)
	h.Write(l.public)
	digits := fmt.Sprintf("%06d", binary.BigEndian.Uint32(h.Sum(nil))%1_000_000)
	return digits[:3] + " " + digits[3:]
}

func (l *browserLink) expired(now time.Time) bool {
	return now.Sub(l.started) > browserLinkTTL
}

// codeFromCallback reads the code out of pangeavpn://signin?code=…&state=…,
// refusing a callback that is not this sign-in's.
func (l *browserLink) codeFromCallback(callback string) (string, error) {
	if len(callback) > maxCallbackSize {
		return "", errBrowserLinkCallback
	}
	parsed, err := url.Parse(strings.TrimSpace(callback))
	if err != nil || !strings.EqualFold(parsed.Scheme, browserLinkScheme) || !strings.EqualFold(parsed.Host, browserLinkHost) {
		return "", errBrowserLinkCallback
	}
	query := parsed.Query()
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(l.state)) != 1 {
		return "", errBrowserLinkCallback
	}
	code, ok := normalizeLinkCode(query.Get("code"))
	if !ok {
		return "", errBrowserLinkCallback
	}
	return code, nil
}

// normalizeLinkCode folds a code the way account numbers are: spaces, dashes,
// case and the O/I/L lookalikes.
func normalizeLinkCode(input string) (string, bool) {
	if len(input) > 32 {
		return "", false
	}
	code := lookAlikeDigits.Replace(strings.ToUpper(linkCodeSeparators.Replace(strings.TrimSpace(input))))
	return code, linkCodePattern.MatchString(code)
}

func sealPart(value string, size int) ([]byte, bool) {
	if !base64URLPattern.MatchString(value) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || (size >= 0 && len(raw) != size) {
		return nil, false
	}
	return raw, true
}

// open opens a `pdl1.<ephemeral key>.<nonce>.<ciphertext>` blob sealed to this
// sign-in's key: X25519, HKDF-SHA256 salted with both public keys, AES-256-GCM.
func (l *browserLink) open(sealed string) ([]byte, error) {
	parts := strings.Split(sealed, ".")
	if len(sealed) > maxSealedLength || len(parts) != 4 || parts[0] != "pdl1" {
		return nil, errBrowserLinkSeal
	}
	ephPub, okKey := sealPart(parts[1], 32)
	nonce, okNonce := sealPart(parts[2], 12)
	body, okBody := sealPart(parts[3], -1)
	if !okKey || !okNonce || !okBody || len(body) < 17 {
		return nil, errBrowserLinkSeal
	}
	eph, err := ecdh.X25519().NewPublicKey(ephPub)
	if err != nil {
		return nil, errBrowserLinkSeal
	}
	shared, err := l.private.ECDH(eph)
	if err != nil {
		return nil, errBrowserLinkSeal
	}
	salt := append(append([]byte{}, ephPub...), l.public...)
	key, err := hkdf.Key(sha256.New, shared, salt, string(browserSealInfo), 32)
	if err != nil {
		return nil, errBrowserLinkSeal
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errBrowserLinkSeal
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, errBrowserLinkSeal
	}
	plain, err := gcm.Open(nil, nonce, body, browserSealInfo)
	if err != nil {
		return nil, errBrowserLinkSeal
	}
	return plain, nil
}

// appToken opens the sealed credential. Only an app token is accepted: the
// website never sends an account number this way.
func (l *browserLink) appToken(sealed string) (string, error) {
	plain, err := l.open(sealed)
	if err != nil {
		return "", err
	}
	var payload struct {
		Credential string `json:"credential"`
	}
	if json.Unmarshal(plain, &payload) != nil || !isAppToken(payload.Credential) {
		return "", errBrowserLinkSeal
	}
	return payload.Credential, nil
}

// namesWrap opens the browser's sealed device-names wrap key, nil when there
// is none or it does not open: names then fall back to labels.
func (l *browserLink) namesWrap(sealed string) []byte {
	if sealed == "" {
		return nil
	}
	plain, err := l.open(sealed)
	if err != nil {
		return nil
	}
	var payload struct {
		NamesWrap string `json:"namesWrap"`
	}
	if json.Unmarshal(plain, &payload) != nil || !namesWrapPattern.MatchString(payload.NamesWrap) {
		return nil
	}
	key, err := base64.RawURLEncoding.DecodeString(payload.NamesWrap)
	if err != nil || len(key) != 32 {
		return nil
	}
	return key
}

// accountWrapKey is the key that unwraps the account's device-names key: from
// the account number when that is the credential, else the one the browser
// handed over at sign-in.
func accountWrapKey(credential, storedWrap string) []byte {
	if key := numberWrapKey(credential); key != nil {
		return key
	}
	if !isAppToken(credential) {
		return nil
	}
	key, err := base64.RawURLEncoding.DecodeString(storedWrap)
	if err != nil || len(key) != 32 {
		return nil
	}
	return key
}
