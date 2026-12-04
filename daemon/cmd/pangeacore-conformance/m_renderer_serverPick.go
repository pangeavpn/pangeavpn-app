package main

import (
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// src/renderer/serverPick.ts -> daemon/internal/clientkit/view/server_pick.go
func init() {
	registerPure("renderer/serverPick.constants", func([]any) (any, error) {
		return map[string]any{"PREFERRED_MAX_LOAD": view.PreferredMaxLoad}, nil
	})
	// random is a JavaScript callback: a[1] holds the rolls the adapter has
	// taken so far. Go asks for one ({need}) the first time it calls random
	// with none left, and the adapter calls the real random and runs it again.
	// The server comes back as its index in the list ({done}), so the adapter
	// returns the very object the test passed in.
	registerPure("renderer/serverPick.pickRandomServer", func(a []any) (result any, err error) {
		servers := rvServers(arg(a, 0))
		rolls, _ := arg(a, 1).([]any)
		type needRoll struct{}
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(needRoll); !ok {
					panic(r)
				}
				result, err = map[string]any{"need": "random"}, nil
			}
		}()
		next := 0
		picked := view.PickRandomServer(servers, func() float64 {
			if next >= len(rolls) {
				panic(needRoll{})
			}
			roll := rvNumber(rolls[next])
			next++
			return roll
		})
		return map[string]any{"done": rvIndexOf(servers, picked)}, nil
	})
	registerPure("renderer/serverPick.resolveSelection", func(a []any) (any, error) {
		return view.ResolveSelection(rvServers(arg(a, 0)), str(a, 1), str(a, 2)), nil
	})
}

// rvServer reads a ServerInfo-shaped JS object the way the renderer does:
// a load counts only when typeof load === "number", and multihop only when
// it is exactly true.
func rvServer(v any) view.ServerInfo {
	m, _ := v.(map[string]any)
	s := view.ServerInfo{Multihop: m["multihop"] == true}
	s.ID, _ = m["id"].(string)
	s.Name, _ = m["name"].(string)
	s.Region, _ = m["region"].(string)
	s.Country, _ = m["country"].(string)
	if load, ok := m["load"].(float64); ok {
		s.Load = &load
	}
	return s
}

func rvServers(v any) []view.ServerInfo {
	list, _ := v.([]any)
	out := make([]view.ServerInfo, len(list))
	for i, item := range list {
		out[i] = rvServer(item)
	}
	return out
}

// rvIndexOf is the index of the element p points at, or nil (JS null) when
// p is nil or points elsewhere.
func rvIndexOf[T any](list []T, p *T) any {
	for i := range list {
		if &list[i] == p {
			return i
		}
	}
	return nil
}

// rvNumber is a JS number argument; anything else is NaN.
func rvNumber(v any) float64 {
	if f, ok := v.(float64); ok {
		return f
	}
	return math.NaN()
}
