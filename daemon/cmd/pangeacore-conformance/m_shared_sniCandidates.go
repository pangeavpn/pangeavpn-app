package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"

// src/shared/sniCandidates.ts -> daemon/internal/clientkit/hub/snicandidates.go
func init() {
	registerPure("shared/sniCandidates.constants", func([]any) (any, error) {
		return map[string]any{"SNI_PROBE_CANDIDATES": hub.SNIProbeCandidates()}, nil
	})
}
