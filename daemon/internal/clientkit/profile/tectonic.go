package profile

// Port of src/shared/tectonicProfile.ts.

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// TectonicHubBlock is the hub's Tectonic block from /api/register, in
// Tectonic's own snake_case JSON; byte fields are base64. Per-device and
// expiring, so never cached. Absent optional fields are their zero value.
type TectonicHubBlock struct {
	Node        string       `json:"node"`
	Nodes       []string     `json:"nodes,omitempty"`
	CoverDomain string       `json:"cover_domain,omitempty"`
	KeyID       string       `json:"key_id"`
	DeviceKey   string       `json:"device_key"`
	Pins        []string     `json:"pins,omitempty"`
	OwnPins     []string     `json:"own_pins,omitempty"`
	BorrowedSNI []string     `json:"borrowed_sni,omitempty"`
	CDN         *TectonicCDN `json:"cdn,omitempty"`
	// Shaping is passed through untouched, and only when it is a non-empty
	// array; anything else the hub sends there is dropped.
	Shaping any `json:"shaping,omitempty"`
}

// TectonicCDN is the CDN lane of a Tectonic block.
type TectonicCDN struct {
	Host string `json:"host"`
	Path string `json:"path"`
	Edge string `json:"edge,omitempty"`
	// ECH is the ECHConfigList the CDN publishes for Host, base64.
	ECH string `json:"ech,omitempty"`
}

// TectonicProfileBlock is what the daemon gets; the omitempty fields are
// absent, not zero, when unset.
type TectonicProfileBlock struct {
	LocalPort int    `json:"localPort"`
	Node      string `json:"node"`
	// Nodes are more addresses of the same node; lanes spread one per address.
	Nodes       []string     `json:"nodes,omitempty"`
	CoverDomain string       `json:"coverDomain,omitempty"`
	KeyID       string       `json:"keyId"`
	DeviceKey   string       `json:"deviceKey"`
	Pins        []string     `json:"pins,omitempty"`
	OwnPins     []string     `json:"ownPins,omitempty"`
	BorrowedSNI []string     `json:"borrowedSni,omitempty"`
	CDN         *TectonicCDN `json:"cdn,omitempty"`
	Shaping     []any        `json:"shaping,omitempty"`
	SNIMode     string       `json:"sniMode,omitempty"`
	SNI         string       `json:"sni,omitempty"`
}

const tectonicDefaultPort = 443

// NodeAddress is a split node. Port is 0 when none was given (TS: undefined).
type NodeAddress struct {
	Host string `json:"host"`
	Port int    `json:"port,omitempty"`
}

var (
	tectonicBracketed = regexp.MustCompile(`^\[([^\]]+)\](?::(\d+))?$`)
	tectonicDigits    = regexp.MustCompile(`^\d+$`)
)

// SplitNode splits "host", "host:port", "[v6]" or "[v6]:port"; a bare v6 has no port.
func SplitNode(node string) NodeAddress {
	if bracketed := tectonicBracketed.FindStringSubmatch(node); bracketed != nil {
		return NodeAddress{Host: bracketed[1], Port: tectonicParsePort(bracketed[2])}
	}
	if clientkit.IsIPv6Literal(node) {
		return NodeAddress{Host: node}
	}
	colon := strings.LastIndex(node, ":")
	if colon < 0 {
		return NodeAddress{Host: node}
	}
	return NodeAddress{Host: node[:colon], Port: tectonicParsePort(node[colon+1:])}
}

// tectonicParsePort is 0 (TS: undefined) for anything but 1..65535.
func tectonicParsePort(raw string) int {
	if raw == "" || !tectonicDigits.MatchString(raw) {
		return 0
	}
	port := clientkit.JSNumber(raw)
	if port >= 1 && port <= 65535 {
		return int(port)
	}
	return 0
}

func tectonicJoinHostPort(host string, port int) string {
	if clientkit.IsIPv6Literal(host) {
		return "[" + host + "]:" + strconv.Itoa(port)
	}
	return host + ":" + strconv.Itoa(port)
}

