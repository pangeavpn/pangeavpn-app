package wg

import (
	"net/netip"
	"slices"

	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// unsetResolvers are the site-local addresses Windows lists for an adapter that has no resolver.
var unsetResolvers = netip.MustParsePrefix("fec0::/10")

// TailscaleAnswersDNS reports whether the user's Tailscale network has "Override DNS servers" on, so
// that public names go to a server of its choice. False also where that can't be told.
//
// Only then does Tailscale give its adapter a resolver; with MagicDNS alone it clears the list and
// steers its own suffixes by policy rules. The rule for all names that it adds isn't asked about: it
// outlives a Tailscale that crashed, and other programs set the same one.
func TailscaleAnswersDNS() bool {
	luid := tailscaleAdapter()
	if luid == 0 {
		return false
	}
	resolvers, err := winipcfg.LUID(luid).DNS()
	return err == nil && namesResolver(resolvers)
}

func namesResolver(resolvers []netip.Addr) bool {
	return slices.ContainsFunc(resolvers, func(addr netip.Addr) bool {
		return addr.IsValid() && !unsetResolvers.Contains(addr.WithZone(""))
	})
}
