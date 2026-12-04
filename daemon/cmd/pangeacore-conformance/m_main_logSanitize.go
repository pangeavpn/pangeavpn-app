package main

import (
	"errors"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
)

// src/main/logSanitize.ts -> daemon/desktopcore/diag/logsanitize.go
func init() {
	registerPure("main/logSanitize.sanitizeLog", func(a []any) (any, error) {
		return diag.SanitizeLog(jsValue(arg(a, 0))), nil
	})
}

// adapterString is a value only JavaScript could stringify (an object with
// its own toString, a Symbol): the adapter ran String() on it and sends the
// result, or ok false when String() threw.
type adapterString struct {
	text string
	ok   bool
}

func (s adapterString) JSString() (string, bool) { return s.text, s.ok }

// jsValue unwraps an adapter's description of an arbitrary JS value
// ({kind: "error"|"value"|"string"|"throws"}, see adapters/main/logSanitize.ts):
// an Error becomes a Go error carrying its message, a JSON-able primitive is
// itself, anything else is what String() made of it.
func jsValue(v any) any {
	w, _ := v.(map[string]any)
	switch w["kind"] {
	case "error":
		msg, _ := w["message"].(string)
		return errors.New(msg)
	case "value":
		return w["value"]
	case "string":
		text, _ := w["text"].(string)
		return adapterString{text: text, ok: true}
	case "throws":
		return adapterString{}
	}
	return v
}
