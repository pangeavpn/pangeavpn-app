package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// src/main/windowAnchor.ts -> daemon/internal/clientkit/view/window_anchor.go
func init() {
	registerPure("main/windowAnchor.hasTrayBounds", func(a []any) (any, error) {
		if v := arg(a, 0); v == nil || v == clientkit.Undefined {
			return view.HasTrayBounds(nil), nil
		}
		var rect view.AnchorRect
		if err := decodeInto(a, 0, &rect); err != nil {
			return nil, err
		}
		return view.HasTrayBounds(&rect), nil
	})
	// The TS returns one of the caller's display objects (the test compares
	// by identity), so Go's pointer comes back as where it points.
	registerPure("main/windowAnchor.pickDisplay", func(a []any) (any, error) {
		var input view.AnchorInput
		if err := decodeInto(a, 0, &input); err != nil {
			return nil, err
		}
		picked := view.PickDisplay(&input)
		if picked == &input.Primary {
			return map[string]any{"primary": true}, nil
		}
		return map[string]any{"display": rvIndexOf(input.Displays, picked)}, nil
	})
	registerPure("main/windowAnchor.panelEdge", func(a []any) (any, error) {
		var display view.AnchorDisplay
		if err := decodeInto(a, 0, &display); err != nil {
			return nil, err
		}
		return view.PanelEdge(display, str(a, 1)), nil
	})
	registerPure("main/windowAnchor.anchorPosition", func(a []any) (any, error) {
		var input view.AnchorInput
		if err := decodeInto(a, 0, &input); err != nil {
			return nil, err
		}
		return view.AnchorPosition(input), nil
	})
	registerPure("main/windowAnchor.samePoint", func(a []any) (any, error) {
		var p, q view.AnchorPoint
		if err := decodeInto(a, 0, &p); err != nil {
			return nil, err
		}
		if err := decodeInto(a, 1, &q); err != nil {
			return nil, err
		}
		tolerance := float64(view.DefaultSamePointTolerance)
		switch v := arg(a, 2); {
		case v == clientkit.Undefined:
		case v == nil:
			tolerance = 0 // a null tolerance compares as 0
		default:
			tolerance = rvNumber(v)
		}
		return view.SamePoint(p, q, tolerance), nil
	})
	registerPure("main/windowAnchor.requestedOzonePlatform", func(a []any) (any, error) {
		if platform, ok := view.RequestedOzonePlatform(rvEnv(arg(a, 0)), rvStrings(arg(a, 1))); ok {
			return platform, nil
		}
		return nil, nil
	})
	registerPure("main/windowAnchor.canAnchorWindow", func(a []any) (any, error) {
		return view.CanAnchorWindow(rvEnv(arg(a, 0)), str(a, 1), rvStrings(arg(a, 2))), nil
	})
}

// rvEnv reads a NodeJS.ProcessEnv: only the variables set to a string.
func rvEnv(v any) map[string]string {
	m, _ := v.(map[string]any)
	env := map[string]string{}
	for k, value := range m {
		if s, ok := value.(string); ok {
			env[k] = s
		}
	}
	return env
}
