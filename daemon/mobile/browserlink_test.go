package mobile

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
	"net/url"
	"strings"
	"testing"
	"time"
)

// The desktop app's vectors (desktopcore/app/desktoplink_test.go), which the
// website and the hub pin too: all four must change together.
const (
	linkVectorPrivateHex = "a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1a1"
	linkVectorK          = "wwb7DvK_i3-TutmBVfo32ux02wxMvtpsbx26nTZVglI"
	linkVectorSealed     = "pdl1.20glfhI3l2p0rYz-3KACE0CP6JrGJR8bkwJF8kK1wxo.w8PDw8PDw8PDw8PD.YgANvB5ipYXZbVrZfu7PSkyZ5JMedQr9bmyXLknqso-07qQNS7BGMqjtpsDQdQLYHC_sb__O68Vu"
	linkVectorState      = "c3RhdGUtc3RhdGUtc3RhdGUtc3RhdGUtc3RhdGUtc3Q"
	testAppToken         = "pgt1_ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopq"
)

func vectorLink(t *testing.T) *browserLink {
	t.Helper()
	raw, _ := hex.DecodeString(linkVectorPrivateHex)
	private, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	return browserLinkFrom(private, linkVectorState, "ios", time.Unix(1_700_000_000, 0))
}

// sealTo is the website's side.
func sealTo(t *testing.T, link *browserLink, payload string) string {
	t.Helper()
	eph, _ := ecdh.X25519().GenerateKey(rand.Reader)
	app, _ := ecdh.X25519().NewPublicKey(link.public)
	shared, _ := eph.ECDH(app)
	ephPub := eph.PublicKey().Bytes()
	key, _ := hkdf.Key(sha256.New, shared, append(append([]byte{}, ephPub...), link.public...), "pangea-desktop-link v1", 32)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	enc := base64.RawURLEncoding.EncodeToString
	return "pdl1." + enc(ephPub) + "." + enc(nonce) + "." + enc(gcm.Seal(nil, nonce, []byte(payload), []byte("pangea-desktop-link v1")))
}

func TestBrowserLinkMatchesTheSharedVector(t *testing.T) {
	link := vectorLink(t)
	if got := base64.RawURLEncoding.EncodeToString(link.public); got != linkVectorK {
		t.Fatalf("public key %q, want %q", got, linkVectorK)
	}
	plain, err := link.open(linkVectorSealed)
	if err != nil || string(plain) != `{"credential":"ABCDEFGHJKMNPQRSTVWXYZ01"}` {
		t.Fatalf("open = %q, %v", plain, err)
	}
	if got := link.pairingCode(); got != "297 264" {
		t.Fatalf("pairing code %q", got)
	}
}

func TestBrowserLinkPageURLCarriesTheKeyStateAndReturn(t *testing.T) {
	parsed, err := url.Parse(vectorLink(t).pageURL())
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.Scheme + "://" + parsed.Host + parsed.Path; got != "https://pangeavpn.org/app/link-desktop" {
		t.Fatalf("page %q", got)
	}
	query := parsed.Query()
	if query.Get("k") != linkVectorK || query.Get("s") != linkVectorState || query.Get("r") != "ios" || len(query) != 3 {
		t.Fatalf("query %v", query)
	}
}

func TestBrowserLinkTakesOnlyAnAppTokenFromTheSeal(t *testing.T) {
	link := vectorLink(t)
	token, err := link.appToken(sealTo(t, link, `{"credential":"`+testAppToken+`"}`))
	if err != nil || token != testAppToken {
		t.Fatalf("appToken = %q, %v", token, err)
	}
	other, _ := newBrowserLink("ios", time.Now())
	parts := strings.Split(linkVectorSealed, ".")
	refused := map[string]string{
		"an account number":   linkVectorSealed,
		"another app's seal":  sealTo(t, other, `{"credential":"`+testAppToken+`"}`),
		"a token with a tail": sealTo(t, link, `{"credential":"`+testAppToken+`x"}`),
		"no credential":       sealTo(t, link, `{"namesWrap":"x"}`),
		"not JSON":            sealTo(t, link, `nope`),
		"another format":      "pdl2." + parts[1] + "." + parts[2] + "." + parts[3],
		"a short key":         "pdl1." + parts[1][:40] + "." + parts[2] + "." + parts[3],
		"padding":             "pdl1." + parts[1] + "." + parts[2] + "." + parts[3] + "==",
		"a short body":        "pdl1." + parts[1] + "." + parts[2] + ".AAAA",
		"a changed body":      "pdl1." + parts[1] + "." + parts[2] + ".Z" + parts[3][1:],
		"too long":            "pdl1." + parts[1] + "." + parts[2] + "." + strings.Repeat("A", maxSealedLength),
		"nothing":             "",
	}
	for name, sealed := range refused {
		if got, err := link.appToken(sealed); !errors.Is(err, errBrowserLinkSeal) || got != "" {
			t.Errorf("%s: appToken = %q, %v", name, got, err)
		}
	}
}

