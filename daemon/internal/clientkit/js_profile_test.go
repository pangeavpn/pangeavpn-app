package clientkit

import (
	"math"
	"testing"
)

func TestJSLength(t *testing.T) {
	for s, want := range map[string]int{
		"":     0,
		"abc":  3,
		"é":    1, // two UTF-8 bytes, one UTF-16 unit
		"😀":    2, // four UTF-8 bytes, a surrogate pair
		"a😀b ": 5,
	} {
		if got := JSLength(s); got != want {
			t.Errorf("JSLength(%q) = %d, want %d", s, got, want)
		}
	}
}

// Expected values are what node prints for String(n).
func TestJSNumberToStringFromProfiles(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "0"},
		{1, "1"},
		{-5, "-5"},
		{51901, "51901"},
		{1.5, "1.5"},
		{0.1, "0.1"},
		{0.000001, "0.000001"},
		{1e-7, "1e-7"},
		{1.5e-7, "1.5e-7"},
		{123e-20, "1.23e-18"},
		{1e20, "100000000000000000000"},
		{1e21, "1e+21"},
		{1.25e22, "1.25e+22"},
		{123456.789, "123456.789"},
		{math.NaN(), "NaN"},
		{math.Inf(1), "Infinity"},
		{math.Inf(-1), "-Infinity"},
	} {
		if got := JSNumberToString(c.in); got != c.want {
			t.Errorf("JSNumberToString(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}
