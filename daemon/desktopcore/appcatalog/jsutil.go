package appcatalog

import (
	"bytes"
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// JavaScript semantics the TS module leans on, kept private to this package.
//
// Its regexes carry no u flag, so:
//   - /i only folds ASCII letters (Go's (?i) would also fold ſ and K, the
//     Kelvin sign, into s and k). Patterns are therefore matched,
//     case-sensitively and lower-case, against lowerASCII(input), and any
//     capture is sliced from the original string by index.
//   - . stops at every line terminator, not only \n; reNT stands in for it.
//   - \s is Unicode whitespace; reWS stands in for it.

const (
	reNT   = `[^\n\r\x{2028}\x{2029}]`
	reTerm = `[\n\r\x{2028}\x{2029}]`
	reWS   = `[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`
)

// lowerASCII lower-cases A-Z only, keeping every byte offset.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

func hasSuffixFold(s, suffix string) bool {
	return strings.HasSuffix(lowerASCII(s), suffix)
}

func isLineTerminator(r rune) bool {
	return r == 0x0a || r == 0x0d || r == 0x2028 || r == 0x2029
}

func isASCIILetter(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// splitLines is s.split(/\r?\n/).
func splitLines(s string) []string {
	parts := strings.Split(s, "\n")
	for i := 0; i < len(parts)-1; i++ {
		parts[i] = strings.TrimSuffix(parts[i], "\r")
	}
	return parts
}

// sliceUTF16 is s.slice(start) where start counts UTF-16 code units.
func sliceUTF16(s string, start int) string {
	units := utf16.Encode([]rune(s))
	if start >= len(units) {
		return ""
	}
	return string(utf16.Decode(units[start:]))
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// parseIntBase10 is Number.parseInt(s, 10).
func parseIntBase10(s string) float64 {
	s = strings.TrimLeftFunc(s, clientkit.IsJSWhitespace)
	sign := 1.0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	end := 0
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	if end == 0 {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s[:end], 64) // out of range gives ±Inf, as in JS
	return sign * f
}

// toInt32 is ECMAScript ToInt32, for the bitwise &.
func toInt32(f float64) int32 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	m := math.Mod(math.Trunc(f), 1<<32)
	if m < 0 {
		m += 1 << 32
	}
	return int32(uint32(m))
}

// isArrayIndex reports whether a property key is an array index, which a
// JavaScript object lists before its other keys, in numeric order.
func isArrayIndex(key string) (uint32, bool) {
	if key == "" || (len(key) > 1 && key[0] == '0') || !isDigits(key) {
		return 0, false
	}
	n, err := strconv.ParseUint(key, 10, 32)
	if err != nil || n == math.MaxUint32 {
		return 0, false
	}
	return uint32(n), true
}

// jsOwnKeys orders keys (given in insertion order) as Object.keys would.
func jsOwnKeys(insertion []string) []string {
	var indices, others []string
	for _, k := range insertion {
		if _, ok := isArrayIndex(k); ok {
			indices = append(indices, k)
		} else {
			others = append(others, k)
		}
	}
	slices.SortStableFunc(indices, func(a, b string) int {
		x, _ := isArrayIndex(a)
		y, _ := isArrayIndex(b)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	})
	return append(indices, others...)
}

// marshalOrdered writes a JSON object whose keys come out in JavaScript's order.
func marshalOrdered(keys []string, value func(string) any) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, k := range jsOwnKeys(keys) {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := json.Marshal(k)
		if err != nil {
			return nil, err
		}
		vb, err := json.Marshal(value(k))
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// runeAt decodes the rune at byte i, or reports false at the end.
func runeAt(s string, i int) (rune, int, bool) {
	if i >= len(s) {
		return 0, 0, false
	}
	r, size := utf8.DecodeRuneInString(s[i:])
	return r, size, true
}
