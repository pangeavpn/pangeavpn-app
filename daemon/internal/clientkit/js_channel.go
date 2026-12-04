package clientkit

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// JavaScript semantics the hub channel's port leans on (daemon/desktopcore/hub):
// String(), Number#toString, JSON.stringify of a string, Buffer#toString("utf8"),
// String#slice and the default Array#sort order, all of which work in UTF-16
// code units where Go works in bytes or runes.

// JSString is String(v) for the values encoding/json produces, plus Undefined.
func JSString(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case undefinedValue:
		return "undefined"
	case bool:
		if t {
			return "true"
		}
		return "false"
	case string:
		return t
	case []any:
		// Array.prototype.join: null and undefined elements become "".
		parts := make([]string, len(t))
		for i, e := range t {
			if e == nil || e == Undefined {
				continue
			}
			parts[i] = JSString(e)
		}
		return strings.Join(parts, ",")
	case map[string]any:
		return "[object Object]"
	}
	if f, ok := jsNumberValue(v); ok {
		return JSNumberToString(f)
	}
	return "[object Object]"
}

// JSNumberToString is Number.prototype.toString() with no radix
// (ECMAScript Number::toString).
func JSNumberToString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case f == 0:
		return "0"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f < 0:
		return "-" + JSNumberToString(-f)
	}
	// The shortest digits that round-trip, and n such that f = 0.digits × 10^n.
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mantissa, expPart, _ := strings.Cut(e, "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	exp, _ := strconv.Atoi(expPart)
	k, n := len(digits), exp+1
	switch {
	case k <= n && n <= 21:
		return digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return "0." + strings.Repeat("0", -n) + digits
	}
	sign := "+"
	if n-1 < 0 {
		sign = "-"
	}
	abs := strconv.Itoa(int(math.Abs(float64(n - 1))))
	if k == 1 {
		return digits + "e" + sign + abs
	}
	return digits[:1] + "." + digits[1:] + "e" + sign + abs
}

// JSONQuote is JSON.stringify(s) for a string: only '"', '\\' and control
// characters are escaped, so '<', '>', '&', U+2028 and U+2029 stay literal
// where encoding/json would escape them.
func JSONQuote(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(`\u00`)
				b.WriteByte("0123456789abcdef"[r>>4])
				b.WriteByte("0123456789abcdef"[r&0xF])
			} else {
				// An invalid byte reads as U+FFFD, as it would have on the way into JS.
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// JSDecodeUTF8 is Buffer#toString("utf8") and TextDecoder: the WHATWG UTF-8
// decoder, which replaces each maximal ill-formed subsequence with one U+FFFD
// (Go's conversions replace each bad byte instead).
func JSDecodeUTF8(p []byte) string {
	var b strings.Builder
	b.Grow(len(p))
	var cp rune
	needed, seen := 0, 0
	lower, upper := byte(0x80), byte(0xBF)
	for i := 0; i < len(p); {
		c := p[i]
		if needed == 0 {
			i++
			switch {
			case c <= 0x7F:
				b.WriteByte(c)
			case c >= 0xC2 && c <= 0xDF:
				needed, cp = 1, rune(c&0x1F)
			case c >= 0xE0 && c <= 0xEF:
				if c == 0xE0 {
					lower = 0xA0
				}
				if c == 0xED {
					upper = 0x9F
				}
				needed, cp = 2, rune(c&0x0F)
			case c >= 0xF0 && c <= 0xF4:
				if c == 0xF0 {
					lower = 0x90
				}
				if c == 0xF4 {
					upper = 0x8F
				}
				needed, cp = 3, rune(c&0x07)
			default:
				b.WriteRune(utf8.RuneError)
			}
			continue
		}
		if c < lower || c > upper {
			// The byte is not consumed: it starts the next sequence.
			cp, needed, seen, lower, upper = 0, 0, 0, 0x80, 0xBF
			b.WriteRune(utf8.RuneError)
			continue
		}
		i++
		lower, upper = 0x80, 0xBF
		cp = cp<<6 | rune(c&0x3F)
		seen++
		if seen == needed {
			b.WriteRune(cp)
			cp, needed, seen = 0, 0, 0
		}
	}
	if needed != 0 {
		b.WriteRune(utf8.RuneError)
	}
	return b.String()
}

// JSSliceUTF16 is s.slice(0, n) counted in UTF-16 code units. A surrogate
// pair cut in half leaves a lone surrogate in JavaScript, which a Go string
// cannot hold, so it becomes U+FFFD (what it turns into on any JSON boundary).
func JSSliceUTF16(s string, n int) string {
	if n <= 0 {
		return ""
	}
	units := 0
	for i, r := range s {
		w := utf16.RuneLen(r)
		if w < 0 {
			w = 1
		}
		if units+w > n {
			if units < n {
				return s[:i] + string(utf8.RuneError)
			}
			return s[:i]
		}
		units += w
	}
	return s
}

// JSCompareStrings orders a and b as Array#sort's default comparator does:
// by UTF-16 code units, which differs from Go's byte order above U+FFFF.
func JSCompareStrings(a, b string) int {
	ua, ub := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(ua) && i < len(ub); i++ {
		if ua[i] != ub[i] {
			if ua[i] < ub[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(ua) < len(ub):
		return -1
	case len(ua) > len(ub):
		return 1
	}
	return 0
}
