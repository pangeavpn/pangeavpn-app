package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/diag"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// src/main/diagnosticsRedact.ts -> daemon/desktopcore/diag/redact.go
func init() {
	registerPure("main/diagnosticsRedact.isKeptIpv4", func(a []any) (any, error) {
		return diag.IsKeptIPv4(str(a, 0)), nil
	})
	registerPure("main/diagnosticsRedact.isKeptIpv6", func(a []any) (any, error) {
		return diag.IsKeptIPv6(str(a, 0)), nil
	})
	registerPure("main/diagnosticsRedact.redactDiagnostics", func(a []any) (any, error) {
		// An omitted homeDir means the current user's, as the TS default does.
		if arg(a, 1) == clientkit.Undefined {
			return diag.RedactDiagnostics(str(a, 0)), nil
		}
		return diag.RedactDiagnosticsWithHome(str(a, 0), str(a, 1)), nil
	})
}
