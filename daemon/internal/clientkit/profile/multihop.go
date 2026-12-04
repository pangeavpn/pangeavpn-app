package profile

// Multihop preferences and entry selection for main. Port of
// src/shared/multihop.ts. The renderer keeps its own copy in
// renderer/multihop.ts, as regions.ts mirrors serverFallback.ts.

import (
	"errors"
	"math"
	"regexp"
	"slices"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// MultihopPrefs is the stored multihop setting.
type MultihopPrefs struct {
	Enabled bool `json:"enabled"`
	// EntryServerID is the entry chosen by hand; nil lets the lightest
	// qualifying entry win.
	EntryServerID *string `json:"entryServerId"`
}

// HopServer is what entry selection reads from a server.
type HopServer struct {
	ID string `json:"id"`
	// Load is nil when absent or null (TS: not a number).
	Load *float64 `json:"load,omitempty"`
	// Multihop is true only when the hub said true.
	Multihop bool `json:"multihop,omitempty"`
}

// Hop lets entry selection work over any server type, returning the
// caller's own values as the TS generic <T extends HopServer> does.
type Hop interface {
	HopServer() HopServer
}

// HopServer makes a bare HopServer a Hop.
func (s HopServer) HopServer() HopServer { return s }

var multihopSuffix = regexp.MustCompile(`-(\d+)$`)

// RegionKeyOf is `eu-west-1` -> `eu-west`, matching the renderer's region grouping.
func RegionKeyOf(serverID string) string {
	// Anchored at the end, the pattern matches at most once, as the TS
	// non-global replace does.
	return multihopSuffix.ReplaceAllString(serverID, "")
}

// NormalizeMultihopPrefs reads the stored setting, tolerating hand-edited values.
func NormalizeMultihopPrefs(value any) MultihopPrefs {
	v, isObject := value.(map[string]any)
	if !isObject {
		v = map[string]any{}
	}
	entry := ""
	if s, isString := v["entryServerId"].(string); isString {
		entry = clientkit.JSTrim(s)
	}
	enabled, _ := v["enabled"].(bool)
	prefs := MultihopPrefs{Enabled: enabled}
	if entry != "" {
		prefs.EntryServerID = &entry
	}
	return prefs
}

// ErrInvalidEntryServer is returned for an IPC entry that is neither absent
// nor an id. The capital is the TS message, verbatim.
var ErrInvalidEntryServer = errors.New("Invalid entry server")

// NormalizeEntryServer reads the IPC argument: absent or empty means
// single-hop (ok false; TS: null); anything else must be an id.
func NormalizeEntryServer(value any) (id string, ok bool, err error) {
	if value == clientkit.Undefined || value == nil || value == "" {
		return "", false, nil
	}
	s, isString := value.(string)
	if !isString || clientkit.JSTrim(s) == "" || clientkit.JSLength(s) > 128 {
		return "", false, ErrInvalidEntryServer
	}
	return clientkit.JSTrim(s), true, nil
}

func multihopLoadOf(server HopServer) float64 {
	if server.Load != nil && !math.IsNaN(*server.Load) && !math.IsInf(*server.Load, 0) {
		return *server.Load
	}
	return 100
}

// EntryCandidates is the entry-capable servers outside the exit's region,
// lightest first, hub order on ties.
func EntryCandidates[T Hop](servers []T, exitServerID string) []T {
	exitRegion := RegionKeyOf(exitServerID)
	candidates := []T{}
	for _, server := range servers {
		hop := server.HopServer()
		if hop.Multihop && RegionKeyOf(hop.ID) != exitRegion {
			candidates = append(candidates, server)
		}
	}
	// Array.prototype.sort is stable, and loadOf(a) - loadOf(b) has the
	// sign of the comparison for every finite load.
	slices.SortStableFunc(candidates, func(a, b T) int {
		la, lb := multihopLoadOf(a.HopServer()), multihopLoadOf(b.HopServer())
		switch {
		case la < lb:
			return -1
		case la > lb:
			return 1
		}
		return 0
	})
	return candidates
}

// ResolveEntry is the chosen entry while it still qualifies, else the
// lightest candidate, else not ok (TS: null). chosenEntryID "" is no choice.
func ResolveEntry[T Hop](servers []T, exitServerID string, chosenEntryID string) (T, bool) {
	candidates := EntryCandidates(servers, exitServerID)
	if chosenEntryID != "" {
		for _, server := range candidates {
			if server.HopServer().ID == chosenEntryID {
				return server, true
			}
		}
	}
	if len(candidates) > 0 {
		return candidates[0], true
	}
	var none T
	return none, false
}
