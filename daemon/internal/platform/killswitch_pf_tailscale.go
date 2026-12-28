package platform

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// Tailscale's Mac app ties its sockets to the physical interface and refuses tunnels, so no route
// can bring them into ours. The lock does: what they send out of the wrong interface is steered into
// the tunnel (route-to) and given the tunnel's address there (nat). None of it leaves elsewhere.
//
// Untagged like killswitch_pf.go, so the rules are testable off-macOS.

// Child anchors for a Tailscale client, held in kernel memory like pfSplitAnchor. pfTailscaleAnchor
// settles its interface ahead of every other rule; pfSteerAnchor comes after them all.
const (
	pfTailscaleAnchor = "tailscale"
	pfSteerAnchor     = "steer"
)

// pfTranslationAnchor holds the nat rule, which pf reads only from a nat anchor. Every Mac's
// pf.conf has one for com.apple/*, so none has to be added to a file that isn't ours.
const pfTranslationAnchor = "com.apple/pangeavpn.tailscale"

// pfSteerTag follows a steered packet from the rule that caught it to those on the tunnel.
const pfSteerTag = "PANGEA_STEER"

// pfTailscale is what the anchors are rendered from: whether a Tailscale client runs, its interface
// once it is signed in, and ours. It signs in through us, so steering can't wait for the interface.
type pfTailscale struct {
	Running   bool
	Interface string
	Tunnel    string
}

func (t pfTailscale) steers() bool { return t.Running && t.Tunnel != "" }

func (t pfTailscale) valid() error {
	for _, name := range []string{t.Interface, t.Tunnel} {
		if name != "" && !tunnelNamePattern.MatchString(name) {
			return fmt.Errorf("invalid interface name %q", name)
		}
	}
	if t.Interface != "" && t.Interface == t.Tunnel {
		return fmt.Errorf("%s is the VPN's own interface", t.Tunnel)
	}
	return nil
}

// pfTailscaleRules lets apps and the tailnet reach each other over Tailscale's interface, and
// nothing else use it. Without state: connections open since before the lock go on, and none of
// them can be matched on another interface once Tailscale's is gone. They also pass what pfSteerRules
// sent into the tunnel. That state is bound to the tunnel: pf would otherwise match it on the
// physical interface too, and let the flow's next packet out there.
func pfTailscaleRules(t pfTailscale) []string {
	var rules []string
	if t.Interface != "" {
		v4, v6 := "{ "+tailscaleDestinationList(" ")+" }", tailscaleDestinationV6
		rules = append(rules,
			fmt.Sprintf("pass out quick on %s inet to %s no state", t.Interface, v4),
			fmt.Sprintf("pass out quick on %s inet6 to %s no state", t.Interface, v6),
			fmt.Sprintf("pass in quick on %s inet from %s no state", t.Interface, v4),
			fmt.Sprintf("pass in quick on %s inet6 from %s no state", t.Interface, v6),
			pfDropV6(t.Interface, "all"),
			fmt.Sprintf("block quick on %s all", t.Interface),
		)
	}
	if t.steers() {
		rules = append(rules,
			fmt.Sprintf("pass out quick on %s inet proto { tcp udp } all tagged %s keep state (if-bound)", t.Tunnel, pfSteerTag),
			// A connection from before the lock can't go on from another address. Told so, Tailscale
			// redials at once instead of waiting out its own timeouts.
			fmt.Sprintf("block return-rst out quick on %s inet proto tcp all tagged %s", t.Tunnel, pfSteerTag),
		)
	}
	return rules
}

// pfSteerRules catches what sockets tied to another interface send to public addresses. Only what
// every rule before it refused gets here. No state: it would match on the tunnel first, and the
// packet would go in with the wrong address. Private destinations stay blocked, as LAN chatter has
// no business at the VPN's end, and so does traffic no local socket owns, such as a virtual machine's.
func pfSteerRules(t pfTailscale) []string {
	if !t.steers() {
		return nil
	}
	return []string{
		fmt.Sprintf("block out quick inet to { %s }", strings.Join(LANAllowPrefixes, " ")),
		fmt.Sprintf("pass out quick on ! %s route-to %s inet proto { tcp udp } all user != unknown no state tag %s", t.Tunnel, t.Tunnel, pfSteerTag),
	}
}

// pfTranslationRules give steered packets the tunnel's address. The port is kept, or Tailscale
// would seem to be behind a NAT that hinders direct connections. Its packets can be larger than the
// tunnel's MTU, so replies come in fragments, which match no state until they are put together.
// no-df, as some senders mark even fragments "don't fragment", and pf drops those otherwise.
func pfTranslationRules(t pfTailscale) []string {
	if !t.steers() {
		return nil
	}
	return []string{
		fmt.Sprintf("scrub in on %s inet proto udp all no-df fragment reassemble", t.Tunnel),
		fmt.Sprintf("nat on %s inet proto { tcp udp } from any to any tagged %s -> (%s) static-port", t.Tunnel, pfSteerTag, t.Tunnel),
	}
}

// pfEndSteeredArgs ends the flows steered into tunnel from the given addresses. pf knows a flow by
// the address it had before the nat rule. The apps' own have the tunnel's, and must be left alone:
// pf lets no TCP connection go on whose state is gone.
func pfEndSteeredArgs(tunnel string, from []netip.Addr) [][]string {
	var out [][]string
	for _, a := range from {
		if a.Is4() { // nothing else is steered
			out = append(out, []string{"-i", tunnel, "-k", netip.PrefixFrom(a, a.BitLen()).String()})
		}
	}
	return out
}

// tailscaleInterfaceAmong picks the tunnel that holds an address only a Tailscale node has. macOS
// numbers these interfaces as they come, so the name says nothing.
func tailscaleInterfaceAmong(ifaces []net.Interface, addrs func(net.Interface) ([]net.Addr, error)) string {
	for _, iface := range ifaces {
		if !strings.HasPrefix(iface.Name, "utun") || iface.Flags&net.FlagUp == 0 {
			continue
		}
		list, err := addrs(iface)
		if err != nil {
			continue
		}
		for _, a := range list {
			if n, ok := a.(*net.IPNet); ok {
				if ip, ok := netip.AddrFromSlice(n.IP); ok && tailscaleDestinationV6.Contains(ip.Unmap()) {
					return iface.Name
				}
			}
		}
	}
	return ""
}

// isTailscaleProcess knows, by the 16 characters the kernel keeps of a name, the processes that hold
// Tailscale's sockets: the network extension of its app, of its App Store app, and tailscaled.
func isTailscaleProcess(comm string) bool {
	return strings.HasPrefix(comm, "io.tailscale.ipn") || comm == "IPNExtension" || comm == "tailscaled"
}
