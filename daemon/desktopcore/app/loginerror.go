package app

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// Port of src/main/loginError.ts.

// LoginErrorCode is one cause the sign-in UI can explain (shared/ipc.ts).
type LoginErrorCode string

const (
	LoginSubscriptionExpired LoginErrorCode = "SUBSCRIPTION_EXPIRED"
	LoginHubUnreachable      LoginErrorCode = "HUB_UNREACHABLE"
	LoginInvalidCode         LoginErrorCode = "INVALID_CODE"
	LoginRateLimited         LoginErrorCode = "RATE_LIMITED"
	LoginServerError         LoginErrorCode = "SERVER_ERROR"
	LoginInvalidAccount      LoginErrorCode = "INVALID_ACCOUNT_NUMBER"
	LoginTimeout             LoginErrorCode = "TIMEOUT"
	LoginLocalStorageFailed  LoginErrorCode = "LOCAL_STORAGE_FAILED"
	LoginUnknown             LoginErrorCode = "UNKNOWN"
)

// LoginFailure is what the classifier reads from whatever sign-in threw.
// The TS matched on name and status rather than instanceof; a field the
// thrown value lacks, or holds with another type, is nil here.
type LoginFailure struct {
	// IsError is `err instanceof Error`; anything else is UNKNOWN.
	IsError bool
	// Name is String(err.name ?? "").
	Name    string
	Message *string  // when typeof message === "string"
	Status  *float64 // when typeof status === "number"
	Code    *string  // when typeof code === "string"
}

var statusCarriers = map[string]bool{"LoginRejectedError": true, "AuthError": true}

// Every way the platform spells "the bytes never got there". A hub that
// answered has a status, which is checked first.
var transportFailure = clientkit.MustCompileJS(
	`(fetch failed|ENOTFOUND|ECONNREFUSED|ECONNRESET|ETIMEDOUT|ENETUNREACH|EHOSTUNREACH|EAI_AGAIN|certificate|CERT_|SSL|socket hang up|Hub transport unavailable)`, "i")

var timeoutMessage = clientkit.MustCompileJS(`timeout|timed out|aborted`, "i")

// Errnos that mean this computer could not store the credential. Network
// errnos are deliberately absent: those are reachability, not storage.
var localStorageErrnos = map[string]bool{
	"EACCES": true, "EPERM": true, "EROFS": true, "ENOSPC": true, "EDQUOT": true, "EXDEV": true, "EIO": true,
	"EISDIR": true, "ENOTDIR": true, "ELOOP": true, "ENAMETOOLONG": true, "EMFILE": true, "ENFILE": true, "EBUSY": true,
}

func fromStatus(status float64) LoginErrorCode {
	switch {
	case status == 429:
		return LoginRateLimited
	case status >= 500:
		return LoginServerError
	case status >= 400:
		return LoginInvalidAccount
	}
	// NaN lands here too: every comparison with it is false.
	return LoginUnknown
}

// ClassifyLoginError turns whatever the sign-in path threw into one code
// the UI can explain. Unrecognised failures stay UNKNOWN rather than guess
// at a cause.
func ClassifyLoginError(err LoginFailure) LoginErrorCode {
	if !err.IsError {
		return LoginUnknown
	}
	switch err.Name {
	case "SubscriptionExpiredError":
		return LoginSubscriptionExpired
	case "HubUnreachableError":
		return LoginHubUnreachable
	// A seal that won't open was meant for another app's key: same remedy
	// as a dead code.
	case "DesktopLinkCodeError", "DesktopLinkSealError":
		return LoginInvalidCode
	}
	if statusCarriers[err.Name] && err.Status != nil {
		return fromStatus(*err.Status)
	}
	message := ""
	if err.Message != nil {
		message = *err.Message
	}
	if err.Name == "AbortError" || timeoutMessage.Test(message) {
		return LoginTimeout
	}
	if transportFailure.Test(message) {
		return LoginHubUnreachable
	}
	if err.Code != nil && localStorageErrnos[*err.Code] {
		return LoginLocalStorageFailed
	}
	return LoginUnknown
}
