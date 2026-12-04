package clientkit

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	capitalIWithDot   = 0x0130 // İ
	combiningDotAbove = 0x0307
	capitalSigma      = 0x03a3
	smallSigma        = 0x03c3
	smallFinalSigma   = 0x03c2
)

// JSToLower is String.prototype.toLowerCase: Unicode's full lowercase
// mapping without a locale. It differs from strings.ToLower in two places:
// U+0130 becomes "i" plus U+0307, not "i", and a capital sigma at the end of
// a word becomes the final sigma U+03C2 (Unicode's Final_Sigma), not U+03C3.
func JSToLower(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range s {
		switch r {
		case capitalIWithDot:
			b.WriteByte('i')
			b.WriteRune(combiningDotAbove)
		case capitalSigma:
			if isFinalSigma(s, i) {
				b.WriteRune(smallFinalSigma)
			} else {
				b.WriteRune(smallSigma)
			}
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// isFinalSigma is Unicode's Final_Sigma condition for the sigma at byte i:
// a cased letter before it and none after it, skipping case-ignorable runes.
func isFinalSigma(s string, i int) bool {
	before := false
	for j := i; j > 0; {
		r, size := utf8.DecodeLastRuneInString(s[:j])
		j -= size
		if isCaseIgnorable(r) {
			continue
		}
		before = isCased(r)
		break
	}
	if !before {
		return false
	}
	for j := i + utf8.RuneLen(capitalSigma); j < len(s); {
		r, size := utf8.DecodeRuneInString(s[j:])
		j += size
		if isCaseIgnorable(r) {
			continue
		}
		return !isCased(r)
	}
	return true
}

func isCased(r rune) bool {
	return unicode.IsLower(r) || unicode.IsUpper(r) || unicode.IsTitle(r) ||
		unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
}

// wordBreakMid is Word_Break MidLetter, MidNumLet and Single_Quote.
var wordBreakMid = map[rune]bool{
	0x0027: true, 0x002e: true, 0x003a: true, 0x00b7: true, 0x0387: true,
	0x055f: true, 0x05f4: true, 0x2018: true, 0x2019: true, 0x2024: true,
	0x2027: true, 0xfe13: true, 0xfe52: true, 0xfe55: true, 0xff07: true,
	0xff0e: true, 0xff1a: true,
}

// isCaseIgnorable: Mn, Me, Cf, Lm, Sk, or a Word_Break mid-word mark.
func isCaseIgnorable(r rune) bool {
	return wordBreakMid[r] || unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}
