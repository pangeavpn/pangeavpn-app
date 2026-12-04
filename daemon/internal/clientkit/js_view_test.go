package clientkit

import (
	"math"
	"testing"
)

// Expected values are what Node 24 returns for the same input.

func TestJSToUpper(t *testing.T) {
	cases := map[string]string{
		"":       "",
		"abc":    "ABC",
		"straße": "STRASSE",
		"ŉ":      "ʼN",
		"ﬁx":     "FIX",
		"ǰ":      "J\u030c",
		"ΐ":      "Ι\u0308\u0301",
		"ᾳ":      "ΑΙ",
		"aɤb":    "AꟋB", // Unicode 16 gave ɤ an upper case
		"i":      "I",
		"ı":      "I",
		"ÿ":      "Ÿ",
	}
	for in, want := range cases {
		if got := JSToUpper(in); got != want {
			t.Errorf("JSToUpper(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJSToLower(t *testing.T) {
	cases := map[string]string{
		"":         "",
		"ABC":      "abc",
		"Wayland":  "wayland",
		"İstanbul": "i\u0307stanbul",
		// Final_Sigma: a capital sigma ending a word lowers to ς.
		"ΑΣ":       "ας",
		"ΑΣ ΑΣΑ Σ": "ας ασα σ",
		"ΑΣ.":      "ας.",
		"AΣ\u0301": "aς\u0301",
		"Σ":        "σ",
		"ΑΣ'Α":     "ασ'α",
		"ΑΣ'":      "ας'",
		"A\u02b0Σ": "a\u02b0ς",
		"ΣΑ":       "σα",
		// Case pairs added after Unicode 15.
		"\u1c89": "\u1c8a",
		"\ua7dc": "\u019b",
	}
	for in, want := range cases {
		if got := JSToLower(in); got != want {
			t.Errorf("JSToLower(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJSRound(t *testing.T) {
	negZero := math.Copysign(0, -1)
	cases := []struct{ in, want float64 }{
		{0, 0},
		{negZero, negZero},
		{0.5, 1},
		{-0.5, negZero},
		{1.5, 2},
		{-1.5, -1},
		{2.5, 3},
		{-2.5, -2},
		{0.49999999999999994, 0},
		{-0.4, negZero},
		{0.3, 0},
		{4503599627370497, 4503599627370497},
		{-4503599627370497, -4503599627370497},
		{1e300, 1e300},
		{math.Inf(1), math.Inf(1)},
		{math.Inf(-1), math.Inf(-1)},
		{1919.5, 1920},
		{-0.50000001, -1},
	}
	for _, c := range cases {
		got := JSRound(c.in)
		if got != c.want || math.Signbit(got) != math.Signbit(c.want) {
			t.Errorf("JSRound(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := JSRound(math.NaN()); !math.IsNaN(got) {
		t.Errorf("JSRound(NaN) = %v, want NaN", got)
	}
}

func TestJSSliceIndex(t *testing.T) {
	cases := []struct {
		n      float64
		length int
		want   int
	}{
		{0, 5, 0}, {2.9, 5, 2}, {-1, 5, 4}, {-1.5, 5, 4}, {-9, 5, 0}, {9, 5, 5},
		{math.NaN(), 5, 0}, {math.Inf(1), 5, 5}, {math.Inf(-1), 5, 0},
	}
	for _, c := range cases {
		if got := JSSliceIndex(c.n, c.length); got != c.want {
			t.Errorf("JSSliceIndex(%v, %d) = %d, want %d", c.n, c.length, got, c.want)
		}
	}
}

func TestJSStripMarks(t *testing.T) {
	cases := map[string]string{
		"Éditeur Ñandú":      "Editeur Nandu",
		"e\u0301\u0327":      "e",
		"\u0130":             "I",
		"한":                  "\u1112\u1161\u11ab", // Hangul decomposes to jamo, which are not marks
		"\U000105c9":         "\U000105d2",         // decomposed by Unicode 16, not yet by norm
		"a\u1acf\U0001e6e3b": "ab",                 // marks newer than Go's tables
		"ﬁ":                  "ﬁ",                  // NFD keeps compatibility characters
	}
	for in, want := range cases {
		if got := JSStripMarks(in); got != want {
			t.Errorf("JSStripMarks(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestJSToLocaleLower(t *testing.T) {
	cases := []struct{ in, locale, want string }{
		{"IJ", "", "ij"},
		{"IJ", "en", "ij"},
		{"IJ", "tr", "\u0131j"},
		{"IJ", "TR-tr", "\u0131j"},
		{"IJ", "az-Cyrl", "\u0131j"},
		{"IJ", "tur", "\u0131j"},
		{"IJ", "azb", "ij"},
		{"IJ", "lt", "ij"},
		{"ΟΔΟΣ", "tr", "οδος"},
	}
	for _, c := range cases {
		if got := JSToLocaleLower(c.in, c.locale); got != c.want {
			t.Errorf("JSToLocaleLower(%q, %q) = %q, want %q", c.in, c.locale, got, c.want)
		}
	}
}
