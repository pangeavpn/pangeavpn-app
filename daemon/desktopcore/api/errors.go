package api

import (
	"errors"
	"fmt"
	"math"
)

// The error classes pangeaApiClient.ts exported. Each is its own type, so a
// caller does with errors.As what main.ts did with instanceof:
//
//	var auth *api.AuthError
//	if errors.As(err, &auth) { ... }
//
// Every other failure is a plain error whose text is the TS Error's message.

// AuthError: the hub refused the session (401/403, or DEVICE_NOT_REGISTERED).
// Its handlers log the user out.
type AuthError struct {
	Message string
	Status  int
}

func (e *AuthError) Error() string { return e.Message }

// LoginRejectedError: the hub answered a sign-in attempt and refused it.
// Separate from AuthError, whose handlers log the user out — there is no
// session to end yet.
type LoginRejectedError struct {
	Message string
	Status  int
}

func (e *LoginRejectedError) Error() string { return e.Message }

// SubscriptionExpiredError: the account is fine, the subscription ran out.
// Deliberately not an AuthError: that logs the user out and burns a device
// slot on every lapsed crypto account.
type SubscriptionExpiredError struct {
	Message string
}

func (e *SubscriptionExpiredError) Error() string { return e.Message }

// ConnectCancelledError: the user pressed Stop while this request was in
// flight. Not a failure — the caller unwinds to an idle UI with no error toast.
type ConnectCancelledError struct{}

func (e *ConnectCancelledError) Error() string { return "Connect cancelled" }

// HubUnreachableError: every path to the hub failed. Returned fast during the
// cooldown that follows, instead of making each caller re-run the whole probe
// cascade.
type HubUnreachableError struct {
	Message string
}

func (e *HubUnreachableError) Error() string { return e.Message }

// newHubUnreachableError is `new HubUnreachableError(retryInMs, detail)`.
func newHubUnreachableError(retryInMs float64, detail string) *HubUnreachableError {
	if detail != "" {
		return &HubUnreachableError{Message: detail}
	}
	return &HubUnreachableError{Message: fmt.Sprintf("Hub unreachable; retrying in %ss", jsNum(math.Ceil(retryInMs/1000)))}
}

// ErrPathTimeout: the search for a route to the hub outlasted the request that waited for it.
var ErrPathTimeout = newError("Hub API timeout (path resolution)")

// HubRequestUnansweredError: a route was found and the request handed to it,
// but no answer came back: the hub may have acted on it all the same, unless
// NeverSent says it can't have.
type HubRequestUnansweredError struct {
	Message string
}

func (e *HubRequestUnansweredError) Error() string { return e.Message }

// UnsentError is any of these failures where the request never went out.
type UnsentError struct{ Err error }

func (e *UnsentError) Error() string { return e.Err.Error() }
func (e *UnsentError) Unwrap() error { return e.Err }

// NeverSent says whether err stopped a request before it went out, so that the hub can't have acted on it.
func NeverSent(err error) bool {
	var (
		unreached *HubUnreachableError
		unsent    *UnsentError
	)
	return errors.As(err, &unreached) || errors.As(err, &unsent) || errors.Is(err, ErrPathTimeout) || isSecureChannelUnavailable(err)
}

// TypeError is a failure the TS hit as a JavaScript TypeError: a property
// read on null or undefined, a method that is not there, or setCustomDns's
// explicit TypeError.
type TypeError struct {
	Message string
}

func (e *TypeError) Error() string { return e.Message }

// jsError is a plain `new Error(message)`.
type jsError struct{ msg string }

func (e *jsError) Error() string { return e.msg }

func newError(format string, args ...any) error {
	if len(args) == 0 {
		return &jsError{msg: format}
	}
	return &jsError{msg: fmt.Sprintf(format, args...)}
}
