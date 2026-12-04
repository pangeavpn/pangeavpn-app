package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/serverRotation.ts -> daemon/internal/clientkit/view/server_rotation.go
func init() {
	registerPure("renderer/serverRotation.planRotation", func(a []any) (any, error) {
		return view.PlanRotation(rvStrings(arg(a, 0)), str(a, 1), rvStrings(arg(a, 2))), nil
	})
	registerPure("renderer/serverRotation.recordRotation", func(a []any) (any, error) {
		return view.RecordRotation(rvStrings(arg(a, 0)), str(a, 1), rvStrings(arg(a, 2)), str(a, 3)), nil
	})
}
