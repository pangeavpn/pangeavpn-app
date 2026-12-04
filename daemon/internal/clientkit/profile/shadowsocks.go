package profile

// Port of src/shared/shadowsocksProfile.ts: the daemon-facing Shadowsocks
// profile block, out of pangeaApiClient so it is testable without electron.

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// ShadowsocksServerInfo is the hub's Shadowsocks block. Absent optional
// fields are their zero value.
type ShadowsocksServerInfo struct {
	RemoteHost string `json:"remoteHost"`
	RemoteIP   string `json:"remoteIp,omitempty"`
	RemotePort int    `json:"remotePort"`
	Method     string `json:"method"`
	Password   string `json:"password"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
	UDPOverTCP bool   `json:"udpOverTcp,omitempty"`
}

// ShadowsocksProfileBlock is what the daemon gets. The omitempty fields are
// absent, not zero, when unset: the daemon applies its own defaults.
type ShadowsocksProfileBlock struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	Method     string `json:"method"`
	Password   string `json:"password"`
	TargetHost string `json:"targetHost,omitempty"`
	TargetPort int    `json:"targetPort,omitempty"`
	UDPOverTCP bool   `json:"udpOverTcp,omitempty"`
}

// IsShadowsocksServerInfo is the shape check for a block that arrives
// outside the validated server list.
func IsShadowsocksServerInfo(value any) bool {
	s, isObject := value.(map[string]any)
	if !isObject {
		return false
	}
	port, isNumber := shadowsocksNumber(s["remotePort"])
	method, methodOK := s["method"].(string)
	password, passwordOK := s["password"].(string)
	return isNumber &&
		clientkit.IsJSInteger(port) &&
		port > 0 &&
		port <= 65535 &&
		methodOK &&
		method != "" &&
		passwordOK &&
		password != ""
}

// shadowsocksNumber is `typeof v === "number"`, accepting Go's integers from Go callers.
func shadowsocksNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float32:
		return float64(n), true
	}
	return 0, false
}

// BuildShadowsocksProfile builds the daemon block. nodeIP is the node
// address the hub already named (cloak.remoteHost).
func BuildShadowsocksProfile(shadowsocks ShadowsocksServerInfo, nodeIP string) ShadowsocksProfileBlock {
	// Dial the IP, never a domain: a lookup leaks the node to a third-party
	// resolver and is impossible behind an engaged Lockdown lock.
	remoteHost := clientkit.JSTrim(shadowsocks.RemoteIP)
	if remoteHost == "" {
		remoteHost = nodeIP
	}
	return ShadowsocksProfileBlock{
		LocalPort:  0,
		RemoteHost: remoteHost,
		RemotePort: shadowsocks.RemotePort,
		Method:     shadowsocks.Method,
		Password:   shadowsocks.Password,
		// targetHost/targetPort stay absent unless the hub named them, so the
		// daemon applies its own 127.0.0.1:51820 default.
		TargetHost: shadowsocks.TargetHost,
		TargetPort: shadowsocks.TargetPort,
		UDPOverTCP: shadowsocks.UDPOverTCP,
	}
}
