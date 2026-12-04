package main

import (
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// src/renderer/regions.ts -> daemon/internal/clientkit/view/regions.go
//
// Regions and nodes the TS returns are the caller's own objects (the tests
// compare some by identity), so Go's pointers come back as indices into
// what was passed in, and the adapter hands back the objects at them.
func init() {
	registerPure("renderer/regions.regionKeyOf", func(a []any) (any, error) {
		return view.RegionKeyOf(rvServer(arg(a, 0))), nil
	})
	registerPure("renderer/regions.groupRegions", func(a []any) (any, error) {
		servers := rvServers(arg(a, 0))
		out := []any{}
		for _, region := range view.GroupRegions(servers) {
			nodes := []any{}
			for _, node := range region.Nodes {
				nodes = append(nodes, rvIndexOf(servers, node))
			}
			out = append(out, map[string]any{"key": region.Key, "name": region.Name, "country": region.Country, "nodes": nodes})
		}
		return out, nil
	})
	registerPure("renderer/regions.pickNode", func(a []any) (any, error) {
		region, servers := rvRegion(arg(a, 0))
		return rvIndexOf(servers, view.PickNode(region)), nil
	})
	registerPure("renderer/regions.loadOf", func(a []any) (any, error) {
		return view.LoadOf(rvServer(arg(a, 0))), nil
	})
	registerPure("renderer/regions.regionLoad", func(a []any) (any, error) {
		region, _ := rvRegion(arg(a, 0))
		if load, ok := view.RegionLoad(region); ok {
			return load, nil
		}
		return nil, nil
	})
	registerPure("renderer/regions.findRegion", func(a []any) (any, error) {
		regions := rvRegions(arg(a, 0))
		return rvRegionIndex(regions, view.FindRegion(regions, str(a, 1))), nil
	})
	registerPure("renderer/regions.regionOfServer", func(a []any) (any, error) {
		regions := rvRegions(arg(a, 0))
		return rvRegionIndex(regions, view.RegionOfServer(regions, str(a, 1))), nil
	})
	registerPure("renderer/regions.buildServerRetryOrder", func(a []any) (any, error) {
		return view.BuildServerRetryOrder(rvServers(arg(a, 0)), str(a, 1)), nil
	})
	registerPure("renderer/regions.orderByRecent", func(a []any) (any, error) {
		regions := rvRegions(arg(a, 0))
		out := []any{}
		for _, region := range view.OrderByRecent(regions, rvStrings(arg(a, 1))) {
			out = append(out, rvRegionIndex(regions, region))
		}
		return out, nil
	})
	registerPure("renderer/regions.promoteRecent", func(a []any) (any, error) {
		limit := view.DefaultRecentLimit
		if v := arg(a, 2); v != clientkit.Undefined {
			limit = rvSliceBound(v)
		}
		return view.PromoteRecent(rvStrings(arg(a, 0)), str(a, 1), limit), nil
	})
}

// rvRegion reads a Region object; its nodes point into the returned slice.
func rvRegion(v any) (*view.Region, []view.ServerInfo) {
	m, _ := v.(map[string]any)
	region := &view.Region{}
	region.Key, _ = m["key"].(string)
	region.Name, _ = m["name"].(string)
	region.Country, _ = m["country"].(string)
	servers := rvServers(m["nodes"])
	for i := range servers {
		region.Nodes = append(region.Nodes, &servers[i])
	}
	return region, servers
}

func rvRegions(v any) []*view.Region {
	list, _ := v.([]any)
	out := make([]*view.Region, len(list))
	for i, item := range list {
		out[i], _ = rvRegion(item)
	}
	return out
}

// rvRegionIndex is the index of region in regions, or undefined (the TS
// find() result for no match).
func rvRegionIndex(regions []*view.Region, region *view.Region) any {
	for i, r := range regions {
		if r == region {
			return i
		}
	}
	return clientkit.Undefined
}

// rvSliceBound is ToIntegerOrInfinity for a slice bound given as a JS value
// (null is 0), clamped into an int.
func rvSliceBound(v any) int {
	f, ok := v.(float64)
	switch {
	case v == nil:
		return 0
	case !ok:
		f = math.NaN()
	}
	switch {
	case math.IsNaN(f):
		return 0
	case f >= math.MaxInt32:
		return math.MaxInt32
	case f <= math.MinInt32:
		return math.MinInt32
	}
	return int(math.Trunc(f))
}
