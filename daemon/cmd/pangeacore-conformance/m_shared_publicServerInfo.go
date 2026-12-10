package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

// src/shared/publicServerInfo.ts -> daemon/internal/clientkit/hub/publicserverinfo.go
//
// Ordered, so the public shape keeps the key order the TS literal has.
func init() {
	registerOrdered("shared/publicServerInfo.toPublicServerInfo", func(a []any) (any, error) {
		return hub.ToPublicServerInfo(arg(a, 0)), nil
	})
}
