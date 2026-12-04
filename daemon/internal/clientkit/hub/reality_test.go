package hub

import "testing"

func realityNode(host string) map[string]any {
	return map[string]any{
		"remoteHost": host, "remotePort": 443.0,
		"uuid":       "2c1f6f1e-5d0a-4a57-9b1e-3f5f0b8a9c11",
		"publicKey":  "dYchF-wg15LxDwTaiRObrl-RYukvcihh-wC6vnJI2To",
		"shortId":    "8d3c2b1a0f9e8d7c",
		"serverName": "swdist.apple.com",
	}
}

func TestIsHubRealityCreds(t *testing.T) {
	if !IsHubRealityCreds(realityNode("192.0.2.10")) {
		t.Fatal("a complete block must pass")
	}
	for name, mutate := range map[string]func(map[string]any){
		"hostname":          func(m map[string]any) { m["remoteHost"] = "reality.example.com" },
		"leading zero":      func(m map[string]any) { m["remoteHost"] = "010.0.2.10" },
		"padded base64":     func(m map[string]any) { m["publicKey"] = "dYchF+wg15LxDwTaiRObrl/RYukvcihh+wC6vnJI2To" },
		"odd short id":      func(m map[string]any) { m["shortId"] = "abc" },
		"ip server name":    func(m map[string]any) { m["serverName"] = "192.0.2.10" },
		"number name":       func(m map[string]any) { m["serverName"] = 5.0 },
		"missing name":      func(m map[string]any) { delete(m, "serverName") },
		"fractional port":   func(m map[string]any) { m["remotePort"] = 443.5 },
		"kelvin in shortId": func(m map[string]any) { m["shortId"] = "\u212a\u212a" },
	} {
		n := realityNode("192.0.2.10")
		mutate(n)
		if IsHubRealityCreds(n) {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestRestoreRealityCredsNormalizes(t *testing.T) {
	padded := realityNode(" 192.0.2.10 ")
	padded["uuid"] = " 2C1F6F1E-5D0A-4A57-9B1E-3F5F0B8A9C11"
	padded["shortId"] = "8D3C2B1A0F9E8D7C "
	padded["serverName"] = " SWDIST.apple.com"
	got := RestoreRealityCreds([]any{padded, realityNode("192.0.2.10")})
	want := HubRealityCreds{RemoteHost: "192.0.2.10", RemotePort: 443, UUID: "2c1f6f1e-5d0a-4a57-9b1e-3f5f0b8a9c11",
		PublicKey: "dYchF-wg15LxDwTaiRObrl-RYukvcihh-wC6vnJI2To", ShortID: "8d3c2b1a0f9e8d7c", ServerName: "swdist.apple.com"}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("restore = %+v", got)
	}
	for _, c := range DefaultHubReality() {
		if !IsHubRealityCreds(c) {
			t.Errorf("shipped node %s is unusable", c.RemoteHost)
		}
	}
}
