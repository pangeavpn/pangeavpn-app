package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"

// src/shared/naiveEndpoint.ts -> daemon/internal/clientkit/profile/naive_endpoint.go
func init() {
	registerPure("shared/naiveEndpoint.resolveNaiveEndpoint", func(a []any) (any, error) {
		var naive profile.NaiveEndpointInput
		if err := decodeInto(a, 0, &naive); err != nil {
			return nil, err
		}
		return profile.ResolveNaiveEndpoint(naive, str(a, 1)), nil
	})
}
