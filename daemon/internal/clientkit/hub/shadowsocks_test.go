package hub

import (
	"encoding/base64"
	"testing"
)

func ssNode(host string) map[string]any {
	return map[string]any{"remoteHost": host, "remotePort": 8489.0, "method": "2022-blake3-aes-128-gcm", "password": "MTIzNDU2Nzg5MGFiY2RlZg=="}
}

func TestIsHubShadowsocksCreds(t *testing.T) {
	if !IsHubShadowsocksCreds(ssNode("192.0.2.10")) {
		t.Fatal("a complete block must pass")
	}
	for name, mutate := range map[string]func(map[string]any){
		"fractional port": func(m map[string]any) { m["remotePort"] = 8489.5 },
		"string port":     func(m map[string]any) { m["remotePort"] = "8489" },
		"unknown cipher":  func(m map[string]any) { m["method"] = "rc4-md5" },
		"blank password":  func(m map[string]any) { m["password"] = " \t" },
	} {
		n := ssNode("192.0.2.10")
		mutate(n)
		if IsHubShadowsocksCreds(n) {
			t.Errorf("%s must be rejected", name)
		}
	}
	if !IsHubShadowsocksCreds(defaultHubShadowsocks[0]) {
		t.Fatal("a Go struct is checked the same way")
	}
}

func TestMergeAdvertisedCredsTrims(t *testing.T) {
	padded := ssNode(" 192.0.2.10\n")
	padded["password"] = " MTIzNDU2Nzg5MGFiY2RlZg==\t"
	merged, ok := MergeAdvertisedCreds(nil, []any{padded, ssNode("192.0.2.10")})
	if !ok || len(merged) != 1 || merged[0].RemoteHost != "192.0.2.10" || merged[0].Password != "MTIzNDU2Nzg5MGFiY2RlZg==" {
		t.Fatalf("merge = %+v, %v", merged, ok)
	}
}

func TestDefaultHubShadowsocksKeys(t *testing.T) {
	for _, c := range DefaultHubShadowsocks() {
		key, err := base64.StdEncoding.DecodeString(c.Password)
		if err != nil || len(key) != 16 || !IsHubShadowsocksCreds(c) {
			t.Errorf("%s: unusable shipped node", c.RemoteHost)
		}
	}
	seeded := SeedCachedCreds(nil)
	seeded[0].Password = "mutated"
	if defaultHubShadowsocks[0].Password == "mutated" {
		t.Fatal("SeedCachedCreds must hand out copies")
	}
}
