package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

// src/shared/hubShadowsocksCreds.ts -> daemon/internal/clientkit/hub/shadowsocks.go
//
// firstWorkingCreds is firstWorking (hubCredList's callback run), as in the TS.
func init() {
	registerPure("shared/hubShadowsocksCreds.constants", func([]any) (any, error) {
		return map[string]any{"DEFAULT_HUB_SHADOWSOCKS": hub.DefaultHubShadowsocks()}, nil
	})
	registerPure("shared/hubShadowsocksCreds.isHubShadowsocksCreds", func(a []any) (any, error) {
		return hub.IsHubShadowsocksCreds(arg(a, 0)), nil
	})
	registerPure("shared/hubShadowsocksCreds.sameHubShadowsocks", func(a []any) (any, error) {
		var x, y hub.HubShadowsocksCreds
		if err := decodeInto(a, 0, &x); err != nil {
			return nil, err
		}
		if err := decodeInto(a, 1, &y); err != nil {
			return nil, err
		}
		return hub.SameHubShadowsocks(x, y), nil
	})
	registerPure("shared/hubShadowsocksCreds.mergeAdvertisedCreds", func(a []any) (any, error) {
		var current []hub.HubShadowsocksCreds
		if err := decodeInto(a, 0, &current); err != nil {
			return nil, err
		}
		advertised, _ := arg(a, 1).([]any)
		return hubNullableList(hub.MergeAdvertisedCreds(current, advertised)), nil
	})
	registerPure("shared/hubShadowsocksCreds.promoteCreds", func(a []any) (any, error) {
		var list []hub.HubShadowsocksCreds
		if err := decodeInto(a, 0, &list); err != nil {
			return nil, err
		}
		index, err := hubIntArg(a, 1)
		if err != nil {
			return nil, err
		}
		return hubNullableList(hub.PromoteCreds(list, index)), nil
	})
	registerPure("shared/hubShadowsocksCreds.restoreCachedCreds", func(a []any) (any, error) {
		return hub.RestoreCachedCreds(arg(a, 0)), nil
	})
	registerPure("shared/hubShadowsocksCreds.seedCachedCreds", func(a []any) (any, error) {
		return hub.SeedCachedCreds(arg(a, 0)), nil
	})
}
