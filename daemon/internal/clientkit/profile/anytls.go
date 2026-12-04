package profile

// Port of src/shared/anytlsProfile.ts: the daemon-facing AnyTLS profile
// block, out of pangeaApiClient so it is testable without electron. Mirrors
// shadowsocks.go.

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// AnyTLSServerInfo is the hub's AnyTLS block. Absent optional fields are
// their zero value.
type AnyTLSServerInfo struct {
	RemoteHost string `json:"remoteHost"`
	RemoteIP   string `json:"remoteIp,omitempty"`
	RemotePort int    `json:"remotePort"`
	Password   string `json:"password"`
	ServerName string `json:"serverName,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`
	PinSHA256  string `json:"pinSha256,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
}

// AnyTLSProfileBlock is what the daemon gets; the omitempty fields are
// absent, not zero, when unset.
type AnyTLSProfileBlock struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Password   string `json:"password"`
	ServerName string `json:"serverName,omitempty"`
	Insecure   bool   `json:"insecure,omitempty"`
	PinSHA256  string `json:"pinSha256,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
}

// BuildAnyTLSProfile builds the daemon block. nodeIP is the node address the
// hub already named (cloak.remoteHost).
func BuildAnyTLSProfile(anytls AnyTLSServerInfo, nodeIP string) AnyTLSProfileBlock {
	// Dial an IP, never a domain: a lookup leaks the node to a third-party
	// resolver and is impossible behind an engaged Lockdown lock.
	remoteIP := clientkit.JSTrim(anytls.RemoteIP)
	hubHost := clientkit.JSTrim(anytls.RemoteHost)
	remoteHost := nodeIP
	if clientkit.IsIPLiteral(remoteIP) {
		remoteHost = remoteIP
	} else if clientkit.IsIPLiteral(hubHost) {
		remoteHost = hubHost
	}
	// Same fallback as Hysteria2; an address is never sent as the SNI.
	serverName := clientkit.JSTrim(anytls.ServerName)
	if serverName == "" && !clientkit.IsIPLiteral(hubHost) {
		serverName = hubHost
	}
	return AnyTLSProfileBlock{
		LocalPort:  0,
		RemoteHost: remoteHost,
		RemotePort: anytls.RemotePort,
		Password:   anytls.Password,
		ServerName: serverName,
		Insecure:   anytls.Insecure,
		PinSHA256:  anytls.PinSHA256,
		// targetHost/targetPort stay absent unless the hub named them, so the
		// daemon applies its own 127.0.0.1:51820 default.
		TargetHost: anytls.TargetHost,
		TargetPort: anytls.TargetPort,
	}
}
