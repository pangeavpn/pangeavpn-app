package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"

// src/shared/ipLiteral.ts -> daemon/internal/clientkit/iplit.go
func init() {
	registerPure("shared/ipLiteral.isIPv4Literal", func(a []any) (any, error) { return clientkit.IsIPv4Literal(str(a, 0)), nil })
	registerPure("shared/ipLiteral.isIPv6Literal", func(a []any) (any, error) { return clientkit.IsIPv6Literal(str(a, 0)), nil })
	registerPure("shared/ipLiteral.isIpLiteral", func(a []any) (any, error) { return clientkit.IsIPLiteral(str(a, 0)), nil })
}
