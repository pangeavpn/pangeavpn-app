package view

// Port of src/renderer/loginErrorText.ts.

// Why a sign-in failed: LoginErrorCode in src/shared/ipc.ts. A stable code,
// not prose: the front end localises it, and only
// LoginErrorInvalidAccountNumber blames what the user typed.
const (
	LoginErrorInvalidAccountNumber = "INVALID_ACCOUNT_NUMBER"
	LoginErrorSubscriptionExpired  = "SUBSCRIPTION_EXPIRED"
	LoginErrorDeviceLimitReached   = "DEVICE_LIMIT_REACHED"
	LoginErrorRateLimited          = "RATE_LIMITED"
	LoginErrorServerError          = "SERVER_ERROR"
	LoginErrorHubUnreachable       = "HUB_UNREACHABLE"
	LoginErrorTimeout              = "TIMEOUT"
	LoginErrorRegistrationFailed   = "REGISTRATION_FAILED"
	LoginErrorLocalStorageFailed   = "LOCAL_STORAGE_FAILED"
	LoginErrorInvalidCode          = "INVALID_CODE"
	LoginErrorUnknown              = "UNKNOWN"
)

var loginErrorKeys = map[string]string{
	LoginErrorInvalidAccountNumber: "login.error.invalidAccountNumber",
	LoginErrorSubscriptionExpired:  "login.error.subscriptionExpired",
	LoginErrorDeviceLimitReached:   "login.error.deviceLimitReached",
	LoginErrorRateLimited:          "login.error.rateLimited",
	LoginErrorServerError:          "login.error.serverError",
	LoginErrorHubUnreachable:       "login.error.hubUnreachable",
	LoginErrorTimeout:              "login.error.timeout",
	LoginErrorRegistrationFailed:   "login.error.registrationFailed",
	LoginErrorLocalStorageFailed:   "login.error.localStorageFailed",
	LoginErrorInvalidCode:          "login.error.invalidCode",
	LoginErrorUnknown:              "login.error.unknown",
}

// LoginErrorText says why sign-in failed; code is "" when the main process
// sent none. An unmapped code falls back rather than showing the raw code —
// a main process newer than this front end must not leak one.
func LoginErrorText(code string, t Translate) string {
	key := ""
	if code != "" {
		key = loginErrorKeys[code]
	}
	if key == "" {
		key = "login.error.unknown"
	}
	return t(key, nil)
}
