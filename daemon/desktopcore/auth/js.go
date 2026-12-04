package auth

import (
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// platformJoin is path.join on the machine running the code.
func platformJoin(parts ...string) string { return platform.JoinPath(parts...) }

// jsTruthy is JavaScript's ToBoolean over a JSON.parse result.
func jsTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0 && !math.IsNaN(t)
	case string:
		return t != ""
	}
	return v != clientkit.Undefined
}

// jsProperty is v[key] for a JSON.parse result that is not null: an
// object's own property, or undefined for anything else (arrays, strings,
// numbers and booleans have no such JSON property).
func jsProperty(v any, key string) any {
	switch t := v.(type) {
	case *clientkit.OrderedJSObject:
		if got, ok := t.Get(key); ok {
			return got
		}
	case map[string]any:
		if got, ok := t[key]; ok {
			return got
		}
	}
	return clientkit.Undefined
}

// nodeBase64Decode is Buffer.from(s, "base64url"), which decodes exactly as
// "base64" does: it reads both the standard and the URL-safe alphabet,
// skips every other character (whitespace included), stops at the first
// '=', and drops a trailing lone sextet. A strict decoder would refuse a
// key file the Electron app accepted.
func nodeBase64Decode(s string) []byte {
	out := make([]byte, 0, len(s)*3/4)
	var acc uint32
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		var v byte
		switch {
		case c >= 'A' && c <= 'Z':
			v = c - 'A'
		case c >= 'a' && c <= 'z':
			v = c - 'a' + 26
		case c >= '0' && c <= '9':
			v = c - '0' + 52
		case c == '+' || c == '-':
			v = 62
		case c == '/' || c == '_':
			v = 63
		case c == '=':
			i = len(s)
			continue
		default:
			continue
		}
		acc = acc<<6 | uint32(v)
		n++
		if n == 4 {
			out = append(out, byte(acc>>16), byte(acc>>8), byte(acc))
			acc, n = 0, 0
		}
	}
	switch n {
	case 2:
		out = append(out, byte(acc>>4))
	case 3:
		out = append(out, byte(acc>>10), byte(acc>>2))
	}
	return out
}
