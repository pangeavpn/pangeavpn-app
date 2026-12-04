package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// src/shared/mtu.ts -> daemon/internal/clientkit/mtu.go
func init() {
	registerPure("shared/mtu.constants", func([]any) (any, error) {
		return map[string]int{"MTU_MIN": clientkit.MTUMin, "MTU_MAX": clientkit.MTUMax, "MTU_DEFAULT": clientkit.MTUDefault}, nil
	})
	registerPure("shared/mtu.normalizeMtu", func(a []any) (any, error) {
		if mtu, ok := clientkit.NormalizeMTU(arg(a, 0)); ok {
			return mtu, nil
		}
		return nil, nil
	})
	registerPure("shared/mtu.normalizeMtuOrDefault", func(a []any) (any, error) {
		return clientkit.NormalizeMTUOrDefault(arg(a, 0)), nil
	})
}
