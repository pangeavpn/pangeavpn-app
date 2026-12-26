package view

// Port of src/renderer/multihop.ts.
//
// Entry selection for multihop. The TypeScript mirrored shared/multihop.ts,
// which main uses for tray-driven reconnects, because the renderer cannot
// import across tsconfigs; here it reuses the region grouping of regions.go.

import (
	"sort"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// EntryCandidates are the entry-capable servers outside the exit's region,
// lightest first, hub order on ties. They point into servers.
func EntryCandidates(servers []ServerInfo, exitServerID string) []*ServerInfo {
	exitRegion := RegionKeyOf(ServerInfo{ID: exitServerID})
	candidates := []*ServerInfo{}
	for i := range servers {
		if servers[i].Multihop && RegionKeyOf(servers[i]) != exitRegion {
			candidates = append(candidates, &servers[i])
		}
	}
	sort.SliceStable(candidates, func(a, b int) bool {
		return clientkit.CompareLoad(candidates[a].ID, LoadOf(*candidates[a]), candidates[b].ID, LoadOf(*candidates[b])) < 0
	})
	return candidates
}

// ResolveEntry is the chosen entry while it still qualifies, else the
// lightest candidate, else nil. chosenEntryID is "" when there is no choice.
func ResolveEntry(servers []ServerInfo, exitServerID string, chosenEntryID string) *ServerInfo {
	candidates := EntryCandidates(servers, exitServerID)
	if chosenEntryID != "" {
		for _, server := range candidates {
			if server.ID == chosenEntryID {
				return server
			}
		}
	}
	if len(candidates) > 0 {
		return candidates[0]
	}
	return nil
}
