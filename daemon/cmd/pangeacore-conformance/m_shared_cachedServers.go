package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

// src/shared/cachedServers.ts -> daemon/internal/clientkit/hub/cachedservers.go
func init() {
	registerPure("shared/cachedServers.isCachedServer", func(a []any) (any, error) {
		return hub.IsCachedServer(arg(a, 0)), nil
	})
	registerPure("shared/cachedServers.restoreCachedServers", func(a []any) (any, error) {
		restored := hub.RestoreCachedServers(arg(a, 0))
		out := make([]any, len(restored))
		for i, s := range restored {
			out[i] = s
		}
		return out, nil
	})
}
