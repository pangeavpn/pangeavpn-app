package profile

// Port of src/shared/wssProfile.ts.

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// WSSProfileBlock is the daemon-facing block, state.WSSProfile on the daemon
// side: VMess over a WebSocket over TLS straight to the node, no CDN.
// TargetHost/TargetPort are the daemon's to set under a hop; the hub never
// names them. UserAgent is absent, not blank, when unset.
type WSSProfileBlock struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	// RemotePort is `wss.remotePort || 443`: whatever truthy value the hub
	// sent (a number), else 443.
	RemotePort any    `json:"remotePort"`
	UUID       string `json:"uuid"`
	ServerName string `json:"serverName"`
	Path       string `json:"path"`
	UserAgent  string `json:"userAgent,omitempty"`
}

// BuildWSSProfile reads the hub's wss block (remoteHost is the node's
// address; serverName its own hostname, whose public certificate carries the
// session through networks that inspect TLS). Not ok (TS: undefined) unless
// the block can be dialled as given, so the picker and the profile agree on
// which nodes offer wss.
//
// wss is the block as decoded JSON: a map, a *clientkit.OrderedJSObject or a
// clientkit.JSObject; anything else has none of its fields.
func BuildWSSProfile(wss any) (WSSProfileBlock, bool) {
	if !clientkit.JSTruthy(wss) || !isJSObject(wss) {
		return WSSProfileBlock{}, false
	}
	// An address only: resolving the node's name outside the tunnel tells the
	// network which server this is, and an engaged Lockdown lock blocks the
	// lookup anyway.
	remoteHost := trimmedString(jsGet(wss, "remoteHost"))
	if !clientkit.IsIPLiteral(remoteHost) {
		return WSSProfileBlock{}, false
	}
	// The node's certificate is issued to its name; an address here fails
	// verification.
	serverName := trimmedString(jsGet(wss, "serverName"))
	if serverName == "" || clientkit.IsIPLiteral(serverName) {
		return WSSProfileBlock{}, false
	}
	uuid := trimmedString(jsGet(wss, "uuid"))
	if uuid == "" {
		return WSSProfileBlock{}, false
	}
	path := trimmedString(jsGet(wss, "path"))
	if path == "" {
		path = "/"
	}
	// Verbatim when it is more than whitespace, else left out.
	userAgent := ""
	if ua, ok := jsGet(wss, "userAgent").(string); ok && clientkit.JSTrim(ua) != "" {
		userAgent = ua
	}
	var remotePort any = 443.0
	if port := jsGet(wss, "remotePort"); clientkit.JSTruthy(port) {
		remotePort = port
	}
	return WSSProfileBlock{
		LocalPort:  0,
		RemoteHost: remoteHost,
		RemotePort: remotePort,
		UUID:       uuid,
		ServerName: serverName,
		Path:       path,
		UserAgent:  userAgent,
	}, true
}

// trimmedString is `typeof v === "string" ? v.trim() : ""`.
func trimmedString(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return clientkit.JSTrim(s)
}

// isJSObject is `typeof v === "object"` for a non-null decoded JSON value.
func isJSObject(v any) bool {
	switch v.(type) {
	case map[string]any, *clientkit.OrderedJSObject, clientkit.JSObject, []any:
		return true
	}
	return false
}

// jsGet is `v.key` on a decoded JSON value: undefined when v has no such
// property (or is not an object at all).
func jsGet(v any, key string) any {
	switch o := v.(type) {
	case map[string]any:
		if value, ok := o[key]; ok {
			return value
		}
	case *clientkit.OrderedJSObject:
		if o != nil {
			if value, ok := o.Get(key); ok {
				return value
			}
		}
	case clientkit.JSObject:
		for _, p := range o {
			if p.Key == key {
				return p.Value
			}
		}
	}
	return clientkit.Undefined
}
