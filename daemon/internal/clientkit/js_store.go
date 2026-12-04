package clientkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// JavaScript semantics the desktop core's local-state modules (secureStore,
// profileCache, panicWipe, settingsFile, the daemon client) rely on: number
// to string, JSON.stringify, property order, Buffer's UTF-8 decoding and
// Node's path.win32 / path.posix joins.

// FormatJSNumber is Number.prototype.toString() in radix 10 (ECMAScript
// Number::toString): the shortest round-tripping digits, in fixed notation
// for exponents in [-7, 21) and exponential notation outside it.
func FormatJSNumber(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Infinity"
	case math.IsInf(f, -1):
		return "-Infinity"
	case f == 0:
		return "0" // -0 too
	}
	sign := ""
	if f < 0 {
		sign = "-"
		f = -f
	}
	// "d.ddde±x": the shortest digits, as ECMAScript picks them.
	e := strconv.FormatFloat(f, 'e', -1, 64)
	mant, expPart, _ := strings.Cut(e, "e")
	digits := strings.Replace(mant, ".", "", 1)
	exp, _ := strconv.Atoi(expPart)
	k := len(digits)
	n := exp + 1 // value = 0.digits × 10^n
	switch {
	case k <= n && n <= 21:
		return sign + digits + strings.Repeat("0", n-k)
	case 0 < n && n <= 21:
		return sign + digits[:n] + "." + digits[n:]
	case -6 < n && n <= 0:
		return sign + "0." + strings.Repeat("0", -n) + digits
	}
	es := "+"
	if n-1 < 0 {
		es = "-"
	}
	ev := strconv.Itoa(abs(n - 1))
	if k == 1 {
		return sign + digits + "e" + es + ev
	}
	return sign + digits[:1] + "." + digits[1:] + "e" + es + ev
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

// OrderedJSObject is a JavaScript object's own enumerable string properties
// in the order Object.keys reports them: array-index keys ascending, then
// the rest in insertion order. JSON objects decoded with DecodeOrderedJSON
// are this type, so key order survives a round trip as it does in JS.
type OrderedJSObject struct {
	order  []string
	values map[string]any
}

// NewOrderedJSObject returns an empty object.
func NewOrderedJSObject() *OrderedJSObject {
	return &OrderedJSObject{values: map[string]any{}}
}

// Get returns the property's value.
func (o *OrderedJSObject) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.values[key]
	return v, ok
}

// Set assigns a property; a new key goes last, an existing one keeps its place.
func (o *OrderedJSObject) Set(key string, value any) {
	if _, ok := o.values[key]; !ok {
		o.order = append(o.order, key)
	}
	o.values[key] = value
}

// Delete removes a property.
func (o *OrderedJSObject) Delete(key string) {
	if _, ok := o.values[key]; !ok {
		return
	}
	delete(o.values, key)
	for i, k := range o.order {
		if k == key {
			o.order = append(o.order[:i:i], o.order[i+1:]...)
			break
		}
	}
}

// Len is the number of properties.
func (o *OrderedJSObject) Len() int {
	if o == nil {
		return 0
	}
	return len(o.order)
}

// Keys is Object.keys(o).
func (o *OrderedJSObject) Keys() []string {
	if o == nil {
		return nil
	}
	return JSPropertyOrder(o.order)
}

// JSPropertyOrder orders keys given in insertion order as JavaScript
// enumerates them: array indices (canonical integers below 2^32-1)
// ascending first, then every other key in insertion order.
func JSPropertyOrder(insertion []string) []string {
	var indices, rest []string
	for _, k := range insertion {
		if isJSArrayIndex(k) {
			indices = append(indices, k)
		} else {
			rest = append(rest, k)
		}
	}
	sort.SliceStable(indices, func(i, j int) bool {
		a, _ := strconv.ParseUint(indices[i], 10, 64)
		b, _ := strconv.ParseUint(indices[j], 10, 64)
		return a < b
	})
	return append(indices, rest...)
}

