package profile

// Port of src/shared/wireguardEndpoint.ts.

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// NodeWireGuardEndpoint is the node's own WireGuard listener for the direct
// method. IP literals only: the host is subtracted from AllowedIPs by
// address, and a lookup leaks the node and dies under lockdown.
type NodeWireGuardEndpoint struct {
	// Endpoint is `host:port`, ready for a WireGuard config's Endpoint line.
	Endpoint string `json:"endpoint"`
	// Host is the address on its own, for the AllowedIPs and kill-switch exclusions.
	Host string `json:"host"`
}

var (
	wgIPv4Literal = regexp.MustCompile(`^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$`)
	wgPort        = regexp.MustCompile(`^\d{1,5}$`)
)

// wgParseIPv4Literal returns the normalized dotted form so an ambiguous
// literal (leading zero) never flows through verbatim — Go's net.ParseIP
// would reject it outright.
func wgParseIPv4Literal(host string) (string, bool) {
	match := wgIPv4Literal.FindStringSubmatch(host)
	if match == nil {
		return "", false
	}
	octets := match[1:5]
	for _, octet := range octets {
		if octet == "0" {
			continue
		}
		if strings.HasPrefix(octet, "0") || clientkit.JSNumber(octet) > 255 {
			return "", false
		}
	}
	normalized := make([]string, len(octets))
	for i, octet := range octets {
		normalized[i] = clientkit.JSNumberToString(clientkit.JSNumber(octet))
	}
	return strings.Join(normalized, "."), true
}

// ParseNodeWireGuardEndpoint is not ok (direct method unavailable) for
// anything but a valid host:port literal, which beats shipping an endpoint
// that cannot work.
func ParseNodeWireGuardEndpoint(value any) (NodeWireGuardEndpoint, bool) {
	text, isString := value.(string)
	if !isString {
		return NodeWireGuardEndpoint{}, false
	}
	endpoint := clientkit.JSTrim(text)
	separator := strings.LastIndex(endpoint, ":")
	if separator <= 0 {
		return NodeWireGuardEndpoint{}, false
	}

	host, hostOK := wgParseIPv4Literal(endpoint[:separator])
	portText := endpoint[separator+1:]
	if !hostOK || !wgPort.MatchString(portText) {
		return NodeWireGuardEndpoint{}, false
	}
	port := clientkit.JSNumber(portText)
	if port <= 0 || port > 65535 {
		return NodeWireGuardEndpoint{}, false
	}

	return NodeWireGuardEndpoint{Endpoint: host + ":" + strconv.Itoa(int(port)), Host: host}, true
}

// WireGuardHop is the multihop part of a registration. WireguardPort is a
// JS number: 0 (or NaN) stands for absent, as `hop.wireguardPort ?` treats it.
type WireGuardHop struct {
	WireguardPort float64 `json:"wireguardPort"`
}

// DirectWireGuardEndpoint is the direct-WireGuard endpoint: single-hop (hop
// nil), the node's own listener; multihop, the ENTRY's public relay port
// (never the exit, which the client never dials).
func DirectWireGuardEndpoint(serverEndpoint any, hop *WireGuardHop, entryHost string) (NodeWireGuardEndpoint, bool) {
	if hop != nil {
		if hop.WireguardPort != 0 && !math.IsNaN(hop.WireguardPort) {
			return ParseNodeWireGuardEndpoint(entryHost + ":" + clientkit.JSNumberToString(hop.WireguardPort))
		}
		return NodeWireGuardEndpoint{}, false
	}
	return ParseNodeWireGuardEndpoint(serverEndpoint)
}
