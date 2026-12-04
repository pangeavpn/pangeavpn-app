package profile

import "testing"

// The behaviour is specified by src/shared/cdnProfile.test.ts, run against
// this package by apps/desktop/conformance; these cover what it leaves out.
func TestBuildCDNProfile(t *testing.T) {
	got := BuildCDNProfile(CDNServerInfo{RemoteHost: " 198.51.100.9 ", RemoteIP: "edge.example", UUID: "u", Path: "  ", ECH: " AEX= ", TargetPort: 51821})
	want := CDNProfileBlock{RemoteHost: "198.51.100.9", RemotePort: 443, UUID: "u", Path: "/", TargetPort: 51821, ECHConfig: "AEX="}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestBuildCDNWSProfile(t *testing.T) {
	if _, ok := BuildCDNWSProfile(CDNServerInfo{RemoteHost: "edge.example", Vmess: &CDNVmess{Path: "/m"}}); ok {
		t.Error("a VMess route without a uuid must leave cdnws out")
	}
	got, ok := BuildCDNWSProfile(CDNServerInfo{RemoteHost: "edge.example", UUID: "vless", Path: "/v", RemotePort: 8443, Vmess: &CDNVmess{UUID: "vmess"}})
	want := CDNProfileBlock{RemoteHost: "edge.example", RemotePort: 443, UUID: "vmess", ServerName: "edge.example", Path: "/"}
	if !ok || got != want {
		t.Errorf("got %+v, %v; want %+v", got, ok, want)
	}
}
