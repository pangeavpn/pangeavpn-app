package clientkit

// Port of src/shared/dns.ts.

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Ranges a resolver behind the tunnel can never sit in: unspecified, LAN,
// CGNAT, link-local, multicast and broadcast. Loopback stays: a local proxy works.
var unroutableDNS = []struct {
	prefix [4]uint32
	bits   uint
}{
	{[4]uint32{0, 0, 0, 0}, 8},
	{[4]uint32{10, 0, 0, 0}, 8},
	{[4]uint32{100, 64, 0, 0}, 10},
	{[4]uint32{169, 254, 0, 0}, 16},
	{[4]uint32{172, 16, 0, 0}, 12},
	{[4]uint32{192, 168, 0, 0}, 16},
	{[4]uint32{224, 0, 0, 0}, 3},
}

var dnsOctetPattern = regexp.MustCompile(`^\d{1,3}$`)

func ipv4ToUint(o [4]uint32) uint32 { return o[0]<<24 | o[1]<<16 | o[2]<<8 | o[3] }

func isUnroutableDNS(octets [4]uint32) bool {
	ip := ipv4ToUint(octets)
	for _, r := range unroutableDNS {
		mask := uint32(0xffffffff) << (32 - r.bits)
		if ip&mask == ipv4ToUint(r.prefix) {
			return true
		}
	}
	return false
}

// NormalizeCustomDNS validates a custom DNS setting. Empty means "use the VPN
// server default"; ok false means invalid input (TS: null). The WireGuard
// daemon currently supports IPv4 DNS servers only.
func NormalizeCustomDNS(value any) (servers []string, ok bool) {
	var values []any
	switch v := value.(type) {
	case string:
		trimmed := JSTrim(v)
		if trimmed == "" {
			return []string{}, true
		}
		for _, part := range JSSplitRun(trimmed, ",") {
			values = append(values, part)
		}
	case []any:
		values = v
	case []string:
		for _, s := range v {
			values = append(values, s)
		}
	default:
		return nil, false
	}

	normalized := []string{}
	for _, valuePart := range values {
		s, isString := valuePart.(string)
		if !isString {
			return nil, false
		}
		parts := strings.Split(JSTrim(s), ".")
		if len(parts) != 4 {
			return nil, false
		}
		var octets [4]uint32
		for i, part := range parts {
			if !dnsOctetPattern.MatchString(part) {
				return nil, false
			}
			n, _ := strconv.Atoi(part)
			if n > 255 {
				return nil, false
			}
			octets[i] = uint32(n)
		}
		if isUnroutableDNS(octets) {
			return nil, false
		}
		address := strconv.Itoa(int(octets[0])) + "." + strconv.Itoa(int(octets[1])) + "." +
			strconv.Itoa(int(octets[2])) + "." + strconv.Itoa(int(octets[3]))
		if !slices.Contains(normalized, address) {
			normalized = append(normalized, address)
		}
	}
	return normalized, true
}

// WireGuardDNS is the DNS written to both the WireGuard config text and the profile.
type WireGuardDNS struct {
	Servers     []string `json:"servers"`
	ConfigValue string   `json:"configValue"`
}

// ResolveWireGuardDNS prefers the custom resolvers (nil or empty: the
// server's own).
func ResolveWireGuardDNS(serverDNS string, customDNS []string) WireGuardDNS {
	servers := []string{}
	if len(customDNS) > 0 {
		servers = append(servers, customDNS...)
	} else {
		for _, value := range strings.Split(serverDNS, ",") {
			if trimmed := JSTrim(value); trimmed != "" {
				servers = append(servers, trimmed)
			}
		}
	}
	return WireGuardDNS{Servers: servers, ConfigValue: strings.Join(servers, ", ")}
}
