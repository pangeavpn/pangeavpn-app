//go:build !windows

package netwatch

import (
	"net"
	"net/netip"
)

// SystemInterfaces is os.networkInterfaces() as libuv builds it: only
// interfaces that are up and running (operationally up on Windows), each
// address with its family, printed without zone or prefix, and internal
// for a loopback interface. An address's family comes from the socket
// family it was reported under, so an IPv4-mapped IPv6 address stays IPv6
// as it does in Node.
func SystemInterfaces() Interfaces {
	out := Interfaces{}
	ifaces, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagRunning == 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			continue
		}
		internal := ifi.Flags&net.FlagLoopback != 0
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			addr, ok := nodeAddress(ipnet, internal)
			if !ok {
				continue
			}
			out[ifi.Name] = append(out[ifi.Name], addr)
		}
	}
	return out
}

func nodeAddress(ipnet *net.IPNet, internal bool) (Address, bool) {
	if len(ipnet.Mask) == net.IPv4len {
		ip4 := ipnet.IP.To4()
		if ip4 == nil {
			return Address{}, false
		}
		return Address{Family: "IPv4", Address: ip4.String(), Internal: internal}, true
	}
	ip16 := ipnet.IP.To16()
	if ip16 == nil {
		return Address{}, false
	}
	return Address{Family: "IPv6", Address: netip.AddrFrom16([16]byte(ip16)).String(), Internal: internal}, true
}
