package platform

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"
)

// stubHostLookup answers every lookup of the test with what answer returns, from an empty cache.
func stubHostLookup(t *testing.T, answer func(host string) []string) {
	t.Helper()
	original := lookupIPUncached
	clear := func() {
		for _, m := range []*sync.Map{&hostAnswers, &hostFailures} {
			m.Clear()
		}
	}
	clear()
	t.Cleanup(func() { lookupIPUncached = original; clear() })
	lookupIPUncached = func(_ context.Context, host string) ([]net.IP, error) {
		var ips []net.IP
		for _, ip := range answer(host) {
			ips = append(ips, net.ParseIP(ip))
		}
		return ips, nil
	}
}

func refuseAddress(t *testing.T, refused string) {
	t.Helper()
	original := RefusedAddress
	t.Cleanup(func() { RefusedAddress = original })
	RefusedAddress = func(addr netip.Addr) bool { return addr == netip.MustParseAddr(refused) }
}

// The network chooses what a name answers, and every address of the answer is opened to every app.
func TestResolveEndpointHosts_PermitsOnlyPublicAnswersThatAreNoResolver(t *testing.T) {
	isolateStateDir(t)
	refuseAddress(t, "9.9.9.9")
	stubHostLookup(t, func(string) []string {
		return []string{"192.168.50.1", "100.100.100.100", "0.0.0.0", "224.0.0.251", "169.254.1.1", "127.0.0.1", "9.9.9.9", "203.0.113.5"}
	})

	ips, err := resolveEndpointHosts(context.Background(), []string{"node.example"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"203.0.113.5"}; !slices.Equal(ips, want) {
		t.Errorf("resolveEndpointHosts() = %v, want %v", ips, want)
	}
}

func TestResolveEndpointHosts_CapsWhatOneNameOpens(t *testing.T) {
	isolateStateDir(t)
	stubHostLookup(t, func(string) []string {
		answer := []string{"2001:db8::1"}
		for i := range 70 {
			answer = append(answer, fmt.Sprintf("203.0.113.%d", i+1))
		}
		return answer
	})

	ips, err := resolveEndpointHosts(context.Background(), []string{"node.example"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ips) != hostAnswerCap || slices.Contains(ips, "2001:db8::1") {
		t.Errorf("one name opened %d addresses (%v), want %d, IPv4 first", len(ips), ips, hostAnswerCap)
	}
}

// Addresses handed over as such pass the same test. Refusing them all still arms the lock: an
// idle Lockdown must not stay open because the hub's address was wrong.
func TestResolveEndpointHosts_RefusesLiteralsNoServerHas(t *testing.T) {
	isolateStateDir(t)
	refuseAddress(t, "9.9.9.9")

	ips, err := resolveEndpointHosts(context.Background(), []string{"192.168.50.1", "9.9.9.9", "203.0.113.7"})
	if err != nil || !slices.Equal(ips, []string{"203.0.113.7"}) {
		t.Errorf("resolveEndpointHosts() = %v, %v; want only the public address", ips, err)
	}
	if ips, err := resolveEndpointHosts(context.Background(), []string{"192.168.50.1"}); err != nil || len(ips) != 0 {
		t.Errorf("resolveEndpointHosts() = %v, %v; want a lock without permits", ips, err)
	}
}

func TestResolveEndpointHosts_FiltersThePersistedOnes(t *testing.T) {
	isolateStateDir(t)
	refuseAddress(t, "9.9.9.9")
	if err := saveKillSwitchState(KillSwitchState{Active: true, EndpointIPs: []string{"192.168.50.1", "203.0.113.9", "9.9.9.9"}, Version: KillSwitchStateVersion}); err != nil {
		t.Fatal(err)
	}
	stubHostLookup(t, func(string) []string { return nil })

	ips, err := resolveEndpointHosts(context.Background(), []string{"blocked.example", "203.0.113.5"})
	if want := []string{"203.0.113.5", "203.0.113.9"}; err != nil || !slices.Equal(ips, want) {
		t.Errorf("resolveEndpointHosts() = %v, %v; want %v", ips, err, want)
	}
}

// A captive portal answers every name with itself. Kept as good, that answer held the CDN back for
// more than five minutes after the user signed in.
func TestCachedLookupIP_AnAnswerWithoutAPublicAddressIsAFailure(t *testing.T) {
	answer := []string{"10.0.0.1"}
	stubHostLookup(t, func(string) []string { return answer })

	if ips, err := CachedLookupIP(context.Background(), "edge.example"); err == nil {
		t.Fatalf("CachedLookupIP() = %v, want a failure on the portal's own address", ips)
	}
	answer = []string{"104.21.24.200"}
	hostFailures.Store("edge.example", time.Now().Add(-hostFailureHold))
	ips, err := CachedLookupIP(context.Background(), "edge.example")
	if err != nil || len(ips) != 1 || ips[0].String() != "104.21.24.200" {
		t.Errorf("CachedLookupIP() after signing in = %v, %v; want the edge", ips, err)
	}
}

// The portal's answer must not push out the good one either.
func TestCachedLookupIP_KeepsTheLastGoodAnswerBehindAPortal(t *testing.T) {
	stubHostLookup(t, func(string) []string { return []string{"10.0.0.1"} })
	hostAnswers.Store("edge.example", hostAnswer{ips: []net.IP{net.ParseIP("104.21.24.200")}, at: time.Now().Add(-hostAnswerFresh)})

	if _, err := lookupAndStore(context.Background(), "edge.example"); err == nil {
		t.Fatal("the refresh took the portal's answer")
	}
	if ips, err := CachedLookupIP(context.Background(), "edge.example"); err != nil || len(ips) != 1 {
		t.Errorf("CachedLookupIP() = %v, %v; want the answer from before the portal", ips, err)
	}
}

// The user may set a resolver after a name answered with its address.
func TestCachedLookupIP_ChecksACachedAnswerAgainstTheResolversOfNow(t *testing.T) {
	stubHostLookup(t, func(string) []string { return []string{"9.9.9.9", "203.0.113.5"} })
	if ips, err := CachedLookupIP(context.Background(), "node.example"); err != nil || len(ips) != 2 {
		t.Fatalf("CachedLookupIP() = %v, %v", ips, err)
	}
	refuseAddress(t, "9.9.9.9")
	if ips, err := CachedLookupIP(context.Background(), "node.example"); err != nil || len(ips) != 1 || ips[0].String() != "203.0.113.5" {
		t.Errorf("CachedLookupIP() = %v, %v; want the resolver left out", ips, err)
	}
}
