package hub

// Port of src/shared/hubRealityCreds.ts.

import (
	"regexp"
	"slices"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// HubRealityCreds is a node's control-plane REALITY user, which the node pins
// to the hub on 443.
type HubRealityCreds struct {
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	// PublicKey is X25519, base64url without padding.
	PublicKey string `json:"publicKey"`
	ShortID   string `json:"shortId"`
	// ServerName is the cover SNI the node's REALITY inbound answers to.
	ServerName string `json:"serverName"`
}

// defaultHubReality are shipped nodes, so an install that has never reached
// the hub still has this route in. Serves the same purpose as
// defaultHubShadowsocks.
var defaultHubReality = []HubRealityCreds{
	{
		RemoteHost: "95.179.239.1",
		RemotePort: 443,
		UUID:       "cf550715-b9c8-4a58-a610-dc5cc73e36f4",
		PublicKey:  "8rifnTuJS517L1ysYdVaSvCntor5nkC3dn1XGqWMYlg",
		ShortID:    "355adc938875db2a",
		ServerName: "swdist.apple.com",
	},
}

// DefaultHubReality returns a copy of the shipped nodes (TS:
// DEFAULT_HUB_REALITY, a readonly array).
func DefaultHubReality() []HubRealityCreds {
	return slices.Clone(defaultHubReality)
}

// The JavaScript patterns' i flag folds ASCII only; on these hex classes Go's
// (?i) folds the same characters.
var (
	realityUUID      = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	realityPublicKey = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	realityShortID   = regexp.MustCompile(`(?i)^(?:[0-9a-f]{2}){1,8}$`)
)

// parseHubRealityCreds is the isHubRealityCreds type guard, returning the
// candidate as a struct (untrimmed) when it passes. value is a decoded JSON
// object or a HubRealityCreds.
//
// An IP literal only: a name needs DNS before this path can help, and the
// kill switch will only permit an address.
func parseHubRealityCreds(value any) (HubRealityCreds, bool) {
	var c HubRealityCreds
	var serverName any
	switch v := value.(type) {
	case HubRealityCreds:
		c, serverName = v, v.ServerName
	case *HubRealityCreds:
		if v == nil {
			return c, false
		}
		c, serverName = *v, v.ServerName
	case map[string]any:
		host, okHost := v["remoteHost"].(string)
		port, okPort := jsNumber(v["remotePort"])
		uuid, okUUID := v["uuid"].(string)
		publicKey, okKey := v["publicKey"].(string)
		shortID, okShort := v["shortId"].(string)
		if !okHost || !okPort || !okUUID || !okKey || !okShort {
			return c, false
		}
		// Checked here, before the integer conversion below loses a fraction.
		if !clientkit.IsJSInteger(port) || port <= 0 || port > 65535 {
			return c, false
		}
		serverName = field(v, "serverName")
		name, _ := serverName.(string)
		c = HubRealityCreds{RemoteHost: host, RemotePort: int(port), UUID: uuid, PublicKey: publicKey, ShortID: shortID, ServerName: name}
	default:
		return c, false
	}
	_, serverNameOK := NormalizeFrontedEndpoint(serverName)
	ok := clientkit.IsIPv4Literal(clientkit.JSTrim(c.RemoteHost)) &&
		c.RemotePort > 0 && c.RemotePort <= 65535 &&
		realityUUID.MatchString(clientkit.JSTrim(c.UUID)) &&
		realityPublicKey.MatchString(clientkit.JSTrim(c.PublicKey)) &&
		realityShortID.MatchString(clientkit.JSTrim(c.ShortID)) &&
		serverNameOK
	return c, ok
}

// IsHubRealityCreds reports whether value is a complete block that dials an
// IPv4 literal.
func IsHubRealityCreds(value any) bool {
	_, ok := parseHubRealityCreds(value)
	return ok
}

func normalizeHubReality(candidate HubRealityCreds) HubRealityCreds {
	serverName, _ := NormalizeFrontedEndpoint(candidate.ServerName)
	return HubRealityCreds{
		RemoteHost: clientkit.JSTrim(candidate.RemoteHost),
		RemotePort: candidate.RemotePort,
		UUID:       clientkit.JSToLowerCase(clientkit.JSTrim(candidate.UUID)),
		PublicKey:  clientkit.JSTrim(candidate.PublicKey),
		ShortID:    clientkit.JSToLowerCase(clientkit.JSTrim(candidate.ShortID)),
		ServerName: serverName,
	}
}

// SameHubReality compares every field.
func SameHubReality(a, b HubRealityCreds) bool {
	return a == b
}

// RealityCreds is the REALITY CredKind (TS: REALITY_CREDS).
var RealityCreds = CredKind[HubRealityCreds]{
	IsValid:   parseHubRealityCreds,
	Normalize: normalizeHubReality,
	Same:      SameHubReality,
}

// RestoreRealityCreds is RestoreCached for REALITY nodes.
func RestoreRealityCreds(stored any) []HubRealityCreds {
	return RestoreCached(RealityCreds, stored)
}

// SeedRealityCreds is SeedCached for REALITY nodes, falling back to the
// shipped ones.
func SeedRealityCreds(stored any) []HubRealityCreds {
	return SeedCached(RealityCreds, stored, defaultHubReality)
}
