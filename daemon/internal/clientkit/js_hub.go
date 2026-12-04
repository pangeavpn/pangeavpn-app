package clientkit

// JavaScript semantics needed by the hub package (clientkit/hub), kept apart
// from js.go so modules can be ported in parallel.

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// JSTruthy is JavaScript's ToBoolean: false for undefined, null, false, 0,
// NaN and "", true for everything else (objects and arrays included).
func JSTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case undefinedValue:
		return false
	case bool:
		return t
	case string:
		return t != ""
	}
	if f, ok := jsNumberValue(v); ok {
		return f != 0 && !math.IsNaN(f)
	}
	return true
}

// JSStringLength is String.prototype.length: UTF-16 code units, so a rune
// outside the Basic Multilingual Plane counts twice.
func JSStringLength(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// JSToLowerCase is String.prototype.toLowerCase: Unicode's full, locale
// independent lowercase mapping. It differs from strings.ToLower in two
// places: U+0130 (İ) becomes "i̇" (two code points, not a bare "i"), and a
// capital sigma at the end of a word becomes the final form ς.
func JSToLowerCase(s string) string {
	if isASCII(s) {
		return strings.ToLower(s)
	}
	runes := []rune(s)
	var b strings.Builder
	b.Grow(len(s))
	for i, r := range runes {
		switch r {
		case 'İ':
			b.WriteString("i̇")
		case 'Σ':
			if jsFinalSigma(runes, i) {
				b.WriteRune('ς')
			} else {
				b.WriteRune('σ')
			}
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// jsFinalSigma is Unicode's Final_Sigma condition for the sigma at i: a cased
// letter before it and none after it, skipping case-ignorable characters.
func jsFinalSigma(runes []rune, i int) bool {
	before := false
	for j := i - 1; j >= 0; j-- {
		if jsCaseIgnorable(runes[j]) {
			continue
		}
		before = jsCased(runes[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(runes); j++ {
		if jsCaseIgnorable(runes[j]) {
			continue
		}
		return !jsCased(runes[j])
	}
	return true
}

func jsCased(r rune) bool {
	return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) ||
		unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
}

// jsCaseIgnorable is Unicode's Case_Ignorable: Mn, Me, Cf, Lm, Sk, and the
// Word_Break MidLetter, MidNumLet and Single_Quote characters.
func jsCaseIgnorable(r rune) bool {
	switch r {
	case '\'', '.', ':', '·', '·', '՟', '״', '‘', '’',
		'․', '‧', '︓', '﹒', '﹕', '＇', '．', '：':
		return true
	}
	return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk)
}

// Date.parse, as V8 (node and Electron) implements it: the ECMAScript Date
// Time String Format first, then V8's legacy fallback parser, which accepts
// far more than the spec requires ("Aug 21", "1", "2026-08-21 00:00:00").
// Ported from V8's src/date/dateparser*.{h,cc} and ParseDateTimeString,
// quirks included: a NUL character ends the input, fractional seconds keep
// only their first nine significant digits before scaling, and a legacy UTC
// offset wraps around in 32-bit unsigned arithmetic.

const (
	dpNone                 = math.MaxInt32 // V8's kNone (kMaxInt)
	dpMaxSignificantDigits = 9
	// Smi::kMaxValue on 64-bit V8 without pointer compression (node).
	dpSmiMax = math.MaxInt32
)

const (
	dpMaxTimeInMs          = 864e13
	dpMaxTimeBeforeUTCInMs = dpMaxTimeInMs + 864e6
)

// Token tags. Keywords have tags >= 0: their keyword type.
const (
	dpTagInvalid    = -6
	dpTagUnknown    = -5
	dpTagWhiteSpace = -4
	dpTagNumber     = -3
	dpTagSymbol     = -2
	dpTagEnd        = -1
)

// Keyword types.
const (
	dpKwInvalid = iota
	dpKwMonthName
	dpKwTimeZoneName
	dpKwTimeSeparator
	dpKwAmPm
)

type dpToken struct {
	tag, length, value int
}

func (t dpToken) isNumber() bool                 { return t.tag == dpTagNumber }
func (t dpToken) isSymbol(c int) bool            { return t.tag == dpTagSymbol && t.value == c }
func (t dpToken) isWhiteSpace() bool             { return t.tag == dpTagWhiteSpace }
func (t dpToken) isEnd() bool                    { return t.tag == dpTagEnd }
func (t dpToken) isInvalid() bool                { return t.tag == dpTagInvalid }
func (t dpToken) isKeyword() bool                { return t.tag >= 0 }
func (t dpToken) isKeywordType(k int) bool       { return t.tag == k }
func (t dpToken) isFixedLengthNumber(n int) bool { return t.isNumber() && t.length == n }
func (t dpToken) isAsciiSign() bool {
	return t.tag == dpTagSymbol && (t.value == '-' || t.value == '+')
}
func (t dpToken) asciiSign() int { return 44 - t.value }
func (t dpToken) isKeywordZ() bool {
	return t.tag == dpKwTimeZoneName && t.length == 1 && t.value == 0
}

var dpKeywords = []struct {
	prefix [3]rune
	kind   int
	value  int
}{
	{[3]rune{'j', 'a', 'n'}, dpKwMonthName, 1},
	{[3]rune{'f', 'e', 'b'}, dpKwMonthName, 2},
	{[3]rune{'m', 'a', 'r'}, dpKwMonthName, 3},
	{[3]rune{'a', 'p', 'r'}, dpKwMonthName, 4},
	{[3]rune{'m', 'a', 'y'}, dpKwMonthName, 5},
	{[3]rune{'j', 'u', 'n'}, dpKwMonthName, 6},
	{[3]rune{'j', 'u', 'l'}, dpKwMonthName, 7},
	{[3]rune{'a', 'u', 'g'}, dpKwMonthName, 8},
	{[3]rune{'s', 'e', 'p'}, dpKwMonthName, 9},
	{[3]rune{'o', 'c', 't'}, dpKwMonthName, 10},
	{[3]rune{'n', 'o', 'v'}, dpKwMonthName, 11},
	{[3]rune{'d', 'e', 'c'}, dpKwMonthName, 12},
	{[3]rune{'a', 'm', 0}, dpKwAmPm, 0},
	{[3]rune{'p', 'm', 0}, dpKwAmPm, 12},
	{[3]rune{'u', 't', 0}, dpKwTimeZoneName, 0},
	{[3]rune{'u', 't', 'c'}, dpKwTimeZoneName, 0},
	{[3]rune{'z', 0, 0}, dpKwTimeZoneName, 0},
	{[3]rune{'g', 'm', 't'}, dpKwTimeZoneName, 0},
	{[3]rune{'c', 'd', 't'}, dpKwTimeZoneName, -5},
	{[3]rune{'c', 's', 't'}, dpKwTimeZoneName, -6},
	{[3]rune{'e', 'd', 't'}, dpKwTimeZoneName, -4},
	{[3]rune{'e', 's', 't'}, dpKwTimeZoneName, -5},
	{[3]rune{'m', 'd', 't'}, dpKwTimeZoneName, -6},
	{[3]rune{'m', 's', 't'}, dpKwTimeZoneName, -7},
	{[3]rune{'p', 'd', 't'}, dpKwTimeZoneName, -7},
	{[3]rune{'p', 's', 't'}, dpKwTimeZoneName, -8},
	{[3]rune{'t', 0, 0}, dpKwTimeSeparator, 0},
}

// dpLookup is KeywordTable::Lookup: a word longer than its keyword only
// matches a month name.
func dpLookup(prefix [3]rune, length int) (kind, value int) {
	for _, k := range dpKeywords {
		if k.prefix == prefix && (length <= 3 || k.kind == dpKwMonthName) {
			return k.kind, k.value
		}
	}
	return dpKwInvalid, 0
}

// dpReader is V8's InputReader over UTF-16 code units. ch is 0 at the end,
// and so is a NUL in the input, which therefore ends it.
type dpReader struct {
	buf   []uint16
	index int
	ch    rune
}

func (r *dpReader) next() {
	if r.index < len(r.buf) {
		r.ch = rune(r.buf[r.index])
	} else {
		r.ch = 0
	}
	r.index++
}

func (r *dpReader) isEnd() bool               { return r.ch == 0 }
func (r *dpReader) isAsciiDigit() bool        { return r.ch >= '0' && r.ch <= '9' }
func (r *dpReader) isAsciiAlphaOrAbove() bool { return r.ch >= 'A' }
func (r *dpReader) isWhiteSpaceChar() bool    { return dpIsWhiteSpace(r.ch) }

func (r *dpReader) skip(c rune) bool {
	if r.ch == c {
		r.next()
		return true
	}
	return false
}

func (r *dpReader) readUnsignedNumeral() int {
	n, i := 0, 0
	for r.ch == '0' {
		r.next()
	}
	for r.isAsciiDigit() {
		if i < dpMaxSignificantDigits {
			n = n*10 + int(r.ch-'0')
		}
		i++
		r.next()
	}
	return n
}

func (r *dpReader) readWord() (prefix [3]rune, length int) {
	for ; r.isAsciiAlphaOrAbove() && !r.isWhiteSpaceChar(); r.next() {
		if length < 3 {
			prefix[length] = r.ch | 0x20 // AsciiAlphaToLower
		}
		length++
	}
	return prefix, length
}

func (r *dpReader) skipWhiteSpace() bool {
	if dpIsWhiteSpace(r.ch) || dpIsLineTerminator(r.ch) {
		r.next()
		return true
	}
	return false
}

func (r *dpReader) skipParentheses() bool {
	if r.ch != '(' {
		return false
	}
	balance := 0
	for {
		if r.ch == ')' {
			balance--
		} else if r.ch == '(' {
			balance++
		}
		r.next()
		if !(balance > 0 && r.ch != 0) {
			break
		}
	}
	return true
}

// dpIsWhiteSpace is V8's IsWhiteSpace: ECMAScript WhiteSpace, without the
// line terminators.
func dpIsWhiteSpace(c rune) bool {
	return IsJSWhitespace(c) && !dpIsLineTerminator(c)
}

func dpIsLineTerminator(c rune) bool {
	return c == '\n' || c == '\r' || c == ' ' || c == ' '
}

type dpTokenizer struct {
	in   *dpReader
	peek dpToken
}

func (s *dpTokenizer) scan() dpToken {
	in := s.in
	pre := in.index
	if in.isEnd() {
		return dpToken{tag: dpTagEnd}
	}
	if in.isAsciiDigit() {
		n := in.readUnsignedNumeral()
		return dpToken{tag: dpTagNumber, length: in.index - pre, value: n}
	}
	for _, c := range []rune{':', '-', '+', '.', ')'} {
		if in.skip(c) {
			return dpToken{tag: dpTagSymbol, length: 1, value: int(c)}
		}
	}
	if in.isAsciiAlphaOrAbove() && !in.isWhiteSpaceChar() {
		prefix, length := in.readWord()
		kind, value := dpLookup(prefix, length)
		return dpToken{tag: kind, length: length, value: value}
	}
	if in.skipWhiteSpace() {
		return dpToken{tag: dpTagWhiteSpace, length: in.index - pre}
	}
	if in.skipParentheses() {
		return dpToken{tag: dpTagUnknown, length: 1, value: -1}
	}
	in.next()
	return dpToken{tag: dpTagUnknown, length: 1, value: -1}
}

func (s *dpTokenizer) next() dpToken {
	t := s.peek
	s.peek = s.scan()
	return t
}

func (s *dpTokenizer) skipSymbol(c int) bool {
	if s.peek.isSymbol(c) {
		s.peek = s.scan()
		return true
	}
	return false
}

func dpBetween(x, lo, hi int) bool { return x >= lo && x <= hi }

type dpTimeZone struct{ sign, hour, minute int }

func newDPTimeZone() dpTimeZone { return dpTimeZone{dpNone, dpNone, dpNone} }

func (z *dpTimeZone) set(offsetInHours int) {
	if offsetInHours < 0 {
		z.sign = -1
	} else {
		z.sign = 1
	}
	z.hour = offsetInHours * z.sign
	z.minute = 0
}

func (z *dpTimeZone) setSign(sign int) {
	if sign < 0 {
		z.sign = -1
	} else {
		z.sign = 1
	}
}

func (z *dpTimeZone) isExpecting(n int) bool {
	return z.hour != dpNone && z.minute == dpNone && dpBetween(n, 0, 59)
}
func (z *dpTimeZone) isUTC() bool   { return z.hour == 0 && z.minute == 0 }
func (z *dpTimeZone) isEmpty() bool { return z.hour == dpNone }

// write returns the offset in seconds, NaN for local time.
func (z *dpTimeZone) write() (float64, bool) {
	if z.sign == dpNone {
		return math.NaN(), true
	}
	if z.hour == dpNone {
		z.hour = 0
	}
	if z.minute == dpNone {
		z.minute = 0
	}
	// V8 does this in unsigned 32-bit arithmetic, so it wraps.
	total := uint32(z.hour)*3600 + uint32(z.minute)*60
	if total > dpSmiMax {
		return 0, false
	}
	seconds := int(total)
	if z.sign < 0 {
		seconds = -seconds
	}
	return float64(seconds), true
}

type dpTime struct {
	comp       [4]int
	index      int
	hourOffset int
}

func (t *dpTime) isEmpty() bool { return t.index == 0 }
func (t *dpTime) isExpecting(n int) bool {
	return (t.index == 1 && dpBetween(n, 0, 59)) || (t.index == 2 && dpBetween(n, 0, 59)) ||
		(t.index == 3 && dpBetween(n, 0, 999))
}
func (t *dpTime) add(n int) bool {
	if t.index < 4 {
		t.comp[t.index] = n
		t.index++
		return true
	}
	return false
}
func (t *dpTime) addFinal(n int) bool {
	if !t.add(n) {
		return false
	}
	for t.index < 4 {
		t.comp[t.index] = 0
		t.index++
	}
	return true
}

func (t *dpTime) write() (h, m, s, ms int, ok bool) {
	for t.index < 4 {
		t.comp[t.index] = 0
		t.index++
	}
	h, m, s, ms = t.comp[0], t.comp[1], t.comp[2], t.comp[3]
	if t.hourOffset != dpNone {
		if !dpBetween(h, 0, 12) {
			return 0, 0, 0, 0, false
		}
		h %= 12
		h += t.hourOffset
	}
	if !dpBetween(h, 0, 23) || !dpBetween(m, 0, 59) || !dpBetween(s, 0, 59) || !dpBetween(ms, 0, 999) {
		// A 24th hour is allowed if minutes, seconds, and milliseconds are 0.
		if h != 24 || m != 0 || s != 0 || ms != 0 {
			return 0, 0, 0, 0, false
		}
	}
	return h, m, s, ms, true
}

type dpDay struct {
	comp       [3]int
	index      int
	namedMonth int
	isISODate  bool
}

func (d *dpDay) isEmpty() bool { return d.index == 0 }
func (d *dpDay) add(n int) bool {
	if d.index < 3 {
		d.comp[d.index] = n
		d.index++
		return true
	}
	return false
}

func (d *dpDay) write() (year, month, day int, ok bool) {
	if d.index < 1 {
		return 0, 0, 0, false
	}
	// Day and month default to 1. This also leaves index at 3, which is why a
	// lone day with a named month reads its year from the defaulted slot.
	for d.index < 3 {
		d.comp[d.index] = 1
		d.index++
	}
	year = 0 // Default year is 0 (=> 2000) for KJS compatibility.
	month, day = dpNone, dpNone
	isDay := func(x int) bool { return dpBetween(x, 1, 31) }
	if d.namedMonth == dpNone {
		if d.isISODate || (d.index == 3 && !isDay(d.comp[0])) {
			year, month, day = d.comp[0], d.comp[1], d.comp[2]
		} else {
			month, day = d.comp[0], d.comp[1]
			if d.index == 3 {
				year = d.comp[2]
			}
		}
	} else {
		month = d.namedMonth
		if d.index == 1 {
			day = d.comp[0]
		} else if !isDay(d.comp[0]) {
			year, day = d.comp[0], d.comp[1]
		} else {
			day, year = d.comp[0], d.comp[1]
		}
	}
	if !d.isISODate {
		if dpBetween(year, 0, 49) {
			year += 2000
		} else if dpBetween(year, 50, 99) {
			year += 1900
		}
	}
	if year < math.MinInt32 || year > math.MaxInt32 || !dpBetween(month, 1, 12) || !isDay(day) {
		return 0, 0, 0, false
	}
	return year, month - 1, day, true
}

// dpReadMilliseconds keeps the first three significant digits of the
// numeral, inferred from its value and digit count (leading zeros included).
func dpReadMilliseconds(t dpToken) int {
	number, length := t.value, t.length
	if length < 3 {
		if length == 1 {
			number *= 100
		} else if length == 2 {
			number *= 10
		}
	} else if length > 3 {
		if length > dpMaxSignificantDigits {
			length = dpMaxSignificantDigits
		}
		factor := 1
		for {
			factor *= 10
			length--
			if length <= 3 {
				break
			}
		}
		number /= factor
	}
	return number
}

func dpParseES5(s *dpTokenizer, day *dpDay, tm *dpTime, tz *dpTimeZone) dpToken {
	// Mandatory date: [('-'|'+')yy]yyyy[':'MM[':'DD]]
	if s.peek.isAsciiSign() {
		// Keep the sign token, so invalid dates can be detected.
		sign := s.next()
		if !s.peek.isFixedLengthNumber(6) {
			return sign
		}
		year := s.next().value
		if sign.asciiSign() < 0 && year == 0 {
			return sign
		}
		day.add(sign.asciiSign() * year)
	} else if s.peek.isFixedLengthNumber(4) {
		day.add(s.next().value)
	} else {
		return s.next()
	}
	if s.skipSymbol('-') {
		if !s.peek.isFixedLengthNumber(2) || !dpBetween(s.peek.value, 1, 12) {
			return s.next()
		}
		day.add(s.next().value)
		if s.skipSymbol('-') {
			if !s.peek.isFixedLengthNumber(2) || !dpBetween(s.peek.value, 1, 31) {
				return s.next()
			}
			day.add(s.next().value)
		}
	}
	// Optional time: 'T'HH':'mm[':'ss['.'sss]]Z
	if !s.peek.isKeywordType(dpKwTimeSeparator) {
		if !s.peek.isEnd() {
			return s.next()
		}
	} else {
		s.next()
		if !s.peek.isFixedLengthNumber(2) || !dpBetween(s.peek.value, 0, 24) {
			return dpToken{tag: dpTagInvalid}
		}
		// Allow 24:00[:00[.000]], but no other time starting with 24.
		hourIs24 := s.peek.value == 24
		tm.add(s.next().value)
		if !s.skipSymbol(':') {
			return dpToken{tag: dpTagInvalid}
		}
		if !s.peek.isFixedLengthNumber(2) || !dpBetween(s.peek.value, 0, 59) || (hourIs24 && s.peek.value > 0) {
			return dpToken{tag: dpTagInvalid}
		}
		tm.add(s.next().value)
		if s.skipSymbol(':') {
			if !s.peek.isFixedLengthNumber(2) || !dpBetween(s.peek.value, 0, 59) || (hourIs24 && s.peek.value > 0) {
				return dpToken{tag: dpTagInvalid}
			}
			tm.add(s.next().value)
			if s.skipSymbol('.') {
				if !s.peek.isNumber() || (hourIs24 && s.peek.value > 0) {
					return dpToken{tag: dpTagInvalid}
				}
				// Allow more or less than the mandated three digits.
				tm.add(dpReadMilliseconds(s.next()))
			}
		}
		// Optional time zone: 'Z' | ('+'|'-')hh':'mm
		if s.peek.isKeywordZ() {
			s.next()
			tz.set(0)
		} else if s.peek.isSymbol('+') || s.peek.isSymbol('-') {
			if s.next().value == '+' {
				tz.setSign(1)
			} else {
				tz.setSign(-1)
			}
			if s.peek.isFixedLengthNumber(4) {
				// hhmm extension syntax.
				hourmin := s.next().value
				hour, minute := hourmin/100, hourmin%100
				if !dpBetween(hour, 0, 23) || !dpBetween(minute, 0, 59) {
					return dpToken{tag: dpTagInvalid}
				}
				tz.hour, tz.minute = hour, minute
			} else {
				if !s.peek.isFixedLengthNumber(2) || !dpBetween(s.peek.value, 0, 23) {
					return dpToken{tag: dpTagInvalid}
				}
				tz.hour = s.next().value
				if !s.skipSymbol(':') {
					return dpToken{tag: dpTagInvalid}
				}
				if !s.peek.isFixedLengthNumber(2) || !dpBetween(s.peek.value, 0, 59) {
					return dpToken{tag: dpTagInvalid}
				}
				tz.minute = s.next().value
			}
		}
		if !s.peek.isEnd() {
			return dpToken{tag: dpTagInvalid}
		}
	}
	// "When the time zone offset is absent, date-only forms are interpreted
	// as a UTC time and date-time forms are interpreted as a local time."
	if tz.isEmpty() && tm.isEmpty() {
		tz.set(0)
	}
	day.isISODate = true
	return dpToken{tag: dpTagEnd}
}

// dpParse is DateParser::Parse: the broken-down fields and the UTC offset in
// seconds (NaN: local time).
func dpParse(str string) (year, month, dayOfMonth, h, m, sec, ms int, offset float64, ok bool) {
	in := &dpReader{buf: utf16.Encode([]rune(str))}
	in.next()
	s := &dpTokenizer{in: in}
	s.peek = s.scan()
	tz := newDPTimeZone()
	tm := dpTime{hourOffset: dpNone}
	day := dpDay{namedMonth: dpNone}

	token := dpParseES5(s, &day, &tm, &tz)
	if token.isInvalid() {
		return
	}
	hasReadNumber := !day.isEmpty()
	// Anything left goes to the legacy parser.
	for ; !token.isEnd(); token = s.next() {
		switch {
		case token.isNumber():
			hasReadNumber = true
			n := token.value
			if s.skipSymbol(':') {
				if s.skipSymbol(':') {
					// n + "::"
					if !tm.isEmpty() {
						return
					}
					tm.add(n)
					tm.add(0)
				} else {
					// n + ":"
					if !tm.add(n) {
						return
					}
					if s.peek.isSymbol('.') {
						s.next()
					}
				}
			} else if s.skipSymbol('.') && tm.isExpecting(n) {
				tm.add(n)
				if !s.peek.isNumber() {
					return
				}
				msv := dpReadMilliseconds(s.next())
				if msv < 0 {
					return
				}
				tm.addFinal(msv)
			} else if tz.isExpecting(n) {
				tz.minute = n
			} else if tm.isExpecting(n) {
				tm.addFinal(n)
				// Require end, white space, "Z", "+" or "-" immediately after
				// finalizing time.
				p := s.peek
				if !p.isEnd() && !p.isWhiteSpace() && !p.isKeywordZ() && !p.isAsciiSign() {
					return
				}
			} else {
				if !day.add(n) {
					return
				}
				s.skipSymbol('-')
			}
		case token.isKeyword():
			if token.tag == dpKwAmPm && !tm.isEmpty() {
				tm.hourOffset = token.value
			} else if token.tag == dpKwMonthName {
				day.namedMonth = token.value
				s.skipSymbol('-')
			} else if token.tag == dpKwTimeZoneName && hasReadNumber {
				tz.set(token.value)
			} else {
				// Garbage words are illegal if a number has been read.
				if hasReadNumber {
					return
				}
				// The first number has to be separated from garbage words by
				// whitespace or other separators.
				if s.peek.isNumber() {
					return
				}
			}
		case token.isAsciiSign() && (tz.isUTC() || !tm.isEmpty()):
			// Parse UTC offset (only after UTC or time).
			tz.setSign(token.asciiSign())
			// The following number may be empty.
			n, length := 0, 0
			if s.peek.isNumber() {
				t := s.next()
				length, n = t.length, t.value
			}
			hasReadNumber = true
			if s.peek.isSymbol(':') {
				tz.hour = n
				tz.minute = dpNone
			} else if length == 2 || length == 1 {
				// Time zones like GMT-8.
				tz.hour, tz.minute = n, 0
			} else if length == 4 || length == 3 {
				// Time zones like GMT-0800.
				tz.hour, tz.minute = n/100, n%100
			} else {
				// No need to accept time zones like GMT-12345.
				return
			}
		case (token.isAsciiSign() || token.isSymbol(')')) && hasReadNumber:
			// Extra sign or ')' is illegal if a number has been read.
			return
		default:
			// Ignore other characters and whitespace.
		}
	}

	if year, month, dayOfMonth, ok = day.write(); !ok {
		return
	}
	if h, m, sec, ms, ok = tm.write(); !ok {
		return
	}
	offset, ok = tz.write()
	return
}

// JSDateParse is Date.parse for a string: epoch milliseconds, or NaN.
func JSDateParse(s string) float64 {
	year, month, day, h, m, sec, ms, offset, ok := dpParse(s)
	// MakeDay is NaN outside V8's year range.
	if !ok || year < -1000000 || year > 1000000 {
		return math.NaN()
	}
	date := float64(jsDaysFromCivil(year, month)+int64(day)-1)*864e5 +
		float64(h)*36e5 + float64(m)*6e4 + float64(sec)*1e3 + float64(ms)
	if math.IsNaN(offset) {
		if date < -dpMaxTimeBeforeUTCInMs || date > dpMaxTimeBeforeUTCInMs {
			return math.NaN()
		}
		date = jsLocalToUTC(date)
	} else {
		date -= offset * 1000
		if date < -dpMaxTimeInMs || date > dpMaxTimeInMs {
			return math.NaN()
		}
	}
	// TimeClip.
	if math.Abs(date) > dpMaxTimeInMs {
		return math.NaN()
	}
	return math.Trunc(date) + 0
}

// jsDaysFromCivil is the day number of the first of month (0-based) in year,
// counted from 1970-01-01 in the proleptic Gregorian calendar.
func jsDaysFromCivil(year, month int) int64 {
	y := int64(year) + int64(month/12)
	mo := int64(month % 12)
	if mo < 0 {
		mo += 12
		y--
	}
	// Howard Hinnant's days_from_civil, with March as the first month.
	if mo < 2 {
		y--
	}
	era := y
	if era < 0 {
		era -= 399
	}
	era /= 400
	yoe := y - era*400
	mp := (mo + 10) % 12 // 0-based month, counted from March
	doy := (153*mp + 2) / 5
	doe := yoe*365 + yoe/4 - yoe/100 + doy
	return era*146097 + doe - 719468
}

// jsLocalToUTC converts a local wall-clock time, given as milliseconds as if
// it were UTC, to UTC milliseconds using the system time zone. Like V8 (ICU's
// UCAL_TZ_LOCAL_FORMER), a time repeated when clocks go back is the earlier
// of the two instants, and a time skipped when clocks go forward is read with
// the offset from before the change; time.Date leaves both unspecified.
func jsLocalToUTC(localMs float64) float64 {
	local := int64(localMs)
	offsetAt := func(utcMs int64) int64 {
		_, seconds := time.UnixMilli(utcMs).In(time.Local).Zone()
		return int64(seconds) * 1000
	}
	const day = 86400000
	var best, earliest int64
	found := false
	for i, probe := range []int64{local - day, local, local + day} {
		offset := offsetAt(probe)
		candidate := local - offset
		if i == 0 || candidate < earliest {
			earliest = candidate
		}
		if offsetAt(candidate) == offset && (!found || candidate < best) {
			best, found = candidate, true
		}
	}
	if !found {
		// Skipped: use the offset in force just before the change.
		best = local - offsetAt(earliest)
	}
	return float64(best)
}
