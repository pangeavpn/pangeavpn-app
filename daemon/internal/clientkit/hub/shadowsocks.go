package hub

// Port of src/shared/hubShadowsocksCreds.ts.

import (
	"context"
	"slices"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// HubShadowsocksCreds are control-plane Shadowsocks credentials, out of
// pangeaApiClient so the cache rules are testable without electron.
type HubShadowsocksCreds struct {
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Method     string `json:"method"`
	Password   string `json:"password"`
}

// defaultHubShadowsocks are the shipped control-plane nodes, so an install
// that has never reached the hub still has this route in. Each listener
// relays only to the hub on 443.
var defaultHubShadowsocks = []HubShadowsocksCreds{
	{
		RemoteHost: "192.248.175.17",
		RemotePort: 8489,
		Method:     "2022-blake3-aes-128-gcm",
		Password:   "tUnJ/XLnK31LxBHhimZP5g==",
	},
	{
		RemoteHost: "64.176.205.92",
		RemotePort: 8489,
		Method:     "2022-blake3-aes-128-gcm",
		Password:   "RsMy+zj1BTQVj+jTa8ZPfA==",
	},
	{
		RemoteHost: "136.244.108.254",
		RemotePort: 8489,
		Method:     "2022-blake3-aes-128-gcm",
		Password:   "MIASyWggp3VO21RKPCB5cA==",
	},
	{
		RemoteHost: "136.244.66.46",
		RemotePort: 8489,
		Method:     "2022-blake3-aes-128-gcm",
		Password:   "YySUjWAvg9bDSTEYA0WdEw==",
	},
	{
		RemoteHost: "208.76.222.40",
		RemotePort: 8489,
		Method:     "2022-blake3-aes-128-gcm",
		Password:   "NulRaTBF6QqLx1dRaM1F3w==",
	},
}

// DefaultHubShadowsocks returns a copy of the shipped nodes (TS:
// DEFAULT_HUB_SHADOWSOCKS, a readonly array).
func DefaultHubShadowsocks() []HubShadowsocksCreds {
	return slices.Clone(defaultHubShadowsocks)
}

// supportedShadowsocksMethods are sing-shadowsocks2's shadowaead and
// shadowaead_2022 families; the legacy shadowstream ciphers are
// unauthenticated, so the daemon rejects them too.
var supportedShadowsocksMethods = map[string]bool{
	"aes-128-gcm":                   true,
	"aes-192-gcm":                   true,
	"aes-256-gcm":                   true,
	"chacha20-ietf-poly1305":        true,
	"xchacha20-ietf-poly1305":       true,
	"2022-blake3-aes-128-gcm":       true,
	"2022-blake3-aes-256-gcm":       true,
	"2022-blake3-chacha20-poly1305": true,
}

// parseHubShadowsocksCreds is the isHubShadowsocksCreds type guard, returning
// the candidate as a struct (untrimmed) when it passes. value is a decoded
// JSON object or a HubShadowsocksCreds.
func parseHubShadowsocksCreds(value any) (HubShadowsocksCreds, bool) {
	var c HubShadowsocksCreds
	switch v := value.(type) {
	case HubShadowsocksCreds:
		c = v
	case *HubShadowsocksCreds:
		if v == nil {
			return c, false
		}
		c = *v
	case map[string]any:
		host, okHost := v["remoteHost"].(string)
		port, okPort := jsNumber(v["remotePort"])
		method, okMethod := v["method"].(string)
		password, okPassword := v["password"].(string)
		if !okHost || !okPort || !okMethod || !okPassword {
			return c, false
		}
		// Checked here, before the integer conversion below loses a fraction.
		if !clientkit.IsJSInteger(port) || port <= 0 || port > 65535 {
			return c, false
		}
		c = HubShadowsocksCreds{RemoteHost: host, RemotePort: int(port), Method: method, Password: password}
	default:
		return c, false
	}
	ok := clientkit.JSTrim(c.RemoteHost) != "" &&
		c.RemotePort > 0 && c.RemotePort <= 65535 &&
		supportedShadowsocksMethods[clientkit.JSTrim(c.Method)] &&
		clientkit.JSTrim(c.Password) != ""
	return c, ok
}

// IsHubShadowsocksCreds reports whether value is a complete block with a
// supported cipher.
func IsHubShadowsocksCreds(value any) bool {
	_, ok := parseHubShadowsocksCreds(value)
	return ok
}

// normalizeHubShadowsocksCreds trims the strings a validated candidate
// carries, so padding or a stray newline from the hub never lands in the
// cache or reaches proxy.start().
func normalizeHubShadowsocksCreds(candidate HubShadowsocksCreds) HubShadowsocksCreds {
	return HubShadowsocksCreds{
		RemoteHost: clientkit.JSTrim(candidate.RemoteHost),
		RemotePort: candidate.RemotePort,
		Method:     clientkit.JSTrim(candidate.Method),
		Password:   clientkit.JSTrim(candidate.Password),
	}
}

// SameHubShadowsocks compares every field.
func SameHubShadowsocks(a, b HubShadowsocksCreds) bool {
	return a == b
}

var shadowsocksCreds = CredKind[HubShadowsocksCreds]{
	IsValid:   parseHubShadowsocksCreds,
	Normalize: normalizeHubShadowsocksCreds,
	Same:      SameHubShadowsocks,
}

// MergeAdvertisedCreds is MergeAdvertised for Shadowsocks nodes.
func MergeAdvertisedCreds(current []HubShadowsocksCreds, advertised []any) ([]HubShadowsocksCreds, bool) {
	return MergeAdvertised(shadowsocksCreds, current, advertised)
}

// PromoteCreds is PromoteEntry for Shadowsocks nodes.
func PromoteCreds(list []HubShadowsocksCreds, index int) ([]HubShadowsocksCreds, bool) {
	return PromoteEntry(list, index)
}

// FirstWorkingCreds is FirstWorking for Shadowsocks nodes.
func FirstWorkingCreds[T any](ctx context.Context, list []HubShadowsocksCreds, attempt Attempt[HubShadowsocksCreds, T], onError func(err error, index int)) (Win[T], bool) {
	return FirstWorking(ctx, list, attempt, onError)
}

// RestoreCachedCreds is RestoreCached for Shadowsocks nodes.
func RestoreCachedCreds(stored any) []HubShadowsocksCreds {
	return RestoreCached(shadowsocksCreds, stored)
}

// SeedCachedCreds is SeedCached for Shadowsocks nodes, falling back to the
// shipped ones.
func SeedCachedCreds(stored any) []HubShadowsocksCreds {
	return SeedCached(shadowsocksCreds, stored, defaultHubShadowsocks)
}
