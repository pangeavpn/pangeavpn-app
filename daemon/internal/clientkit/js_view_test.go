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
