// Package clientkit holds the desktop client's pure logic, ported from
// apps/desktop/src/shared and the renderer's helpers. The Electron tests
// run against it unchanged (apps/desktop/conformance), so every function
// keeps its TypeScript behaviour, including on untrusted input. Functions
// that took `unknown` take `any` holding what encoding/json produces (nil,
// bool, float64, string, []any, map[string]any) or Undefined.
package clientkit

import (
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

type undefinedValue struct{}

// Undefined stands for JavaScript's undefined, which JSON cannot carry.
var Undefined any = undefinedValue{}

// IsJSWhitespace is ECMAScript WhiteSpace or LineTerminator: what trim()
// strips and what \s matches.
func IsJSWhitespace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', '\ufeff', '\u2028', '\u2029':
		return true
	}
	return unicode.Is(unicode.Zs, r)
}

// JSTrim is String.prototype.trim.
func JSTrim(s string) string {
	return strings.TrimFunc(s, IsJSWhitespace)
}

// JSSplitRun is s.split(/[\s<extra>]+/): it splits on maximal runs of JS
// whitespace or any rune in extra, keeping the empty strings JavaScript
// keeps at either end.
func JSSplitRun(s, extra string) []string {
	sep := func(r rune) bool { return IsJSWhitespace(r) || strings.ContainsRune(extra, r) }
	var parts []string
	var cur strings.Builder
	inSep := false
	for _, r := range s {
		if sep(r) {
			if !inSep {
				parts = append(parts, cur.String())
				cur.Reset()
				inSep = true
			}
			continue
		}
		inSep = false
		cur.WriteRune(r)
	}
	return append(parts, cur.String())
}

var (
	jsDecimal    = regexp.MustCompile(`^[+-]?(?:Infinity|(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?)$`)
	jsNonDecimal = regexp.MustCompile(`^0(?:[xX][0-9a-fA-F]+|[oO][0-7]+|[bB][01]+)$`)
)

// JSNumber is Number(s) for a string: StringToNumber in ECMAScript.
func JSNumber(s string) float64 {
	t := JSTrim(s)
	if t == "" {
		return 0
	}
	if jsNonDecimal.MatchString(t) {
		base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[t[1]]
		f := 0.0
		for _, c := range t[2:] {
			d, _ := strconv.ParseInt(string(c), base, 64)
			f = f*float64(base) + float64(d)
		}
		return f
	}
	if !jsDecimal.MatchString(t) {
		return math.NaN()
	}
	switch strings.TrimLeft(t, "+") {
	case "Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return math.NaN()
	}
	// Out of range, ParseFloat returns ±Inf or ±0 as JavaScript does.
	return f
}

// IsJSInteger is Number.isInteger for a float64.
func IsJSInteger(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
}

// jsNumberValue reports v as a number when it is one in JavaScript terms
// (typeof v === "number"), accepting Go's integer types from Go callers.
func jsNumberValue(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	}
	return 0, false
}
