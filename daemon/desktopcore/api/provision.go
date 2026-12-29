package api

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// cidrBlock is a network address as a 32-bit unsigned integer and a prefix length 0-32.
type cidrBlock struct {
	base      uint32
	prefixLen int
}

// ipToInt is `ip.split(".").map(Number)` packed into a uint32: callers pass
// IPv4 literals only.
func ipToInt(ip string) uint32 {
	parts := strings.Split(ip, ".")
	var out uint32
	for i := 0; i < 4; i++ {
		var n float64
		if i < len(parts) {
			n = clientkit.JSNumber(parts[i])
		}
		// `|` and `<<` take ToInt32 of NaN as 0.
		v := uint32(0)
		if n == n {
			v = uint32(int64(n))
		}
		out |= v << (24 - 8*uint(i))
	}
	return out
}

func intToIP(n uint32) string {
	return strconv.Itoa(int(n>>24&0xff)) + "." + strconv.Itoa(int(n>>16&0xff)) + "." + strconv.Itoa(int(n>>8&0xff)) + "." + strconv.Itoa(int(n&0xff))
}

// cidrContains: true if ip falls inside block.
func cidrContains(block cidrBlock, ip uint32) bool {
	if block.prefixLen == 0 {
		return true
	}
	maskBits := 32 - block.prefixLen
	mask := uint32(0xffffffff) << uint(maskBits)
	return ip&mask == block.base&mask
}

// splitBlockExcluding splits block into sibling sub-blocks covering it
// minus host ip. Generalized from 0.0.0.0/0 so allowedIPsExcludingAll can
// recurse into an already-split range.
func splitBlockExcluding(block cidrBlock, ip uint32) []cidrBlock {
	ranges := []cidrBlock{}
	base := block.base
	for prefixLen := block.prefixLen + 1; prefixLen <= 32; prefixLen++ {
		bit := 32 - prefixLen
		mask := uint32(1) << uint(bit)
		ipBitSet := ip&mask != 0
		// Sibling subnet: the half that does NOT contain the excluded IP
		sibling := base | mask
		if ipBitSet {
			sibling = base
		}
		ranges = append(ranges, cidrBlock{base: sibling, prefixLen: prefixLen})
		if ipBitSet {
			base |= mask
		}
	}
	return ranges
}

// allowedIPsExcludingAll is the AllowedIPs CIDRs covering 0.0.0.0/0 minus
// every IP in excludeIPs — each transport's own outbound connection must
// stay off the tunnel or routing loops.
func allowedIPsExcludingAll(excludeIPs []string) []string {
	blocks := []cidrBlock{{base: 0, prefixLen: 0}}
	for _, excludeIP := range excludeIPs {
		ip := ipToInt(excludeIP)
		next := []cidrBlock{}
		for _, block := range blocks {
			if cidrContains(block, ip) {
				next = append(next, splitBlockExcluding(block, ip)...)
			} else {
				next = append(next, block)
			}
		}
		blocks = next
	}
	out := make([]string, len(blocks))
	for i, b := range blocks {
		out[i] = intToIP(b.base) + "/" + strconv.Itoa(b.prefixLen)
	}
	return out
}

func buildWireGuardConfig(privateKey, assignedIP string, dns, serverPubkey string, cloakLocalPort int, excludeIPs []string, mtu int, presharedKey string) string {
	allowedIPs := strings.Join(allowedIPsExcludingAll(excludeIPs), ", ")
	lines := []string{
		"[Interface]",
		"PrivateKey = " + privateKey,
		"Address = " + assignedIP + "/32",
		"DNS = " + dns,
		"MTU = " + strconv.Itoa(clientkit.NormalizeMTUOrDefault(float64(mtu))),
		"",
		"[Peer]",
		"PublicKey = " + serverPubkey,
	}
	if presharedKey != "" {
		lines = append(lines, "PresharedKey = "+presharedKey)
	}
	lines = append(lines,
		"Endpoint = 127.0.0.1:"+strconv.Itoa(cloakLocalPort),
		"AllowedIPs = "+allowedIPs,
		"PersistentKeepalive = 25",
	)
	return strings.Join(lines, "\n")
}

