package diag

import (
	"errors"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// The full behaviour is pinned by src/main/logSanitize.test.ts through the
// conformance run; this keeps `go test` honest on its own.
func TestSanitizeLog(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{"real\r\nforged", "realforged"},
		{"clear\x1b[2Jscreen", "clear [2Jscreen"},
		{"Token login failed (401): Bearer abc123.def-GHI", "Token login failed (401): Bearer [redacted]"},
		{`{"password":"hunter2","uuid":"1"}`, `{"password":"[redacted]","uuid":"[redacted]"}`},
		{errors.New("boom\nsecond"), "boomsecond"},
		{nil, "null"},
		{clientkit.Undefined, "undefined"},
		{42.0, "42"},
	} {
		if got := SanitizeLog(c.in); got != c.want {
			t.Errorf("SanitizeLog(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}
