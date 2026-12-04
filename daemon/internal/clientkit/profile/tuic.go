package profile

// Port of src/shared/tuicProfile.ts: the daemon-facing TUIC profile block;
// same dial and SNI rules as anytls.go.

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// TUICServerInfo is the hub's TUIC block. Absent optional fields are their
// zero value.
type TUICServerInfo struct {
	RemoteHost string `json:"remoteHost"`
	RemoteIP   string `json:"remoteIp,omitempty"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	Password   string `json:"password"`
	ServerName string `json:"serverName,omitempty"`
	PinSHA256  string `json:"pinSha256,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
}

// TUICProfileBlock is what the daemon gets; the omitempty fields are absent,
// not zero, when unset.
type TUICProfileBlock struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	UUID       string `json:"uuid"`
	Password   string `json:"password"`
	ServerName string `json:"serverName,omitempty"`
	PinSHA256  string `json:"pinSha256,omitempty"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
}

// BuildTUICProfile builds the daemon block. nodeIP is the node address the
// hub already named (cloak.remoteHost).
func BuildTUICProfile(tuic TUICServerInfo, nodeIP string) TUICProfileBlock {
	remoteIP := clientkit.JSTrim(tuic.RemoteIP)
	hubHost := clientkit.JSTrim(tuic.RemoteHost)
	remoteHost := nodeIP
	if clientkit.IsIPLiteral(remoteIP) {
		remoteHost = remoteIP
	} else if clientkit.IsIPLiteral(hubHost) {
		remoteHost = hubHost
	}
	serverName := clientkit.JSTrim(tuic.ServerName)
	if serverName == "" && !clientkit.IsIPLiteral(hubHost) {
		serverName = hubHost
	}
	return TUICProfileBlock{
		LocalPort:  0,
		RemoteHost: remoteHost,
		RemotePort: tuic.RemotePort,
		UUID:       tuic.UUID,
		Password:   tuic.Password,
		ServerName: serverName,
		PinSHA256:  tuic.PinSHA256,
		TargetHost: tuic.TargetHost,
		TargetPort: tuic.TargetPort,
	}
}
