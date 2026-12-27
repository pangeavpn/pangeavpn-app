package api

import (
	"net/netip"
	"testing"
)

func TestIsStoredResolver(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.DNS = []string{" 9.9.9.9 "}
	other := testProfile()
	other.ID = "other"
	other.WireGuard.ConfigText = "[Interface]\nPrivateKey = YWJjZGVmZw==\nDNS = 149.112.112.112\n\n[Peer]\nPublicKey = eHl6MTIzNDU=\nEndpoint = 127.0.0.1:51820\nAllowedIPs = 0.0.0.0/0\n"
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile, other)

	for ip, want := range map[string]bool{"9.9.9.9": true, "::ffff:9.9.9.9": true, "149.112.112.112": true, "203.0.113.7": false} {
		if got := svc.IsStoredResolver(netip.MustParseAddr(ip)); got != want {
			t.Errorf("IsStoredResolver(%s) = %v, want %v", ip, got, want)
		}
	}
}
