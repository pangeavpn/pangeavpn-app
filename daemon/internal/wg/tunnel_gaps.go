package wg

import (
	"net/netip"
	"slices"
)

// tunnelGaps returns the IPv4 ranges allowed leaves out of the tunnel, whole: a host entry inside
// one (the tunnel's address, a resolver) keeps its own, narrower route and doesn't split it.
// Multicast and above is left alone, as every interface has its own routes for that.
func tunnelGaps(allowed []netip.Prefix) []netip.Prefix {
	var wide []netip.Prefix
	for _, p := range maskedPrefixes(allowed) {
		if p.Addr().Is4() && p.Bits() < 32 {
			wide = append(wide, p)
		}
	}
	gaps := subtractRanges([]netip.Prefix{netip.PrefixFrom(netip.IPv4Unspecified(), 0)}, wide)
	return slices.DeleteFunc(gaps, func(p netip.Prefix) bool { return p.Addr().As4()[0] >= 224 })
}

// unservedGaps leaves out each gap that lies in a prefix some other route serves: the LAN's own, a
// subnet route of Tailscale's, a virtual switch, another VPN. The anchor is wider than any of them
// and takes nothing off them, but a side route is narrower and would.
func unservedGaps(gaps, served []netip.Prefix) []netip.Prefix {
	return slices.DeleteFunc(slices.Clone(gaps), func(gap netip.Prefix) bool {
		return slices.ContainsFunc(served, func(p netip.Prefix) bool {
			return p.Bits() <= gap.Bits() && p.Contains(gap.Addr())
		})
	})
}
