package wg

import (
	"net/netip"
	"testing"
)

func TestNamesResolver(t *testing.T) {
	for name, c := range map[string]struct {
		resolvers []string
		want      bool
	}{
		"override":                           {[]string{"100.100.100.100"}, true},
		"override, over IPv6":                {[]string{"fd7a:115c:a1e0::53"}, true},
		"override beside what Windows fills": {[]string{"100.100.100.100", "fec0:0:0:ffff::1"}, true},
		"MagicDNS alone":                     {nil, false},
		"MagicDNS alone, as Windows has it":  {[]string{"fec0:0:0:ffff::1", "fec0:0:0:ffff::2", "fec0:0:0:ffff::3%1"}, false},
	} {
		var resolvers []netip.Addr
		for _, r := range c.resolvers {
			resolvers = append(resolvers, netip.MustParseAddr(r))
		}
		if got := namesResolver(resolvers); got != c.want {
			t.Errorf("%s: %t, want %t", name, got, c.want)
		}
	}
}

func TestTailscaleAnswersDNS_NotWithoutItsAdapter(t *testing.T) {
	stubTailscaleAdapter(t, 0)
	if TailscaleAnswersDNS() {
		t.Error("no adapter")
	}
	stubTailscaleAdapter(t, 1) // no interface has this LUID
	if TailscaleAnswersDNS() {
		t.Error("an adapter that can't be read")
	}
}
