package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/diagnosticsUpload.ts -> daemon/desktopcore/diag/upload.go
//
// The test's send is forwarded over the callback bridge (see
// m_main_diagnosticsReport.go); the timer that aborts it runs in Go and
// reaches the test's AbortSignal as an abort event.
func init() {
	registerPure("main/diagnosticsUpload.constants", func([]any) (any, error) {
		return map[string]string{"DIAGNOSTICS_ROUTE": diag.DiagnosticsRoute}, nil
	})
	registerCallbackOp("main/diagnosticsUpload.uploadDiagnostics", func(ctx context.Context, r *callbackRun, raw json.RawMessage) (any, error) {
		var a struct {
			Payload   diag.Payload    `json:"payload"`
			TimeoutMs json.RawMessage `json:"timeoutMs"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		opts := diag.UploadOptions{
			Send: func(ctx context.Context, route string, payload *diag.Payload) (diag.SendResult, error) {
				v, err := r.Call(ctx, "send", map[string]any{"route": route, "payload": payload})
				if err != nil {
					return diag.SendResult{}, err
				}
				reply, err := decodeJS(v)
				if err != nil {
					return diag.SendResult{}, err
				}
				obj, ok := reply.(map[string]any)
				if !ok {
					// `const { status, body } = await send(...)` on undefined or null.
					return diag.SendResult{}, errors.New("Cannot destructure property 'status' of '(intermediate value)' as it is " + jsTypeName(reply) + ".")
				}
				status, hasStatus := obj["status"]
				if !hasStatus {
					status = clientkit.Undefined
				}
				return diag.SendResult{Status: jsToNumber(status), Body: obj["body"]}, nil
			},
		}
		if len(a.TimeoutMs) > 0 {
			v, err := decodeJS(a.TimeoutMs)
			if err != nil {
				return nil, err
			}
			if v != clientkit.Undefined && v != nil {
				ms := jsToNumber(v)
				opts.TimeoutMs = &ms
			}
		}
		return diag.UploadDiagnostics(ctx, &a.Payload, opts), nil
	})
}

func jsTypeName(v any) string {
	if v == nil {
		return "null"
	}
	return "undefined"
}

// jsToNumber is ToNumber for the values the bridge carries.
func jsToNumber(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case string:
		return clientkit.JSNumber(t)
	case bool:
		if t {
			return 1
		}
		return 0
	case nil:
		return 0
	}
	return math.NaN()
}
