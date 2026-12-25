package netwatch

import (
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SystemInterfaces is os.networkInterfaces() from a single walk of the adapters.
// net.Interface.Addrs repeats the whole walk for every interface, and this
// runs every PollInterval for as long as the app does.
func SystemInterfaces() Interfaces {
	buf, ok := adapterWalk()
	if !ok {
		return Interfaces{}
	}
	return interfacesOf((*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])))
}

// adapterWalk is GetAdaptersAddresses into a buffer it says is large enough.
func adapterWalk() ([]byte, bool) {
	const flags = windows.GAA_FLAG_SKIP_ANYCAST | windows.GAA_FLAG_SKIP_MULTICAST | windows.GAA_FLAG_SKIP_DNS_SERVER
	size := uint32(15000) // the starting size Microsoft recommends
	for {
		buf := make([]byte, size)
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, flags, 0, (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0])), &size)
		if err == nil {
			return buf, size > 0
		}
		if err != windows.ERROR_BUFFER_OVERFLOW || size <= uint32(len(buf)) {
			return nil, false
		}
	}
}

func interfacesOf(first *windows.IpAdapterAddresses) Interfaces {
	out := Interfaces{}
	for a := first; a != nil; a = a.Next {
		if a.OperStatus != windows.IfOperStatusUp {
			continue
		}
		name := windows.UTF16PtrToString(a.FriendlyName)
		internal := a.IfType == windows.IF_TYPE_SOFTWARE_LOOPBACK
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			if addr, ok := socketAddress(u.Address, internal); ok {
				out[name] = append(out[name], addr)
			}
		}
	}
	return out
}

func socketAddress(sa windows.SocketAddress, internal bool) (Address, bool) {
	if sa.Sockaddr == nil {
		return Address{}, false
	}
	switch sa.Sockaddr.Addr.Family {
	case windows.AF_INET:
		if uintptr(sa.SockaddrLength) < unsafe.Sizeof(windows.RawSockaddrInet4{}) {
			return Address{}, false
		}
		ip := netip.AddrFrom4((*windows.RawSockaddrInet4)(unsafe.Pointer(sa.Sockaddr)).Addr)
		return Address{Family: "IPv4", Address: ip.String(), Internal: internal}, true
	case windows.AF_INET6:
		if uintptr(sa.SockaddrLength) < unsafe.Sizeof(windows.RawSockaddrInet6{}) {
			return Address{}, false
		}
		ip := netip.AddrFrom16((*windows.RawSockaddrInet6)(unsafe.Pointer(sa.Sockaddr)).Addr)
		return Address{Family: "IPv6", Address: ip.String(), Internal: internal}, true
	}
	return Address{}, false
}