// uniqueNonEmpty is the deduplicated, non-empty entries, order preserved —
// node endpoint addresses from the hub can repeat when several transports
// share the node's IP. Each value is a string or nullish; anything else is
// the TypeError `value?.trim()` threw.
func uniqueNonEmpty(values []any) ([]string, error) {
	out := []string{}
	for _, value := range values {
		if isNullish(value) {
			continue
		}
		s, ok := value.(string)
		if !ok {
			return nil, &TypeError{Message: "value?.trim is not a function"}
		}
		trimmed := clientkit.JSTrim(s)
		if trimmed != "" && !contains(out, trimmed) {
			out = append(out, trimmed)
		}
	}
	return out, nil
}

func filterIPv4(list []string) []string {
	out := []string{}
	for _, s := range list {
		if clientkit.IsIPv4Literal(s) {
			out = append(out, s)
		}
	}
	return out
}

// register asks again when no answer came back. The same keys go out each
// time, so a register the hub did act on is simply repeated. When the second
// try stops short of the hub, the first is still the one to report.
func (c *Client) register(ctx context.Context, body any) (any, error) {
	var sent error
	for attempt := 0; ; attempt++ {
		reg, err := c.hubRequest("POST", "/api/register", body, ctx, nil)
		if err == nil {
			return reg, nil
		}
		if sent != nil && NeverSent(err) {
			if cancelled(ctx) {
				return nil, &ConnectCancelledError{}
			}
			return nil, sent
		}
		var unanswered *HubRequestUnansweredError
		if !errors.As(err, &unanswered) || attempt >= registerRetries {
			return nil, err
		}
		if !NeverSent(err) {
			sent = err
		}
		c.logf("[register] No answer from the hub, asking again: %s", sanitizeLog(err))
	}
}

func (c *Client) findCachedServer(id string) *clientkit.OrderedJSObject {
	for _, s := range c.cachedServers {
		if get(s, "id") == id {
			return s
		}
	}
	return nil
}

