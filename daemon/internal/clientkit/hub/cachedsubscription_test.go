package hub

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

func subscription(overrides map[string]any) map[string]any {
	s := map[string]any{"status": "active", "entitled": true, "renews": true, "expiresAt": "2027-01-01T00:00:00.000Z"}
	for k, v := range overrides {
		s[k] = v
	}
	return s
}

func TestIsSubscriptionInfo(t *testing.T) {
	if !IsSubscriptionInfo(subscription(map[string]any{"entitled": clientkit.Undefined, "expiresAt": nil})) {
		t.Fatal("undefined entitled and null expiresAt must pass")
	}
	missing := subscription(nil)
	delete(missing, "expiresAt")
	for name, bad := range map[string]any{
		"missing expiresAt": missing,
		"undefined expiry":  subscription(map[string]any{"expiresAt": clientkit.Undefined}),
		"null entitled":     subscription(map[string]any{"entitled": nil}),
		"unknown status":    subscription(map[string]any{"status": "lapsed"}),
	} {
		if IsSubscriptionInfo(bad) {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestRestoreCachedSubscription(t *testing.T) {
	defer func(saved func() float64) { nowMs = saved }(nowMs)
	nowMs = func() float64 { return 1_000_000_000_000 }
	sub := subscription(map[string]any{"extra": "kept"})
	got, ok := RestoreCachedSubscription(map[string]any{"subscription": sub, "cachedAt": 1_000_000_000_000 + 86_400_000.0})
	if !ok || got.Subscription["extra"] != "kept" {
		t.Fatalf("restore = %+v, %v", got, ok)
	}
	if _, ok := RestoreCachedSubscription(map[string]any{"subscription": sub, "cachedAt": 1_000_000_000_000 + 86_400_001.0}); ok {
		t.Fatal("a blob from more than a day ahead must be rejected")
	}
}

func TestCachedEntitlement(t *testing.T) {
	expiry := clientkit.JSDateParse("2026-06-01T00:00:00.000Z")
	renewing := CachedSubscription{Subscription: subscription(map[string]any{"expiresAt": "2026-06-01T00:00:00.000Z"}), CachedAt: expiry}
	if !CachedEntitlement(renewing, expiry+renewalGraceMs) {
		t.Fatal("the last moment of the renewal grace still counts")
	}
	if CachedEntitlement(renewing, expiry+renewalGraceMs+1) {
		t.Fatal("past the renewal grace is not entitled")
	}
	legacy := CachedSubscription{Subscription: map[string]any{"status": "trialing", "renews": false, "expiresAt": nil}, CachedAt: expiry}
	if !CachedEntitlement(legacy, expiry) {
		t.Fatal("an old hub's trialing status is trusted")
	}
}