func isJSArrayIndex(k string) bool {
	if k == "" || len(k) > 10 || (len(k) > 1 && k[0] == '0') {
		return false
	}
	for i := 0; i < len(k); i++ {
		if k[i] < '0' || k[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(k, 10, 64)
	return err == nil && n < math.MaxUint32
}

// MarshalJSON writes the object as JSON.stringify would.
func (o *OrderedJSObject) MarshalJSON() ([]byte, error) {
	s, _ := StringifyJSON(o)
	return []byte(s), nil
}

// DecodeOrderedJSON is JSON.parse: objects come back as *OrderedJSObject,
// arrays as []any, numbers as float64, and a repeated key keeps the place of
// its first occurrence with the last value, as in JavaScript.
func DecodeOrderedJSON(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeOrderedValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after JSON value")
	}
	return v, nil
}

func decodeOrderedValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := NewOrderedJSObject()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, ok := kt.(string)
				if !ok {
					return nil, errors.New("object key is not a string")
				}
				v, err := decodeOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				obj.Set(key, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				v, err := decodeOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("unexpected delimiter %v", t)
	case json.Number:
		// JSON.parse never fails on a number: out of range is ±Infinity or 0.
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, err
		}
		return f, nil
	}
	return tok, nil
}

// StringifyJSON is JSON.stringify(v) with no replacer or indent. ok is false
// where JSON.stringify returns undefined (an undefined top-level value).
// Values are what DecodeOrderedJSON or encoding/json produce, plus Undefined
// and Go's integer types. A plain map[string]any has no insertion order, so
// its non-index keys are written sorted; use *OrderedJSObject to keep order.
func StringifyJSON(v any) (string, bool) {
	var b strings.Builder
	if !stringifyInto(&b, v) {
		return "", false
	}
	return b.String(), true
}

func stringifyInto(b *strings.Builder, v any) bool {
	if v == Undefined {
		return false
	}
	if f, ok := jsNumberValue(v); ok {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			b.WriteString("null")
		} else {
			b.WriteString(FormatJSNumber(f))
		}
		return true
	}
	switch t := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if t {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case string:
		b.WriteString(QuoteJSONString(t))
	case []string:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(QuoteJSONString(e))
		}
		b.WriteByte(']')
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			if !stringifyInto(b, e) {
				b.WriteString("null")
			}
		}
		b.WriteByte(']')
	case *OrderedJSObject:
		writeObject(b, t.Keys(), func(k string) any { return t.values[k] })
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		writeObject(b, JSPropertyOrder(keys), func(k string) any { return t[k] })
	case json.RawMessage:
		var c bytes.Buffer
		if json.Compact(&c, t) != nil {
			return false
		}
		b.Write(c.Bytes())
	default:
		raw, err := json.Marshal(t)
		if err != nil {
			return false
		}
		decoded, err := DecodeOrderedJSON(raw)
		if err != nil {
			return false
		}
		return stringifyInto(b, decoded)
	}
	return true
}

