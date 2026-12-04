package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// src/shared/multihop.ts -> daemon/internal/clientkit/profile/multihop.go
func init() {
	registerPure("shared/multihop.regionKeyOf", func(a []any) (any, error) {
		return profile.RegionKeyOf(str(a, 0)), nil
	})
	registerPure("shared/multihop.normalizeMultihopPrefs", func(a []any) (any, error) {
		return profile.NormalizeMultihopPrefs(arg(a, 0)), nil
	})
	registerPure("shared/multihop.normalizeEntryServer", func(a []any) (any, error) {
		id, ok, err := profile.NormalizeEntryServer(arg(a, 0))
		if err != nil || !ok {
			return nil, err
		}
		return id, nil
	})
	// Entry selection returns indices into the caller's array, so the
	// adapter hands back the caller's own objects, as the generic TS does.
	registerPure("shared/multihop.entryCandidates", func(a []any) (any, error) {
		indices := []int{}
		for _, server := range profile.EntryCandidates(hopServersArg(a, 0), str(a, 1)) {
			indices = append(indices, server.index)
		}
		return indices, nil
	})
	registerPure("shared/multihop.resolveEntry", func(a []any) (any, error) {
		if server, ok := profile.ResolveEntry(hopServersArg(a, 0), str(a, 1), str(a, 2)); ok {
			return server.index, nil
		}
		return nil, nil
	})
}

// indexedHop is a server from the test, remembering where it came from.
type indexedHop struct {
	index int
	hop   profile.HopServer
}

func (h indexedHop) HopServer() profile.HopServer { return h.hop }

// hopServersArg reads argument i as the TS reads a HopServer: load counts
// only when it is a number, multihop only when it is true.
func hopServersArg(a []any, i int) []indexedHop {
	list, _ := arg(a, i).([]any)
	servers := make([]indexedHop, 0, len(list))
	for index, item := range list {
		m, _ := item.(map[string]any)
		h := indexedHop{index: index}
		h.hop.ID, _ = m["id"].(string)
		if load, isNumber := m["load"].(float64); isNumber {
			h.hop.Load = &load
		}
		h.hop.Multihop = m["multihop"] == true
		servers = append(servers, h)
	}
	return servers
}
