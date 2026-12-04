package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"

// src/shared/wireguardEndpoint.ts -> daemon/internal/clientkit/profile/wireguard_endpoint.go
func init() {
	registerPure("shared/wireguardEndpoint.parseNodeWireGuardEndpoint", func(a []any) (any, error) {
		if ep, ok := profile.ParseNodeWireGuardEndpoint(arg(a, 0)); ok {
			return ep, nil
		}
		return nil, nil
	})
	registerPure("shared/wireguardEndpoint.directWireGuardEndpoint", func(a []any) (any, error) {
		var hop *profile.WireGuardHop
		if m, isObject := arg(a, 1).(map[string]any); isObject {
			hop = &profile.WireGuardHop{}
			hop.WireguardPort, _ = m["wireguardPort"].(float64)
		}
		if ep, ok := profile.DirectWireGuardEndpoint(arg(a, 0), hop, str(a, 2)); ok {
			return ep, nil
		}
		return nil, nil
	})
}
