package clientkit

// JavaScript semantics the desktop main-process ports (desktopcore/diag and
// desktopcore/app) rely on and Go's standard library does not reproduce:
// RegExp (lookbehind, lookahead, the i flag's canonicalisation, \s as JS
// whitespace, lastIndex), String() of a value, Number#toString, UTF-16
// lengths and the case mappings of toUpperCase/toLowerCase, Node's UTF-8
// decoding of a Buffer, Date#toISOString, and JSON.parse/JSON.stringify with
// JavaScript's property order and number formatting.

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf16"
)

// ---------------------------------------------------------------------------
// Bytes, dates and JSON as Node sees them.

// NodeUTF8Decode is buf.toString("utf8"): the WHATWG decoder, which replaces
// each maximal invalid subsequence with one U+FFFD (Go's range loop would
// emit one per byte).
func NodeUTF8Decode(b []byte) string {
	var out strings.Builder
	out.Grow(len(b))
	needed, seen := 0, 0
	var cp rune
	lower, upper := byte(0x80), byte(0xBF)
	for i := 0; i < len(b); i++ {
		c := b[i]
		if needed == 0 {
			switch {
			case c <= 0x7F:
				out.WriteByte(c)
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
				out.WriteRune(0xFFFD)
			}
			continue
		}
		if c < lower || c > upper {
			needed, seen, cp = 0, 0, 0
			lower, upper = 0x80, 0xBF
			out.WriteRune(0xFFFD)
			i-- // the byte starts over
			continue
		}
		lower, upper = 0x80, 0xBF
		cp = cp<<6 | rune(c&0x3F)
		seen++
		if seen == needed {
			out.WriteRune(cp)
			needed, seen, cp = 0, 0, 0
		}
	}
	if needed != 0 {
		out.WriteRune(0xFFFD)
	}
	return out.String()
}

// ErrInvalidTimeValue is the RangeError Date#toISOString throws on an invalid date.
var ErrInvalidTimeValue = errors.New("Invalid time value")

// JSDateISO is new Date(ms).toISOString().
func JSDateISO(ms float64) (string, error) {
	// TimeClip.
	if math.IsNaN(ms) || math.IsInf(ms, 0) || math.Abs(ms) > 8.64e15 {
		return "", ErrInvalidTimeValue
	}
	t := time.UnixMilli(int64(math.Trunc(ms))).UTC()
	year := t.Year()
	var y string
	switch {
	case year >= 0 && year <= 9999:
		y = fmt.Sprintf("%04d", year)
	case year < 0:
		y = fmt.Sprintf("-%06d", -year)
	default:
		y = fmt.Sprintf("+%06d", year)
	}
	return fmt.Sprintf("%s-%02d-%02dT%02d:%02d:%02d.%03dZ", y, t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond()/1e6), nil
}

// jsArrayIndex reports whether key is an array index ("0".."4294967294" in
// canonical form), which JavaScript orders before every other key.
func jsArrayIndex(key string) (uint64, bool) {
	if key == "" || len(key) > 10 || (len(key) > 1 && key[0] == '0') {
		return 0, false
	}
	n, err := strconv.ParseUint(key, 10, 64)
	if err != nil || n >= 4294967295 {
		return 0, false
	}
	return n, true
}

// set is CreateDataProperty: a new key goes in JavaScript's order, an
// existing one keeps its place and takes the new value.
func (o JSObject) set(key string, value any) JSObject {
	for i := range o {
		if o[i].Key == key {
			o[i].Value = value
			return o
		}
	}
	return append(o, JSProp{key, value})
}

// ordered returns o's properties in OrdinaryOwnPropertyKeys order.
func (o JSObject) ordered() []JSProp {
	var idx, rest []JSProp
	for _, p := range o {
		if _, ok := jsArrayIndex(p.Key); ok {
			idx = append(idx, p)
		} else {
			rest = append(rest, p)
		}
	}
	sort.SliceStable(idx, func(i, j int) bool {
		a, _ := jsArrayIndex(idx[i].Key)
		b, _ := jsArrayIndex(idx[j].Key)
		return a < b
	})
	return append(idx, rest...)
}

// JSONParse is JSON.parse: objects come back as JSObject so their key
// order survives, numbers as float64.
func JSONParse(raw []byte) (any, error) {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	v, err := jsonParseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err == nil {
		return nil, errors.New("Unexpected non-whitespace character after JSON")
	}
	return v, nil
}

func jsonParseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := JSObject{}
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return nil, err
				}
				v, err := jsonParseValue(dec)
				if err != nil {
					return nil, err
				}
				obj = obj.set(k.(string), v)
			}
			_, err := dec.Token()
			return obj, err
		case '[':
			arr := []any{}
			for dec.More() {
				v, err := jsonParseValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			_, err := dec.Token()
			return arr, err
		}
		return nil, fmt.Errorf("unexpected %v", t)
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, err
		}
		return f, nil
	}
	return tok, nil
}

// JSONStringify is JSON.stringify(value, null, indent). ok is false where
// JavaScript returns undefined (value is Undefined). It takes the values
// JSONParse returns, encoding/json's (map keys then go integer-first, the
// rest sorted, since a Go map keeps no order), and json.RawMessage, which is
// parsed first so that it comes out as JSON.parse would have left it.
func JSONStringify(value any, indent string) (string, bool) {
	var b strings.Builder
	ok := jsonStringify(&b, value, indent, "")
	return b.String(), ok
}

