package diag

import (
	"context"
	"log"
	"math"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of src/main/diagnosticsUpload.ts.

// DiagnosticsRoute is where reports are posted.
const DiagnosticsRoute = "/api/client/diagnostics"

const defaultUploadTimeoutMs = 30000

var reportCodePattern = clientkit.MustCompileJS(`^[A-Z0-9-]{4,32}$`, "")

// UploadResult is DiagnosticsUploadResult: {ok: true, reportCode} or
// {ok: false, reason: "unreachable" | "rejected"}.
type UploadResult struct {
	OK         bool   `json:"ok"`
	ReportCode string `json:"reportCode,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// SendResult is what a send resolves with. Status is a JS number: NaN (a
// reply without one) compares false both ways, as it does in the TS.
type SendResult struct {
	Status float64
	Body   any
}

// UploadOptions is DiagnosticsUploadOptions.
type UploadOptions struct {
	// Send is a sealed, anonymous POST over the hub path the app has
	// resolved: the report never goes out as a bare request the way nothing
	// else in the app does. ctx ends when the upload times out.
	Send func(ctx context.Context, route string, payload *Payload) (SendResult, error)
	// TimeoutMs is nil for the default 30s.
	TimeoutMs *float64
}

// nodeTimerDelay is how setTimeout reads a delay: anything below 1, above
// 2^31-1 or not a number is 1ms.
func nodeTimerDelay(ms float64) time.Duration {
	if math.IsNaN(ms) || ms < 1 || ms > 2147483647 {
		ms = 1
	}
	return time.Duration(math.Trunc(ms)) * time.Millisecond
}

// UploadDiagnostics is uploadDiagnostics.
func UploadDiagnostics(ctx context.Context, payload *Payload, options UploadOptions) UploadResult {
	timeoutMs := float64(defaultUploadTimeoutMs)
	if options.TimeoutMs != nil {
		timeoutMs = *options.TimeoutMs
	}
	ctx, cancel := context.WithTimeout(ctx, nodeTimerDelay(timeoutMs))
	defer cancel()
	res, err := options.Send(ctx, DiagnosticsRoute, payload)
	if err != nil {
		// A transport failure is not the hub's answer; the path cascade already
		// tried every way the app knows to reach it.
		log.Printf("diagnostics: hub unreachable: %s", err.Error())
		return UploadResult{OK: false, Reason: "unreachable"}
	}
	if res.Status < 200 || res.Status >= 300 {
		log.Printf("diagnostics: the hub refused the report (%s)", clientkit.JSNumberToString(res.Status))
		return UploadResult{OK: false, Reason: "rejected"}
	}
	code := ""
	if reportCode, ok := jsProperty(res.Body, "reportCode"); ok {
		if s, isString := reportCode.(string); isString {
			code = clientkit.JSTrim(s)
		}
	}
	if !reportCodePattern.Test(code) {
		log.Printf("diagnostics: the hub answered without a usable report code")
		return UploadResult{OK: false, Reason: "rejected"}
	}
	return UploadResult{OK: true, ReportCode: code}
}

// jsProperty is `typeof v === "object" && v !== null && key in v ? v[key]`
// for the values JSON decoding produces.
func jsProperty(v any, key string) (any, bool) {
	switch o := v.(type) {
	case map[string]any:
		value, ok := o[key]
		return value, ok
	case clientkit.JSObject:
		for _, p := range o {
			if p.Key == key {
				return p.Value, true
			}
		}
	}
	return nil, false
}
