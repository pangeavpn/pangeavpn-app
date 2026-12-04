package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"

// src/main/statusNotifications.ts -> daemon/desktopcore/app/statusnotifications.go
func init() {
	registerPure("main/statusNotifications.statusNotificationKind", func(a []any) (any, error) {
		var prev *app.StatusSnapshot
		// `!prev`: any falsy prev is the first snapshot.
		if toBooleanJS(arg(a, 0)) {
			p := statusSnapshotJS(arg(a, 0))
			prev = &p
		}
		if kind := app.StatusNotificationKindFor(prev, statusSnapshotJS(arg(a, 1))); kind != app.NotifyNone {
			return string(kind), nil
		}
		return nil, nil
	})
}

func statusSnapshotJS(v any) app.StatusSnapshot {
	obj, _ := v.(map[string]any)
	state, _ := obj["state"].(string)
	return app.StatusSnapshot{
		State:            state,
		Reconnecting:     toBooleanJS(jsProp(obj, "reconnecting")),
		KillSwitchActive: obj["killSwitchActive"] == true,
	}
}
