package clientkit

import (
	"math"
	"testing"
)

func TestJSTruthy(t *testing.T) {
	for _, c := range []struct {
		v    any
		want bool
	}{
		{nil, false}, {Undefined, false}, {false, false}, {true, true},
		{0.0, false}, {math.Copysign(0, -1), false}, {math.NaN(), false}, {1.0, true}, {-1.0, true},
		{"", false}, {"0", true}, {" ", true}, {"false", true},
		{[]any{}, true}, {map[string]any{}, true}, {0, false}, {3, true},
	} {
		if got := JSTruthy(c.v); got != c.want {
			t.Errorf("JSTruthy(%#v) = %v, want %v", c.v, got, c.want)
		}
	}
}

func TestJSStringLength(t *testing.T) {
	for s, want := range map[string]int{"": 0, "abc": 3, "é": 1, "€": 1, "😀": 2, "a😀b": 4} {
		if got := JSStringLength(s); got != want {
			t.Errorf("JSStringLength(%q) = %d, want %d", s, got, want)
		}
	}
}

// Expected values are what node's "".toLowerCase() returns.
func TestJSToLowerCase(t *testing.T) {
	for in, want := range map[string]string{
		"Relay-A.Example.COM": "relay-a.example.com",
		"İstanbul":            "i̇stanbul",
		"K":                   "k", // Kelvin sign lowercases to ASCII k
		"ΟΔΟΣ":                "οδος",
		"ΟΔΟΣ.":               "οδος.",
		"ΟΔΟΣ ΣΑ":             "οδος σα",
		"Σ":                   "σ",
		"AΣ'B":                "aσ'b",
		"ÀÉÎ":                 "àéî",
	} {
		if got := JSToLowerCase(in); got != want {
			t.Errorf("JSToLowerCase(%q) = %q, want %q", in, got, want)
		}
	}
}
