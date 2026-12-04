package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/deviceName.ts -> daemon/desktopcore/app/devicename.go
//
// Buffers cross as standard base64, null as null. Hub lists and rows cross
// as JSON text (the adapter's JSON.stringify of toWire), parsed here with
// key order kept, and rows come back the same way: the TS handed the hub's
// row objects through with their order and unknown fields intact, and so
// does the Go. renameDevice runs in Go; the test's HubCall is called back
// over the bridge, and a failure it throws is rethrown by identity.
func init() {
	registerPure("main/deviceName.constants", func([]any) (any, error) {
		return map[string]any{
			"NAME_MAX":                    float64(app.NameMax),
			"RENAME_NEEDS_ACCOUNT_NUMBER": app.RenameNeedsAccountNumber,
			"NAME_KEY_UNREADABLE":         app.NameKeyUnreadable,
			"RENAME_NEEDS_NAMES_KEY":      app.RenameNeedsNamesKey,
		}, nil
	})
	registerPure("main/deviceName.normalizeAccountNumber", func(a []any) (any, error) {
		return app.NormalizeAccountNumber(str(a, 0)), nil
	})
	registerPure("main/deviceName.numberWrapKey", func(a []any) (any, error) {
		return wireBytes(app.NumberWrapKey(credentialArg(a, 0))), nil
	})
	registerPure("main/deviceName.isAppToken", func(a []any) (any, error) {
		return app.IsAppToken(credentialArg(a, 0)), nil
	})
	registerPure("main/deviceName.wrapKeyFor", func(a []any) (any, error) {
		namesWrap, err := bytesArg(a, 1)
		if err != nil {
			return nil, err
		}
		key := app.WrapKeyFor(credentialArg(a, 0), namesWrap)
		if key == nil {
			return nil, nil
		}
		// The TS hands back the namesWrap Buffer itself; say so, so the
		// adapter can too.
		same := len(namesWrap) > 0 && &key[0] == &namesWrap[0]
		return map[string]any{"key": wireBytes(key), "namesWrap": same}, nil
	})
	registerPure("main/deviceName.newNameKey", func([]any) (any, error) {
		return wireBytes(app.NewNameKey()), nil
	})
	registerPure("main/deviceName.sealValue", func(a []any) (any, error) {
		key, err := bytesArg(a, 1)
		if err != nil {
			return nil, err
		}
		plain, err := bytesArg(a, 2)
		if err != nil {
			return nil, err
		}
		nonce, err := bytesArg(a, 4)
		if err != nil {
			return nil, err
		}
		return cryptoReply(app.SealValue(str(a, 0), key, plain, str(a, 3), nonce))
	})
	registerPure("main/deviceName.openValue", func(a []any) (any, error) {
		key, err := bytesArg(a, 1)
		if err != nil {
			return nil, err
		}
		plain, ok := app.OpenValue(str(a, 0), key, arg(a, 2), str(a, 3))
		if !ok {
			return nil, nil
		}
		return wireBytes(plain), nil
	})
	registerPure("main/deviceName.wrapNameKey", func(a []any) (any, error) {
		wrapKey, err := bytesArg(a, 0)
		if err != nil {
			return nil, err
		}
		k, err := bytesArg(a, 1)
		if err != nil {
			return nil, err
		}
		nonce, err := bytesArg(a, 2)
		if err != nil {
			return nil, err
		}
		return cryptoReply(app.WrapNameKey(wrapKey, k, nonce))
	})
	registerPure("main/deviceName.unwrapNameKey", func(a []any) (any, error) {
		wrapKey, err := bytesArg(a, 0)
		if err != nil {
			return nil, err
		}
		return wireBytes(app.UnwrapNameKey(wrapKey, arg(a, 1))), nil
	})
	registerPure("main/deviceName.sealName", func(a []any) (any, error) {
		k, err := bytesArg(a, 0)
		if err != nil {
			return nil, err
		}
		nonce, err := bytesArg(a, 3)
		if err != nil {
			return nil, err
		}
		return cryptoReply(app.SealName(k, str(a, 1), str(a, 2), nonce))
	})
	registerPure("main/deviceName.openName", func(a []any) (any, error) {
		k, err := bytesArg(a, 0)
		if err != nil {
			return nil, err
		}
		if name, ok := app.OpenName(k, str(a, 1), arg(a, 2)); ok {
			return name, nil
		}
		return nil, nil
	})
	registerPure("main/deviceName.checkDeviceName", func(a []any) (any, error) {
		name, err := app.CheckDeviceName(arg(a, 0))
		if err != nil {
			return nil, err
		}
		return name, nil
	})
	registerPure("main/deviceName.displayName", func(a []any) (any, error) {
		row, err := orderedArg(a, 0)
		if err != nil {
			return nil, err
		}
		k, err := bytesArg(a, 1)
		if err != nil {
			return nil, err
		}
		name, err := app.DisplayName(row, k)
		if err != nil {
			return nil, &ErrorReply{Kind: "type", Message: err.Error()}
		}
		return orderedJSON(name), nil
	})
	registerPure("main/deviceName.shownDevices", func(a []any) (any, error) {
		list, err := orderedArg(a, 0)
		if err != nil {
			return nil, err
		}
		namesWrap, err := bytesArg(a, 2)
		if err != nil {
			return nil, err
		}
		rows, err := app.ShownDevices(list, credentialArg(a, 1), namesWrap)
		if err != nil {
			return nil, &ErrorReply{Kind: "type", Message: err.Error()}
		}
		return orderedJSON(rows), nil
	})
	registerPure("main/deviceName.sealRename", func(a []any) (any, error) {
		list, err := orderedArg(a, 0)
		if err != nil {
			return nil, err
		}
		namesWrap, err := bytesArg(a, 4)
		if err != nil {
			return nil, err
		}
		body, err := app.SealRename(list, credentialArg(a, 1), str(a, 2), str(a, 3), namesWrap)
		var typeErr *app.TypeError
		if errors.As(err, &typeErr) {
			return nil, &ErrorReply{Kind: "type", Message: err.Error()}
		}
		if err != nil {
			return nil, err
		}
		return body, nil
	})
	registerCallbackOp("main/deviceName.renameDevice", func(ctx context.Context, r *callbackRun, raw json.RawMessage) (any, error) {
		var a struct {
			Credential *string         `json:"credential"`
			DeviceID   string          `json:"deviceId"`
			Name       json.RawMessage `json:"name"`
			NamesWrap  *string         `json:"namesWrap"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		name, err := decodeJS(a.Name)
		if err != nil {
			return nil, err
		}
		var namesWrap []byte
		if a.NamesWrap != nil {
			if namesWrap, err = base64.StdEncoding.DecodeString(*a.NamesWrap); err != nil {
				return nil, err
			}
		}
		call := func(ctx context.Context, method, route string, body any) (any, error) {
			args := map[string]any{"method": method, "route": route, "hasBody": body != nil}
			if body != nil {
				args["body"] = body
			}
			v, err := r.Call(ctx, "call", args)
			if err != nil {
				return nil, err
			}
			if len(v) == 0 {
				return clientkit.Undefined, nil
			}
			parsed, err := clientkit.JSONParse(v)
			if err != nil {
				return nil, err
			}
			return reviveJSObject(parsed), nil
		}
		return nil, app.RenameDevice(ctx, call, a.Credential, a.DeviceID, name, namesWrap)
	})
}

// credentialArg is `string | null`; undefined counts as null (`?? ""`).
func credentialArg(a []any, i int) *string {
	if s, ok := arg(a, i).(string); ok {
		return &s
	}
	return nil
}

func bytesArg(a []any, i int) ([]byte, error) {
	s, ok := arg(a, i).(string)
	if !ok {
		return nil, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

func wireBytes(b []byte) any {
	if b == nil {
		return nil
	}
	return base64.StdEncoding.EncodeToString(b)
}

// cryptoReply keeps Node's cipher errors' classes: a bad key length is a
// RangeError, a bad IV a TypeError.
func cryptoReply(s string, err error) (any, error) {
	switch {
	case err == nil:
		return s, nil
	case err.Error() == "Invalid key length":
		return nil, &ErrorReply{Kind: "range", Message: err.Error()}
	case err.Error() == "Invalid initialization vector":
		return nil, &ErrorReply{Kind: "type", Message: err.Error()}
	}
	return nil, err
}

// orderedArg parses argument i, JSON text of a toWire value, keeping key
// order.
func orderedArg(a []any, i int) (any, error) {
	text, ok := arg(a, i).(string)
	if !ok {
		return nil, errors.New("deviceName adapter: expected JSON text")
	}
	v, err := clientkit.JSONParse([]byte(text))
	if err != nil {
		return nil, err
	}
	return reviveJSObject(v), nil
}

// reviveJSObject undoes toWire's tags in an ordered parse.
func reviveJSObject(v any) any {
	switch t := v.(type) {
	case clientkit.JSObject:
		if len(t) == 1 && t[0].Key == "$js" {
			if tag, ok := t[0].Value.(string); ok {
				switch tag {
				case "undefined":
					return clientkit.Undefined
				case "NaN":
					return math.NaN()
				case "Infinity":
					return math.Inf(1)
				case "-Infinity":
					return math.Inf(-1)
				}
			}
		}
		out := make(clientkit.JSObject, len(t))
		for i, p := range t {
			out[i] = clientkit.JSProp{Key: p.Key, Value: reviveJSObject(p.Value)}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = reviveJSObject(e)
		}
		return out
	}
	return v
}

// orderedJSON writes a value for fromWire with object key order kept.
func orderedJSON(v any) json.RawMessage {
	var b strings.Builder
	writeOrdered(&b, v)
	return json.RawMessage(b.String())
}

func writeOrdered(b *strings.Builder, v any) {
	switch t := v.(type) {
	case clientkit.JSObject:
		b.WriteByte('{')
		for i, p := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			key, _ := json.Marshal(p.Key)
			b.Write(key)
			b.WriteByte(':')
			writeOrdered(b, p.Value)
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				b.WriteByte(',')
			}
			writeOrdered(b, e)
		}
		b.WriteByte(']')
	default:
		raw, err := json.Marshal(encodeJS(v))
		if err != nil {
			raw = []byte("null")
		}
		b.Write(raw)
	}
}
