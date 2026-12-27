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
