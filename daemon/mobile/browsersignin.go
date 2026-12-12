//go:build android || ios

package mobile

// Browser sign-in for the phone apps: the host opens the website's approval
// page in its web sign-in sheet and hands back the redirect it ended on.

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

const keyNamesWrap = "namesWrap"

var (
	browserLinkMu      sync.Mutex
	pendingBrowserLink *browserLink
)

type browserSignInStart struct {
	URL            string `json:"url"`
	PairingCode    string `json:"pairingCode"`
	CallbackScheme string `json:"callbackScheme"`
}

// BrowserSignInStart begins a browser sign-in, replacing any still waiting,
// and returns the page to open, the pairing code to show beside it and the
// URL scheme the browser comes back on.
func BrowserSignInStart() (string, error) {
	link, err := newBrowserLink(strings.ToLower(platformName), time.Now())
	if err != nil {
		return "", err
	}
	browserLinkMu.Lock()
	pendingBrowserLink = link
	browserLinkMu.Unlock()
	out, err := json.Marshal(browserSignInStart{
		URL:            link.pageURL(),
		PairingCode:    link.pairingCode(),
		CallbackScheme: browserLinkScheme,
	})
	return string(out), err
}

// BrowserSignInCancel forgets the waiting sign-in, so a late redirect opens nothing.
func BrowserSignInCancel() {
	browserLinkMu.Lock()
	pendingBrowserLink = nil
	browserLinkMu.Unlock()
}

// BrowserSignInRedeem trades the redirect the browser ended on for this app's
// own sign-in token, which Login then takes like an account number. The token
// is a bearer credential: the host keeps it in memory for the login alone.
func BrowserSignInRedeem(callbackURL string) (string, error) {
	browserLinkMu.Lock()
	link := pendingBrowserLink
	browserLinkMu.Unlock()
	if link == nil {
		return "", errBrowserLinkNone
	}
	if link.expired(time.Now()) {
		BrowserSignInCancel()
		return "", errBrowserLinkExpired
	}
	code, err := link.codeFromCallback(callbackURL)
	if err != nil {
		return "", err
	}

	wipe := currentWipeEpoch()
	body, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		return "", err
	}
	// Anonymous: the code is the only thing tying this to anyone, and the hub relays ciphertext.
	answer, status, err := hubFetchSince(wipe, browserLinkRedeemRoute, http.MethodPost,
		map[string]string{"Content-Type": "application/json"}, body)
	if err != nil {
		return "", err
	}
	if status == http.StatusTooManyRequests || status >= 500 {
		return "", hubStatusError(status, nil)
	}
	if status < 200 || status >= 300 {
		// Unknown, used and expired read the same, and the code works once: this sign-in is over.
		endBrowserLink(link)
		return "", errBrowserLinkCode
	}
	var redeemed struct {
		Sealed          string  `json:"sealed"`
		NamesWrapSealed *string `json:"namesWrapSealed"`
	}
	if json.Unmarshal(answer, &redeemed) != nil {
		endBrowserLink(link)
		return "", errBrowserLinkSeal
	}
	token, err := link.appToken(redeemed.Sealed)
	if err != nil {
		endBrowserLink(link)
		return "", err
	}
	// Cancelled or replaced while redeeming: don't sign in behind the user's back.
	if !endBrowserLink(link) {
		revokeAppTokenHub(wipe, token)
		return "", errBrowserLinkNone
	}
	wrap := ""
	if redeemed.NamesWrapSealed != nil {
		wrap = base64.RawURLEncoding.EncodeToString(link.namesWrap(*redeemed.NamesWrapSealed))
	}
	setStoredSince(wipe, keyNamesWrap, wrap)
	return token, nil
}

// endBrowserLink clears link if it is still the waiting one, reporting whether it was.
func endBrowserLink(link *browserLink) bool {
	browserLinkMu.Lock()
	defer browserLinkMu.Unlock()
	if pendingBrowserLink != link {
		return false
	}
	pendingBrowserLink = nil
	return true
}

// RevokeAppToken signs out a browser sign-in token this install will not use:
// a login that failed, or one given up on the device-limit screen. Best effort.
func RevokeAppToken(token string) {
	token = strings.TrimSpace(token)
	if !isAppToken(token) {
		return
	}
	mu.Lock()
	inUse := licenseKey == token && store != nil && strings.TrimSpace(store.Get(keyLicense)) == token
	mu.Unlock()
	// The signed-in session's own token ends with Deregister, never here.
	if inUse {
		return
	}
	revokeAppTokenHub(currentWipeEpoch(), token)
}

// revokeAppTokenHub asks the hub to end token. The route answers ok for any
// token, so only reaching it matters, and failing to leaves a token the
// account's "sign out everywhere" still ends.
func revokeAppTokenHub(wipe uint64, token string) {
	if !isAppToken(token) {
		return
	}
	_, _, _ = hubFetchSince(wipe, appTokenRevokeRoute, http.MethodPost,
		map[string]string{"Content-Type": "application/json", "X-License-Key": token}, []byte("{}"))
}

// SignedInWithBrowser reports whether the session's credential is an app token
// rather than an account number, so the host shows no number for it.
func SignedInWithBrowser() bool {
	mu.Lock()
	defer mu.Unlock()
	return isAppToken(licenseKey)
}

// storedNamesWrap is the device-names wrap key the browser handed over, "" when none.
func storedNamesWrap() string {
	mu.Lock()
	st := store
	mu.Unlock()
	if st == nil {
		return ""
	}
	return strings.TrimSpace(st.Get(keyNamesWrap))
}
