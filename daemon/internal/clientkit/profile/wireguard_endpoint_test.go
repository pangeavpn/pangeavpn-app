package profile

import (
	"math"
	"testing"
)

// The behaviour is specified by src/shared/wireguardEndpoint.test.ts, run
// against this package by apps/desktop/conformance; these cover the Go API.
func TestParseNodeWireGuardEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		" 198.51.100.20:51820 ": "198.51.100.20:51820",
		"0.0.0.0:05182":         "0.0.0.0:5182",
		"198.51.100.020:51820":  "",
		"198.51.100.20:0":       "",
		"198.51.100.20:65536":   "",
		":51820":                "",
		"[2001:db8::1]:51820":   "",
	} {
		ep, ok := ParseNodeWireGuardEndpoint(in)
		if ok != (want != "") || ep.Endpoint != want {
			t.Errorf("ParseNodeWireGuardEndpoint(%q) = %+v, %v; want %q", in, ep, ok, want)
		}
	}
	if _, ok := ParseNodeWireGuardEndpoint(51820.0); ok {
		t.Error("a number must not parse")
	}
}

func TestDirectWireGuardEndpoint(t *testing.T) {
	ep, ok := DirectWireGuardEndpoint("198.51.100.20:51820", &WireGuardHop{WireguardPort: 51901}, "203.0.113.9")
	if !ok || ep != (NodeWireGuardEndpoint{Endpoint: "203.0.113.9:51901", Host: "203.0.113.9"}) {
		t.Errorf("multihop = %+v, %v", ep, ok)
	}
	// String(51901.5) is "51901.5", which is not a port.
	for _, port := range []float64{0, math.NaN(), 51901.5, -1} {
		if ep, ok := DirectWireGuardEndpoint("198.51.100.20:51820", &WireGuardHop{WireguardPort: port}, "203.0.113.9"); ok {
			t.Errorf("hop port %v = %+v, want unavailable", port, ep)
		}
	}
	if ep, ok := DirectWireGuardEndpoint("198.51.100.20:51820", nil, "203.0.113.9"); !ok || ep.Host != "198.51.100.20" {
		t.Errorf("single-hop = %+v, %v", ep, ok)
	}
}
