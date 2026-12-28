package wg

import (
	"slices"
	"testing"
)

// Captured on macOS 26 with Tailscale's app installed, plus a disabled service and an awkward name.
const serviceOrder = `An asterisk (*) denotes that a network service is disabled.
(1) Ethernet
(Hardware Port: Ethernet, Device: en0)

(2) Tailscale
(Hardware Port: io.tailscale.ipn.macsys, Device: )

(*) Thunderbolt Bridge
(Hardware Port: Thunderbolt Bridge, Device: bridge0)

(3) Office (2) VPN
(Hardware Port: L2TP, Device: )

`

func TestDarwinServicesLeaveOutTailscalesAndDisabledOnes(t *testing.T) {
	if got, want := parseDarwinServiceOrder(serviceOrder), []string{"Ethernet", "Office (2) VPN"}; !slices.Equal(got, want) {
		t.Fatalf("services = %q, want %q", got, want)
	}
	if got := parseDarwinServiceOrder("** Error: could not open the network configuration\n"); len(got) != 0 {
		t.Fatalf("services = %q from an error", got)
	}
}
