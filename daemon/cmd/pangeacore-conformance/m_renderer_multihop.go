package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"

// src/renderer/multihop.ts -> daemon/internal/clientkit/view/multihop.go
//
// Servers come back as indices into the list passed in, so the adapter
// returns the caller's own objects, as the TS did.
func init() {
	registerPure("renderer/multihop.entryCandidates", func(a []any) (any, error) {
		servers := rvServers(arg(a, 0))
		out := []any{}
		for _, server := range view.EntryCandidates(servers, str(a, 1)) {
			out = append(out, rvIndexOf(servers, server))
		}
		return out, nil
	})
	registerPure("renderer/multihop.resolveEntry", func(a []any) (any, error) {
		servers := rvServers(arg(a, 0))
		return rvIndexOf(servers, view.ResolveEntry(servers, str(a, 1), str(a, 2))), nil
	})
}
