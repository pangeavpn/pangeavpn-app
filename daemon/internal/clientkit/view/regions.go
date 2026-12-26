package view

// Port of src/renderer/regions.ts.
//
// A region groups nodes serving one location. Derived from the node id's
// numeric suffix until the hub sends an explicit region key.

import (
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Region is the nodes serving one location. Nodes point at the ServerInfo
// values of the list the region was grouped from, as the TypeScript's held
// the same objects.
type Region struct {
	Key     string
	Name    string
	Country string
	Nodes   []*ServerInfo
}

var regionSuffix = regexp.MustCompile(`-(\d+)$`)

// RegionKeyOf: `eu-central-1` -> `eu-central`; ids without a numeric suffix stand alone.
func RegionKeyOf(server ServerInfo) string {
	return regionSuffix.ReplaceAllString(server.ID, "")
}

// stripNodeOrdinal is .replace(/\s+\d+$/, "") with JavaScript's \s: a
// trailing run of digits and the whitespace run before it.
func stripNodeOrdinal(name string) string {
	digits := strings.TrimRightFunc(name, func(r rune) bool { return r >= '0' && r <= '9' })
	if len(digits) == len(name) {
		return name
	}
	spaced := strings.TrimRightFunc(digits, clientkit.IsJSWhitespace)
	if len(spaced) == len(digits) {
		return name
	}
	return spaced
}

// regionNameOf is the first node in the group with a name, ordinal suffix
// stripped — avoids a region being labelled with just one of its nodes
// ("Amsterdam 1").
func regionNameOf(key string, nodes []*ServerInfo) string {
	for _, node := range nodes {
		if node.Name != "" {
			return stripNodeOrdinal(node.Name)
		}
	}
	return key
}

// regionCountryOf is the first node in the group that actually reports a
// country, so one node missing it doesn't blank out a flag the rest of the
// region has.
func regionCountryOf(nodes []*ServerInfo) string {
	for _, node := range nodes {
		if node.Country != "" {
			return node.Country
		}
	}
	return ""
}

// GroupRegions groups servers into regions, preserving the order they first
// appear in.
func GroupRegions(servers []ServerInfo) []*Region {
	var regions []*Region
	byKey := map[string]*Region{}
	for i := range servers {
		server := &servers[i]
		key := RegionKeyOf(*server)
		if existing, ok := byKey[key]; ok {
			existing.Nodes = append(existing.Nodes, server)
			continue
		}
		region := &Region{Key: key, Name: key, Country: "", Nodes: []*ServerInfo{server}}
		byKey[key] = region
		regions = append(regions, region)
	}
	out := make([]*Region, len(regions))
	for i, region := range regions {
		out[i] = &Region{
			Key:     region.Key,
			Name:    regionNameOf(region.Key, region.Nodes),
			Country: regionCountryOf(region.Nodes),
			Nodes:   region.Nodes,
		}
	}
	return out
}

// PickNode is the node the client would use in the region: the lightest, or one
// of the lightly loaded ones (see clientkit.CompareLoad). Nodes with no load
// report sort last. nil for a region without nodes.
func PickNode(region *Region) *ServerInfo {
	if len(region.Nodes) == 0 {
		return nil
	}
	best := region.Nodes[0]
	for _, node := range region.Nodes {
		if clientkit.CompareLoad(node.ID, LoadOf(*node), best.ID, LoadOf(*best)) < 0 {
			best = node
		}
	}
	return best
}

// LoadOf: missing load is treated as fully loaded so a reporting node always wins.
func LoadOf(server ServerInfo) float64 {
	if load, ok := server.finiteLoad(); ok {
		return load
	}
	return 100
}

// RegionLoad is the load actually offered by a region — that of the node we
// would pick. ok is false when that node reports none (TS: null).
func RegionLoad(region *Region) (load float64, ok bool) {
	node := PickNode(region)
	if node == nil {
		return 0, false
	}
	return node.finiteLoad()
}

// FindRegion is the region with key, or nil.
func FindRegion(regions []*Region, key string) *Region {
	for _, region := range regions {
		if region.Key == key {
			return region
		}
	}
	return nil
}

// RegionOfServer is the region holding the node serverID, or nil.
func RegionOfServer(regions []*Region, serverID string) *Region {
	for _, region := range regions {
		for _, node := range region.Nodes {
			if node.ID == serverID {
				return region
			}
		}
	}
	return nil
}

// BuildServerRetryOrder is the selected node, then its siblings by load, then
// every later region in hub order.
func BuildServerRetryOrder(servers []ServerInfo, initialServerID string) []string {
	regions := GroupRegions(servers)
	byLoad := func(nodes []*ServerInfo) []*ServerInfo {
		sorted := slices.Clone(nodes)
		sort.SliceStable(sorted, func(a, b int) bool { return LoadOf(*sorted[a]) < LoadOf(*sorted[b]) })
		return sorted
	}
	ids := func(nodes []*ServerInfo) []string {
		out := make([]string, len(nodes))
		for i, node := range nodes {
			out[i] = node.ID
		}
		return out
	}

	initialRegion := RegionOfServer(regions, initialServerID)
	if initialRegion == nil {
		// The persisted server's region is gone (decommissioned, or filtered out
		// by transport) — fall back to every healthy server instead of a dead end.
		order := []string{}
		for _, region := range regions {
			order = append(order, ids(byLoad(region.Nodes))...)
		}
		return order
	}

	order := []string{initialServerID}
	for _, node := range byLoad(initialRegion.Nodes) {
		if node.ID != initialServerID {
			order = append(order, node.ID)
		}
	}
	initialRegionIndex := slices.Index(regions, initialRegion)
	for _, region := range slices.Concat(regions[initialRegionIndex+1:], regions[:initialRegionIndex]) {
		order = append(order, ids(byLoad(region.Nodes))...)
	}
	return order
}

// OrderByRecent is most-recent-first, then everything else in hub order.
func OrderByRecent(regions []*Region, recent []string) []*Region {
	var ranked []*Region
	for _, key := range recent {
		if region := FindRegion(regions, key); region != nil {
			ranked = append(ranked, region)
		}
	}
	out := slices.Clone(ranked)
	for _, region := range regions {
		if !slices.Contains(ranked, region) {
			out = append(out, region)
		}
	}
	if out == nil {
		out = []*Region{}
	}
	return out
}

// DefaultRecentLimit caps the recent-regions list.
const DefaultRecentLimit = 8

// PromoteRecent moves key to the front, dropping any earlier entry and
// capping the list at limit (DefaultRecentLimit in the TS's default). As with
// Array.prototype.slice, a negative limit counts back from the end.
func PromoteRecent(recent []string, key string, limit int) []string {
	promoted := []string{key}
	for _, entry := range recent {
		if entry != key {
			promoted = append(promoted, entry)
		}
	}
	end := limit
	if end < 0 {
		end = max(len(promoted)+end, 0)
	}
	return promoted[:min(end, len(promoted))]
}
