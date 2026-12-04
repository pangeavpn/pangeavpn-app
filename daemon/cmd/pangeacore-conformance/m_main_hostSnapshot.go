package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/hostSnapshot.ts -> daemon/desktopcore/diag/hostsnapshot.go
//
// The macOS collector's TLS SNI probes are sniProbe.ts, which is not ported:
// each runs in the adapter as a "probe" callback, alongside the Go shell run.
func init() {
	registerPure("main/hostSnapshot.constants", func([]any) (any, error) {
		return map[string]string{"DARWIN_SOFTWARE_PATTERN": diag.DarwinSoftwarePattern}, nil
	})
	registerOp("main/hostSnapshot.collectWindowsHostSnapshot", func(ctx context.Context, _ *Session, _ json.RawMessage) (any, error) {
		return snapshotReply(diag.CollectWindowsHostSnapshot(ctx))
	})
	registerCallbackOp("main/hostSnapshot.collectDarwinHostSnapshot", func(ctx context.Context, r *callbackRun, raw json.RawMessage) (any, error) {
		var a struct {
			Probes int `json:"probes"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		probes := make([]func(context.Context) (string, error), a.Probes)
		for i := range probes {
			probes[i] = func(ctx context.Context) (string, error) {
				v, err := r.Call(ctx, "probe", map[string]int{"index": i})
				if err != nil {
					return "", err
				}
				value, err := decodeJS(v)
				if err != nil {
					return "", err
				}
				// collectSniProbe resolves a string; join(String) of anything
				// else is not a case the app has.
				text, _ := value.(string)
				if value != nil && value != clientkit.Undefined && text == "" {
					text, _ = clientkit.JSStringOrThrow(value)
				}
				return text, nil
			}
		}
		return snapshotReply(diag.CollectDarwinHostSnapshot(ctx, probes))
	})
}

// snapshotReply keeps execFile's maxBuffer failure a RangeError.
func snapshotReply(text string, err error) (any, error) {
	var mb *diag.MaxBufferError
	if errors.As(err, &mb) {
		return nil, &ErrorReply{Kind: "range", Message: err.Error()}
	}
	if err != nil {
		return nil, err
	}
	return text, nil
}