// Provision registers this device on serverID (through entryServerID for
// multihop; "" for none) and builds the daemon profile. ctx is the connect's
// cancel: cancelling it ends the request with *ConnectCancelledError. The
// profile is an ordered JSON object in the TS's key order.
func (c *Client) Provision(ctx context.Context, serverID, entryServerID string) (*clientkit.OrderedJSObject, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.licenseKey == nil || *c.licenseKey == "" {
		return nil, newError("Not authenticated")
	}

	exitServer := c.findCachedServer(serverID)
	if exitServer == nil {
		return nil, newError("Unknown server: %s", serverID)
	}

	// Transports terminate on the entry node; `server` stays the entry
	// below, since every credential block describes where a transport dials.
	isMultihop := entryServerID != "" && entryServerID != serverID
	server := exitServer
	if isMultihop {
		server = c.findCachedServer(entryServerID)
	}
	if server == nil {
		return nil, newError("Unknown entry server: %s", entryServerID)
	}

	// Ephemeral WG keypair — generated fresh per connection, never stored
	privateKey, publicKey, err := c.genKeyPair()
	if err != nil {
		return nil, err
	}
	// The daemon keeps the secret half; only the public key travels.
	pqOffer := c.offerPostQuantum(context.WithoutCancel(ctx))

	var identity any
	if c.identityPubkey != nil {
		identity = *c.identityPubkey
	}
	body := newObject().
		set("licenseKey", c.licenseKeyValue()).
		set("identityPubkey", identity).
		set("wgPubkey", publicKey).
		set("region", serverID)
	if isMultihop {
		body.set("entryRegion", entryServerID)
	}
	if pqOffer != nil {
		body.set("pq", newObject().set("algorithm", pqOffer.Algorithm).set("kemPublicKey", pqOffer.KEMPublicKey).o)
	}
	reg, err := c.register(ctx, body.o)
	if err != nil {
		return nil, err
	}

	serverPubkey, err := read(reg, "serverPubkey")
	if err != nil {
		return nil, err
	}
	if !truthy(serverPubkey) || !truthy(get(reg, "assignedIP")) || !truthy(get(reg, "dns")) {
		return nil, &AuthError{Message: "Server returned an incomplete response. Your device may have been removed.", Status: 403}
	}

	regDNS, isString := get(reg, "dns").(string)
	if !isString && len(c.customDNSServers) == 0 {
		return nil, &TypeError{Message: "serverDns.split is not a function"}
	}
	dns := clientkit.ResolveWireGuardDNS(regDNS, c.customDNSServers)

	// Transport endpoints must be excluded from AllowedIPs and permitted
	// through the kill switch — all from the hub (IPv4 literals only; the
	// split does integer arithmetic).
	cloak := get(server, "cloak")
	nodeIP, _ := get(cloak, "remoteHost").(string)
	// Under a hop this is the ENTRY's public relay port (nodeIp is the
	// entry); the exit is never dialed directly, keeping it out of the permits.
	hop := get(reg, "hop")
	var wgHop *profile.WireGuardHop
	if truthy(hop) {
		wgHop = &profile.WireGuardHop{}
		if port, ok := get(hop, "wireguardPort").(float64); ok {
			wgHop.WireguardPort = port
		}
	}
	wireguardEndpoint, hasWireguardEndpoint := profile.DirectWireGuardEndpoint(toPlain(get(reg, "serverEndpoint")), wgHop, nodeIP)

	var tectonicInfo profile.TectonicHubBlock
	// Never under a hop: the node relays only to its own WireGuard, so it
	// would egress at the entry.
	hasTectonic := truthy(get(reg, "tectonic")) && !isMultihop
	if hasTectonic {
		decodeLoose(get(reg, "tectonic"), &tectonicInfo)
	}
	tectonicEdge, _ := tectonicCdnEdge(tectonicInfo.CDN)
	c.findCdnEdges(ctx, []string{serverCdnName(server), tectonicEdge})

	var anytls, tuic, cdn, cdnws, wss any = clientkit.Undefined, clientkit.Undefined, clientkit.Undefined, clientkit.Undefined, clientkit.Undefined
	if raw := get(server, "anytls"); truthy(raw) {
		var info profile.AnyTLSServerInfo
		decodeLoose(raw, &info)
		anytls = toOrdered(profile.BuildAnyTLSProfile(info, nodeIP))
	}
	if raw := get(server, "tuic"); truthy(raw) {
		var info profile.TUICServerInfo
		decodeLoose(raw, &info)
		tuic = toOrdered(profile.BuildTUICProfile(info, nodeIP))
	}
	if raw := get(server, "cdn"); truthy(raw) {
		var info profile.CDNServerInfo
		decodeLoose(raw, &info)
		info = c.withCdnEdge(info)
		cdn = toOrdered(profile.BuildCDNProfile(info))
		if block, ok := profile.BuildCDNWSProfile(info); ok {
			cdnws = toOrdered(block)
		}
	}
	if block, ok := profile.BuildWSSProfile(opt(server, "wss")); ok {
		wss = toOrdered(block)
	}
	var tectonicBlock *profile.TectonicProfileBlock
	var tectonic any = clientkit.Undefined
	if hasTectonic {
		tectonicBlock = profile.BuildTectonicProfile(c.withTectonicCdnEdge(tectonicInfo), nodeIP)
		if tectonicBlock != nil {
			tectonic = toOrdered(tectonicBlock)
		}
	}
	// The reply's copy is current; the cached list may be one this client
	// cannot refresh.
	shadowsocks := get(server, "shadowsocks")
	if regSS := get(reg, "shadowsocks"); profile.IsShadowsocksServerInfo(toPlain(regSS)) {
		shadowsocks = regSS
	}
	naive := get(server, "naive")
	reality := get(server, "reality")
	hysteria2 := get(server, "hysteria2")

	var wgHost any = clientkit.Undefined
	if hasWireguardEndpoint {
		wgHost = wireguardEndpoint.Host
	}
	exclude := []any{
		nodeIP,
		wgHost,
		// resolveNaiveEndpoint dials remoteHost when remoteIp is absent, so
		// that address needs excluding too whenever it happens to be a literal.
		orElse(opt(naive, "remoteIp"), opt(naive, "remoteHost")),
		opt(reality, "remoteIp"),
		opt(hysteria2, "remoteIp"),
		opt(shadowsocks, "remoteIp"),
		opt(anytls, "remoteHost"),
		opt(tuic, "remoteHost"),
		// Unlike the CDN pair, wss dials the node itself.
		opt(wss, "remoteHost"),
	}
	// Every address its lanes may use, or the lanes taking the ones left out
	// would be blocked by the killswitch.
	for _, h := range profile.TectonicNodeHosts(tectonicBlock) {
		exclude = append(exclude, h)
	}
	unique, err := uniqueNonEmpty(exclude)
	if err != nil {
		return nil, err
	}
	// The hub names these, and each leaves the tunnel for every app: none may
	// be a LAN address or the session's resolver.
	excludeIPs := slices.DeleteFunc(filterIPv4(unique), func(ip string) bool {
		return !clientkit.IsPublicIP(ip) || slices.Contains(dns.Servers, ip)
	})
	// CDN edges (and Snowflake) stay in the tunnel: an edge serves other
	// sites too, so the daemon pins its own sockets to the NIC instead of
	// carving the address out for every app.

	presharedKey, err := c.finishPostQuantum(context.WithoutCancel(ctx), pqOffer, orElse(get(reg, "pq"), clientkit.Undefined))
	if err != nil {
		return nil, err
	}

	const cloakLocalPort = 51820
	assignedIP := jsStr(get(reg, "assignedIP"))
	configText := buildWireGuardConfig(privateKey, assignedIP, dns.ConfigValue, jsStr(serverPubkey), cloakLocalPort, excludeIPs, c.wireguardMtu, presharedKey)

	out := newObject()
	// The entry is part of the id so a cached single-hop peer is never reused for a hop.
	exitName := jsStr(get(exitServer, "name"))
	if isMultihop {
		out.set("id", "auto-"+serverID+"-via-"+entryServerID)
		out.set("name", exitName+" via "+jsStr(get(server, "name"))+" (auto)")
	} else {
		out.set("id", "auto-"+serverID)
		out.set("name", exitName+" (auto)")
	}
	if truthy(hop) {
		out.set("hop", hop)
	}
	cloakBlock := newObject().
		set("localPort", 51820.0).
		set("remoteHost", get(cloak, "remoteHost")).
		set("remotePort", orElse(get(cloak, "remotePort"), 443.0)).
		set("uid", get(cloak, "uid")).
		set("publicKey", get(cloak, "publicKey")).
		set("encryptionMethod", "plain").
		set("password", "")
	if serverName := get(cloak, "serverName"); truthy(serverName) {
		cloakBlock.set("serverName", serverName)
	}
	out.set("cloak", cloakBlock.o)
	// Naive dials the node, not its domain — the engine validates against
	// serverName and maps it onto remoteHost. See resolveNaiveEndpoint.
	if truthy(naive) {
		var input profile.NaiveEndpointInput
		decodeLoose(naive, &input)
		endpoint := profile.ResolveNaiveEndpoint(input, nodeIP)
		out.set("naive", newObject().
			set("localPort", 0.0).
			set("remoteHost", endpoint.RemoteHost).
			set("serverName", endpoint.ServerName).
			set("remotePort", get(naive, "remotePort")).
			set("username", get(naive, "username")).
			set("password", get(naive, "password")).o)
	}
	// Reality and Hysteria2 dial the node's IP rather than its domain, so no
	// lookup stands between them and the node — the difference behind a Lockdown lock.
	if truthy(reality) {
		block := newObject().
			set("localPort", 0.0).
			set("remoteHost", orElse(get(reality, "remoteIp"), nodeIP)).
			set("remotePort", get(reality, "remotePort")).
			set("uuid", get(reality, "uuid")).
			set("publicKey", get(reality, "publicKey")).
			set("shortId", get(reality, "shortId"))
		if flow := get(reality, "flow"); truthy(flow) {
			block.set("flow", flow)
		}
		// Reality falls back to its own cover SNI when this is absent, so the
		// domain is only passed through when the hub named one.
		if serverName := get(reality, "serverName"); truthy(serverName) {
			block.set("serverName", serverName)
		}
		out.set("reality", block.o)
	}
	if truthy(hysteria2) {
		block := newObject().
			set("localPort", 0.0).
			set("remoteHost", orElse(get(hysteria2, "remoteIp"), nodeIP)).
			set("remotePort", get(hysteria2, "remotePort")).
			set("password", get(hysteria2, "password")).
			set("obfsPassword", get(hysteria2, "obfsPassword")).
			set("serverName", orElse(get(hysteria2, "serverName"), get(hysteria2, "remoteHost")))
		if pin := get(hysteria2, "pinSha256"); truthy(pin) {
			block.set("pinSha256", pin)
		}
		if ports := get(hysteria2, "remotePorts"); !isNullish(ports) && truthy(get(ports, "length")) {
			block.set("remotePorts", ports)
		}
		out.set("hysteria2", block.o)
	}
	if truthy(shadowsocks) {
		var info profile.ShadowsocksServerInfo
		decodeLoose(shadowsocks, &info)
		out.set("shadowsocks", toOrdered(profile.BuildShadowsocksProfile(info, nodeIP)))
	}
	if truthy(anytls) {
		out.set("anytls", anytls)
	}
	if truthy(tuic) {
		out.set("tuic", tuic)
	}
	if truthy(tectonic) {
		out.set("tectonic", tectonic)
	}
	if truthy(wss) {
		out.set("wss", wss)
	}
	if truthy(cdn) {
		out.set("cdn", cdn)
	}
	if truthy(cdnws) {
		out.set("cdnws", cdnws)
	}
	if snowflake := get(server, "snowflake"); truthy(snowflake) {
		block := newObject().
			set("localPort", 0.0).
			set("brokerURL", get(snowflake, "brokerURL")).
			set("bridgeFingerprint", get(snowflake, "bridgeFingerprint"))
		if v := get(snowflake, "frontDomains"); truthy(v) {
			block.set("fronts", v)
		}
		if v := get(snowflake, "ampCacheURL"); truthy(v) {
			block.set("ampCacheUrl", v)
		}
		if v := get(snowflake, "iceServers"); truthy(v) {
			block.set("iceServers", v)
		}
		out.set("snowflake", block.o)
	}
	// What the daemon permits through the kill switch without a lookup.
	out.set("transportEndpointIPs", stringsToAny(excludeIPs))
	// Every node a hub proxy may dial, or the kill switch refuses a hub route
	// through any node but this session's own.
	var controlHosts []any
	for _, creds := range c.hubShadowsocks {
		controlHosts = append(controlHosts, creds.RemoteHost)
	}
	for _, creds := range c.hubReality {
		controlHosts = append(controlHosts, creds.RemoteHost)
	}
	uniqueHosts, err := uniqueNonEmpty(controlHosts)
	if err != nil {
		return nil, err
	}
	out.set("controlPlaneHosts", stringsToAny(filterIPv4(uniqueHosts)))
	wireguard := newObject().
		set("configText", configText).
		set("tunnelName", "pangeavpn").
		set("dns", stringsToAny(dns.Servers))
	// Where the tunnel goes when the user picks plain WireGuard; configText
	// itself always points at the loopback transport bridge.
	if hasWireguardEndpoint {
		wireguard.set("directEndpoint", wireguardEndpoint.Endpoint)
	}
	// The hub's IP, so the daemon keeps it reachable outside the tunnel and
	// through the kill switch; falls back to the last known good IP if
	// reached by domain.
	bypass := []any{}
	if ip := c.hubIP(); ip != "" {
		bypass = []any{ip}
	}
	wireguard.set("bypassHosts", bypass)
	// The daemon keeps the kill-switch permit either way; this only drops
	// the hub's bypass route, so its traffic rides the tunnel.
	if c.hubInTunnel {
		wireguard.set("hubInTunnel", true)
	}
	out.set("wireguard", wireguard.o)
	return out.o, nil
}
