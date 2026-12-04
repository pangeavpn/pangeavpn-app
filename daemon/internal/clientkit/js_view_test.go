package clientkit

import "testing"

// Expected values are what Node 24 returns for the same input.

func TestJSToUpper(t *testing.T) {
	cases := map[string]string{
		"":       "",
		"abc":    "ABC",
		"straße": "STRASSE",
		"ŉ":      "ʼN",
		"ﬁx":     "FIX",
		"ǰ":      "J̌",
		"ΐ":      "Ϊ́",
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
