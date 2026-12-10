package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// src/shared/wssProfile.ts -> daemon/internal/clientkit/profile/wss.go
func init() {
	registerPure("shared/wssProfile.buildWSSProfile", func(a []any) (any, error) {
		if block, ok := profile.BuildWSSProfile(arg(a, 0)); ok {
			return block, nil
		}
		return clientkit.Undefined, nil
	})
}
