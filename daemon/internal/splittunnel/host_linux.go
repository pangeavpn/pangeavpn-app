package splittunnel

import (
	"net"
	"os"
	"strconv"
	"strings"

	"golang.zx2c4.com/wireguard/tun"
)

// hostTTL is the TTL this machine gives its own packets. One it forwards for a container, a VM or
// a hotspot client has been counted down by at least one.
func hostTTL() uint8 {
	if b, err := os.ReadFile("/proc/sys/net/ipv4/ip_default_ttl"); err == nil {
		if n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 8); err == nil && n > 0 {
			return uint8(n)
		}
	}
	return 64
}

// tunIndex is the interface the engine's packets come from. A socket tied to it is only found by name.
func tunIndex(dev tun.Device) int {
	name, err := dev.Name()
	if err != nil {
		return 0
	}
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return 0
	}
	return ifc.Index
}
