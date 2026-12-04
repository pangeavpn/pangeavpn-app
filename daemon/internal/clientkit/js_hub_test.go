package clientkit

import (
	"encoding/hex"
	"math"
	"testing"
)

// Expected values come from Node 24.

func TestJSNumberToString(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{1, "1"},
		{0.1, "0.1"},
		{123456789012345680000, "123456789012345680000"},
		{1e21, "1e+21"},
		{1.5e-7, "1.5e-7"},
		{0.000001, "0.000001"},
		{1e-7, "1e-7"},
		{-2.5, "-2.5"},
		{1.0 / 3, "0.3333333333333333"},
		{5e-324, "5e-324"},
		{1.7976931348623157e308, "1.7976931348623157e+308"},
		{100, "100"},
		{123.456, "123.456"},
		{1e100, "1e+100"},
		{math.Copysign(0, -1), "0"},
		{math.NaN(), "NaN"},
		{math.Inf(-1), "-Infinity"},
	} {
		if got := JSNumberToString(c.in); got != c.want {
			t.Errorf("JSNumberToString(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestJSString(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{
		{Undefined, "undefined"},
		{nil, "null"},
		{true, "true"},
		{"x", "x"},
		{2.5, "2.5"},
		{[]any{1.0, nil, Undefined, []any{2.0, 3.0}, "x"}, "1,,,2,3,x"},
		{map[string]any{}, "[object Object]"},
	} {
		if got := JSString(c.in); got != c.want {
			t.Errorf("JSString(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestJSONQuote(t *testing.T) {
	got := JSONQuote("a\"\\\b\f\n\r\t\x01\x1f<>& é")
	want := "\"a\\\"\\\\\\b\\f\\n\\r\\t\\u0001\\u001f<>& é\""
	if got != want {
		t.Fatalf("JSONQuote = %q, want %q", got, want)
	}
}

func TestJSDecodeUTF8(t *testing.T) {
	for _, c := range []struct{ hex, want string }{
		{"e282", "�"},
		{"e28241", "�A"},
		{"f0908080", "\U00010000"},
		{"c0af", "��"},
		{"eda080", "���"},
		{"f4908080", "����"},
		{"41ff42", "A�B"},
		{"e2", "�"},
		{"f09f9880", "😀"},
	} {
		raw, _ := hex.DecodeString(c.hex)
		if got := JSDecodeUTF8(raw); got != c.want {
			t.Errorf("JSDecodeUTF8(%s) = %q, want %q", c.hex, got, c.want)
		}
	}
}

func TestJSSliceUTF16(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"abc", 2, "ab"},
		{"abc", 80, "abc"},
		{"a😀b", 2, "a�"},
		{"a😀b", 3, "a😀"},
		{"x", 0, ""},
	} {
		if got := JSSliceUTF16(c.in, c.n); got != c.want {
			t.Errorf("JSSliceUTF16(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

func TestJSCompareStrings(t *testing.T) {
	// U+FF5E sorts after U+1F600 in UTF-8 bytes but before it in UTF-16 units.
	if JSCompareStrings("\U0001F600", "～") >= 0 {
		t.Fatal("astral character must sort before U+FF5E, as in JavaScript")
	}
	if JSCompareStrings("a", "ab") >= 0 || JSCompareStrings("b", "a") <= 0 || JSCompareStrings("a", "a") != 0 {
		t.Fatal("plain ordering broken")
	}
}
