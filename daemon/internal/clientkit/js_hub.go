package clientkit

// JavaScript semantics needed by the hub package (clientkit/hub), kept apart
// from js.go so modules can be ported in parallel.

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// JSTruthy is JavaScript's ToBoolean: false for undefined, null, false, 0,
// NaN and "", true for everything else (objects and arrays included).
func JSTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case undefinedValue:
		return false
	case bool:
		return t
	case string:
		return t != ""
	}
	if f, ok := jsNumberValue(v); ok {
		return f != 0 && !math.IsNaN(f)
	}
	return true
}

// JSStringLength is String.prototype.length: UTF-16 code units, so a rune
// outside the Basic Multilingual Plane counts twice.
func JSStringLength(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// JSToLowerCase is String.prototype.toLowerCase: Unicode's full, locale
// independent lowercase mapping. It differs from strings.ToLower in two
// places: U+0130 (İ) becomes "i̇" (two code points, not a bare "i"), and a
// capital sigma at the end of a word becomes the final form ς.
func JSToLowerCase(s string) string {
	if isASCII(s) {
		return strings.ToLower(s)
	}
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range runes {
		switch r {
		case 'İ':
			b.WriteString("i̇")
		case 'Σ':
			if jsFinalSigma(runes, i) {
				b.WriteRune('ς')
			} else {
				b.WriteRune('σ')
			}
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// jsFinalSigma is Unicode's Final_Sigma condition for the sigma at i: a cased
// letter before it and none after it, skipping case-ignorable characters.
func jsFinalSigma(runes []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if jsCaseIgnorable(runes[j]) {
			continue
		}
		before = jsCased(runes[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(runes); j++ {
		if jsCaseIgnorable(runes[j]) {
			continue
		}
		return !jsCased(runes[j])
	}
	return true
}

func jsCased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) ||
		unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
}

// jsCaseIgnorable is Unicode's Case_Ignorable: Mn, Me, Cf, Lm, Sk, and the
// Word_Break MidLetter, MidNumLet and Single_Quote characters.
func jsCaseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', '·', '·', '՟', '״', '‘', '’',
		'․', '‧', '︓', '﹒', '﹕', '＇', '．', '：':
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}
