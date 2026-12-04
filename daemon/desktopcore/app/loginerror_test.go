package app

import (
	"math"
	"testing"
)

func TestClassifyLoginError(t *testing.T) {
	str := func(s string) *string { return &s }
	num := func(f float64) *float64 { return &f }
	cases := []struct {
		in   LoginFailure
		want LoginErrorCode
	}{
		{LoginFailure{IsError: false, Name: "HubUnreachableError"}, LoginUnknown},
		{LoginFailure{IsError: true, Name: "SubscriptionExpiredError"}, LoginSubscriptionExpired},
		{LoginFailure{IsError: true, Name: "DesktopLinkSealError"}, LoginInvalidCode},
		{LoginFailure{IsError: true, Name: "LoginRejectedError", Status: num(429)}, LoginRateLimited},
		{LoginFailure{IsError: true, Name: "AuthError", Status: num(502)}, LoginServerError},
		// A status beats a message and an errno.
		{LoginFailure{IsError: true, Name: "LoginRejectedError", Message: str("fetch failed"), Status: num(401), Code: str("EACCES")}, LoginInvalidAccount},
		// NaN fails every comparison and so classifies as UNKNOWN, ignoring the message.
		{LoginFailure{IsError: true, Name: "AuthError", Message: str("timeout"), Status: num(math.NaN())}, LoginUnknown},
		// Only the carriers' status counts.
		{LoginFailure{IsError: true, Name: "Error", Message: str("x"), Status: num(401)}, LoginUnknown},
		{LoginFailure{IsError: true, Name: "AbortError"}, LoginTimeout},
		{LoginFailure{IsError: true, Name: "Error", Message: str("Request TIMED OUT")}, LoginTimeout},
		{LoginFailure{IsError: true, Name: "Error", Message: str("self-signed CERTIFICATE")}, LoginHubUnreachable},
		{LoginFailure{IsError: true, Name: "Error", Message: str("write failed"), Code: str("ENOSPC")}, LoginLocalStorageFailed},
		{LoginFailure{IsError: true, Name: "Error", Message: str("connect failed"), Code: str("ECONNREFUSED")}, LoginUnknown},
	}
	for i, c := range cases {
		if got := ClassifyLoginError(c.in); got != c.want {
			t.Errorf("case %d: got %s, want %s", i, got, c.want)
		}
	}
}
