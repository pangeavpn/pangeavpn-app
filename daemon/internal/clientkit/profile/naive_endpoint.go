package profile

// Port of src/shared/naiveEndpoint.ts.

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// NaiveEndpointInput is what the hub sent for naive. The engine MAPs
// serverName to remoteHost, so remoteHost must end up an address, not a
// domain. Absent optional fields are "".
type NaiveEndpointInput struct {
	RemoteHost string `json:"remoteHost"`
	RemoteIP   string `json:"remoteIp,omitempty"`
	ServerName string `json:"serverName,omitempty"`
}

// NaiveEndpoint splits the naive endpoint into the address to dial and the TLS name.
type NaiveEndpoint struct {
	// RemoteHost is what the engine connects to — an address, not a name to look up.
	RemoteHost string `json:"remoteHost"`
	// ServerName is the SNI/certificate name, kept as the node's naive domain.
	ServerName string `json:"serverName"`
}

func naiveFirstNonBlank(values ...string) string {
	for _, value := range values {
		if trimmed := clientkit.JSTrim(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// ResolveNaiveEndpoint picks the dial address and SNI. nodeIP is the node
// address the hub already named (cloak.remoteHost).
func ResolveNaiveEndpoint(naive NaiveEndpointInput, nodeIP string) NaiveEndpoint {
	host := naiveFirstNonBlank(naive.RemoteHost)
	// nodeIp is the last resort so serverName is never blank even when the hub
	// names neither a domain nor a per-transport IP.
	serverName := naiveFirstNonBlank(naive.ServerName, host, nodeIP)
	perTransportIP := naiveFirstNonBlank(naive.RemoteIP)

	// remoteIp first, same precedence as Reality/Hysteria2, but only if it's an address.
	if perTransportIP != "" && clientkit.IsIPLiteral(perTransportIP) {
		return NaiveEndpoint{RemoteHost: perTransportIP, ServerName: serverName}
	}

	// Already an address — dial it as given rather than substituting the node.
	if clientkit.IsIPLiteral(host) {
		return NaiveEndpoint{RemoteHost: host, ServerName: serverName}
	}

	// Otherwise the shared node; hostname only as a last resort.
	return NaiveEndpoint{RemoteHost: naiveFirstNonBlank(nodeIP, host), ServerName: serverName}
}
