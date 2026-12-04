package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// src/shared/cdnProfile.ts -> daemon/internal/clientkit/profile/cdn.go
func init() {
	registerPure("shared/cdnProfile.buildCDNProfile", func(a []any) (any, error) {
		var cdn profile.CDNServerInfo
		if err := decodeInto(a, 0, &cdn); err != nil {
			return nil, err
		}
		return profile.BuildCDNProfile(cdn), nil
	})
	registerPure("shared/cdnProfile.buildCDNWSProfile", func(a []any) (any, error) {
		var cdn profile.CDNServerInfo
		if err := decodeInto(a, 0, &cdn); err != nil {
			return nil, err
		}
		if block, ok := profile.BuildCDNWSProfile(cdn); ok {
			return block, nil
		}
		return clientkit.Undefined, nil
	})
}
