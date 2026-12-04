package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"

// src/shared/anytlsProfile.ts -> daemon/internal/clientkit/profile/anytls.go
func init() {
	registerPure("shared/anytlsProfile.buildAnyTLSProfile", func(a []any) (any, error) {
		var anytls profile.AnyTLSServerInfo
		if err := decodeInto(a, 0, &anytls); err != nil {
			return nil, err
		}
		return profile.BuildAnyTLSProfile(anytls, str(a, 1)), nil
	})
}
