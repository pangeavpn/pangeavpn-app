package platform

import (
	"net/netip"
	"slices"
	"strings"
)

// A Tailscale client beside the VPN works in two halves: apps reach the tailnet through
// Tailscale's own interface, and what that sends must leave through our tunnel. The lock
// permits the first half here; package wg routes the second.

// TailscaleInterface is the name tailscaled gives its device on Linux; see TailscaleLUID for Windows.
const TailscaleInterface = "tailscale0"

// tailscaleDestinations is all the lock lets into Tailscale's interface: tailnet addresses,
// and the private networks its subnet routers offer. Never a public address, or a Tailscale
// exit node would take the VPN's place, and our own transport would loop through it.
var tailscaleDestinations = []netip.Prefix{
	cgnatPrefix,
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

// tailscaleDestinationV6 is the range every tailnet's IPv6 addresses come from. Names resolve
// to both families, so with it blocked each connection would first wait out IPv6.
var tailscaleDestinationV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")

// tailscaled on Linux marks the sockets it opens itself. Package wg sends those into the tunnel, but
// where the lock opens the LAN they still get there directly, which is good for peers in the house.
const (
	tailscaleMark     = "0x80000"
	tailscaleMarkMask = "0xff0000"
)

// portMappingPorts are where it asks the home router for a port mapping: UPnP discovery, and NAT-PMP
// or PCP. The answer holds the user's real public address, which it then tells its servers and peers.
// UPnP itself runs over TCP, on a port each router picks and with no new discovery to renew a
// mapping, so the lock drops these ports and all of tailscaled's own TCP to the LAN.
var portMappingPorts = []string{"1900", "5351"}

// TailscaleMayCarry reports whether the lock lets an IPv4 address into Tailscale's interface.
func TailscaleMayCarry(dst netip.Addr) bool {
	return slices.ContainsFunc(tailscaleDestinations, func(p netip.Prefix) bool { return p.Contains(dst) })
}

func tailscaleDestinationList(sep string) string {
	out := make([]string, 0, len(tailscaleDestinations))
	for _, dst := range tailscaleDestinations {
		out = append(out, dst.String())
	}
	return strings.Join(out, sep)
}
