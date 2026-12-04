package api

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// The hub's replies are untrusted JSON, and the TS read them as plain
// JavaScript values. They are kept here as clientkit.DecodeOrderedJSON
// leaves them (*clientkit.OrderedJSObject for objects, so the hub's key order
// survives into what is cached, fingerprinted and handed on), and read with
// the helpers below, which follow JavaScript's property access.

// SyntaxError is a reply JSON.parse would have refused.
type SyntaxError struct{ Message string }

func (e *SyntaxError) Error() string { return e.Message }

// parseJSON is JSON.parse.
func parseJSON(text string) (any, error) {
	if strings.TrimLeft(text, " \t\r\n") == "" {
		return nil, &SyntaxError{Message: "Unexpected end of JSON input"}
	}
	v, err := clientkit.DecodeOrderedJSON([]byte(text))
	if err != nil {
		return nil, &SyntaxError{Message: fmt.Sprintf("Unexpected token in JSON: %s", err.Error())}
	}
	return v, nil
}

// parseJSONObjects is JSON.parse with objects as clientkit.JSObject, the form
// desktopcore/app's deviceName port reads.
func parseJSONObjects(text string) (any, error) {
	if strings.TrimLeft(text, " \t\r\n") == "" {
		return nil, &SyntaxError{Message: "Unexpected end of JSON input"}
	}
	v, err := clientkit.JSONParse([]byte(text))
	if err != nil {
		return nil, &SyntaxError{Message: fmt.Sprintf("Unexpected token in JSON: %s", err.Error())}
	}
	return v, nil
}

// stringify is JSON.stringify; ok is false for undefined.
func stringify(v any) (string, bool) {
	return clientkit.StringifyJSON(v)
}

// isNullish is `v == null`.
func isNullish(v any) bool {
	return v == nil || v == clientkit.Undefined
}

// get is `v.key` for a value that is known not to be null or undefined (a
// primitive has no such own property, so it reads as undefined).
func get(v any, key string) any {
	switch o := v.(type) {
	case *clientkit.OrderedJSObject:
		if value, ok := o.Get(key); ok {
			return value
		}
	case clientkit.JSObject:
		for _, p := range o {
			if p.Key == key {
				return p.Value
			}
		}
	case map[string]any:
		if value, ok := o[key]; ok {
			return value
		}
	case []any:
		if key == "length" {
			return float64(len(o))
		}
	case string:
		if key == "length" {
			return float64(clientkit.JSStringLength(o))
		}
	}
	return clientkit.Undefined
}

// read is `v.key` where a null or undefined v throws, as V8 words it.
func read(v any, key string) (any, error) {
	if isNullish(v) {
		return nil, &TypeError{Message: fmt.Sprintf("Cannot read properties of %s (reading '%s')", nullishName(v), key)}
	}
	return get(v, key), nil
}

// opt is `v?.key`.
func opt(v any, key string) any {
	if isNullish(v) {
		return clientkit.Undefined
	}
	return get(v, key)
}

func nullishName(v any) string {
	if v == nil {
		return "null"
	}
	return "undefined"
}

// orElse is `a ?? b`.
func orElse(a, b any) any {
	if isNullish(a) {
		return b
	}
	return a
}

func truthy(v any) bool { return clientkit.JSTruthy(v) }

// jsNum is a number as JavaScript prints it.
func jsNum(f float64) string { return clientkit.JSNumberToString(f) }

// jsStr is `${v}` / String(v).
func jsStr(v any) string { return clientkit.JSString(v) }

// toPlain turns ordered objects into map[string]any, the form the
// clientkit/hub validators take. Other values are returned as they are.
func toPlain(v any) any {
	switch t := v.(type) {
	case *clientkit.OrderedJSObject:
		if t == nil {
			return nil
		}
		out := make(map[string]any, t.Len())
		for _, k := range t.Keys() {
			value, _ := t.Get(k)
			out[k] = toPlain(value)
		}
		return out
	case clientkit.JSObject:
		out := make(map[string]any, len(t))
		for _, p := range t {
			out[p.Key] = toPlain(p.Value)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, value := range t {
			out[k] = toPlain(value)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = toPlain(e)
		}
		return out
	}
	return v
}

// toOrdered turns any JSON-able Go value (a struct, a plain map) into the
// ordered form, so it can sit inside a profile with its key order: a
// struct's fields in declaration order, a map's keys sorted.
func toOrdered(v any) any {
	text, ok := stringify(v)
	if !ok {
		return clientkit.Undefined
	}
	out, err := clientkit.DecodeOrderedJSON([]byte(text))
	if err != nil {
		return clientkit.Undefined
	}
	return out
}

// decodeLoose fills a typed struct from a JSON value as far as the types
// allow. The TS trusted the hub's types without checking them; a field of
// the wrong type is left at its zero value here.
func decodeLoose(v any, into any) {
	text, ok := stringify(v)
	if !ok {
		return
	}
	_ = json.Unmarshal([]byte(text), into)
}

// object builds a JS object literal in key order; an undefined value is
// left out, as JSON.stringify leaves it out.
type object struct{ o *clientkit.OrderedJSObject }

func newObject() object { return object{o: clientkit.NewOrderedJSObject()} }

func (b object) set(key string, value any) object {
	if value != clientkit.Undefined {
		b.o.Set(key, value)
	}
	return b
}

// spread is `...src` for an ordered object.
func (b object) spread(src any) object {
	if o, ok := src.(*clientkit.OrderedJSObject); ok && o != nil {
		for _, k := range o.Keys() {
			value, _ := o.Get(k)
			b.set(k, value)
		}
	}
	return b
}

func stringsToAny(list []string) []any {
	out := make([]any, len(list))
	for i, s := range list {
		out[i] = s
	}
	return out
}