func writeObject(b *strings.Builder, keys []string, get func(string) any) {
	b.WriteByte('{')
	first := true
	for _, k := range keys {
		var item strings.Builder
		if !stringifyInto(&item, get(k)) {
			continue // undefined properties are skipped
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		b.WriteString(QuoteJSONString(k))
		b.WriteByte(':')
		b.WriteString(item.String())
	}
	b.WriteByte('}')
}

// QuoteJSONString is JSON.stringify of a string: only '"', '\\' and control
// characters are escaped (\b \f \n \r \t, else \u00xx in lowercase hex);
// '<', '>', '&', U+2028 and U+2029 are written as they are.
func QuoteJSONString(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for _, r := range s { // invalid UTF-8 reads as U+FFFD, as Go's decoder gave it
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
				fmt.Fprintf(&b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// DecodeUTF8Lossy is Buffer.toString("utf8") (the WHATWG UTF-8 decoder):
// each maximal ill-formed subsequence becomes one U+FFFD. Go's own
// conversions differ, replacing whole runs or single bytes.
func DecodeUTF8Lossy(b []byte) string {
	if utf8.Valid(b) {
		return string(b)
	}
	var out strings.Builder
	out.Grow(len(b) + 8)
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			out.WriteByte(c)
			i++
			continue
		}
		need, lo, hi := 0, byte(0x80), byte(0xBF)
		switch {
		case c >= 0xC2 && c <= 0xDF:
			need = 1
		case c == 0xE0:
			need, lo = 2, 0xA0
		case c == 0xED:
			need, hi = 2, 0x9F
		case c >= 0xE1 && c <= 0xEF:
			need = 2
		case c == 0xF0:
			need, lo = 3, 0x90
		case c == 0xF4:
			need, hi = 3, 0x8F
		case c >= 0xF1 && c <= 0xF3:
			need = 3
		default:
			out.WriteRune(utf8.RuneError)
			i++
			continue
		}
		j := i + 1
		ok := true
		for n := 0; n < need; n++ {
			if j >= len(b) || b[j] < lo || b[j] > hi {
				ok = false
				break
			}
			lo, hi = 0x80, 0xBF
			j++
		}
		if ok {
			out.Write(b[i:j])
		} else {
			// The offending byte is not consumed: it starts the next sequence.
			out.WriteRune(utf8.RuneError)
		}
		i = j
	}
	return out.String()
}

// EncodeUTF16LE is Buffer.from(s, "utf16le").
func EncodeUTF16LE(s string) []byte {
	units := utf16.Encode([]rune(s))
	out := make([]byte, 0, len(units)*2)
	for _, u := range units {
		out = append(out, byte(u), byte(u>>8))
	}
	return out
}

func isWin32Sep(c byte) bool { return c == '\\' || c == '/' }
func isPosixSep(c byte) bool { return c == '/' }

// nodeNormalizeString is Node's normalizeString in lib/path.js: it resolves
// "." and ".." segments and collapses separators.
func nodeNormalizeString(path string, allowAboveRoot bool, separator byte, isSep func(byte) bool) string {
	res := ""
	lastSegmentLength := 0
	lastSlash := -1
	dots := 0
	var code byte
	for i := 0; i <= len(path); i++ {
		if i < len(path) {
			code = path[i]
		} else if isSep(code) {
			break
		} else {
			code = '/'
		}
		if isSep(code) {
			if lastSlash == i-1 || dots == 1 {
				// NOOP
			} else if dots == 2 {
				if len(res) < 2 || lastSegmentLength != 2 || res[len(res)-1] != '.' || res[len(res)-2] != '.' {
					if len(res) > 2 {
						lastSlashIndex := strings.LastIndexByte(res, separator)
						if lastSlashIndex == -1 {
							res = ""
							lastSegmentLength = 0
						} else {
							res = res[:lastSlashIndex]
							lastSegmentLength = len(res) - 1 - strings.LastIndexByte(res, separator)
						}
						lastSlash = i
						dots = 0
						continue
					} else if len(res) != 0 {
						res = ""
						lastSegmentLength = 0
						lastSlash = i
						dots = 0
						continue
					}
				}
				if allowAboveRoot {
					if len(res) > 0 {
						res += string(separator) + ".."
					} else {
						res = ".."
					}
					lastSegmentLength = 2
				}
			} else {
				if len(res) > 0 {
					res += string(separator) + path[lastSlash+1:i]
				} else {
					res = path[lastSlash+1 : i]
				}
				lastSegmentLength = i - lastSlash - 1
			}
			lastSlash = i
			dots = 0
		} else if code == '.' && dots != -1 {
			dots++
		} else {
			dots = -1
		}
	}
	return res
}

// NodePathPosixNormalize is path.posix.normalize.
func NodePathPosixNormalize(path string) string {
	if path == "" {
		return "."
	}
	isAbsolute := path[0] == '/'
	trailing := path[len(path)-1] == '/'
	path = nodeNormalizeString(path, !isAbsolute, '/', isPosixSep)
	if path == "" {
		if isAbsolute {
			return "/"
		}
		if trailing {
			return "./"
		}
		return "."
	}
	if trailing {
		path += "/"
	}
	if isAbsolute {
		return "/" + path
	}
	return path
}

// NodePathPosixJoin is path.posix.join.
func NodePathPosixJoin(parts ...string) string {
	joined := ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if joined == "" {
			joined = p
		} else {
			joined += "/" + p
		}
	}
	if joined == "" {
		return "."
	}
	return NodePathPosixNormalize(joined)
}

func isWindowsDeviceRoot(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// NodePathWin32Normalize is path.win32.normalize.
func NodePathWin32Normalize(path string) string {
	n := len(path)
	if n == 0 {
		return "."
	}
	rootEnd := 0
	device := ""
	hasDevice := false
	isAbsolute := false
	code := path[0]

	if n == 1 {
		if isPosixSep(code) {
			return `\`
		}
		return path
	}
	if isWin32Sep(code) {
		isAbsolute = true
		if isWin32Sep(path[1]) {
			// Possible UNC root.
			j := 2
			last := j
			for j < n && !isWin32Sep(path[j]) {
				j++
			}
			if j < n && j != last {
				firstPart := path[last:j]
				last = j
				for j < n && isWin32Sep(path[j]) {
					j++
				}
				if j < n && j != last {
					last = j
					for j < n && !isWin32Sep(path[j]) {
						j++
					}
					if j == n {
						return `\\` + firstPart + `\` + path[last:] + `\`
					}
					if j != last {
						device = `\\` + firstPart + `\` + path[last:j]
						hasDevice = true
						rootEnd = j
					}
				}
			} else {
				rootEnd = 1
			}
		} else {
			rootEnd = 1
		}
	} else if isWindowsDeviceRoot(code) && path[1] == ':' {
		device = path[:2]
		hasDevice = true
		rootEnd = 2
		if n > 2 && isWin32Sep(path[2]) {
			isAbsolute = true
			rootEnd = 3
		}
	}

	tail := ""
	if rootEnd < n {
		tail = nodeNormalizeString(path[rootEnd:], !isAbsolute, '\\', isWin32Sep)
	}
	if tail == "" && !isAbsolute {
		tail = "."
	}
	if tail != "" && isWin32Sep(path[n-1]) {
		tail += `\`
	}
	if !hasDevice {
		if isAbsolute {
			return `\` + tail
		}
		return tail
	}
	if isAbsolute {
		return device + `\` + tail
	}
	return device + tail
}

// NodePathWin32Join is path.win32.join, usable on any host.
func NodePathWin32Join(parts ...string) string {
	joined, firstPart := "", ""
	for _, p := range parts {
		if p == "" {
			continue
		}
		if joined == "" {
			joined, firstPart = p, p
		} else {
			joined += `\` + p
		}
	}
	if joined == "" {
		return "."
	}
	// Make sure the joined path does not start with two slashes unless the
	// first part did: join("//server", "share") stays a UNC path, while
	// join("\\", "\\server") does not become one.
	needsReplace := true
	slashCount := 0
	if isWin32Sep(firstPart[0]) {
		slashCount++
		if len(firstPart) > 1 && isWin32Sep(firstPart[1]) {
			slashCount++
			if len(firstPart) > 2 {
				if isWin32Sep(firstPart[2]) {
					slashCount++
				} else {
					needsReplace = false
				}
			}
		}
	}
	if needsReplace {
		for slashCount < len(joined) && isWin32Sep(joined[slashCount]) {
			slashCount++
		}
		if slashCount >= 2 {
			joined = `\` + joined[slashCount:]
		}
	}
	return NodePathWin32Normalize(joined)
}
