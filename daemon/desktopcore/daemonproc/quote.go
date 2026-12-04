package daemonproc

import (
	"encoding/base64"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// These build commands that run elevated. They are byte-for-byte the TS
// helpers; do not "improve" the quoting.

// combineOutput is `${stdout}\n${stderr}`.trim(), each decoded as
// Buffer#toString() does.
func combineOutput(r Result) string {
	return clientkit.JSTrim(clientkit.DecodeUTF8Lossy(r.Stdout) + "\n" + clientkit.DecodeUTF8Lossy(r.Stderr))
}

// psSingleQuote doubles every single quote, for a PowerShell '...' string.
func psSingleQuote(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}

// psEncodedCommand is PowerShell's -EncodedCommand: base64 of UTF-16LE.
func psEncodedCommand(value string) string {
	return base64.StdEncoding.EncodeToString(clientkit.EncodeUTF16LE(value))
}

// shSingleQuoteMac wraps value in single quotes, each inner quote as '"'"'.
func shSingleQuoteMac(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'"
}

// appleScriptString is an AppleScript string literal: backslashes, then
// double quotes, escaped with a backslash.
func appleScriptString(value string) string {
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}
