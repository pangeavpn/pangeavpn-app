package state

import (
	"encoding/json"
	"net"
	"strings"
)

type DaemonState string

const (
	StateDisconnected  DaemonState = "DISCONNECTED"
	StateConnecting    DaemonState = "CONNECTING"
	StateConnected     DaemonState = "CONNECTED"
	StateDisconnecting DaemonState = "DISCONNECTING"
	StateError         DaemonState = "ERROR"
)

type LogLevel string

const (
	LogInfo  LogLevel = "info"
	LogWarn  LogLevel = "warn"
	LogError LogLevel = "error"
	LogDebug LogLevel = "debug"
)

type LogSource string

const (
	SourceDaemon      LogSource = "daemon"
	SourceCloak       LogSource = "cloak"
	SourceNaive       LogSource = "naive"
	SourceShadowsocks LogSource = "shadowsocks"
	SourceAnyTLS      LogSource = "anytls"
	SourceTectonic    LogSource = "tectonic"
	SourceTUIC        LogSource = "tuic"
	SourceCDN         LogSource = "cdn"
	SourceCDNWS       LogSource = "cdnws"
	SourceWSS         LogSource = "wss"
	SourceSnowflake   LogSource = "snowflake"
	SourceWireGuard   LogSource = "wireguard"
)

type LogEntry struct {
	TS     int64     `json:"ts"`
	Level  LogLevel  `json:"level"`
	Source LogSource `json:"source"`
	Msg    string    `json:"msg"`
}

type CloakStatus struct {
	Running bool `json:"running"`
	PID     *int `json:"pid"`
}

// TransportStatus is a transport-agnostic status snapshot mirrored to the
// client over the status API, parallel to CloakStatus/WireGuardStatus.
type TransportStatus struct {
	Running bool `json:"running"`
	PID     *int `json:"pid"`
	// Interceptor names the issuer when a TLS-inspecting filter the user trusts carries the
	// session (wss and the CDN routes, which accept one); the app shows a notice.
	Interceptor string `json:"interceptor,omitempty"`
}

type WireGuardStatus struct {
	Running  bool   `json:"running"`
	Detail   string `json:"detail"`
	BytesIn  int64  `json:"bytesIn"`
	BytesOut int64  `json:"bytesOut"`
	// LastHandshakeUnix is the latest handshake with any peer, in Unix seconds
	// (0 = none yet); readiness gates on this since the interface can be up unreached.
	LastHandshakeUnix int64 `json:"lastHandshakeUnix"`
	// PostQuantum is true when every peer carries an ML-KEM-derived pre-shared key.
	PostQuantum bool `json:"postQuantum"`
}

