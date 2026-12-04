package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/main/trayHint.ts -> daemon/internal/clientkit/view/tray_hint.go
func init() {
	registerPure("main/trayHint.shouldShowTrayHint", func(a []any) (any, error) {
		var conditions view.TrayHintConditions
		if err := decodeInto(a, 0, &conditions); err != nil {
			return nil, err
		}
		return view.ShouldShowTrayHint(conditions), nil
	})
	registerPure("main/trayHint.trayHintBodyKey", func(a []any) (any, error) {
		return view.TrayHintBodyKey(str(a, 0)), nil
	})
}