func jsonQuote(b *strings.Builder, s string) {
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
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

func jsonStringify(b *strings.Builder, value any, indent, cur string) bool {
	switch v := value.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if v {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		jsonQuote(b, v)
	case json.RawMessage:
		parsed, err := JSONParse(v)
		if err != nil {
			return false
		}
		return jsonStringify(b, parsed, indent, cur)
	case []any:
		if len(v) == 0 {
			b.WriteString("[]")
			return true
		}
		inner := cur + indent
		b.WriteByte('[')
		for i, e := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			if indent != "" {
				b.WriteString("\n" + inner)
			}
			var eb strings.Builder
			if jsonStringify(&eb, e, indent, inner) {
				b.WriteString(eb.String())
			} else {
				b.WriteString("null")
			}
		}
		if indent != "" {
			b.WriteString("\n" + cur)
		}
		b.WriteByte(']')
	case map[string]any:
		obj := JSObject{}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			obj = append(obj, JSProp{k, v[k]})
		}
		return jsonStringify(b, obj, indent, cur)
	case JSObject:
		inner := cur + indent
		var parts []string
		for _, p := range v.ordered() {
			var eb strings.Builder
			if !jsonStringify(&eb, p.Value, indent, inner) {
				continue
			}
			var kb strings.Builder
			jsonQuote(&kb, p.Key)
			sep := ":"
			if indent != "" {
				sep = ": "
			}
			parts = append(parts, kb.String()+sep+eb.String())
		}
		if len(parts) == 0 {
			b.WriteString("{}")
			return true
		}
		if indent == "" {
			b.WriteString("{" + strings.Join(parts, ",") + "}")
			return true
		}
		b.WriteString("{\n" + inner + strings.Join(parts, ",\n"+inner) + "\n" + cur + "}")
	default:
		if value == Undefined {
			return false
		}
		f, isNum := jsNumberValue(value)
		if !isNum {
			raw, err := json.Marshal(value)
			if err != nil {
				return false
			}
			return jsonStringify(b, json.RawMessage(raw), indent, cur)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			b.WriteString("null")
		} else {
			b.WriteString(JSNumberToString(f))
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// Strings as JavaScript sees them: sequences of UTF-16 code units.

// JSUnits is s as UTF-16 code units.
func JSUnits(s string) []uint16 { return utf16.Encode([]rune(s)) }

// JSFromUnits turns UTF-16 code units back into a string. A lone surrogate,
// which a Go string cannot hold, becomes U+FFFD.
func JSFromUnits(u []uint16) string { return string(utf16.Decode(u)) }

// JSLength is s.length: its length in UTF-16 code units.
func JSLength(s string) int {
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

// JSSlice is s.slice(start, end) with non-negative indexes in UTF-16 code
// units, clamped as slice clamps them.
func JSSlice(s string, start, end int) string {
	u := JSUnits(s)
	if end > len(u) {
		end = len(u)
	}
	if start > end {
		return ""
	}
	return JSFromUnits(u[start:end])
}

// JSTrimEnd is String.prototype.trimEnd.
func JSTrimEnd(s string) string { return strings.TrimRightFunc(s, IsJSWhitespace) }

// jsUpperSpecial holds SpecialCasing.txt's unconditional uppercase mappings,
// the ones where toUpperCase yields more than one character.
var jsUpperSpecial = map[rune]string{
	0x00DF: "SS", 0x0149: "ʼN", 0x01F0: "J̌", 0x0390: "Ϊ́",
	0x03B0: "Ϋ́", 0x0587: "ԵՒ", 0x1E96: "H̱", 0x1E97: "T̈",
	0x1E98: "W̊", 0x1E99: "Y̊", 0x1E9A: "Aʾ", 0x1F50: "Υ̓",
	0x1F52: "Υ̓̀", 0x1F54: "Υ̓́", 0x1F56: "Υ̓͂",
	0x1FB2: "ᾺΙ", 0x1FB3: "ΑΙ", 0x1FB4: "ΆΙ", 0x1FB6: "Α͂",
	0x1FB7: "Α͂Ι", 0x1FBC: "ΑΙ", 0x1FC2: "ῊΙ", 0x1FC3: "ΗΙ",
	0x1FC4: "ΉΙ", 0x1FC6: "Η͂", 0x1FC7: "Η͂Ι", 0x1FCC: "ΗΙ",
	0x1FD2: "Ϊ̀", 0x1FD3: "Ϊ́", 0x1FD6: "Ι͂",
	0x1FD7: "Ϊ͂", 0x1FE2: "Ϋ̀", 0x1FE3: "Ϋ́",
	0x1FE4: "Ρ̓", 0x1FE6: "Υ͂", 0x1FE7: "Ϋ͂", 0x1FF2: "ῺΙ",
	0x1FF3: "ΩΙ", 0x1FF4: "ΏΙ", 0x1FF6: "Ω͂", 0x1FF7: "Ω͂Ι",
	0x1FFC: "ΩΙ", 0xFB00: "FF", 0xFB01: "FI", 0xFB02: "FL", 0xFB03: "FFI", 0xFB04: "FFL",
	0xFB05: "ST", 0xFB06: "ST", 0xFB13: "ՄՆ", 0xFB14: "ՄԵ", 0xFB15: "ՄԻ",
	0xFB16: "ՎՆ", 0xFB17: "ՄԽ",
}

func init() {
	// The Greek letters with ypogegrammeni: U+1F80..U+1FAF each become their
	// capital without it plus a capital iota.
	for _, block := range []struct{ from, to rune }{{0x1F80, 0x1F08}, {0x1F88, 0x1F08}, {0x1F90, 0x1F28}, {0x1F98, 0x1F28}, {0x1FA0, 0x1F68}, {0x1FA8, 0x1F68}} {
		for i := rune(0); i < 8; i++ {
			jsUpperSpecial[block.from+i] = string([]rune{block.to + i, 0x0399})
		}
	}
}

// JSToUpperCase is String.prototype.toUpperCase (locale-independent full
// case mapping: "ß" becomes "SS", which strings.ToUpper does not do).
func JSToUpperCase(s string) string {
	var b strings.Builder
	for _, r := range s {
		if sp, ok := jsUpperSpecial[r]; ok {
			b.WriteString(sp)
			continue
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return b.String()
}

// JSToLowerCase is String.prototype.toLowerCase: simple lowercase mappings
// plus "İ" (to "i̇") and the context-dependent final sigma.
func JSToLowerCase(s string) string {
	rs := []rune(s)
	var b strings.Builder
	for i, r := range rs {
		switch r {
		case 0x0130:
			b.WriteString("i̇")
			continue
		case 0x03A3:
			if jsFinalSigma(rs, i) {
				b.WriteRune(0x03C2)
				continue
			}
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// jsFinalSigma is Unicode's Final_Sigma condition: a cased letter before
// (skipping case-ignorables) and none after.
func jsFinalSigma(rs []rune, i int) bool {
	cased := func(r rune) bool {
		return unicode.IsUpper(r) || unicode.IsLower(r) || unicode.IsTitle(r) || unicode.Is(unicode.Other_Lowercase, r) || unicode.Is(unicode.Other_Uppercase, r)
	}
	ignorable := func(r rune) bool {
		return unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Lm, unicode.Sk) || r == '\'' || r == '.' || r == ':' || r == 0x00B7 || r == 0x2019
	}
	before := false
	for j := i - 1; j >= 0; j-- {
		if ignorable(rs[j]) {
			continue
		}
		before = cased(rs[j])
		break
	}
	if !before {
		return false
	}
	for j := i + 1; j < len(rs); j++ {
		if ignorable(rs[j]) {
			continue
		}
		return !cased(rs[j])
	}
	return true
}

// ---------------------------------------------------------------------------
// String(value) and Number#toString.

// JSNumberToString is Number.prototype.toString() in base 10.
func JSNumberToString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0"
	}
	sign := ""
	if f < 0 {
		sign, f = "-", -f
	}
	// Shortest round-tripping digits and their exponent, as ECMAScript's
	// Number::toString picks them.
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mant, expPart, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	exp, _ := strconv.Atoi(expPart)
	k := len(digits)
	n := exp + 1
	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	}
	expSign := "+"
	if n-1 < 0 {
		expSign = "-"
	}
	out := digits[:1]
	if k > 1 {
		out += "." + digits[1:]
	}
	return sign + out + "e" + expSign + strconv.Itoa(absInt(n-1))
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// JSParseInt is Number.parseInt(s, radix) for radix 2..36 (0 means 10, or
// 16 after a 0x prefix): leading whitespace and a sign are skipped, then the
// longest run of valid digits is read; NaN when there is none.
func JSParseInt(s string, radix int) float64 {
	s = strings.TrimLeftFunc(s, IsJSWhitespace)
	sign := 1.0
	if s != "" && (s[0] == '+' || s[0] == '-') {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
	}
	stripPrefix := radix == 0 || radix == 16
	if radix == 0 {
		radix = 10
	}
	if radix < 2 || radix > 36 {
		return math.NaN()
	}
	if stripPrefix && len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		s, radix = s[2:], 16
	}
	value, digits := 0.0, 0
	for _, c := range s {
		d := 99
		switch {
		case c >= '0' && c <= '9':
			d = int(c - '0')
		case c >= 'a' && c <= 'z':
			d = int(c-'a') + 10
		case c >= 'A' && c <= 'Z':
			d = int(c-'A') + 10
		}
		if d >= radix {
			break
		}
		value = value*float64(radix) + float64(d)
		digits++
	}
	if digits == 0 {
		return math.NaN()
	}
	return sign * value
}

// JSStringer is a value whose String() conversion only the JavaScript side
// can perform (an object with its own toString, a Symbol). JSString returns
// what it reports; ok false means the conversion threw.
type JSStringer interface {
	JSString() (s string, ok bool)
}

// ErrJSStringThrew is what JSString returns when the conversion throws.
var ErrJSStringThrew = errors.New("String() threw")

// JSString is String(value) for the values encoding/json produces, Undefined,
// Go numbers, errors (as their Error objects stringify: "Error: message" is
// not used by the ports, so errors give their message) and JSStringer.
func JSString(v any) (string, error) {
	switch t := v.(type) {
	case nil:
		return "null", nil
	case string:
		return t, nil
	case bool:
		if t {
			return "true", nil
		}
		return "false", nil
	case JSStringer:
		s, ok := t.JSString()
		if !ok {
			return "", ErrJSStringThrew
		}
		return s, nil
	case error:
		return t.Error(), nil
	case []any:
		// Array.prototype.join(","), where null and undefined become "".
		parts := make([]string, len(t))
		for i, e := range t {
			if e == nil || e == Undefined {
				continue
			}
			s, err := JSString(e)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return strings.Join(parts, ","), nil
	case map[string]any, JSObject:
		return "[object Object]", nil
	}
	if v == Undefined {
		return "undefined", nil
	}
	if f, ok := jsNumberValue(v); ok {
		return JSNumberToString(f), nil
	}
	return fmt.Sprint(v), nil
}

// JSObject is a JavaScript object with its own property order, for values
// whose key order JSON.stringify would show.
type JSObject []JSProp

// JSProp is one own property of a JSObject.
type JSProp struct {
	Key   string
	Value any
}

// ---------------------------------------------------------------------------
// RegExp: a backtracking matcher with ECMAScript semantics (Annex B syntax),
// for the patterns the ports carry over verbatim. RE2 has no lookbehind or
// lookahead, and its \s, case folding and $ differ from JavaScript's.

// JSRegExp is a compiled JavaScript regular expression. Like a RegExp object
// it is stateful when global or sticky (LastIndex), so such a value must not
// be shared between goroutines; a non-global one may be.
type JSRegExp struct {
	Source    string
	Flags     string
	LastIndex int

	global, ignoreCase, multiline, unicode, dotAll, sticky bool

	nGroups    int
	nRuns      int
	groupNames map[string]int
	root       jsNode
	ast        *reNode

	firstOnce  sync.Once
	first      func(rune) bool // which unit can start a match; nil when any can
	firstASCII [128]bool
}

// JSMatch is one match: Groups[0] is the whole match, Groups[i] capture i.
// A capture that did not participate has Defined[i] false (JS undefined).
type JSMatch struct {
	Index   int // in UTF-16 code units
	End     int
	Groups  []string
	Defined []bool
	Named   map[string]int
}

// MustCompileJS compiles a pattern as `new RegExp(pattern, flags)` would,
// panicking on a SyntaxError. For patterns fixed in the source.
func MustCompileJS(pattern, flags string) *JSRegExp {
	re, err := CompileJS(pattern, flags)
	if err != nil {
		panic(err)
	}
	return re
}

// CompileJS compiles a pattern as `new RegExp(pattern, flags)` would.
func CompileJS(pattern, flags string) (*JSRegExp, error) {
	re := &JSRegExp{Source: pattern, Flags: flags}
	for _, f := range flags {
		var p *bool
		switch f {
		case 'g':
			p = &re.global
		case 'i':
			p = &re.ignoreCase
		case 'm':
			p = &re.multiline
		case 'u':
			p = &re.unicode
		case 's':
			p = &re.dotAll
		case 'y':
			p = &re.sticky
		case 'd':
			continue
		default:
			return nil, fmt.Errorf("Invalid flags supplied to RegExp constructor '%s'", flags)
		}
		if *p {
			return nil, fmt.Errorf("Invalid flags supplied to RegExp constructor '%s'", flags)
		}
		*p = true
	}
	// Outside unicode mode the pattern, like the input, is UTF-16 code units:
	// an astral character is two of them.
	src := []rune(pattern)
	if !re.unicode {
		units := JSUnits(pattern)
		src = make([]rune, len(units))
		for i, u := range units {
			src[i] = rune(u)
		}
	}
	p := &reParser{re: re, src: src}
	p.countGroups()
	ast, err := p.parseDisjunction()
	if err != nil {
		return nil, fmt.Errorf("Invalid regular expression: /%s/%s: %v", pattern, flags, err)
	}
	if p.pos < len(p.src) {
		return nil, fmt.Errorf("Invalid regular expression: /%s/%s: Unmatched ')'", pattern, flags)
	}
	re.nGroups = p.groupCount
	re.groupNames = p.names
	re.ast = ast
	re.root = re.compile(ast, false)
	return re, nil
}

// Global reports the g flag.
func (re *JSRegExp) Global() bool { return re.global }

type reKind int

const (
	reEmpty reKind = iota
	reSeq
	reAlt
	reChar
	reGroup // capturing when group > 0
	reRepeat
	reBOL
	reEOL
	reWordB
	reNotWordB
	reLook
	reBackref
)

type reNode struct {
	kind   reKind
	subs   []*reNode
	set    *reCharSet
	group  int
	min    int
	max    int // -1: unbounded
	greedy bool
	ahead  bool
	negate bool
	// Captures inside a repeated atom, cleared on each iteration.
	firstGroup, lastGroup int
	name                  string // \k<name>, resolved at compile time
}

type reRange struct{ lo, hi rune }

type reCharSet struct {
	negate  bool
	ranges  []reRange
	classes []func(rune) bool
}

func (cs *reCharSet) has(c rune) bool {
	for _, r := range cs.ranges {
		if c >= r.lo && c <= r.hi {
			return true
		}
	}
	for _, f := range cs.classes {
		if f(c) {
			return true
		}
	}
	return false
}

func isJSLineTerminator(c rune) bool {
	return c == '\n' || c == '\r' || c == 0x2028 || c == 0x2029
}

func isJSWordChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func isJSDigit(c rune) bool { return c >= '0' && c <= '9' }

type reParser struct {
	re         *JSRegExp
	src        []rune
	pos        int
	groupCount int
	total      int
	names      map[string]int
	hasNamed   bool
}

// countGroups finds how many capturing groups the pattern has, which decides
// whether \N is a backreference or (Annex B) an octal escape.
func (p *reParser) countGroups() {
	inClass := false
	for i := 0; i < len(p.src); i++ {
		switch c := p.src[i]; {
		case c == '\\':
			i++
		case inClass:
			if c == ']' {
				inClass = false
			}
		case c == '[':
			inClass = true
		case c == '(':
			if i+1 < len(p.src) && p.src[i+1] == '?' {
				if i+2 < len(p.src) && p.src[i+2] == '<' && i+3 < len(p.src) && p.src[i+3] != '=' && p.src[i+3] != '!' {
					p.total++
					p.hasNamed = true
				}
				continue
			}
			p.total++
		}
	}
}

func (p *reParser) eof() bool { return p.pos >= len(p.src) }

func (p *reParser) peek() rune {
	if p.eof() {
		return -1
	}
	return p.src[p.pos]
}

func (p *reParser) lookingAt(s string) bool {
	rs := []rune(s)
	if p.pos+len(rs) > len(p.src) {
		return false
	}
	for i, r := range rs {
		if p.src[p.pos+i] != r {
			return false
		}
	}
	return true
}

func (p *reParser) parseDisjunction() (*reNode, error) {
	first, err := p.parseAlternative()
	if err != nil {
		return nil, err
	}
	if p.peek() != '|' {
		return first, nil
	}
	alt := &reNode{kind: reAlt, subs: []*reNode{first}}
	for p.peek() == '|' {
		p.pos++
		next, err := p.parseAlternative()
		if err != nil {
			return nil, err
		}
		alt.subs = append(alt.subs, next)
	}
	return alt, nil
}

func (p *reParser) parseAlternative() (*reNode, error) {
	seq := &reNode{kind: reSeq}
	for !p.eof() && p.peek() != '|' && p.peek() != ')' {
		term, err := p.parseTerm()
		if err != nil {
			return nil, err
		}
		seq.subs = append(seq.subs, term)
	}
	if len(seq.subs) == 1 {
		return seq.subs[0], nil
	}
	if len(seq.subs) == 0 {
		return &reNode{kind: reEmpty}, nil
	}
	return seq, nil
}

func (p *reParser) parseTerm() (*reNode, error) {
	groupsBefore := p.groupCount
	c := p.peek()
	var atom *reNode
	quantifiable := true
	switch c {
	case '^':
		p.pos++
		return &reNode{kind: reBOL}, nil
	case '$':
		p.pos++
		return &reNode{kind: reEOL}, nil
	case '\\':
		if p.lookingAt(`\b`) {
			p.pos += 2
			return &reNode{kind: reWordB}, nil
		}
		if p.lookingAt(`\B`) {
			p.pos += 2
			return &reNode{kind: reNotWordB}, nil
		}
		p.pos++
		a, err := p.parseAtomEscape()
		if err != nil {
			return nil, err
		}
		atom = a
	case '(':
		p.pos++
		switch {
		case p.lookingAt("?="), p.lookingAt("?!"):
			negate := p.src[p.pos+1] == '!'
			p.pos += 2
			inner, err := p.parseGroupBody()
			if err != nil {
				return nil, err
			}
			atom = &reNode{kind: reLook, subs: []*reNode{inner}, ahead: true, negate: negate}
			// Annex B lets a lookahead be quantified outside unicode mode.
			quantifiable = !p.re.unicode
		case p.lookingAt("?<="), p.lookingAt("?<!"):
			negate := p.src[p.pos+2] == '!'
			p.pos += 3
			inner, err := p.parseGroupBody()
			if err != nil {
				return nil, err
			}
			atom = &reNode{kind: reLook, subs: []*reNode{inner}, negate: negate}
			quantifiable = false
		case p.lookingAt("?:"):
			p.pos += 2
			inner, err := p.parseGroupBody()
			if err != nil {
				return nil, err
			}
			atom = &reNode{kind: reGroup, subs: []*reNode{inner}}
		case p.lookingAt("?<"):
			p.pos += 2
			start := p.pos
			for !p.eof() && p.peek() != '>' {
				p.pos++
			}
			if p.eof() || p.pos == start {
				return nil, errors.New("Invalid capture group name")
			}
			name := string(p.src[start:p.pos])
			p.pos++
			p.groupCount++
			idx := p.groupCount
			if p.names == nil {
				p.names = map[string]int{}
			}
			if _, dup := p.names[name]; dup {
				return nil, errors.New("Duplicate capture group name")
			}
			p.names[name] = idx
			inner, err := p.parseGroupBody()
			if err != nil {
				return nil, err
			}
			atom = &reNode{kind: reGroup, subs: []*reNode{inner}, group: idx}
		case p.peek() == '?':
			return nil, errors.New("Invalid group")
		default:
			p.groupCount++
			idx := p.groupCount
			inner, err := p.parseGroupBody()
			if err != nil {
				return nil, err
			}
			atom = &reNode{kind: reGroup, subs: []*reNode{inner}, group: idx}
		}
	case ')':
		return nil, errors.New("Unmatched ')'")
	case '[':
		p.pos++
		set, err := p.parseClass()
		if err != nil {
			return nil, err
		}
		atom = &reNode{kind: reChar, set: set}
	case '.':
		p.pos++
		set := &reCharSet{classes: []func(rune) bool{func(r rune) bool { return !isJSLineTerminator(r) }}}
		if p.re.dotAll {
			set = &reCharSet{ranges: []reRange{{0, unicode.MaxRune}}}
		}
		atom = &reNode{kind: reChar, set: set}
	case '*', '+', '?':
		return nil, errors.New("Nothing to repeat")
	case '{':
		if p.re.unicode {
			return nil, errors.New("Lone quantifier brackets")
		}
		if _, _, ok := p.tryQuantifierBraces(); ok {
			return nil, errors.New("Nothing to repeat")
		}
		p.pos++
		atom = literalNode('{')
	default:
		p.pos++
		atom = literalNode(c)
	}

	min, max, greedy, ok, err := p.parseQuantifier()
	if err != nil {
		return nil, err
	}
	if !ok {
		return atom, nil
	}
	if !quantifiable {
		return nil, errors.New("Invalid quantifier")
	}
	return &reNode{kind: reRepeat, subs: []*reNode{atom}, min: min, max: max, greedy: greedy,
		firstGroup: groupsBefore + 1, lastGroup: p.groupCount}, nil
}

func literalNode(c rune) *reNode {
	return &reNode{kind: reChar, set: &reCharSet{ranges: []reRange{{c, c}}}}
}

func (p *reParser) parseGroupBody() (*reNode, error) {
	inner, err := p.parseDisjunction()
	if err != nil {
		return nil, err
	}
	if p.peek() != ')' {
		return nil, errors.New("Unterminated group")
	}
	p.pos++
	return inner, nil
}

// tryQuantifierBraces reads {n}, {n,} or {n,m} at pos without consuming it.
func (p *reParser) tryQuantifierBraces() (min, max int, ok bool) {
	i := p.pos
	if i >= len(p.src) || p.src[i] != '{' {
		return 0, 0, false
	}
	i++
	readInt := func() (int, bool) {
		start := i
		for i < len(p.src) && isJSDigit(p.src[i]) {
			i++
		}
		if i == start {
			return 0, false
		}
		n, err := strconv.Atoi(string(p.src[start:i]))
		if err != nil {
			n = math.MaxInt32
		}
		return n, true
	}
	min, ok = readInt()
	if !ok {
		return 0, 0, false
	}
	max = min
	if i < len(p.src) && p.src[i] == ',' {
		i++
		if m, has := readInt(); has {
			max = m
		} else {
			max = -1
		}
	}
	if i >= len(p.src) || p.src[i] != '}' {
		return 0, 0, false
	}
	return min, max, true
}

func (p *reParser) parseQuantifier() (min, max int, greedy, ok bool, err error) {
	switch p.peek() {
	case '*':
		p.pos++
		min, max = 0, -1
	case '+':
		p.pos++
		min, max = 1, -1
	case '?':
		p.pos++
		min, max = 0, 1
	case '{':
		m, x, found := p.tryQuantifierBraces()
		if !found {
			return 0, 0, false, false, nil
		}
		for p.src[p.pos] != '}' {
			p.pos++
		}
		p.pos++
		if x != -1 && x < m {
			return 0, 0, false, false, errors.New("numbers out of order in {} quantifier")
		}
		min, max = m, x
	default:
		return 0, 0, false, false, nil
	}
	greedy = true
	if p.peek() == '?' {
		p.pos++
		greedy = false
	}
	return min, max, greedy, true, nil
}

func hexVal(r rune) int {
	switch {
	case r >= '0' && r <= '9':
		return int(r - '0')
	case r >= 'a' && r <= 'f':
		return int(r-'a') + 10
	case r >= 'A' && r <= 'F':
		return int(r-'A') + 10
	}
	return -1
}

func (p *reParser) readHex(n int) (rune, bool) {
	if p.pos+n > len(p.src) {
		return 0, false
	}
	v := 0
	for i := 0; i < n; i++ {
		h := hexVal(p.src[p.pos+i])
		if h < 0 {
			return 0, false
		}
		v = v*16 + h
	}
	p.pos += n
	return rune(v), true
}

// classEscape returns the set for \d \D \s \S \w \W (and \p{..} in unicode mode).
func (p *reParser) classEscape(c rune) (func(rune) bool, bool, error) {
	ignoreUnicodeWord := p.re.unicode && p.re.ignoreCase
	word := func(r rune) bool {
		return isJSWordChar(r) || ignoreUnicodeWord && (r == 0x017F || r == 0x212A)
	}
	switch c {
	case 'd':
		return isJSDigit, true, nil
	case 'D':
		return func(r rune) bool { return !isJSDigit(r) }, true, nil
	case 's':
		return IsJSWhitespace, true, nil
	case 'S':
		return func(r rune) bool { return !IsJSWhitespace(r) }, true, nil
	case 'w':
		return word, true, nil
	case 'W':
		return func(r rune) bool { return !word(r) }, true, nil
	case 'p', 'P':
		if !p.re.unicode {
			return nil, false, nil
		}
		if p.peek() != '{' {
			return nil, false, errors.New("Invalid property name")
		}
		end := p.pos
		for end < len(p.src) && p.src[end] != '}' {
			end++
		}
		if end >= len(p.src) {
			return nil, false, errors.New("Invalid property name")
		}
		name := string(p.src[p.pos+1 : end])
		p.pos = end + 1
		if _, v, ok := strings.Cut(name, "="); ok {
			name = v
		}
		table := unicode.Categories[name]
		if table == nil {
			table = unicode.Scripts[name]
		}
		if table == nil {
			return nil, false, errors.New("Invalid property name")
		}
		if c == 'P' {
			return func(r rune) bool { return !unicode.Is(table, r) }, true, nil
		}
		return func(r rune) bool { return unicode.Is(table, r) }, true, nil
	}
	return nil, false, nil
}

// characterEscape reads the escape after '\' that stands for one character.
// inClass changes \b (backspace) and \- (unicode mode).
func (p *reParser) characterEscape(c rune, inClass bool) (rune, error) {
	switch c {
	case 't':
		return '\t', nil
	case 'n':
		return '\n', nil
	case 'v':
		return '\v', nil
	case 'f':
		return '\f', nil
	case 'r':
		return '\r', nil
	case 'b':
		if inClass {
			return '\b', nil
		}
	case 'c':
		if n := p.peek(); n >= 'a' && n <= 'z' || n >= 'A' && n <= 'Z' || inClass && !p.re.unicode && (isJSDigit(n) || n == '_') {
			p.pos++
			return n % 32, nil
		}
		if p.re.unicode {
			return 0, errors.New("Invalid unicode escape")
		}
		// Annex B: "\c" not followed by a control letter is a backslash; the
		// 'c' is read again as its own character.
		p.pos--
		return '\\', nil
	case 'x':
		save := p.pos
		if v, ok := p.readHex(2); ok {
			return v, nil
		}
		p.pos = save
		if p.re.unicode {
			return 0, errors.New("Invalid escape")
		}
		return 'x', nil
	case 'u':
		save := p.pos
		if p.re.unicode && p.peek() == '{' {
			end := p.pos + 1
			v := 0
			for end < len(p.src) && hexVal(p.src[end]) >= 0 {
				v = v*16 + hexVal(p.src[end])
				end++
				if v > unicode.MaxRune {
					return 0, errors.New("Invalid Unicode escape")
				}
			}
			if end < len(p.src) && p.src[end] == '}' && end > p.pos+1 {
				p.pos = end + 1
				return rune(v), nil
			}
			return 0, errors.New("Invalid Unicode escape")
		}
		if v, ok := p.readHex(4); ok {
			if p.re.unicode && utf16.IsSurrogate(v) && v < 0xDC00 && p.lookingAt(`\u`) {
				save2 := p.pos
				p.pos += 2
				if lo, ok := p.readHex(4); ok && lo >= 0xDC00 && lo <= 0xDFFF {
					return utf16.DecodeRune(v, lo), nil
				}
				p.pos = save2
			}
			return v, nil
		}
		p.pos = save
		if p.re.unicode {
			return 0, errors.New("Invalid Unicode escape")
		}
		return 'u', nil
	case '0':
		if !isJSDigit(p.peek()) {
			return 0, nil
		}
	case '-':
		return '-', nil
	}
	if c >= '0' && c <= '7' && !p.re.unicode {
		// Annex B legacy octal escape, up to \377.
		v := c - '0'
		if n := p.peek(); n >= '0' && n <= '7' {
			p.pos++
			v = v*8 + (n - '0')
			if n2 := p.peek(); c <= '3' && n2 >= '0' && n2 <= '7' {
				p.pos++
				v = v*8 + (n2 - '0')
			}
		}
		return v, nil
	}
	if p.re.unicode && (isJSWordChar(c) || c > 0x7f) {
		return 0, errors.New("Invalid escape")
	}
	return c, nil
}

func (p *reParser) parseAtomEscape() (*reNode, error) {
	if p.eof() {
		return nil, errors.New("\\ at end of pattern")
	}
	c := p.src[p.pos]
	p.pos++
	// Backreferences.
	if c >= '1' && c <= '9' {
		start := p.pos - 1
		end := p.pos
		for end < len(p.src) && isJSDigit(p.src[end]) {
			end++
		}
		n, _ := strconv.Atoi(string(p.src[start:end]))
		if n <= p.total {
			p.pos = end
			return &reNode{kind: reBackref, group: n}, nil
		}
		if p.re.unicode {
			return nil, errors.New("Invalid escape")
		}
	}
	if c == 'k' && (p.hasNamed || p.re.unicode) {
		if p.peek() != '<' {
			return nil, errors.New("Invalid named reference")
		}
		end := p.pos + 1
		for end < len(p.src) && p.src[end] != '>' {
			end++
		}
		if end >= len(p.src) {
			return nil, errors.New("Invalid named reference")
		}
		name := string(p.src[p.pos+1 : end])
		p.pos = end + 1
		return &reNode{kind: reBackref, group: -1, name: name}, nil
	}
	if f, ok, err := p.classEscape(c); err != nil {
		return nil, err
	} else if ok {
		return &reNode{kind: reChar, set: &reCharSet{classes: []func(rune) bool{f}}}, nil
	}
	r, err := p.characterEscape(c, false)
	if err != nil {
		return nil, err
	}
	return literalNode(r), nil
}

func (p *reParser) parseClass() (*reCharSet, error) {
	set := &reCharSet{}
	if p.peek() == '^' {
		p.pos++
		set.negate = true
	}
	// classAtom reads one atom: a single character (ok single) or a class escape.
	classAtom := func() (r rune, f func(rune) bool, err error) {
		c := p.src[p.pos]
		p.pos++
		if c != '\\' {
			return c, nil, nil
		}
		if p.eof() {
			return 0, nil, errors.New("\\ at end of pattern")
		}
		e := p.src[p.pos]
		p.pos++
		if f, ok, err := p.classEscape(e); err != nil {
			return 0, nil, err
		} else if ok {
			return 0, f, nil
		}
		r, err = p.characterEscape(e, true)
		return r, nil, err
	}
	for {
		if p.eof() {
			return nil, errors.New("Unterminated character class")
		}
		if p.peek() == ']' {
			p.pos++
			return set, nil
		}
		lo, loClass, err := classAtom()
		if err != nil {
			return nil, err
		}
		if p.peek() == '-' && p.pos+1 < len(p.src) && p.src[p.pos+1] != ']' {
			p.pos++
			hi, hiClass, err := classAtom()
			if err != nil {
				return nil, err
			}
			if loClass != nil || hiClass != nil {
				if p.re.unicode {
					return nil, errors.New("Invalid character class")
				}
				// Annex B: a class escape at either end makes '-' literal.
				for _, part := range []struct {
					r rune
					f func(rune) bool
				}{{lo, loClass}, {'-', nil}, {hi, hiClass}} {
					if part.f != nil {
						set.classes = append(set.classes, part.f)
					} else {
						set.ranges = append(set.ranges, reRange{part.r, part.r})
					}
				}
				continue
			}
			if lo > hi {
				return nil, errors.New("Range out of order in character class")
			}
			set.ranges = append(set.ranges, reRange{lo, hi})
			continue
		}
		if loClass != nil {
			set.classes = append(set.classes, loClass)
		} else {
			set.ranges = append(set.ranges, reRange{lo, lo})
		}
	}
}

// ---------------------------------------------------------------------------
// Matching. Each node compiles to a function that tries to match at i and,
// on success, calls the continuation k with the position after it; k's
// failure makes the node backtrack. A lookbehind compiles its body to match
// right to left, as ECMAScript specifies.

type jsCont func(int) bool

type jsState struct {
	in   []uint16
	caps []int
	runs []jsRun
}

// jsRun caches one greedy character-class run: from any position in
// [start, end] the class matches up to end and no further, which depends on
// the input alone. cands are the positions in it where what follows the run
// could begin. Without it, a pattern like the email rule rescans the same
// run from every start, which is what makes it quadratic.
type jsRun struct {
	valid      bool
	start, end int
	cands      []int
	candsReady bool
}

func (re *JSRegExp) newState(in []uint16) *jsState {
	return &jsState{in: in, caps: make([]int, 2*(re.nGroups+1)), runs: make([]jsRun, re.nRuns)}
}

// charMatcher is matches(cs, c) with ASCII precomputed.
func (re *JSRegExp) charMatcher(cs *reCharSet) func(rune) bool {
	var ascii [128]bool
	for c := range ascii {
		ascii[c] = re.matches(cs, rune(c))
	}
	return func(c rune) bool {
		if c >= 0 && c < 128 {
			return ascii[c]
		}
		return re.matches(cs, c)
	}
}

type jsNode func(st *jsState, i int, k jsCont) bool

// jsCanonNonUnicode is Canonicalize for a pattern with i but not u: the
// character's toUpperCase when that is one code unit, never mapping a
// non-ASCII character to an ASCII one.
func jsCanonNonUnicode(ch rune) rune {
	if ch < 0 || ch > 0xFFFF {
		return ch
	}
	jsCanonOnce.Do(jsBuildCanon)
	return rune(jsCanon[ch])
}

var (
	jsCanonOnce sync.Once
	jsCanon     []uint16
	// jsCanonClass lists, for a canonical unit shared by more than one unit,
	// every unit that canonicalises to it.
	jsCanonClass map[uint16][]uint16
)

func jsBuildCanon() {
	jsCanon = make([]uint16, 1<<16)
	for ch := 0; ch < 1<<16; ch++ {
		jsCanon[ch] = uint16(ch)
		if utf16.IsSurrogate(rune(ch)) {
			continue
		}
		u := JSUnits(JSToUpperCase(string(rune(ch))))
		if len(u) == 1 && !(ch >= 128 && u[0] < 128) {
			jsCanon[ch] = u[0]
		}
	}
	members := map[uint16][]uint16{}
	for ch := 0; ch < 1<<16; ch++ {
		members[jsCanon[ch]] = append(members[jsCanon[ch]], uint16(ch))
	}
	jsCanonClass = map[uint16][]uint16{}
	for cc, units := range members {
		if len(units) > 1 {
			jsCanonClass[cc] = units
		}
	}
}

// matches is CharacterSetMatcher: whether c, canonicalised under the i flag,
// is in the set, with the class's negation applied last.
func (re *JSRegExp) matches(cs *reCharSet, c rune) bool {
	found := cs.has(c)
	if !found && re.ignoreCase {
		switch {
		case re.unicode:
			for f := unicode.SimpleFold(c); f != c; f = unicode.SimpleFold(f) {
				if cs.has(f) {
					found = true
					break
				}
			}
		case c < 128:
			// No non-ASCII character canonicalises to an ASCII one.
			if c >= 'a' && c <= 'z' {
				found = cs.has(c - 32)
			} else if c >= 'A' && c <= 'Z' {
				found = cs.has(c + 32)
			}
		case c <= 0xFFFF:
			for _, f := range jsCanonClass[uint16(jsCanonNonUnicode(c))] {
				if rune(f) != c && cs.has(rune(f)) {
					found = true
					break
				}
			}
		}
	}
	return found != cs.negate
}

func (re *JSRegExp) unitsEqual(a, b uint16) bool {
	if a == b {
		return true
	}
	if !re.ignoreCase {
		return false
	}
	if re.unicode {
		for f := unicode.SimpleFold(rune(a)); f != rune(a); f = unicode.SimpleFold(f) {
			if f == rune(b) {
				return true
			}
		}
		return false
	}
	return jsCanonNonUnicode(rune(a)) == jsCanonNonUnicode(rune(b))
}

// charAt reads the character starting at i (or, backwards, ending at i) and
// returns it with its width in code units: one, or two for a surrogate pair
// in unicode mode.
func (re *JSRegExp) charAt(in []uint16, i int, back bool) (rune, int, bool) {
	if back {
		if i <= 0 {
			return 0, 0, false
		}
		c := rune(in[i-1])
		if re.unicode && c >= 0xDC00 && c <= 0xDFFF && i >= 2 && in[i-2] >= 0xD800 && in[i-2] < 0xDC00 {
			return utf16.DecodeRune(rune(in[i-2]), c), 2, true
		}
		return c, 1, true
	}
	if i >= len(in) {
		return 0, 0, false
	}
	c := rune(in[i])
	if re.unicode && c >= 0xD800 && c < 0xDC00 && i+1 < len(in) && in[i+1] >= 0xDC00 && in[i+1] <= 0xDFFF {
		return utf16.DecodeRune(c, rune(in[i+1])), 2, true
	}
	return c, 1, true
}

func (re *JSRegExp) isWordAt(in []uint16, i int) bool {
	if i < 0 || i >= len(in) {
		return false
	}
	c := rune(in[i])
	return isJSWordChar(c) || re.unicode && re.ignoreCase && (c == 0x017F || c == 0x212A)
}

func reHasGroups(n *reNode) bool {
	if n.kind == reGroup && n.group > 0 {
		return true
	}
	for _, s := range n.subs {
		if reHasGroups(s) {
			return true
		}
	}
	return false
}

func (re *JSRegExp) compile(n *reNode, back bool) jsNode {
	switch n.kind {
	case reEmpty:
		return func(_ *jsState, i int, k jsCont) bool { return k(i) }
	case reSeq:
		nodes := make([]jsNode, len(n.subs))
		for i, s := range n.subs {
			if s.kind == reRepeat && !back {
				// What the rest of this sequence can start with bounds where a
				// repeat before it is worth stopping.
				rest := &reNode{kind: reSeq, subs: n.subs[i+1:]}
				follow, nullable := re.firstSet(rest)
				if nullable {
					follow = nil
				}
				nodes[i] = re.compileRepeat(s, back, follow)
				continue
			}
			nodes[i] = re.compile(s, back)
		}
		if back {
			for l, r := 0, len(nodes)-1; l < r; l, r = l+1, r-1 {
				nodes[l], nodes[r] = nodes[r], nodes[l]
			}
		}
		node := nodes[len(nodes)-1]
		for j := len(nodes) - 2; j >= 0; j-- {
			a, b := nodes[j], node
			node = func(st *jsState, i int, k jsCont) bool {
				return a(st, i, func(p int) bool { return b(st, p, k) })
			}
		}
		return node
	case reAlt:
		alts := make([]jsNode, len(n.subs))
		for i, s := range n.subs {
			alts[i] = re.compile(s, back)
		}
		return func(st *jsState, i int, k jsCont) bool {
			for _, a := range alts {
				if a(st, i, k) {
					return true
				}
			}
			return false
		}
	case reChar:
		match := re.charMatcher(n.set)
		return func(st *jsState, i int, k jsCont) bool {
			c, w, ok := re.charAt(st.in, i, back)
			if !ok || !match(c) {
				return false
			}
			if back {
				return k(i - w)
			}
			return k(i + w)
		}
	case reBOL:
		return func(st *jsState, i int, k jsCont) bool {
			if i == 0 || re.multiline && isJSLineTerminator(rune(st.in[i-1])) {
				return k(i)
			}
			return false
		}
	case reEOL:
		return func(st *jsState, i int, k jsCont) bool {
			if i == len(st.in) || re.multiline && isJSLineTerminator(rune(st.in[i])) {
				return k(i)
			}
			return false
		}
	case reWordB, reNotWordB:
		want := n.kind == reWordB
		return func(st *jsState, i int, k jsCont) bool {
			if (re.isWordAt(st.in, i-1) != re.isWordAt(st.in, i)) == want {
				return k(i)
			}
			return false
		}
	case reGroup:
		inner := re.compile(n.subs[0], back)
		if n.group == 0 {
			return inner
		}
		g := n.group
		return func(st *jsState, i int, k jsCont) bool {
			return inner(st, i, func(j int) bool {
				os, oe := st.caps[2*g], st.caps[2*g+1]
				if back {
					st.caps[2*g], st.caps[2*g+1] = j, i
				} else {
					st.caps[2*g], st.caps[2*g+1] = i, j
				}
				if k(j) {
					return true
				}
				st.caps[2*g], st.caps[2*g+1] = os, oe
				return false
			})
		}
	case reBackref:
		g := n.group
		if g < 0 {
			g = re.groupNames[n.name]
		}
		return func(st *jsState, i int, k jsCont) bool {
			s, e := st.caps[2*g], st.caps[2*g+1]
			if s < 0 || e < 0 {
				return k(i)
			}
			l := e - s
			start := i
			if back {
				start = i - l
			}
			if start < 0 || start+l > len(st.in) {
				return false
			}
			for t := 0; t < l; t++ {
				if !re.unitsEqual(st.in[s+t], st.in[start+t]) {
					return false
				}
			}
			if back {
				return k(i - l)
			}
			return k(i + l)
		}
	case reLook:
		inner := re.compile(n.subs[0], !n.ahead)
		negate := n.negate
		groups := reHasGroups(n.subs[0])
		accept := func(int) bool { return true }
		return func(st *jsState, i int, k jsCont) bool {
			var saved []int
			if groups {
				saved = append([]int(nil), st.caps...)
			}
			matched := inner(st, i, accept)
			if negate {
				if groups {
					copy(st.caps, saved)
				}
				if matched {
					return false
				}
				return k(i)
			}
			if !matched {
				return false
			}
			// A lookaround is atomic: k's failure does not backtrack into it.
			if k(i) {
				return true
			}
			if groups {
				copy(st.caps, saved)
			}
			return false
		}
	case reRepeat:
		return re.compileRepeat(n, back, nil)
	}
	panic("unknown regexp node")
}

// compileRepeat compiles a quantifier. follow, when known, is the set of
// characters the rest of the enclosing sequence must start with (forward
// matching only): positions where it cannot start are not tried.
func (re *JSRegExp) compileRepeat(n *reNode, back bool, follow func(rune) bool) jsNode {
	min, max, greedy := n.min, n.max, n.greedy
	sub := n.subs[0]
	if sub.kind == reChar && !back && !re.unicode {
		return re.compileCharRun(n, follow)
	}
	if sub.kind == reChar {
		// One character per iteration: count iteratively instead of
		// recursing once per character.
		match := re.charMatcher(sub.set)
		step := func(st *jsState, p int) (int, bool) {
			c, w, ok := re.charAt(st.in, p, back)
			if !ok || !match(c) {
				return 0, false
			}
			if back {
				return p - w, true
			}
			return p + w, true
		}
		return func(st *jsState, i int, k jsCont) bool {
			if greedy {
				positions := []int{i}
				p := i
				for max == -1 || len(positions)-1 < max {
					q, ok := step(st, p)
					if !ok {
						break
					}
					p = q
					positions = append(positions, p)
				}
				for c := len(positions) - 1; c >= min; c-- {
					if k(positions[c]) {
						return true
					}
				}
				return false
			}
			p := i
			count := 0
			for ; count < min; count++ {
				q, ok := step(st, p)
				if !ok {
					return false
				}
				p = q
			}
			for {
				if k(p) {
					return true
				}
				if max != -1 && count >= max {
					return false
				}
				q, ok := step(st, p)
				if !ok {
					return false
				}
				p = q
				count++
			}
		}
	}
	inner := re.compile(sub, back)
	fg, lg := n.firstGroup, n.lastGroup
	hasGroups := lg >= fg
	var rep func(st *jsState, i, count int, k jsCont) bool
	rep = func(st *jsState, i, count int, k jsCont) bool {
		if max != -1 && count >= max {
			return k(i)
		}
		iter := func() bool {
			var saved []int
			if hasGroups {
				// Each iteration starts with the captures inside it undefined.
				saved = append(saved, st.caps[2*fg:2*lg+2]...)
				for x := 2 * fg; x < 2*lg+2; x++ {
					st.caps[x] = -1
				}
			}
			ok := inner(st, i, func(j int) bool {
				// An iteration past the minimum that matched nothing ends the loop.
				if j == i && count >= min {
					return false
				}
				return rep(st, j, count+1, k)
			})
			if !ok && hasGroups {
				copy(st.caps[2*fg:], saved)
			}
			return ok
		}
		if count < min {
			return iter()
		}
		if greedy {
			return iter() || k(i)
		}
		return k(i) || iter()
	}
	return func(st *jsState, i int, k jsCont) bool { return rep(st, i, 0, k) }
}

// compileCharRun is a quantified character class matched forwards outside
// unicode mode (one code unit per character), with its run cached in the
// match state so that later starts inside the same run reuse it.
func (re *JSRegExp) compileCharRun(n *reNode, follow func(rune) bool) jsNode {
	min, max, greedy := n.min, n.max, n.greedy
	match := re.charMatcher(n.subs[0].set)
	var followASCII [128]bool
	if follow != nil {
		for c := range followASCII {
			followASCII[c] = follow(rune(c))
		}
	}
	canFollow := func(in []uint16, q int) bool {
		if follow == nil {
			return true
		}
		if q >= len(in) {
			return false
		}
		if in[q] < 128 {
			return followASCII[in[q]]
		}
		return follow(rune(in[q]))
	}
	id := re.nRuns
	re.nRuns++
	return func(st *jsState, i int, k jsCont) bool {
		in := st.in
		run := &st.runs[id]
		if !run.valid || i < run.start || i > run.end {
			e := i
			for e < len(in) && match(rune(in[e])) {
				e++
			}
			*run = jsRun{valid: true, start: i, end: e}
		}
		end := run.end
		if max != -1 && end > i+max {
			end = i + max
		}
		lo := i + min
		if end < lo {
			return false
		}
		if follow != nil && greedy {
			if !run.candsReady {
				for q := run.start; q <= run.end; q++ {
					if canFollow(in, q) {
						run.cands = append(run.cands, q)
					}
				}
				run.candsReady = true
			}
			// The callee may refill this slot for another start; keep our view.
			cands := run.cands
			for x := sort.SearchInts(cands, end+1) - 1; x >= 0 && cands[x] >= lo; x-- {
				if k(cands[x]) {
					return true
				}
			}
			return false
		}
		if greedy {
			for q := end; q >= lo; q-- {
				if k(q) {
					return true
				}
			}
			return false
		}
		for q := lo; q <= end; q++ {
			if canFollow(in, q) && k(q) {
				return true
			}
		}
		return false
	}
}

// firstSet reports which characters can begin a match of n (nil: any) and
// whether n can match the empty string. It lets search skip positions.
func (re *JSRegExp) firstSet(n *reNode) (func(rune) bool, bool) {
	none := func(rune) bool { return false }
	switch n.kind {
	case reEmpty, reBOL, reEOL, reWordB, reNotWordB, reLook:
		return none, true
	case reBackref:
		return nil, true
	case reChar:
		cs := n.set
		return func(c rune) bool {
			if re.unicode && utf16.IsSurrogate(c) {
				return true
			}
			return re.matches(cs, c)
		}, false
	case reGroup:
		return re.firstSet(n.subs[0])
	case reRepeat:
		if n.max == 0 {
			return none, true
		}
		f, nullable := re.firstSet(n.subs[0])
		return f, nullable || n.min == 0
	case reAlt, reSeq:
		var fns []func(rune) bool
		nullable := n.kind == reSeq
		for _, s := range n.subs {
			f, nl := re.firstSet(s)
			if f == nil {
				return nil, true
			}
			fns = append(fns, f)
			if n.kind == reSeq && !nl {
				nullable = false
				break
			}
			if n.kind == reAlt && nl {
				nullable = true
			}
		}
		return func(c rune) bool {
			for _, f := range fns {
				if f(c) {
					return true
				}
			}
			return false
		}, nullable
	}
	return nil, true
}

func (re *JSRegExp) computeFirst() {
	f, nullable := re.firstSet(re.ast)
	if f == nil || nullable {
		return
	}
	// ASCII is tabled; anything else asks the set, which is cheap enough for
	// the rare non-ASCII unit and keeps compiling a pattern cheap.
	for u := range re.firstASCII {
		re.firstASCII[u] = f(rune(u))
	}
	re.first = f
}

// canStart reports whether a match could begin with unit u.
func (re *JSRegExp) canStart(u uint16) bool {
	if u < 128 {
		return re.firstASCII[u]
	}
	return re.first(rune(u))
}

func (re *JSRegExp) matchAt(st *jsState, start int) *JSMatch {
	for i := range st.caps {
		st.caps[i] = -1
	}
	end := -1
	if !re.root(st, start, func(e int) bool { end = e; return true }) {
		return nil
	}
	st.caps[0], st.caps[1] = start, end
	m := &JSMatch{Index: start, End: end, Groups: make([]string, re.nGroups+1), Defined: make([]bool, re.nGroups+1), Named: re.groupNames}
	for g := 0; g <= re.nGroups; g++ {
		s, e := st.caps[2*g], st.caps[2*g+1]
		if s >= 0 && e >= 0 {
			m.Groups[g] = JSFromUnits(st.in[s:e])
			m.Defined[g] = true
		}
	}
	return m
}

// advance is AdvanceStringIndex.
func (re *JSRegExp) advance(in []uint16, i int) int {
	if re.unicode && i+1 < len(in) && in[i] >= 0xD800 && in[i] < 0xDC00 && in[i+1] >= 0xDC00 && in[i+1] <= 0xDFFF {
		return i + 2
	}
	return i + 1
}

func (re *JSRegExp) search(in []uint16, from int, sticky bool) *JSMatch {
	re.firstOnce.Do(re.computeFirst)
	st := re.newState(in)
	for i := from; i <= len(in); i = re.advance(in, i) {
		if re.first != nil && (i >= len(in) || !re.canStart(in[i])) {
			if sticky {
				return nil
			}
			continue
		}
		if m := re.matchAt(st, i); m != nil {
			return m
		}
		if sticky {
			return nil
		}
	}
	return nil
}

// execUnits is RegExpBuiltinExec, lastIndex included.
func (re *JSRegExp) execUnits(in []uint16) *JSMatch {
	stateful := re.global || re.sticky
	from := 0
	if stateful {
		from = re.LastIndex
		if from > len(in) {
			re.LastIndex = 0
			return nil
		}
	}
	m := re.search(in, from, re.sticky)
	if !stateful {
		return m
	}
	if m == nil {
		re.LastIndex = 0
		return nil
	}
	re.LastIndex = m.End
	return m
}

// Exec is RegExp.prototype.exec.
func (re *JSRegExp) Exec(s string) *JSMatch { return re.execUnits(JSUnits(s)) }

// Test is RegExp.prototype.test.
func (re *JSRegExp) Test(s string) bool { return re.execUnits(JSUnits(s)) != nil }

func (re *JSRegExp) allMatches(in []uint16) []*JSMatch {
	if !re.global {
		if m := re.execUnits(in); m != nil {
			return []*JSMatch{m}
		}
		return nil
	}
	// @@replace sets lastIndex to 0, walks it through the matches and leaves
	// it 0 again, so the walk is kept local: a global RegExp then stays safe
	// to share for replace, which is all the ports do with one.
	if re.LastIndex != 0 {
		re.LastIndex = 0
	}
	var out []*JSMatch
	last := 0
	for last <= len(in) {
		m := re.search(in, last, re.sticky)
		if m == nil {
			break
		}
		out = append(out, m)
		last = m.End
		if m.End == m.Index {
			last = re.advance(in, last)
		}
	}
	return out
}

func (re *JSRegExp) replaceWith(s string, fn func(m *JSMatch, in []uint16) string) string {
	in := JSUnits(s)
	matches := re.allMatches(in)
	if len(matches) == 0 {
		return s
	}
	var out []uint16
	next := 0
	for _, m := range matches {
		out = append(out, in[next:m.Index]...)
		out = append(out, JSUnits(fn(m, in))...)
		next = m.End
	}
	out = append(out, in[next:]...)
	return JSFromUnits(out)
}

// Replace is s.replace(re, replacement) with a replacement string, $-patterns
// included.
func (re *JSRegExp) Replace(s, replacement string) string {
	return re.replaceWith(s, func(m *JSMatch, in []uint16) string {
		return jsSubstitution(m, in, replacement)
	})
}

// ReplaceFunc is s.replace(re, fn).
func (re *JSRegExp) ReplaceFunc(s string, fn func(m *JSMatch) string) string {
	return re.replaceWith(s, func(m *JSMatch, _ []uint16) string { return fn(m) })
}

// jsSubstitution is GetSubstitution.
func jsSubstitution(m *JSMatch, in []uint16, replacement string) string {
	r := JSUnits(replacement)
	var out []uint16
	groups := len(m.Groups) - 1
	isDigit := func(u uint16) bool { return u >= '0' && u <= '9' }
	for i := 0; i < len(r); i++ {
		if r[i] != '$' || i+1 >= len(r) {
			out = append(out, r[i])
			continue
		}
		switch c := r[i+1]; {
		case c == '$':
			out = append(out, '$')
			i++
		case c == '&':
			out = append(out, in[m.Index:m.End]...)
			i++
		case c == '`':
			out = append(out, in[:m.Index]...)
			i++
		case c == '\'':
			out = append(out, in[m.End:]...)
			i++
		case isDigit(c):
			n, width := int(c-'0'), 1
			if i+2 < len(r) && isDigit(r[i+2]) {
				if nn := n*10 + int(r[i+2]-'0'); nn >= 1 && nn <= groups {
					n, width = nn, 2
				}
			}
			if n < 1 || n > groups {
				out = append(out, '$')
				continue
			}
			out = append(out, JSUnits(m.Groups[n])...)
			i += width
		case c == '<':
			end := -1
			for j := i + 2; j < len(r); j++ {
				if r[j] == '>' {
					end = j
					break
				}
			}
			if m.Named == nil || end < 0 {
				out = append(out, '$')
				continue
			}
			if g, ok := m.Named[JSFromUnits(r[i+2:end])]; ok {
				out = append(out, JSUnits(m.Groups[g])...)
			}
			i = end
		default:
			out = append(out, '$')
		}
	}
	return JSFromUnits(out)
}

// Split is s.split(re, limit); limit < 0 means no limit. Captures are
// spliced in as JavaScript does, an undefined one as "".
func (re *JSRegExp) Split(s string, limit int) []string {
	in := JSUnits(s)
	if limit == 0 {
		return []string{}
	}
	st := re.newState(in)
	if len(in) == 0 {
		if re.matchAt(st, 0) != nil {
			return []string{}
		}
		return []string{s}
	}
	var out []string
	p, q := 0, 0
	for q < len(in) {
		m := re.matchAt(st, q)
		if m == nil {
			q = re.advance(in, q)
			continue
		}
		e := m.End
		if e > len(in) {
			e = len(in)
		}
		if e == p {
			q = re.advance(in, q)
			continue
		}
		out = append(out, JSFromUnits(in[p:q]))
		if len(out) == limit {
			return out
		}
		p = e
		for g := 1; g < len(m.Groups); g++ {
			out = append(out, m.Groups[g])
			if len(out) == limit {
				return out
			}
		}
		q = p
	}
	return append(out, JSFromUnits(in[p:]))
}