type StatusResponse struct {
	State  DaemonState `json:"state"`
	Detail string      `json:"detail"`
	// ProfileID is the profile the session runs on (or is held for), "" when idle.
	ProfileID string `json:"profileId,omitempty"`
	// ActiveTransport is "tectonic", "cloak", "naive", "reality", "hysteria2", "shadowsocks",
	// "anytls", "tuic", "wss", "cdn", "cdnws", "snowflake", "wireguard" (no transport at all), or "" when disconnected.
	ActiveTransport string `json:"activeTransport"`
	// ConnectingTransport is the candidate the cascade is trying right now,
	// "" outside a bring-up. Lets clients show "via X" while connecting.
	ConnectingTransport string          `json:"connectingTransport"`
	Tectonic            TransportStatus `json:"tectonic"`
	Cloak               CloakStatus     `json:"cloak"`
	Naive               TransportStatus `json:"naive"`
	Reality             TransportStatus `json:"reality"`
	Hysteria2           TransportStatus `json:"hysteria2"`
	Shadowsocks         TransportStatus `json:"shadowsocks"`
	AnyTLS              TransportStatus `json:"anytls"`
	TUIC                TransportStatus `json:"tuic"`
	CDN                 TransportStatus `json:"cdn"`
	CDNWS               TransportStatus `json:"cdnws"`
	WSS                 TransportStatus `json:"wss"`
	Snowflake           TransportStatus `json:"snowflake"`
	WireGuard           WireGuardStatus `json:"wireguard"`
	KillSwitchActive    bool            `json:"killSwitchActive"`
	// Reconnecting marks an ERROR the daemon is still working on via backoff
	// retries; clients show it as in-progress rather than a dead connection.
	Reconnecting bool `json:"reconnecting"`
	// TransportsExhausted marks a session no transport gets traffic through here.
	// Clients rotate servers on it; the daemon cannot, a server being a profile.
	TransportsExhausted bool `json:"transportsExhausted"`
	// Offline marks a confident OS verdict of no internet while a session is
	// intended; clients show "no internet" instead of an endlessly failing retry.
	Offline bool `json:"offline"`
	// SplitTunnel summarises split tunnelling; absent where the daemon has none wired in.
	SplitTunnel *SplitTunnelStatus `json:"splitTunnel,omitempty"`
	// TailscaleDNS marks a session beside a Tailscale network that overrides DNS servers: website
	// lookups go to the server it chose. Clients show a notice. Absent when not so, or not known.
	TailscaleDNS bool `json:"tailscaleDns,omitempty"`
	// StartedAt is when this process began, in unix milliseconds.
	StartedAt int64 `json:"startedAt"`
	// Build names the binary that answered: the app's own version says nothing
	// about a daemon installed or upgraded separately.
	Build DaemonBuild `json:"build"`
}

// DaemonBuild is what the Go toolchain recorded about this build; the fields
// are empty for a build made outside a checkout or with -buildvcs=false.
type DaemonBuild struct {
	Version  string `json:"version,omitempty"`
	Revision string `json:"revision,omitempty"`
	Time     string `json:"time,omitempty"`
	Modified bool   `json:"modified,omitempty"`
}

// SplitTunnelStatus carries counts only: the app paths and ranges stay on GET /split-tunnel,
// so the polled /status never carries them.
type SplitTunnelStatus struct {
	Enabled   bool `json:"enabled"`
	AppCount  int  `json:"appCount"`
	CIDRCount int  `json:"cidrCount"`
	// AppsActive is true while excluded apps really bypass: rules set, a tunnel device
	// pumping and the off-tunnel egress permitted.
	AppsActive  bool `json:"appsActive"`
	BypassFlows int  `json:"bypassFlows"`
	// Pending marks saved settings the live session does not carry yet.
	Pending bool `json:"pending"`
	// UnavailableReason is "" or why excluded apps cannot bypass (classifierFailed,
	// egressFailed, permitFailed, stackFailed, strictReversePath).
	UnavailableReason string `json:"unavailableReason"`
	// CIDRsDropped marks ranges kept in the tunnel because this server's routes could not fit them.
	CIDRsDropped bool `json:"cidrsDropped,omitempty"`
}

type CloakProfile struct {
	LocalPort        int    `json:"localPort"`
	RemoteHost       string `json:"remoteHost"`
	RemotePort       int    `json:"remotePort"`
	UID              string `json:"uid"`
	PublicKey        string `json:"publicKey"`
	EncryptionMethod string `json:"encryptionMethod"`
	Password         string `json:"password"`
	// Cover SNI Cloak presents; empty => buildRawConfig defaults to www.microsoft.com.
	ServerName string `json:"serverName,omitempty"`
	// ProxyMethod is the server-side ProxyBook key naming where decoded
	// traffic goes. Empty => DefaultCloakProxyMethod. Set by ApplyHop.
	ProxyMethod string `json:"proxyMethod,omitempty"`
}

