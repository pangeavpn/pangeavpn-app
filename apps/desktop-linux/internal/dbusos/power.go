package dbusos

import (
	"github.com/godbus/dbus/v5"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

// WatchSleep reports logind's PrepareForSleep on the system bus as
// powerMonitor's "suspend" (true) and "resume" (false), which is where
// Electron's powerMonitor got them on Linux.
func WatchSleep(system *Router, events Events) (cancel func(), err error) {
	return system.Handle("/org/freedesktop/login1", "org.freedesktop.login1.Manager", "PrepareForSleep", func(s *dbus.Signal) {
		if kind, ok := SleepEvent(s.Body); ok {
			events(kind, map[string]any{})
		}
	})
}

// SleepEvent maps PrepareForSleep's argument to a host event kind.
func SleepEvent(body []any) (string, bool) {
	if len(body) != 1 {
		return "", false
	}
	start, ok := body[0].(bool)
	if !ok {
		return "", false
	}
	if start {
		return host.EventPowerSuspend, true
	}
	return host.EventPowerResume, true
}
