package hub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// Port of apps/desktop/src/main/hubRouteMemory.ts, with the few pieces of
// src/shared/hubMethods.ts it reads.

// HubMethod is one way the app may reach the hub.
type HubMethod string

// The hub methods, as hubMethods.ts names them.
const (
	HubMethodDirectIP    HubMethod = "directIp"
	HubMethodReality     HubMethod = "reality"
	HubMethodShadowsocks HubMethod = "shadowsocks"
	HubMethodFronted     HubMethod = "fronted"
	HubMethodNormal      HubMethod = "normal"
)

// Attempt order: directIp needs no lookup, REALITY passes for TLS where SS-2022
// is flagged as random, fronted only leaks timing, normal names the hub in cleartext.
var hubMethodOrder = []HubMethod{HubMethodDirectIP, HubMethodReality, HubMethodShadowsocks, HubMethodFronted, HubMethodNormal}

// HubMethods are the user's switches, one per method.
type HubMethods struct {
	DirectIP    bool `json:"directIp"`
	Reality     bool `json:"reality"`
	Shadowsocks bool `json:"shadowsocks"`
	Fronted     bool `json:"fronted"`
	Normal      bool `json:"normal"`
}

func (m HubMethods) enabled(method HubMethod) bool {
	switch method {
	case HubMethodDirectIP:
		return m.DirectIP
	case HubMethodReality:
		return m.Reality
	case HubMethodShadowsocks:
		return m.Shadowsocks
	case HubMethodFronted:
		return m.Fronted
	case HubMethodNormal:
		return m.Normal
	}
	return false
}

// isHubMethod is hubMethods.ts isHubMethod for an untrusted value.
func isHubMethod(value any) (HubMethod, bool) {
	s, ok := value.(string)
	if !ok {
		return "", false
	}
	for _, m := range hubMethodOrder {
		if string(m) == s {
			return m, true
		}
	}
	return "", false
}

// enabledHubMethods is hubMethods.ts enabledHubMethods.
func enabledHubMethods(methods HubMethods) []HubMethod {
	var out []HubMethod
	for _, m := range hubMethodOrder {
		if methods.enabled(m) {
			out = append(out, m)
		}
	}
	return out
}

// HubRouteTTLMs is how long a remembered route jumps the queue before the
// whole ladder is walked again, so a network that has opened up is not held
// to a slower route for good.
const HubRouteTTLMs = 7 * 24 * 60 * 60 * 1000

const maxNetworks = 32

// Adapters that are not the network the machine sits on: our own tunnel, other VPNs, VM switches.
var virtualPrefixes = []string{
	"tun", "utun", "wg", "pangea", "tailscale", "ppp", "ipsec", "docker", "veth", "br-", "vmnet", "vboxnet",
}

// HubRouteRecord is the method the full ladder last settled on, and when
// (milliseconds since the epoch).
type HubRouteRecord struct {
	Method HubMethod `json:"method"`
	At     float64   `json:"at"`
}

// HubRouteEntry is one network's record.
type HubRouteEntry struct {
	Network string
	Record  HubRouteRecord
}

// HubRoutes is the TS Record<string, HubRouteRecord>, in the order a
// JavaScript object keeps its keys (array-index keys first, ascending, then
// insertion order): which networks survive the cap on a tie depends on it.
type HubRoutes []HubRouteEntry

