//go:build android || ios

package mobile

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"testing"
)

// startedLink begins a browser sign-in and returns it with the redirect the website would send.
func startedLink(t *testing.T) (*browserLink, string) {
	t.Helper()
	t.Cleanup(BrowserSignInCancel)
	raw, err := BrowserSignInStart()
	if err != nil {
		t.Fatalf("BrowserSignInStart: %v", err)
	}
	var start browserSignInStart
	if err := json.Unmarshal([]byte(raw), &start); err != nil {
		t.Fatal(err)
	}
	browserLinkMu.Lock()
	link := pendingBrowserLink
	browserLinkMu.Unlock()
	page, err := url.Parse(start.URL)
	if err != nil || page.Query().Get("s") != link.state || page.Query().Get("r") == "" {
		t.Fatalf("start = %s", raw)
	}
	if start.PairingCode != link.pairingCode() || start.CallbackScheme != "pangeavpn" {
		t.Fatalf("start = %s", raw)
	}
	return link, "pangeavpn://signin?code=ABCDEFGHJK&state=" + link.state
}

func TestBrowserSignInRedeemsTheCodeForAnAppToken(t *testing.T) {
	s, _ := initForTest(t, nil)
	h := newFakeHub(t)
	link, callback := startedLink(t)
	wrap := bytes.Repeat([]byte{5}, 32)
	h.handle(browserLinkRedeemRoute, replyWith(http.StatusOK, map[string]string{
		"sealed":          sealTo(t, link, `{"credential":"`+testAppToken+`"}`),
		"namesWrapSealed": sealTo(t, link, `{"namesWrap":"`+base64.RawURLEncoding.EncodeToString(wrap)+`"}`),
	}))

	token, err := BrowserSignInRedeem(callback)
	if err != nil || token != testAppToken {
		t.Fatalf("BrowserSignInRedeem = %q, %v", token, err)
	}
	sent := h.requestsTo(browserLinkRedeemRoute)
	if len(sent) != 1 || string(sent[0].Body) != `{"code":"ABCDEFGHJK"}` || sent[0].Headers["X-License-Key"] != "" {
		t.Fatalf("redeem requests = %+v", sent)
	}
	if got := accountWrapKey(testAppToken, s.Get(keyNamesWrap)); !bytes.Equal(got, wrap) {
		t.Fatalf("stored names wrap = %x", got)
	}
	// The code works once, so the redirect does too.
	if _, err := BrowserSignInRedeem(callback); !errors.Is(err, errBrowserLinkNone) {
		t.Fatalf("second redeem = %v", err)
	}
}

func TestBrowserSignInIgnoresARedirectThatIsNotItsOwn(t *testing.T) {
	initForTest(t, nil)
	h := newFakeHub(t)
	_, callback := startedLink(t)

	if _, err := BrowserSignInRedeem("pangeavpn://signin?code=ABCDEFGHJK&state=forged"); !errors.Is(err, errBrowserLinkCallback) {
		t.Fatalf("forged state = %v", err)
	}
	if len(h.requests()) != 0 {
		t.Fatalf("a forged redirect reached the hub: %+v", h.requests())
	}
	// The real one still works afterwards.
	h.handle(browserLinkRedeemRoute, replyCode(http.StatusNotFound, "INVALID_CODE"))
	if _, err := BrowserSignInRedeem(callback); !errors.Is(err, errBrowserLinkCode) {
		t.Fatalf("refused code = %v", err)
	}
	if _, err := BrowserSignInRedeem(callback); !errors.Is(err, errBrowserLinkNone) {
		t.Fatalf("after a refused code = %v", err)
	}
}

func TestBrowserSignInKeepsWaitingWhenTheHubIsBusy(t *testing.T) {
	initForTest(t, nil)
	h := newFakeHub(t)
	link, callback := startedLink(t)
	h.handle(browserLinkRedeemRoute, replyCode(http.StatusTooManyRequests, "RATE_LIMITED"))
	if _, err := BrowserSignInRedeem(callback); err == nil || errors.Is(err, errBrowserLinkCode) {
		t.Fatalf("busy hub = %v", err)
	}
	h.handle(browserLinkRedeemRoute, replyWith(http.StatusOK, map[string]string{
		"sealed": sealTo(t, link, `{"credential":"`+testAppToken+`"}`),
	}))
	if token, err := BrowserSignInRedeem(callback); err != nil || token != testAppToken {
		t.Fatalf("retry = %q, %v", token, err)
	}
}

func TestBrowserSignInCancelDropsALateRedirect(t *testing.T) {
	initForTest(t, nil)
	h := newFakeHub(t)
	_, callback := startedLink(t)
	BrowserSignInCancel()
	if _, err := BrowserSignInRedeem(callback); !errors.Is(err, errBrowserLinkNone) {
		t.Fatalf("after cancel = %v", err)
	}
	if len(h.requests()) != 0 {
		t.Fatalf("a cancelled sign-in reached the hub: %+v", h.requests())
	}
}

func TestRevokeAppTokenSendsOnlyAnUnusedAppToken(t *testing.T) {
	initForTest(t, nil)
	h := newFakeHub(t)
	h.handle(appTokenRevokeRoute, replyWith(http.StatusOK, map[string]bool{"ok": true}))

	RevokeAppToken("ABCDEFGHJKMNPQRSTVWXYZ01")
	if len(h.requests()) != 0 {
		t.Fatalf("an account number was sent to revoke: %+v", h.requests())
	}
	RevokeAppToken(" " + testAppToken + " ")
	sent := h.requestsTo(appTokenRevokeRoute)
	if len(sent) != 1 || sent[0].Headers["X-License-Key"] != testAppToken {
		t.Fatalf("revoke requests = %+v", sent)
	}
	if SignedInWithBrowser() {
		t.Fatal("signed in with nothing stored")
	}
}
