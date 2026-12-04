package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// src/shared/dns.ts -> daemon/internal/clientkit/dns.go
func init() {
	registerPure("shared/dns.normalizeCustomDns", func(a []any) (any, error) {
		if servers, ok := clientkit.NormalizeCustomDNS(arg(a, 0)); ok {
			return servers, nil
		}
		return nil, nil
	})
	registerPure("shared/dns.resolveWireGuardDns", func(a []any) (any, error) {
		var custom []string
		if list, ok := arg(a, 1).([]any); ok {
			custom = []string{}
			for _, v := range list {
				s, _ := v.(string)
				custom = append(custom, s)
			}
		}
		return clientkit.ResolveWireGuardDNS(str(a, 0), custom), nil
	})
}
