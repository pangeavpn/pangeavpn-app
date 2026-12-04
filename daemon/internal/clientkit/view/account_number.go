package view

// Port of src/renderer/accountNumber.ts.
//
// Sign-in credential handling: a 24-char Crockford-base32 account number, or a
// legacy 16-digit token. The server decides validity — nothing here rejects input.

import (
	"regexp"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

const accountGroupSize = 4

var (
	// JavaScript's \d is ASCII-only, as Go's is.
	legacyTokenPattern = regexp.MustCompile(`^\d*$`)
	// Not Crockford: I, L, O and U.
	signInCodeStray = regexp.MustCompile(`[^0-9A-HJKMNP-TV-Z]`)
)

// isLegacyToken: a pure-digit entry is a legacy token; leave it exactly as the user typed it.
func isLegacyToken(value string) bool {
	return legacyTokenPattern.MatchString(value)
}

// stripAccountSeparators is .replace(/[\s-]/g, "").
func stripAccountSeparators(value string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || clientkit.IsJSWhitespace(r) {
			return -1
		}
		return r
	}, value)
}

// foldCrockford is .replace(/O/g, "0").replace(/[IL]/g, "1").
func foldCrockford(value string) string {
	return strings.NewReplacer("O", "0", "I", "1", "L", "1").Replace(value)
}

// NormalizeAccountNumber folds the characters Crockford omits, so a
// hand-copied number still matches.
func NormalizeAccountNumber(value string) string {
	trimmed := clientkit.JSTrim(value)
	if isLegacyToken(trimmed) {
		return trimmed
	}
	return foldCrockford(clientkit.JSToUpper(stripAccountSeparators(trimmed)))
}

// FormatSignInCodeInput is the browser sign-in code as it's typed:
// Crockford, upper case, XXXXX-XXXXX.
func FormatSignInCodeInput(value string) string {
	compact := signInCodeStray.ReplaceAllString(foldCrockford(clientkit.JSToUpper(stripAccountSeparators(value))), "")
	// Only ASCII is left, so bytes are characters.
	if len(compact) > 10 {
		compact = compact[:10]
	}
	if len(compact) > 5 {
		return compact[:5] + "-" + compact[5:]
	}
	return compact
}

// FormatAccountNumberInput is the display form for what is being typed:
// upper case, blocks of 4.
func FormatAccountNumberInput(value string) string {
	trimmed := clientkit.JSTrim(value)
	if isLegacyToken(trimmed) {
		return trimmed
	}
	compact := []rune(clientkit.JSToUpper(stripAccountSeparators(trimmed)))
	// .replace(/(.{4})(?=.)/g, "$1-"): a dash after every full block that is
	// followed by more. Separators are gone, so "." matches every character.
	var b strings.Builder
	for i, r := range compact {
		if i > 0 && i%accountGroupSize == 0 {
			b.WriteByte('-')
		}
		b.WriteRune(r)
	}
	return b.String()
}