// MarshalJSON writes the routes as the JSON object the TS persisted.
func (r HubRoutes) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, e := range r {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(clientkit.JSONQuote(e.Network))
		b.WriteString(`:{"method":`)
		b.WriteString(clientkit.JSONQuote(string(e.Record.Method)))
		b.WriteString(`,"at":`)
		b.WriteString(clientkit.JSNumberToString(e.Record.At))
		b.WriteByte('}')
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

func (r HubRoutes) get(network string) (HubRouteRecord, bool) {
	for _, e := range r {
		if e.Network == network {
			return e.Record, true
		}
	}
	return HubRouteRecord{}, false
}

// isArrayIndex reports a key JavaScript orders numerically ahead of the rest.
func isArrayIndex(key string) bool {
	if key == "0" {
		return true
	}
	if key == "" || key[0] < '1' || key[0] > '9' {
		return false
	}
	for i := 1; i < len(key); i++ {
		if key[i] < '0' || key[i] > '9' {
			return false
		}
	}
	n, err := strconv.ParseUint(key, 10, 64)
	return err == nil && n < math.MaxUint32
}

// jsKeyOrder puts entries in the order a JavaScript object enumerates them.
func jsKeyOrder(routes HubRoutes) HubRoutes {
	var indices, rest HubRoutes
	for _, e := range routes {
		if isArrayIndex(e.Network) {
			indices = append(indices, e)
		} else {
			rest = append(rest, e)
		}
	}
	sort.SliceStable(indices, func(i, j int) bool {
		a, _ := strconv.ParseUint(indices[i].Network, 10, 64)
		b, _ := strconv.ParseUint(indices[j].Network, 10, 64)
		return a < b
	})
	return append(indices, rest...)
}

// NetworkInterfaceInfo is the part of Node's os.NetworkInterfaceInfo read here.
type NetworkInterfaceInfo struct {
	Address  string `json:"address"`
	Netmask  string `json:"netmask"`
	Family   string `json:"family"`
	Internal bool   `json:"internal"`
}

// NamedInterface is one entry of os.networkInterfaces().
type NamedInterface struct {
	Name  string
	Addrs []NetworkInterfaceInfo
}

// SystemInterfaces is os.networkInterfaces(): interfaces that are up and
// running, with each address as Node describes it.
func SystemInterfaces() ([]NamedInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []NamedInterface
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagRunning == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil || len(addrs) == 0 {
			continue
		}
		named := NamedInterface{Name: iface.Name}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			info := NetworkInterfaceInfo{
				Address:  ipnet.IP.String(),
				Netmask:  net.IP(ipnet.Mask).String(),
				Family:   "IPv6",
				Internal: iface.Flags&net.FlagLoopback != 0,
			}
			if ipnet.IP.To4() != nil && len(ipnet.Mask) == net.IPv4len {
				info.Family = "IPv4"
			}
			named.Addrs = append(named.Addrs, info)
		}
		out = append(out, named)
	}
	return out, nil
}

// jsToInt32 is ToInt32, what the TS's `&` applied to each side.
func jsToInt32(f float64) int32 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	m := math.Mod(math.Trunc(f), 4294967296)
	if m < 0 {
		m += 4294967296
	}
	return int32(uint32(m))
}

// NetworkKeyOf fingerprints the networks this machine is on, or "" when it
// is on none. Subnets rather than addresses, so a new lease is still the same network.
func NetworkKeyOf(interfaces []NamedInterface) string {
	var parts []string
	for _, iface := range interfaces {
		lower := strings.ToLower(iface.Name)
		virtual := false
		for _, prefix := range virtualPrefixes {
			if strings.HasPrefix(lower, prefix) {
				virtual = true
				break
			}
		}
		if virtual {
			continue
		}
		for _, addr := range iface.Addrs {
			if addr.Internal || addr.Family != "IPv4" || strings.HasPrefix(addr.Address, "169.254.") {
				continue
			}
			mask := strings.Split(addr.Netmask, ".")
			octets := strings.Split(addr.Address, ".")
			subnet := make([]string, len(octets))
			for i, octet := range octets {
				// mask[i] past the mask's end is undefined, and undefined & x is 0.
				m := int32(0)
				if i < len(mask) {
					m = jsToInt32(clientkit.JSNumber(mask[i]))
				}
				subnet[i] = strconv.Itoa(int(jsToInt32(clientkit.JSNumber(octet)) & m))
			}
			parts = append(parts, iface.Name+":"+strings.Join(subnet, ".")+"/"+addr.Netmask)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	sort.SliceStable(parts, func(i, j int) bool { return clientkit.JSCompareStrings(parts[i], parts[j]) < 0 })
	sum := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])[:16]
}