// NaiveProfile carries per-device NaiveProxy credentials, hub-provisioned
// the same way CloakProfile is. Nil means no NaiveProxy fallback configured.
type NaiveProfile struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	// ServerName is the cover SNI presented during the TLS handshake
	// (naive's --proxy host), analogous to CloakProfile.ServerName.
	ServerName string `json:"serverName,omitempty"`
	// BridgePort is the remote node's framed-UDP bridge this tunnel dials
	// through the CONNECT stream. Zero => DefaultNaiveBridgePort. Set by ApplyHop.
	BridgePort int `json:"bridgePort,omitempty"`
}

// RealityProfile carries per-device VLESS+REALITY credentials, hub-provisioned
// the same way NaiveProfile is. Nil means no REALITY transport configured.
type RealityProfile struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	// PublicKey is the REALITY server's X25519 public key, base64
	// RawURLEncoding (32 bytes decoded).
	PublicKey string `json:"publicKey"`
	// ShortID is the REALITY short ID, hex-encoded (<=8 bytes).
	ShortID string `json:"shortId"`
	Flow    string `json:"flow,omitempty"`
	// ServerName is the REALITY SNI / camouflage target hostname.
	ServerName string `json:"serverName,omitempty"`
	// TargetPort is the loopback port on the remote node that decoded UDP
	// is forwarded to (the node's WireGuard listener). Defaults to 51820.
	TargetPort int `json:"targetPort,omitempty"`
}

// Hysteria2Profile carries per-device Hysteria2 (QUIC, Salamander obfuscation)
// credentials, hub-provisioned the same way NaiveProfile is; nil means unconfigured.
type Hysteria2Profile struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	// ServerName is the SNI presented during the TLS handshake.
	ServerName string `json:"serverName,omitempty"`
	// Password is the Hysteria2 client auth password.
	Password string `json:"password"`
	// ObfsPassword is the Salamander QUIC obfuscator password.
	ObfsPassword string `json:"obfsPassword"`
	// UpMbps/DownMbps cap Hysteria2's bandwidth-aware congestion control;
	// 0 means unset (server default / no explicit cap).
	UpMbps   int `json:"upMbps,omitempty"`
	DownMbps int `json:"downMbps,omitempty"`
	// Insecure skips server certificate verification.
	Insecure bool `json:"insecure,omitempty"`
	// PinSHA256 is a base64-encoded SHA-256 hash of the server certificate's
	// public key; when set, the cert is pinned regardless of Insecure.
	PinSHA256 string `json:"pinSha256,omitempty"`
	// RemotePorts are "start:end" UDP ranges the client hops across so a network
	// blocking the single RemotePort can't stop the tunnel; empty disables hopping.
	RemotePorts []string `json:"remotePorts,omitempty"`
	// TargetPort is the loopback port on the remote node that decoded UDP is
	// forwarded to. Zero => DefaultWireGuardPort. Set by ApplyHop.
	TargetPort int `json:"targetPort,omitempty"`
}

// ShadowsocksProfile carries per-node Shadowsocks (AEAD or SS-2022) settings.
// Nil on a Profile means no Shadowsocks transport is configured.
type ShadowsocksProfile struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Method     string `json:"method"`
	Password   string `json:"password"`
	// Where the SS server relays decoded packets: the node's WireGuard listener.
	// Client config because the node's ACL scopes it. Default 127.0.0.1:51820.
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
	// UDPOverTCP tunnels WireGuard's UDP inside the SS TCP stream. Slower, but
	// the only thing that works where UDP is dropped outright.
	UDPOverTCP bool `json:"udpOverTcp,omitempty"`
}

// AnyTLSProfile is a node's AnyTLS settings (padded TLS, WireGuard inside as
// UDP-over-TCP). Nil on a Profile means unconfigured.
type AnyTLSProfile struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	// Password is the AnyTLS auth password; sha256 of it opens the session.
	Password string `json:"password"`
	// ServerName is the SNI presented during the TLS handshake, and the name
	// the certificate is verified against. Empty => RemoteHost.
	ServerName string `json:"serverName,omitempty"`
	// Insecure skips server certificate verification; PinSHA256 must then be set.
	Insecure bool `json:"insecure,omitempty"`
	// PinSHA256 is a base64-encoded SHA-256 hash of the server certificate's
	// public key; when set, the cert is pinned regardless of Insecure.
	PinSHA256 string `json:"pinSha256,omitempty"`
	// Where the AnyTLS server relays decoded packets: the node's WireGuard
	// listener. Client config because the node's ACL scopes it. Default 127.0.0.1:51820.
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
}

