package main

import (
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// src/shared/cachedSubscription.ts -> daemon/internal/clientkit/hub/cachedsubscription.go
func init() {
	registerPure("shared/cachedSubscription.isSubscriptionInfo", func(a []any) (any, error) {
		return hub.IsSubscriptionInfo(arg(a, 0)), nil
	})
	registerPure("shared/cachedSubscription.restoreCachedSubscription", func(a []any) (any, error) {
		cached, ok := hub.RestoreCachedSubscription(arg(a, 0))
		if !ok {
			return nil, nil
		}
		return map[string]any{"subscription": cached.Subscription, "cachedAt": cached.CachedAt}, nil
	})
	registerPure("shared/cachedSubscription.cachedEntitlement", func(a []any) (any, error) {
		// The TS takes a CachedSubscription; read it field by field so the
		// subscription keeps every key (an explicit undefined included).
		blob, _ := arg(a, 0).(map[string]any)
		subscription, _ := blob["subscription"].(map[string]any)
		cachedAt, ok := blob["cachedAt"].(float64)
		if !ok {
			cachedAt = math.NaN()
		}
		nowMs, _ := arg(a, 1).(float64)
		return hub.CachedEntitlement(hub.CachedSubscription{Subscription: subscription, CachedAt: cachedAt}, nowMs), nil
	})
}
