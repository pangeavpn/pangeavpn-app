package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"

// src/main/serverRotation.ts -> daemon/desktopcore/app/serverrotation.go
// (the main process's module, not the renderer's of the same name).
func init() {
	registerPure("main/serverRotation.constants", func([]any) (any, error) {
		return map[string]float64{"SERVER_ROTATION_COOLDOWN_MS": app.ServerRotationCooldownMs}, nil
	})
	registerPure("main/serverRotation.shouldRotateServers", func(a []any) (any, error) {
		d, _ := arg(a, 0).(map[string]any)
		return app.ShouldRotateServers(app.RotationDecision{
			TransportsExhausted:      toBooleanJS(jsProp(d, "transportsExhausted")),
			ConnectionAttemptRunning: toBooleanJS(jsProp(d, "connectionAttemptRunning")),
			RotationInFlight:         toBooleanJS(jsProp(d, "rotationInFlight")),
			LastRotationAtMs:         jsToNumber(jsProp(d, "lastRotationAtMs")),
			NowMs:                    jsToNumber(jsProp(d, "nowMs")),
		}), nil
	})
	registerPure("main/serverRotation.planAfterServerExhausted", func(a []any) (any, error) {
		var order []string
		if err := decodeInto(a, 0, &order); err != nil {
			return nil, err
		}
		var failed *string
		if s, ok := arg(a, 1).(string); ok {
			failed = &s
		}
		return app.PlanAfterServerExhausted(order, failed), nil
	})
}
