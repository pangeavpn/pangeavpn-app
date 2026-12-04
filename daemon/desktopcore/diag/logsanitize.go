// Package diag holds the desktop core's diagnostics: log sanitising, the
// redaction of reports bound for the hub, collecting and uploading those
// reports, and the host snapshot. Ported from apps/desktop/src/main; the old
// TS tests run against it unchanged through apps/desktop/conformance, so
// behaviour, including on odd input, must stay identical.
package diag

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// Port of src/main/logSanitize.ts.

var (
	logLineBreaks = clientkit.MustCompileJS(`[\r\n]`, "g")
	logControls   = clientkit.MustCompileJS(`[\x00-\x1f\x7f]`, "g")
)

// SanitizeLog makes untrusted text safe to write to the console: CR/LF could
// forge extra log lines, and raw control bytes can drive a terminal via
// escape sequences. An error contributes its message (TS: value instanceof
// Error ? value.message : String(value)).
func SanitizeLog(value any) string {
	var text string
	if err, ok := value.(error); ok {
		text = err.Error()
	} else {
		text = safeString(value)
	}
	// Drop CR/LF first, then blank the remaining control characters.
	stripped := logControls.Replace(logLineBreaks.Replace(text, ""), " ")
	return redactSecrets(stripped)
}

// Called mostly from catch handlers, so a throwing coercion must not escape.
func safeString(value any) string {
	s, err := clientkit.JSStringOrThrow(value)
	if err != nil {
		return "[unstringifiable value]"
	}
	return s
}

type secretPattern struct {
	pattern     *clientkit.JSRegExp
	replacement string
}

var secretPatterns = []secretPattern{
	{clientkit.MustCompileJS(`(?<![A-Za-z0-9])pgt1_[A-Za-z0-9_-]{43}(?![A-Za-z0-9_-])`, "g"), "[redacted]"},
	{clientkit.MustCompileJS(`\bBearer\s+[A-Za-z0-9\-_.]+`, "gi"), "Bearer [redacted]"},
	{clientkit.MustCompileJS(`(x-license-key["']?\s*[:=]\s*["']?)[^\s"',}]+`, "gi"), "$1[redacted]"},
	{clientkit.MustCompileJS(`\b[0-9a-f]{64}\b`, "gi"), "[redacted]"},
	{clientkit.MustCompileJS(`\b[A-Za-z0-9+/]{43}=(?![A-Za-z0-9+/=])`, "g"), "[redacted]"},
	{clientkit.MustCompileJS(`("(?:password|token|secret|api[_-]?key|license[_-]?key|uuid)"\s*:\s*")[^"]*(")`, "gi"), "$1[redacted]$2"},
}

// Blanks credential shapes (bearer tokens, license keys, daemon/WireGuard keys, JSON secret fields).
func redactSecrets(text string) string {
	for _, p := range secretPatterns {
		text = p.pattern.Replace(text, p.replacement)
	}
	return text
}
