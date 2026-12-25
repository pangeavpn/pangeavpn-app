package netwatch

import (
	"net"
	"net/netip"
	"reflect"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// netInterfaces is the list built from package net, which walks the adapters
// once more for every interface.
func netInterfaces(t *testing.T) Interfaces {
	t.Helper()
	out := Interfaces{}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, ifi := range ifaces {
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagRunning == 0 {
			continue
		}
		addrs, err := ifi.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			addr := Address{Family: "IPv4", Internal: ifi.Flags&net.FlagLoopback != 0}
			if len(ipnet.Mask) == net.IPv6len {
				addr.Family = "IPv6"
				addr.Address = netip.AddrFrom16([16]byte(ipnet.IP.To16())).String()
			} else {
				addr.Address = ipnet.IP.String()
			}
			out[ifi.Name] = append(out[ifi.Name], addr)
		}
	}
	return out
}

func TestOneWalkSeesWhatNetSees(t *testing.T) {
	var got, want Interfaces
	// An address may come or go between the two readings.
	for range 5 {
		got, want = SystemInterfaces(), netInterfaces(t)
		if reflect.DeepEqual(got, want) {
			return
		}
	}
	t.Fatalf("one walk = %v\nnet      = %v", got, want)
}

func socketAddr4(s string) windows.SocketAddress {
	sa := &windows.RawSockaddrAny{}
	*(*windows.RawSockaddrInet4)(unsafe.Pointer(sa)) = windows.RawSockaddrInet4{Family: windows.AF_INET, Addr: netip.MustParseAddr(s).As4()}
	return windows.SocketAddress{Sockaddr: (*syscall.RawSockaddrAny)(unsafe.Pointer(sa)), SockaddrLength: int32(unsafe.Sizeof(windows.RawSockaddrInet4{}))}
}

func socketAddr6(s string, zone uint32) windows.SocketAddress {
	sa := &windows.RawSockaddrAny{}
	*(*windows.RawSockaddrInet6)(unsafe.Pointer(sa)) = windows.RawSockaddrInet6{Family: windows.AF_INET6, Addr: netip.MustParseAddr(s).As16(), Scope_id: zone}
	return windows.SocketAddress{Sockaddr: (*syscall.RawSockaddrAny)(unsafe.Pointer(sa)), SockaddrLength: int32(unsafe.Sizeof(windows.RawSockaddrInet6{}))}
}

func adapter(name string, ifType, status uint32, addrs ...windows.SocketAddress) *windows.IpAdapterAddresses {
	a := &windows.IpAdapterAddresses{FriendlyName: windows.StringToUTF16Ptr(name), IfType: ifType, OperStatus: status}
	for i := len(addrs) - 1; i >= 0; i-- {
		a.FirstUnicastAddress = &windows.IpAdapterUnicastAddress{Next: a.FirstUnicastAddress, Address: addrs[i]}
	}
	return a
}

// Networks this machine is not on: IPv6 only, with a tunnel up, and off.
func TestInterfacesOfAnAdapterList(t *testing.T) {
	short := socketAddr6("2001:db8::9", 0)
	short.SockaddrLength = int32(unsafe.Sizeof(windows.RawSockaddrInet4{}))
	wifi := adapter("Wi-Fi", windows.IF_TYPE_IEEE80211, windows.IfOperStatusUp,
		socketAddr6("2001:db8:1:2::3", 0), socketAddr6("::ffff:192.0.2.1", 0), socketAddr6("fe80::1", 9), short, windows.SocketAddress{})
	wifi.FirstAnycastAddress = &windows.IpAdapterAnycastAddress{Address: socketAddr6("2001:db8:1:3::", 0)}
	adapters := []*windows.IpAdapterAddresses{
		wifi,
		adapter("PangeaTun", windows.IF_TYPE_TUNNEL, windows.IfOperStatusUp, socketAddr4("10.8.0.2"), socketAddr6("fd00::2", 0)),
		adapter("Ethernet", windows.IF_TYPE_ETHERNET_CSMACD, windows.IfOperStatusDown, socketAddr4("192.0.2.7")),
		adapter("Loopback", windows.IF_TYPE_SOFTWARE_LOOPBACK, windows.IfOperStatusUp, socketAddr4("127.0.0.1")),
	}
	for i := range adapters[:len(adapters)-1] {
		adapters[i].Next = adapters[i+1]
	}

	got := interfacesOf(adapters[0])
	want := Interfaces{
		"Wi-Fi": {
			{Family: "IPv6", Address: "2001:db8:1:2::3"},
			{Family: "IPv6", Address: "::ffff:192.0.2.1"},
			{Family: "IPv6", Address: "fe80::1"},
		},
		"PangeaTun": {{Family: "IPv4", Address: "10.8.0.2"}, {Family: "IPv6", Address: "fd00::2"}},
		"Loopback":  {{Family: "IPv4", Address: "127.0.0.1", Internal: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
	if sig := ComputeSignature(got); sig != "Wi-Fi:2001:db8:1:2|Wi-Fi:0:0:0:0" {
		t.Errorf("signature = %q", sig)
	}
	if none := interfacesOf(nil); len(none) != 0 {
		t.Errorf("no adapters gave %v", none)
	}
}

func BenchmarkSystemInterfaces(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		ComputeSignature(SystemInterfaces())
	}
}