// RestoreHubRoutes reads the persisted routes from their JSON, keeping only
// well-formed records. Anything but a JSON object restores as none.
func RestoreHubRoutes(stored json.RawMessage) HubRoutes {
	entries, ok := decodeOrderedObject(stored)
	if !ok {
		return HubRoutes{}
	}
	routes := HubRoutes{}
	for _, entry := range entries {
		// routes["__proto__"] = ... set the prototype rather than a key, so the
		// TS never kept such an entry.
		if entry.key == "__proto__" {
			continue
		}
		var fields map[string]any
		_ = json.Unmarshal(entry.value, &fields)
		method, isMethod := isHubMethod(fields["method"])
		at, isNumber := fields["at"].(float64)
		if isMethod && isNumber && !math.IsInf(at, 0) && !math.IsNaN(at) {
			routes = append(routes, HubRouteEntry{Network: entry.key, Record: HubRouteRecord{Method: method, At: at}})
		}
	}
	return routes
}

type objectEntry struct {
	key   string
	value json.RawMessage
}

// decodeOrderedObject is JSON.parse's view of an object: keys in JavaScript
// order, a repeated key keeping its first place and its last value.
func decodeOrderedObject(raw json.RawMessage) ([]objectEntry, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, false
	}
	var entries []objectEntry
	index := map[string]int{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, _ := keyTok.(string)
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		if i, seen := index[key]; seen {
			entries[i].value = value
			continue
		}
		index[key] = len(entries)
		entries = append(entries, objectEntry{key, value})
	}
	ordered := make(HubRoutes, len(entries))
	for i, e := range entries {
		ordered[i] = HubRouteEntry{Network: e.key}
	}
	ordered = jsKeyOrder(ordered)
	out := make([]objectEntry, len(entries))
	for i, e := range ordered {
		out[i] = entries[index[e.Network]]
	}
	return out, true
}

// RememberedHubRoute is the method that last won on this network, while
// that is still fresh; ok is false for none (TS null).
func RememberedHubRoute(routes HubRoutes, network string, now float64) (HubMethod, bool) {
	if network == "" {
		return "", false
	}
	record, found := routes.get(network)
	if !found {
		return "", false
	}
	age := now - record.At
	if age >= 0 && age < HubRouteTTLMs {
		return record.Method, true
	}
	return "", false
}

// RecordHubRoute records the ladder's winner for this network, dropping the
// oldest networks past the cap.
func RecordHubRoute(routes HubRoutes, network string, method HubMethod, now float64) HubRoutes {
	if network == "" {
		return routes
	}
	// { ...routes, [network]: { method, at: now } }
	entries := make(HubRoutes, 0, len(routes)+1)
	replaced := false
	for _, e := range routes {
		if e.Network == network {
			e.Record = HubRouteRecord{Method: method, At: now}
			replaced = true
		}
		entries = append(entries, e)
	}
	if !replaced {
		entries = append(entries, HubRouteEntry{Network: network, Record: HubRouteRecord{Method: method, At: now}})
	}
	entries = jsKeyOrder(entries)
	// Array#sort is stable: ties keep their order.
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].Record.At > entries[j].Record.At })
	if len(entries) > maxNetworks {
		entries = entries[:maxNetworks]
	}
	return jsKeyOrder(entries)
}

// HubMethodAttemptOrder is the enabled methods in ladder order, with the
// remembered one (if any, "" for none) moved to the front.
func HubMethodAttemptOrder(methods HubMethods, remembered HubMethod) []HubMethod {
	enabled := enabledHubMethods(methods)
	found := false
	for _, m := range enabled {
		if m == remembered {
			found = true
		}
	}
	if remembered == "" || !found {
		return enabled
	}
	out := []HubMethod{remembered}
	for _, m := range enabled {
		if m != remembered {
			out = append(out, m)
		}
	}
	return out
}