// BuildTectonicProfile builds the daemon block, nil (TS: undefined) without
// a credential or an address to dial. nodeIP is the node address the hub
// already named (cloak.remoteHost).
func BuildTectonicProfile(tectonic TectonicHubBlock, nodeIP string) *TectonicProfileBlock {
	keyID := clientkit.JSTrim(tectonic.KeyID)
	deviceKey := clientkit.JSTrim(tectonic.DeviceKey)
	if keyID == "" || deviceKey == "" {
		return nil
	}
	// Dial an IP, never a domain: the daemon refuses a hostname, which would
	// otherwise resolve outside the tunnel.
	hub := SplitNode(clientkit.JSTrim(tectonic.Node))
	fallback := clientkit.JSTrim(nodeIP)
	host := ""
	if clientkit.IsIPLiteral(hub.Host) {
		host = hub.Host
	} else if clientkit.IsIPLiteral(fallback) {
		host = fallback
	}
	if host == "" {
		return nil
	}
	var cdnHost, cdnEdge, cdnPath, cdnECH string
	if tectonic.CDN != nil {
		cdnHost = clientkit.JSTrim(tectonic.CDN.Host)
		cdnEdge = clientkit.JSTrim(tectonic.CDN.Edge)
		cdnPath = tectonic.CDN.Path
		cdnECH = clientkit.JSTrim(tectonic.CDN.ECH)
	}
	coverDomain := clientkit.JSTrim(tectonic.CoverDomain)
	// More addresses of the same node, if it has them. Lanes spread one per
	// address, which is what a browser shows per address. IP literals only, as
	// the primary address is, and never the primary address again.
	port := hub.Port
	if port == 0 {
		port = tectonicDefaultPort
	}
	primary := tectonicJoinHostPort(host, port)
	var unique []string
	seen := map[string]bool{}
	for _, raw := range tectonic.Nodes {
		a := SplitNode(clientkit.JSTrim(raw))
		if !clientkit.IsIPLiteral(a.Host) {
			continue
		}
		addressPort := a.Port
		if addressPort == 0 {
			addressPort = port
		}
		address := tectonicJoinHostPort(a.Host, addressPort)
		if !seen[address] {
			seen[address] = true
			unique = append(unique, address)
		}
	}
	var extra []string
	for _, a := range unique {
		if a != primary {
			extra = append(extra, a)
		}
	}

	block := &TectonicProfileBlock{
		LocalPort:   0,
		Node:        primary,
		Nodes:       extra,
		CoverDomain: coverDomain,
		KeyID:       keyID,
		DeviceKey:   deviceKey,
	}
	if len(tectonic.Pins) > 0 {
		block.Pins = tectonic.Pins
	}
	// Own mode then takes only the node's own key, so an interceptor whose
	// CA the device trusts never sees a login. They pin the cover domain's
	// certificate, so they go only with one, as the hub sends them.
	if coverDomain != "" && len(tectonic.OwnPins) > 0 {
		block.OwnPins = tectonic.OwnPins
	}
	if len(tectonic.BorrowedSNI) > 0 {
		block.BorrowedSNI = tectonic.BorrowedSNI
	}
	if cdnHost != "" {
		block.CDN = &TectonicCDN{Host: cdnHost, Path: cdnPath, Edge: cdnEdge, ECH: cdnECH}
	}
	// Left to the daemon as it came; sniMode/sni stay unset so Tectonic picks.
	if shaping, isArray := tectonic.Shaping.([]any); isArray && len(shaping) > 0 {
		block.Shaping = shaping
	}
	return block
}

// TectonicNodeHost is the node's host without its port or brackets; not ok
// (TS: undefined) without a block.
func TectonicNodeHost(block *TectonicProfileBlock) (string, bool) {
	if block == nil {
		return "", false
	}
	return SplitNode(block.Node).Host, true
}

// TectonicNodeHosts is every address the node's lanes may use, hosts only.
// All of them need permitting through the killswitch, or the lanes that
// take the addresses left out would be blocked.
func TectonicNodeHosts(block *TectonicProfileBlock) []string {
	if block == nil {
		return []string{}
	}
	hosts := []string{}
	for _, a := range append([]string{block.Node}, block.Nodes...) {
		hosts = append(hosts, SplitNode(a).Host)
	}
	return hosts
}
