//go:build windows && (amd64 || arm64)

package platform

import (
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The real BFE must answer for each filter of the lock, or every health tick would rebuild a lock
// that is whole; and one removed over another handle, as by another program, must come back.
func TestLiveWFPReassertPutsARemovedFilterBack(t *testing.T) {
	requireLive(t)
	isolateStateDir(t)
	other, err := wfpOpen()
	if err != nil {
		t.Fatal(err)
	}
	defer other.close()

	ks := NewKillSwitch()
	defer func() {
		if err := ks.Clear(t.Context()); err != nil {
			t.Errorf("clear: %v", err)
		}
	}()
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, true, false); err != nil {
		t.Fatal(err)
	}
	reassert := func(after string, want bool) {
		t.Helper()
		if restored, err := ks.(Reasserter).Reassert(t.Context()); err != nil || restored != want {
			t.Fatalf("%s: Reassert = %v, %v; want %v", after, restored, err, want)
		}
	}
	reassert("a fresh lock", false)
	for _, step := range persistentLockFilters {
		if err := other.deleteFilterByKey(step.key); err != nil {
			t.Fatalf("remove %q: %v", step.name, err)
		}
		reassert(step.name+" removed", true)
		if live, err := other.filterExistsByKey(step.key); err != nil || !live {
			t.Fatalf("%q did not come back (%v)", step.name, err)
		}
	}
	reassert("the last rebuild", false)
	if err := liveDial(liveTarget + ":443"); err == nil {
		t.Errorf("%s was reached through the rebuilt lock", liveTarget)
	}

	if err := ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	reassert("a Clear", false)
	for _, step := range persistentLockFilters {
		if live, err := other.filterExistsByKey(step.key); err != nil || live {
			t.Fatalf("%q is there after a Clear (%v)", step.name, err)
		}
	}
}

// liveRefused says whether the filter engine turned a connection down. Nobody answering is something else.
func liveRefused(network, addr string) bool {
	conn, err := net.DialTimeout(network, addr, time.Second)
	if err == nil {
		conn.Close()
	}
	return errors.Is(err, windows.WSAEACCES)
}

// liveLinkLocalV6 is an address nobody has, on a card that speaks IPv6. Runners have no other IPv6.
func liveLinkLocalV6(t *testing.T) string {
	t.Helper()
	cards, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, card := range cards {
		if card.Flags&net.FlagUp == 0 || card.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := card.Addrs()
		for _, addr := range addrs {
			if ip, ok := addr.(*net.IPNet); ok && ip.IP.To4() == nil && ip.IP.IsLinkLocalUnicast() {
				return fmt.Sprintf("[fe80::c0de:1%%%d]:443", card.Index)
			}
		}
	}
	t.Fatal("no card has an IPv6 address")
	return ""
}

// What the lock refuses on the network card, by address and by port, with and without Allow LAN.
func TestLiveWFPLockRefusesOnTheCard(t *testing.T) {
	requireLive(t)
	isolateStateDir(t)
	const private, tailnet = "10.255.254.9", "100.64.0.9"
	v6 := liveLinkLocalV6(t)
	type dial struct {
		network, addr  string
		withLAN, noLAN bool // refused
	}
	dials := []dial{
		{"tcp4", liveTarget + ":443", true, true},
		{"tcp4", private + ":443", false, true},
		{"tcp4", tailnet + ":443", false, true},
		{"tcp4", private + ":53", true, true},
		{"tcp4", private + ":853", true, true},
		{"tcp6", v6, true, true}, // the LAN permits are IPv4 only
	}
	check := func(state string, want func(dial) bool) {
		t.Helper()
		for _, d := range dials {
			if got := liveRefused(d.network, d.addr); got != want(d) {
				t.Errorf("%s: %s refused = %v, want %v", state, d.addr, got, want(d))
			}
		}
	}
	check("no lock", func(dial) bool { return false })

	ks := NewKillSwitch()
	defer func() {
		if err := ks.Clear(t.Context()); err != nil {
			t.Errorf("clear: %v", err)
		}
	}()
	for _, allowLAN := range []bool{true, false} {
		if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, allowLAN, false); err != nil {
			t.Fatal(err)
		}
		check(fmt.Sprintf("Allow LAN %v", allowLAN), func(d dial) bool {
			if allowLAN {
				return d.withLAN
			}
			return d.noLAN
		})
	}
	if err := ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("cleared", func(dial) bool { return false })
}
