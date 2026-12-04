package hub

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

// hubRouteMemory.ts has no test of its own; the expectations below are what
// the TS returns for the same input under Node 24.

func v4(address, netmask string) NetworkInterfaceInfo {
	return NetworkInterfaceInfo{Address: address, Netmask: netmask, Family: "IPv4"}
}

func TestNetworkKeyOfMatchesTheTS(t *testing.T) {
	loopback := v4("127.0.0.1", "255.0.0.0")
	loopback.Internal = true
	interfaces := []NamedInterface{
		{"Wi-Fi", []NetworkInterfaceInfo{v4("192.168.1.23", "255.255.255.0"), {Address: "fe80::1", Netmask: "ffff:ffff:ffff:ffff::", Family: "IPv6"}}},
		{"Ethernet", []NetworkInterfaceInfo{v4("10.1.2.3", "255.0.0.0")}},
		{"Loopback", []NetworkInterfaceInfo{loopback}},
		{"tun0", []NetworkInterfaceInfo{v4("10.8.0.2", "255.255.255.0")}},
		{"Ünïcode 😀", []NetworkInterfaceInfo{v4("172.16.5.4", "255.255.240.0")}},
		{"LinkLocal", []NetworkInterfaceInfo{v4("169.254.3.3", "255.255.0.0")}},
		{"weird", []NetworkInterfaceInfo{v4("1.2.3.4.5", "255.255"), v4("x.300.4294967295.1", "255.255.255.255")}},
	}
	if got := NetworkKeyOf(interfaces); got != "4cf92fef88b3b834" {
		t.Fatalf("NetworkKeyOf = %q", got)
	}
	// Reordering the interfaces is still the same network.
	reversed := make([]NamedInterface, len(interfaces))
	for i := range interfaces {
		reversed[len(interfaces)-1-i] = interfaces[i]
	}
	if got := NetworkKeyOf(reversed); got != "4cf92fef88b3b834" {
		t.Fatalf("NetworkKeyOf(reversed) = %q", got)
	}
	if got := NetworkKeyOf([]NamedInterface{{"tun0", []NetworkInterfaceInfo{v4("10.8.0.2", "255.255.255.0")}}}); got != "" {
		t.Fatalf("only a tunnel: %q", got)
	}
}

const storedRoutes = `{"b":{"method":"reality","at":5},"10":{"method":"normal","at":5},"a":{"method":"bogus","at":1},"2":{"method":"fronted","at":7},"c":{"method":"directIp","at":"5"},"b":{"method":"shadowsocks","at":9}}`

func TestRestoreAndRecordHubRoutesKeepJavaScriptOrder(t *testing.T) {
	routes := RestoreHubRoutes(json.RawMessage(storedRoutes))
	got, _ := json.Marshal(routes)
	if want := `{"2":{"method":"fronted","at":7},"10":{"method":"normal","at":5},"b":{"method":"shadowsocks","at":9}}`; string(got) != want {
		t.Fatalf("restored %s, want %s", got, want)
	}

	for i := 0; i < 33; i++ {
		routes = RecordHubRoute(routes, fmt.Sprintf("n%d", i), HubMethodDirectIP, 5)
	}
	got, _ = json.Marshal(routes)
	want := `{"2":{"method":"fronted","at":7},"10":{"method":"normal","at":5},"b":{"method":"shadowsocks","at":9}`
	for i := 0; i <= 28; i++ {
		want += fmt.Sprintf(`,"n%d":{"method":"directIp","at":5}`, i)
	}
	want += "}"
	if string(got) != want {
		t.Fatalf("recorded %s\nwant %s", got, want)
	}

	for _, bad := range []string{`[]`, `null`, `"x"`, `7`, `{"__proto__":{"method":"normal","at":1}}`} {
		if got := RestoreHubRoutes(json.RawMessage(bad)); len(got) != 0 {
			t.Errorf("RestoreHubRoutes(%s) = %v", bad, got)
		}
	}
}

func TestRememberedHubRoute(t *testing.T) {
	routes := HubRoutes{{"net", HubRouteRecord{HubMethodReality, 1000}}}
	for _, c := range []struct {
		network string
		now     float64
		want    HubMethod
		ok      bool
	}{
		{"net", 1000, HubMethodReality, true},
		{"net", 1000 + HubRouteTTLMs - 1, HubMethodReality, true},
		{"net", 1000 + HubRouteTTLMs, "", false},
		{"net", 999, "", false},
		{"", 1000, "", false},
		{"other", 1000, "", false},
	} {
		got, ok := RememberedHubRoute(routes, c.network, c.now)
		if got != c.want || ok != c.ok {
			t.Errorf("RememberedHubRoute(%q, %v) = %q, %v", c.network, c.now, got, ok)
		}
	}
	if got := RecordHubRoute(routes, "", HubMethodNormal, 5); !reflect.DeepEqual(got, routes) {
		t.Fatal("an empty network must not be recorded")
	}
}

func TestHubMethodAttemptOrder(t *testing.T) {
	methods := HubMethods{DirectIP: true, Reality: true, Fronted: true}
	if got := HubMethodAttemptOrder(methods, ""); !reflect.DeepEqual(got, []HubMethod{"directIp", "reality", "fronted"}) {
		t.Fatalf("no memory: %v", got)
	}
	if got := HubMethodAttemptOrder(methods, HubMethodFronted); !reflect.DeepEqual(got, []HubMethod{"fronted", "directIp", "reality"}) {
		t.Fatalf("remembered fronted: %v", got)
	}
	if got := HubMethodAttemptOrder(methods, HubMethodNormal); !reflect.DeepEqual(got, []HubMethod{"directIp", "reality", "fronted"}) {
		t.Fatalf("remembered a disabled method: %v", got)
	}
}

func TestSystemInterfacesDescribeAddressesLikeNode(t *testing.T) {
	ifaces, err := SystemInterfaces()
	if err != nil {
		t.Skip(err)
	}
	for _, iface := range ifaces {
		for _, a := range iface.Addrs {
			if a.Family != "IPv4" && a.Family != "IPv6" {
				t.Errorf("%s: family %q", iface.Name, a.Family)
			}
		}
	}
	_ = NetworkKeyOf(ifaces)
}
