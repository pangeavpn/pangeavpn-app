package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/daemonHealth.ts -> daemon/internal/clientkit/view/daemon_health.go
func init() {
	registerPure("renderer/daemonHealth.initialDaemonHealth", func([]any) (any, error) {
		return view.InitialDaemonHealth(), nil
	})
	registerPure("renderer/daemonHealth.daemonHealthAfterFailure", func(a []any) (any, error) {
		var health view.DaemonHealth
		if err := decodeInto(a, 0, &health); err != nil {
			return nil, err
		}
		return view.DaemonHealthAfterFailure(health), nil
	})
	registerPure("renderer/daemonHealth.daemonHealthAfterSuccess", func(a []any) (any, error) {
		var health view.DaemonHealth
		if err := decodeInto(a, 0, &health); err != nil {
			return nil, err
		}
		return view.DaemonHealthAfterSuccess(health), nil
	})
}