// TectonicProfile is the hub's per-device Tectonic credential for one node. It is
// issued per registration, since key_id carries an expiry and is bound to the node.
type TectonicProfile struct {
	LocalPort int `json:"localPort"`
	// Node is "ip:port" (port defaults to 443); always an IP literal, so permitting
	// it never needs a lookup.
	Node string `json:"node"`
	// Nodes are more addresses of the same node, if it has them. Lanes spread
	// one per address, which is what a browser shows per address. Each must be
	// an IP literal like Node, and each must be permitted through the
	// killswitch; one that is not a literal is dropped rather than refused,
	// because losing it costs cover and not the tunnel.
	Nodes []string `json:"nodes,omitempty"`
	// CoverDomain is the node's own domain, sent as the SNI in Own mode.
	CoverDomain string `json:"coverDomain,omitempty"`
	// KeyID (20 bytes, with its expiry) and DeviceKey (32 bytes) are the credential,
	// base64 in JSON; the node derives DeviceKey from KeyID.
	KeyID     []byte `json:"keyId"`
	DeviceKey []byte `json:"deviceKey"`
	// Pins are base64 SHA-256 hashes of the node's default certificate's
	// public key, checked when the SNI is borrowed or absent.
	Pins []string `json:"pins,omitempty"`
	// OwnPins are base64 SHA-256 hashes of the public keys the node's own
	// certificate may hold. With them, Own mode accepts that certificate only
	// if its key is one of them, so an interceptor whose CA the device trusts
	// never sees a login.
	OwnPins []string `json:"ownPins,omitempty"`
	// BorrowedSNI is the hub's list of names to borrow on SNI-allowlist networks.
	BorrowedSNI []string `json:"borrowedSni,omitempty"`
	// CDN routes lanes through a CDN edge when the node's own address is blocked.
	CDN *TectonicCDNRoute `json:"cdn,omitempty"`
	// Shaping is the hub's shaping profiles, passed to Tectonic as they came.
	Shaping json.RawMessage `json:"shaping,omitempty"`
	// SNIMode pins one SNI mode ("own", "borrowed", "none"); empty or "auto"
	// lets Tectonic pick per network. SNI is a user-supplied borrowed name.
	SNIMode string `json:"sniMode,omitempty"`
	SNI     string `json:"sni,omitempty"`
}

// TectonicCDNRoute reaches a Tectonic node through a CDN (WebSocket over TLS).
type TectonicCDNRoute struct {
	// ECH is the ECHConfigList the CDN publishes for Host, base64; with it the
	// ClientHello carries Host encrypted.
	ECH string `json:"ech,omitempty"`
	// Host is the CDN host name, used as the SNI and the HTTP Host.
	Host string `json:"host"`
	// Path is the WebSocket path the CDN forwards to the node.
	Path string `json:"path"`
	// Edge is the address to dial when it is not Host on port 443.
	Edge string `json:"edge,omitempty"`
}

// NodeHost is the node's address without the port.
func (p *TectonicProfile) NodeHost() string {
	node := strings.TrimSpace(p.Node)
	if host, _, err := net.SplitHostPort(node); err == nil {
		return host
	}
	return node
}

// CDNEdgeHost is the host a CDN lane dials, "" without a CDN route. Like the
// CDN transport's edge, it names the CDN and never the node.
func (p *TectonicProfile) CDNEdgeHost() string {
	if p.CDN == nil {
		return ""
	}
	edge := strings.TrimSpace(p.CDN.Edge)
	if edge == "" {
		return strings.TrimSpace(p.CDN.Host)
	}
	if host, _, err := net.SplitHostPort(edge); err == nil {
		return host
	}
	return edge
}

