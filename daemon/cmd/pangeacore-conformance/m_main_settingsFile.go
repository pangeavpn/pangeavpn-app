package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/settingsFile.ts -> daemon/desktopcore/store/settingsfile.go
//
// Also the helpers the other daemon/desktopcore/store modules share here.

// storeErrorReply carries a store error to the adapters: DaemonNotReadyError
// keeps its class, and an fs error its Node code.
func storeErrorReply(err error) error {
	if err == nil {
		return nil
	}
	var notReady *store.DaemonNotReadyError
	if errors.As(err, &notReady) {
		return &ErrorReply{Kind: "daemon_not_ready", Message: notReady.Message}
	}
	return &ErrorReply{Kind: "fs", Message: err.Error(), Fields: map[string]any{"code": store.NodeErrorCode(err)}}
}

// decodeOrdered is JSON.parse of an argument with its key order kept, and
// goBridge.ts's {"$js": ...} tags revived.
func decodeOrdered(raw json.RawMessage) (any, error) {
	if len(raw) == 0 {
		return clientkit.Undefined, nil
	}
	v, err := clientkit.DecodeOrderedJSON(raw)
	if err != nil {
		return nil, err
	}
	return reviveOrdered(v), nil
}

func reviveOrdered(v any) any {
	switch t := v.(type) {
	case *clientkit.OrderedJSObject:
		if t.Len() == 1 {
			if tag, ok := t.Get("$js"); ok {
				if s, ok := tag.(string); ok {
					if revived := reviveJS(map[string]any{"$js": s}); revived != nil {
						if _, still := revived.(map[string]any); !still {
							return revived
						}
					}
				}
			}
		}
		for _, k := range t.Keys() {
			e, _ := t.Get(k)
			t.Set(k, reviveOrdered(e))
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = reviveOrdered(e)
		}
		return t
	}
	return v
}

func init() {
	registerOp("main/settingsFile", func(_ context.Context, _ *Session, raw json.RawMessage) (any, error) {
		var a struct {
			Method string `json:"method"`
			Paths  struct {
				Primary string  `json:"primary"`
				Legacy  *string `json:"legacy"`
			} `json:"paths"`
			Primary  string          `json:"primary"`
			Settings json.RawMessage `json:"settings"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		switch a.Method {
		case "readSettings":
			paths := store.SettingsPaths{Primary: a.Paths.Primary}
			if a.Paths.Legacy != nil {
				paths.Legacy = *a.Paths.Legacy
			}
			out, err := store.ReadSettings(paths)
			if err != nil {
				return nil, storeErrorReply(err)
			}
			return out, nil
		case "writeSettings":
			settings, err := decodeOrdered(a.Settings)
			if err != nil {
				return nil, err
			}
			return nil, storeErrorReply(store.WriteSettings(a.Primary, settings))
		}
		return nil, fmt.Errorf("settingsFile.%s is not ported", a.Method)
	})
}
