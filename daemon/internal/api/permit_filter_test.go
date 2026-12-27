package api

import (
	"context"
	"net/netip"
	"slices"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
)

// Without a session the lock opens the stored hub addresses to every app. A router, a resolver or
// a shared edge among them would let lookups out for as long as Lockdown is on.
func TestIdleLock_RefusesWhatASessionRefuses(t *testing.T) {
	profile := cdnEdgeProfile(testCDNEdgeIP)
	profile.Cloak.RemoteHost = "192.0.2.50"
	profile.WireGuard.DNS = []string{"9.9.9.9"}
	profile.WireGuard.BypassHosts = []string{"192.168.50.1", "10.10.0.1", "0.0.0.0", "9.9.9.9", testCDNEdgeIP, "203.0.113.7"}
	other := testProfile()
	other.ID = "other"
	other.WireGuard.DNS = []string{"149.112.112.112"}
	other.WireGuard.BypassHosts = []string{"9.9.9.9", "149.112.112.112"}
	want := []string{"203.0.113.7"}
	ctx := context.Background()

	for name, arm := range map[string]func(*Service, *fakeKillSwitch) error{
		"engaged": func(svc *Service, _ *fakeKillSwitch) error { return svc.EngageKillSwitch(ctx, "", false) },
		"kept after a disconnect": func(svc *Service, ks *fakeKillSwitch) error {
			ks.active = true
			return svc.Disconnect(ctx, true)
		},
		"after a restart": func(svc *Service, _ *fakeKillSwitch) error {
			stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true})
			svc.reconcilePersistedKillSwitch(ctx)
			return nil
		},
		"asked for by the app": func(svc *Service, ks *fakeKillSwitch) error {
			ks.active = true
			stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true})
			return svc.PermitHosts(ctx, profile.WireGuard.BypassHosts)
		},
		"the app without an address": func(svc *Service, ks *fakeKillSwitch) error {
			ks.active = true
			stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true})
			return svc.PermitHosts(ctx, nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			ks := &fakeKillSwitch{}
			svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile, other)
			if err := arm(svc, ks); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(ks.enableEndpoints, want) {
				t.Errorf("Enable() endpoints = %v, want %v", ks.enableEndpoints, want)
			}
		})
	}
}

func TestPermitHosts_SaysNoWhenNothingMayBePermitted(t *testing.T) {
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true})

	if err := svc.PermitHosts(context.Background(), []string{"192.168.50.1"}); err == nil {
		t.Error("PermitHosts() = nil for a LAN address, want a refusal")
	}
	if ks.enableCount != 0 {
		t.Errorf("Enable() called %d times with %v, want the lock untouched", ks.enableCount, ks.enableEndpoints)
	}
}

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
