package hub

// Port of src/shared/cachedSubscription.ts.
//
// Validation for the subscription cached to settings.json, kept out of
// pangeaApiClient so the rules are testable without electron. The
// subscription stays the decoded JSON object it was stored as, so a field
// this code does not check reaches the caller unchanged, as in the TS (which
// spreads it into what the UI sees).

import (
	"math"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

var subscriptionStatuses = map[string]bool{
	"trialing":   true,
	"active":     true,
	"past_due":   true,
	"canceled":   true,
	"unpaid":     true,
	"incomplete": true,
	"none":       true,
}

// CachedSubscription is the blob cached to settings.json.
type CachedSubscription struct {
	// Subscription is a SubscriptionInfo object: status, renews, expiresAt
	// and an optional entitled.
	Subscription map[string]any `json:"subscription"`
	// CachedAt is the epoch ms the hub last answered. Used to age the cache out.
	CachedAt float64 `json:"cachedAt"`
}

// nowMs is Date.now(); a variable so tests can pin it.
var nowMs = func() float64 { return float64(time.Now().UnixMilli()) }

// IsSubscriptionInfo reports whether value is a well-formed SubscriptionInfo.
func IsSubscriptionInfo(value any) bool {
	s, ok := value.(map[string]any)
	if !ok || s == nil {
		return false
	}
	status, isString := s["status"].(string)
	if !isString || !subscriptionStatuses[status] {
		return false
	}
	if _, isBool := s["renews"].(bool); !isBool {
		return false
	}
	// expiresAt must be present: undefined fails `!== null && typeof !== "string"`.
	if expiresAt := field(s, "expiresAt"); expiresAt != nil {
		if _, isString := expiresAt.(string); !isString {
			return false
		}
	}
	if entitled := field(s, "entitled"); entitled != clientkit.Undefined {
		if _, isBool := entitled.(bool); !isBool {
			return false
		}
	}
	return true
}

// RestoreCachedSubscription returns the stored blob, or ok false (TS: null)
// when it is missing, malformed or from the future (a clock that jumped would
// otherwise pin a stale answer indefinitely).
func RestoreCachedSubscription(stored any) (CachedSubscription, bool) {
	blob, ok := stored.(map[string]any)
	if !ok || blob == nil {
		return CachedSubscription{}, false
	}
	cachedAt, isNumber := jsNumber(blob["cachedAt"])
	if !isNumber || math.IsNaN(cachedAt) || math.IsInf(cachedAt, 0) {
		return CachedSubscription{}, false
	}
	if cachedAt > nowMs()+86_400_000 {
		return CachedSubscription{}, false
	}
	if !IsSubscriptionInfo(blob["subscription"]) {
		return CachedSubscription{}, false
	}
	return CachedSubscription{Subscription: blob["subscription"].(map[string]any), CachedAt: cachedAt}, true
}

const (
	maxOfflineGraceMs = 14 * 24 * 60 * 60 * 1000
	renewalGraceMs    = 3 * 24 * 60 * 60 * 1000
)

var entitledStatuses = map[string]bool{"trialing": true, "active": true}

// CachedEntitlement is bounded benefit of the doubt: a renewing sub survives
// a missed renewal by renewalGraceMs, and anything past maxOfflineGraceMs
// loses entitlement outright.
//
// It reads the fields as SubscriptionInfo types them. Outside those types the
// TS would coerce (Date.parse(String(expiresAt)) for a non-string expiresAt,
// or return a non-boolean entitled as is); here a non-string expiresAt counts
// as no expiry and a non-boolean entitled by its truthiness.
func CachedEntitlement(cached CachedSubscription, nowMs float64) bool {
	subscription, cachedAt := cached.Subscription, cached.CachedAt
	if nowMs-cachedAt > maxOfflineGraceMs {
		return false
	}
	entitled := field(subscription, "entitled")
	if entitled == false {
		return false
	}
	if expiresAt, isString := subscription["expiresAt"].(string); isString && expiresAt != "" {
		expiry := clientkit.JSDateParse(expiresAt)
		if !math.IsNaN(expiry) && !math.IsInf(expiry, 0) && expiry <= nowMs {
			graceDeadline := expiry
			if clientkit.JSTruthy(field(subscription, "renews")) {
				graceDeadline = expiry + renewalGraceMs
			}
			if nowMs > graceDeadline {
				return false
			}
		}
	}
	if entitled != clientkit.Undefined {
		return clientkit.JSTruthy(entitled)
	}
	status, _ := subscription["status"].(string)
	return entitledStatuses[status]
}