func TestBrowserLinkReadsItsOwnCallbackOnly(t *testing.T) {
	link := vectorLink(t)
	good := "pangeavpn://signin?code=ABCDE-FGHJK&state=" + linkVectorState
	if code, err := link.codeFromCallback(good); err != nil || code != "ABCDEFGHJK" {
		t.Fatalf("code = %q, %v", code, err)
	}
	if code, err := link.codeFromCallback("PangeaVPN://signin?state=" + linkVectorState + "&code=abcde%20fghjo"); err != nil || code != "ABCDEFGHJ0" {
		t.Fatalf("folded code = %q, %v", code, err)
	}
	refused := map[string]string{
		"another state":  "pangeavpn://signin?code=ABCDEFGHJK&state=" + strings.Repeat("A", 43),
		"no state":       "pangeavpn://signin?code=ABCDEFGHJK",
		"a state prefix": "pangeavpn://signin?code=ABCDEFGHJK&state=" + linkVectorState[:20],
		"no code":        "pangeavpn://signin?state=" + linkVectorState,
		"a short code":   "pangeavpn://signin?code=ABCDE&state=" + linkVectorState,
		"a bad letter":   "pangeavpn://signin?code=ABCDEFGHJU&state=" + linkVectorState,
		"another scheme": "https://signin?code=ABCDEFGHJK&state=" + linkVectorState,
		"another host":   "pangeavpn://other?code=ABCDEFGHJK&state=" + linkVectorState,
		"not a URL":      "%zz",
		"too long":       good + "&x=" + strings.Repeat("a", maxCallbackSize),
		"nothing":        "",
	}
	for name, callback := range refused {
		if code, err := link.codeFromCallback(callback); !errors.Is(err, errBrowserLinkCallback) || code != "" {
			t.Errorf("%s: code = %q, %v", name, code, err)
		}
	}
}

func TestBrowserLinkExpires(t *testing.T) {
	link := vectorLink(t)
	if link.expired(link.started.Add(browserLinkTTL)) {
		t.Fatal("expired at the limit")
	}
	if !link.expired(link.started.Add(browserLinkTTL + time.Second)) {
		t.Fatal("still waiting past the limit")
	}
}

func TestBrowserLinkOpensTheNamesWrap(t *testing.T) {
	link := vectorLink(t)
	wrap := bytes.Repeat([]byte{7}, 32)
	enc := base64.RawURLEncoding.EncodeToString
	if got := link.namesWrap(sealTo(t, link, `{"namesWrap":"`+enc(wrap)+`"}`)); !bytes.Equal(got, wrap) {
		t.Fatalf("namesWrap = %x", got)
	}
	for name, sealed := range map[string]string{
		"none":          "",
		"a short key":   sealTo(t, link, `{"namesWrap":"`+enc(wrap[:31])+`"}`),
		"a credential":  sealTo(t, link, `{"credential":"`+testAppToken+`"}`),
		"does not open": linkVectorSealed[:len(linkVectorSealed)-2] + "AA",
	} {
		if got := link.namesWrap(sealed); got != nil {
			t.Errorf("%s: namesWrap = %x", name, got)
		}
	}
}

func TestAccountWrapKeyPrefersTheNumberAndTrustsTheBrowserOnlyForAToken(t *testing.T) {
	stored := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	number := "ABCD-EFGH-JKMN-PQRS-TVWX-YZ01"
	if got := accountWrapKey(number, stored); !bytes.Equal(got, numberWrapKey(number)) {
		t.Fatalf("number: %x", got)
	}
	if got := accountWrapKey(testAppToken, stored); !bytes.Equal(got, bytes.Repeat([]byte{9}, 32)) {
		t.Fatalf("token: %x", got)
	}
	for name, got := range map[string][]byte{
		"a token with no stored key": accountWrapKey(testAppToken, ""),
		"a token with a short key":   accountWrapKey(testAppToken, stored[:20]),
		"a legacy token":             accountWrapKey("1234567890123456", stored),
	} {
		if got != nil {
			t.Errorf("%s: %x", name, got)
		}
	}
}

func TestIsAppToken(t *testing.T) {
	if !isAppToken(testAppToken) {
		t.Fatal("refused an app token")
	}
	for _, other := range []string{"", "ABCDEFGHJKMNPQRSTVWXYZ01", strings.ToUpper(testAppToken), testAppToken + "A", " " + testAppToken, testAppToken[:47]} {
		if isAppToken(other) {
			t.Errorf("took %q for an app token", other)
		}
	}
}

func TestDiagnosticsRedactAnAppToken(t *testing.T) {
	got := redactDiagnostics("revoke failed for "+testAppToken+": timeout", "")
	if strings.Contains(got, "ABCDEFGH") || !strings.Contains(got, "[redacted:appToken]") {
		t.Fatalf("redacted to %q", got)
	}
}
