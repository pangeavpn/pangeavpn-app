package profile

// Port of src/shared/cdnProfile.ts.

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// CDNServerInfo is the hub's CDN block. RemoteHost is the CDN-proxied
// hostname and RemoteIP an edge address; the node's own address is what this
// transport hides. Absent optional fields are their zero value.
type CDNServerInfo struct {
	RemoteHost string `json:"remoteHost"`
	RemoteIP   string `json:"remoteIp,omitempty"`
	RemotePort int    `json:"remotePort,omitempty"`
	UUID       string `json:"uuid"`
	Path       string `json:"path,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
	// Vmess is the node's VMess-over-WebSocket route on the same hostname
	// (the cdnws transport); its edge port defaults to 443.
	Vmess *CDNVmess `json:"vmess,omitempty"`
	// ECH is the edge's ECHConfigList (base64): the daemon then hides the
	// hostname from SNI filters.
	ECH string `json:"ech,omitempty"`
}

// CDNVmess is the VMess route of a CDN block.
type CDNVmess struct {
	UUID       string `json:"uuid"`
	Path       string `json:"path,omitempty"`
	RemotePort int    `json:"remotePort,omitempty"`
}

// CDNProfileBlock is the same block for both CDN transports: `cdn` (VLESS)
// and `cdnws` (VMess). The omitempty fields are absent, not zero, when unset.
type CDNProfileBlock struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	ServerName string `json:"serverName"`
	Path       string `json:"path"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
	ECHConfig  string `json:"echConfig,omitempty"`
}

// BuildCDNProfile is VLESS over HTTPUpgrade through the edge: the `cdn` transport.
func BuildCDNProfile(cdn CDNServerInfo) CDNProfileBlock {
	return cdnEdgeProfile(cdn, cdn.UUID, cdn.Path, cdn.RemotePort)
}

// BuildCDNWSProfile is VMess over a WebSocket through the same edge: the
// `cdnws` transport. Not ok (TS: undefined) when the node serves only VLESS there.
func BuildCDNWSProfile(cdn CDNServerInfo) (CDNProfileBlock, bool) {
	vmess := cdn.Vmess
	if vmess == nil || vmess.UUID == "" {
		return CDNProfileBlock{}, false
	}
	return cdnEdgeProfile(cdn, vmess.UUID, vmess.Path, vmess.RemotePort), true
}

func cdnEdgeProfile(cdn CDNServerInfo, uuid, path string, remotePort int) CDNProfileBlock {
	remoteIP := clientkit.JSTrim(cdn.RemoteIP)
	hubHost := clientkit.JSTrim(cdn.RemoteHost)
	// Never falls back to the node IP: a hostname dial goes to the CDN, not the node.
	remoteHost := hubHost
	if clientkit.IsIPLiteral(remoteIP) {
		remoteHost = remoteIP
	}
	serverName := clientkit.JSTrim(cdn.ServerName)
	if serverName == "" && !clientkit.IsIPLiteral(hubHost) {
		serverName = hubHost
	}
	if remotePort == 0 {
		remotePort = 443
	}
	path = clientkit.JSTrim(path)
	if path == "" {
		path = "/"
	}
	return CDNProfileBlock{
		LocalPort:  0,
		RemoteHost: remoteHost,
		RemotePort: remotePort,
		UUID:       uuid,
		ServerName: serverName,
		Path:       path,
		TargetHost: cdn.TargetHost,
		TargetPort: cdn.TargetPort,
		ECHConfig:  clientkit.JSTrim(cdn.ECH),
	}
}
