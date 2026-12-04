package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

// src/shared/hubRealityCreds.ts -> daemon/internal/clientkit/hub/reality.go
func init() {
	// REALITY_CREDS can be handed to hubCredList's generic functions.
	hubCredKinds["reality"] = hubCredKind[hub.HubRealityCreds]{hub.RealityCreds}

	registerPure("shared/hubRealityCreds.constants", func([]any) (any, error) {
		return map[string]any{"DEFAULT_HUB_REALITY": hub.DefaultHubReality()}, nil
	})
	registerPure("shared/hubRealityCreds.isHubRealityCreds", func(a []any) (any, error) {
		return hub.IsHubRealityCreds(arg(a, 0)), nil
	})
	registerPure("shared/hubRealityCreds.normalize", func(a []any) (any, error) {
		var c hub.HubRealityCreds
		if err := decodeInto(a, 0, &c); err != nil {
			return nil, err
		}
		return hub.RealityCreds.Normalize(c), nil
	})
	registerPure("shared/hubRealityCreds.sameHubReality", func(a []any) (any, error) {
		var x, y hub.HubRealityCreds
		if err := decodeInto(a, 0, &x); err != nil {
			return nil, err
		}
		if err := decodeInto(a, 1, &y); err != nil {
			return nil, err
		}
		return hub.SameHubReality(x, y), nil
	})
	registerPure("shared/hubRealityCreds.restoreRealityCreds", func(a []any) (any, error) {
		return hub.RestoreRealityCreds(arg(a, 0)), nil
	})
	registerPure("shared/hubRealityCreds.seedRealityCreds", func(a []any) (any, error) {
		return hub.SeedRealityCreds(arg(a, 0)), nil
	})
}
