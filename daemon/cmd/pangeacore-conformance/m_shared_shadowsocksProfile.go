package main

import "github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"

// src/shared/shadowsocksProfile.ts -> daemon/internal/clientkit/profile/shadowsocks.go
func init() {
	registerPure("shared/shadowsocksProfile.isShadowsocksServerInfo", func(a []any) (any, error) {
		return profile.IsShadowsocksServerInfo(arg(a, 0)), nil
	})
	registerPure("shared/shadowsocksProfile.buildShadowsocksProfile", func(a []any) (any, error) {
		var shadowsocks profile.ShadowsocksServerInfo
		if err := decodeInto(a, 0, &shadowsocks); err != nil {
			return nil, err
		}
		return profile.BuildShadowsocksProfile(shadowsocks, str(a, 1)), nil
	})
}
