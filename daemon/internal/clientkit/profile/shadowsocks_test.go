package profile

import (
	"math"
	"testing"
)

// The builder is specified by src/shared/shadowsocksProfile.test.ts, run
// against this package by apps/desktop/conformance. Nothing tests the shape
// check there, so it is covered here.
func TestIsShadowsocksServerInfo(t *testing.T) {
	good := func() map[string]any {
		return map[string]any{"remotePort": 8488.0, "method": "aes-128-gcm", "password": "p"}
	}
	if !IsShadowsocksServerInfo(good()) {
		t.Error("a complete block must pass")
	}
	withInt := good()
	withInt["remotePort"] = 8488
	if !IsShadowsocksServerInfo(withInt) {
		t.Error("a Go int port must pass")
	}
	for name, mutate := range map[string]func(map[string]any){
		"port 0":          func(m map[string]any) { m["remotePort"] = 0.0 },
		"port 65536":      func(m map[string]any) { m["remotePort"] = 65536.0 },
		"fractional port": func(m map[string]any) { m["remotePort"] = 8488.5 },
		"NaN port":        func(m map[string]any) { m["remotePort"] = math.NaN() },
		"string port":     func(m map[string]any) { m["remotePort"] = "8488" },
		"no method":       func(m map[string]any) { delete(m, "method") },
		"empty password":  func(m map[string]any) { m["password"] = "" },
	} {
		m := good()
		mutate(m)
		if IsShadowsocksServerInfo(m) {
			t.Errorf("%s must fail", name)
		}
	}
	for _, v := range []any{nil, "x", []any{}, 8488.0} {
		if IsShadowsocksServerInfo(v) {
			t.Errorf("%#v must fail", v)
		}
	}
}

func TestBuildShadowsocksProfile(t *testing.T) {
	got := BuildShadowsocksProfile(ShadowsocksServerInfo{RemoteHost: "ss.example", RemoteIP: " 198.51.100.4 ", RemotePort: 8488, TargetPort: 51821}, "192.0.2.10")
	want := ShadowsocksProfileBlock{RemoteHost: "198.51.100.4", RemotePort: 8488, TargetPort: 51821}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
