package main

import (
	"encoding/base64"
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// src/shared/deadDropBlob.ts -> daemon/internal/clientkit/hub/deaddropblob.go
func init() {
	// The adapter sends a string blob as {text} and a Buffer as {bytes}
	// (base64), so the Go does the utf8 decoding the TS does.
	registerPure("shared/deadDropBlob.verifyDeadDropBlob", func(a []any) (any, error) {
		raw, _ := arg(a, 0).(map[string]any)
		options, _ := arg(a, 1).(map[string]any)
		keys, _ := options["keys"].(map[string]any)
		active, _ := keys["active"].(string)
		reserve, _ := keys["reserve"].(string)
		opts := hub.VerifyDeadDropOptions{
			Keys:   hub.DeadDropKeys{Active: active, Reserve: reserve},
			MinSeq: deadDropNumber(options["minSeq"]),
			NowMs:  deadDropNumber(options["nowMs"]),
		}
		var payload hub.DeadDropPayload
		var ok bool
		if text, isText := raw["text"].(string); isText {
			payload, ok = hub.VerifyDeadDropText(text, opts)
		} else {
			b64, _ := raw["bytes"].(string)
			bytes, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				return nil, err
			}
			payload, ok = hub.VerifyDeadDropBlob(bytes, opts)
		}
		if !ok {
			return nil, nil
		}
		return payload, nil
	})
}

// deadDropNumber reads a number option; anything else compares like NaN.
func deadDropNumber(v any) float64 {
	if n, ok := v.(float64); ok {
		return n
	}
	return math.NaN()
}
