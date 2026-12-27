package splittunnel

import (
	"os"
	"strconv"
	"strings"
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
