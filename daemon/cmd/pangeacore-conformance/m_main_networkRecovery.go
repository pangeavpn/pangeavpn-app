package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/networkRecovery.ts -> daemon/desktopcore/app/networkrecovery.go
func init() {
	registerPure("main/networkRecovery.constants", func([]any) (any, error) {
		return map[string]float64{"NETWORK_RECOVER_COOLDOWN_MS": app.NetworkRecoverCooldownMs}, nil
	})
	registerPure("main/networkRecovery.shouldRecoverFromNetworkChange", func(a []any) (any, error) {
		d, _ := arg(a, 0).(map[string]any)
		in := app.NetworkRecoveryDecision{
			AutoConnectEnabled:       toBooleanJS(jsProp(d, "autoConnectEnabled")),
			UserDisconnected:         toBooleanJS(jsProp(d, "userDisconnected")),
			ConnectionAttemptRunning: toBooleanJS(jsProp(d, "connectionAttemptRunning")),
			RecoverInProgress:        toBooleanJS(jsProp(d, "recoverInProgress")),
			LastRecoverAtMs:          jsToNumber(jsProp(d, "lastRecoverAtMs")),
			NowMs:                    jsToNumber(jsProp(d, "nowMs")),
		}
		// lastConnectedProfileId !== null: undefined, too, counts as present.
		if id := jsProp(d, "lastConnectedProfileId"); id != nil {
			s, _ := id.(string)
			in.LastConnectedProfileID = &s
		}
		return app.ShouldRecoverFromNetworkChange(in), nil
	})
}

// jsProp reads a property, Undefined when the object lacks it.
func jsProp(obj map[string]any, key string) any {
	if v, ok := obj[key]; ok {
		return v
	}
	return clientkit.Undefined
}

// toBooleanJS is ToBoolean for the values the bridge carries.
func toBooleanJS(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t == t && t != 0
	case string:
		return t != ""
	}
	return v != clientkit.Undefined
}