// TUICProfile is a node's TUIC v5 (QUIC) settings; the node's cert is self-signed and pinned.
type TUICProfile struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	Password   string `json:"password"`
	ServerName string `json:"serverName,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`
	PinSHA256  string `json:"pinSha256,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
}

// WSSProfile is VMess over a WebSocket over TLS straight to the node, the shape that a
// filter decrypting TLS lets through as an ordinary site. RemoteHost is the node's
// address literal, so the dial needs no DNS; ServerName is the node's own hostname,
// whose public certificate makes the session pass both plain and inspecting networks.
type WSSProfile struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	ServerName string `json:"serverName"`
	Path       string `json:"path,omitempty"`
	// UserAgent is "" for the WebSocket client's own non-browser value, "chrome" for a
	// browser's upgrade headers, or a literal value. A filter that authenticates "known
	// browsers" by cookie redirects a browser-looking request it can't follow, so a
	// non-browser value is the default.
	UserAgent  string `json:"userAgent,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
	// ExtraRootsPEM holds roots the signed-in user trusts that this service's account
	// cannot see. Set at dial time, never stored.
	ExtraRootsPEM string `json:"-"`
}

// CDNProfile is a TLS connection to a CDN edge that proxies to the node: VLESS over
// HTTPUpgrade as Profile.CDN, VMess over a WebSocket as Profile.CDNWS. RemoteHost is the
// edge, never the node; ServerName is the proxied hostname.
type CDNProfile struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	ServerName string `json:"serverName"`
	Path       string `json:"path,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
	// ECHConfig is the edge's ECHConfigList, base64 as in its HTTPS record: with it a filter
	// that blocks by SNI sees only the CDN's public name, never this hostname.
	ECHConfig string `json:"echConfig,omitempty"`
	// ExtraRootsPEM holds roots the signed-in user trusts that this service's account
	// cannot see, such as a school's TLS-inspection CA. Set at dial time, never stored.
	ExtraRootsPEM string `json:"-"`
}

// SnowflakeProfile carries per-device Tor Snowflake (WebRTC rendezvous)
// settings; unlike other transports it has no fixed remote host, only a broker.
type SnowflakeProfile struct {
	LocalPort int    `json:"localPort"`
	BrokerURL string `json:"brokerURL"`
	// FrontDomains are candidate domain-fronting SNI hosts tried during
	// rendezvous; empty means no fronting (direct broker connection).
	FrontDomains []string `json:"fronts,omitempty"`
	// AmpCacheURL, when set, routes rendezvous through an AMP cache instead
	// of a direct/fronted broker request.
	AmpCacheURL string `json:"ampCacheUrl,omitempty"`
	// ICEServers are STUN/TURN URLs used for WebRTC NAT traversal.
	ICEServers []string `json:"iceServers,omitempty"`
	// BridgeFingerprint identifies the Tor bridge the rendezvous connects to.
	BridgeFingerprint string `json:"bridgeFingerprint"`
	// KeepLocalAddresses retains local/loopback ICE candidates; only useful
	// for local testing, never set in production profiles.
	KeepLocalAddresses bool `json:"keepLocalAddresses,omitempty"`
}

type WireGuardProfile struct {
	ConfigText  string   `json:"configText"`
	TunnelName  string   `json:"tunnelName"`
	DNS         []string `json:"dns"`
	BypassHosts []string `json:"bypassHosts,omitempty"`
	// HubInTunnel keeps BypassHosts out of the routing bypass so hub traffic
	// goes through the tunnel; they stay kill-switch permitted either way.
	HubInTunnel bool `json:"hubInTunnel,omitempty"`
	// DirectEndpoint is the node's own WireGuard listener as host:port, used
	// by the direct "wireguard" method; empty requires a transport in front.
	DirectEndpoint string `json:"directEndpoint,omitempty"`
}

// DefaultWireGuardPort is where a node's own WireGuard listener sits, and so
// where every transport forwards decoded traffic on a single-hop profile.
const DefaultWireGuardPort = 51820

// HopProfile makes a profile multihop: the transport terminates on an entry
// node relaying WireGuard to the exit node holding the peer. Nil means single-hop.
type HopProfile struct {
	// SingBoxPort is the entry's loopback hop port for REALITY, Hysteria2,
	// Shadowsocks, AnyTLS, TUIC and both CDN transports.
	SingBoxPort int `json:"singBoxPort"`
	// CloakProxyMethod is the entry's ProxyBook key routing to this exit.
	CloakProxyMethod string `json:"cloakProxyMethod,omitempty"`
	// NaiveBridgePort is the entry's framed-UDP bridge for this exit.
	NaiveBridgePort int `json:"naiveBridgePort,omitempty"`
	// EntryRegion and ExitRegion label the session for the UI. Display only;
	// routing never reads them.
	EntryRegion string `json:"entryRegion,omitempty"`
	ExitRegion  string `json:"exitRegion,omitempty"`
}

type Profile struct {
	ID    string       `json:"id"`
	Name  string       `json:"name"`
	Cloak CloakProfile `json:"cloak"`
	// Hop is optional; nil means single-hop. See HopProfile.
	Hop *HopProfile `json:"hop,omitempty"`
	// Naive is optional; nil means this profile has no NaiveProxy fallback
	// configured and Connect only ever tries Cloak.
	Naive *NaiveProfile `json:"naive,omitempty"`
	// Reality is optional; nil means this profile has no VLESS+REALITY
	// transport configured.
	Reality *RealityProfile `json:"reality,omitempty"`
	// Hysteria2 is optional; nil means this profile has no Hysteria2
	// transport configured.
	Hysteria2 *Hysteria2Profile `json:"hysteria2,omitempty"`
	// Shadowsocks is optional; nil means this profile has no Shadowsocks
	// transport configured.
	Shadowsocks *ShadowsocksProfile `json:"shadowsocks,omitempty"`
	// AnyTLS is optional; nil means this profile has no AnyTLS transport
	// configured.
	AnyTLS *AnyTLSProfile `json:"anytls,omitempty"`
	TUIC   *TUICProfile   `json:"tuic,omitempty"`
	// Tectonic is optional; nil means the hub issued no Tectonic credential.
	// Never set on a multihop profile: see ApplyHop.
	Tectonic *TectonicProfile `json:"tectonic,omitempty"`
	CDN      *CDNProfile      `json:"cdn,omitempty"`
	// CDNWS is the node's VMess-over-WebSocket route through the same CDN; nil when the
	// node serves only VLESS there.
	CDNWS *CDNProfile `json:"cdnws,omitempty"`
	// WSS is the node's own VMess-over-WebSocket listener, dialled directly; nil when the
	// node has no hostname for it.
	WSS *WSSProfile `json:"wss,omitempty"`
	// Snowflake is optional; nil means this profile has no Snowflake
	// transport configured.
	Snowflake *SnowflakeProfile `json:"snowflake,omitempty"`
	// TransportEndpointIPs are this node's transport endpoints as raw IPs. The
	// kill switch permits these with no DNS lookup, which Lockdown mode blocks.
	TransportEndpointIPs []string `json:"transportEndpointIPs,omitempty"`
	// ControlPlaneHosts are the nodes whose hub proxies may carry hub traffic. The
	// kill switch lets one out only while a hub proxy to it runs.
	ControlPlaneHosts []string         `json:"controlPlaneHosts,omitempty"`
	WireGuard         WireGuardProfile `json:"wireguard"`
}

type Config struct {
	Profiles []Profile `json:"profiles"`
}

func DefaultConfig() Config {
	return Config{Profiles: []Profile{}}
}
