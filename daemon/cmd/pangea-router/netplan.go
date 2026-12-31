package main

import (
	"slices"
	"strings"
)

// The daemon's lock and policy routing are written for one host. A router needs four more things:
// the LAN's packets sent into the tunnel, NAT, no way into the LAN through the lock's permits, and
// nothing let out while there is no tunnel.

// Ahead of the rules GL.iNet's firmware sends a LAN's packets to the main table by (6000). Tailscale's
// own are ahead of these or behind them, depending on its build, so the LAN gets one to its table.
const (
	prefLocal   = "1400"
	prefTailnet = "1401"
	prefTunnel  = "1402"
	prefBlock   = "1403"

	tunnelTable  = "51820"
	tailnetTable = "52"
	tailscaleIf  = "tailscale0"
	chainName    = "PANGEA_ROUTER"
)

var lanBridges = []string{"br-lan", "br-guest"}

// guardRules are the ip rules, as arguments after "ip -4 rule add" or "ip -6 rule add". The last one
// of each bridge refuses what no tunnel route took.
func guardRules() (v4, v6 [][]string) {
	for _, br := range lanBridges {
		v4 = append(v4,
			[]string{"pref", prefLocal, "iif", br, "lookup", "main", "suppress_prefixlength", "0"},
			// Not its default route: an exit node never takes the VPN's place.
			[]string{"pref", prefTailnet, "iif", br, "lookup", tailnetTable, "suppress_prefixlength", "0"},
			[]string{"pref", prefTunnel, "iif", br, "lookup", tunnelTable},
			[]string{"pref", prefBlock, "iif", br, "prohibit"},
		)
		v6 = append(v6, []string{"pref", prefBlock, "iif", br, "prohibit"})
	}
	return v4, v6
}

// chainRules is what our chain in a table holds, and the hook it hangs from.
type chainRules struct {
	table, hook, chain string
	rules              []string
}

// firewallPlan is for a tunnel named tun, or "" without one. The mangle table is judged before the
// filter table, where the lock's Allow LAN permits accept packets whichever side they come from.
func firewallPlan(tun string) []chainRules {
	fwd := chainRules{table: "mangle", hook: "FORWARD", chain: chainName + "_F"}
	in := chainRules{table: "mangle", hook: "INPUT", chain: chainName + "_I"}
	nat := chainRules{table: "nat", hook: "POSTROUTING", chain: chainName + "_N"}

	// The LAN's own and Tailscale's connections may go on; any other new one towards the LAN not.
	for _, br := range lanBridges {
		fwd.rules = append(fwd.rules, "-i "+br+" -j RETURN")
	}
	if tun != "" {
		clamp := "-p tcp -m tcp --tcp-flags SYN,RST SYN -j TCPMSS --clamp-mss-to-pmtu"
		fwd.rules = slices.Insert(fwd.rules, 0, "-o "+tun+" "+clamp, "-i "+tun+" "+clamp)
		in.rules = append(in.rules, "-i "+tun+" -m conntrack --ctstate INVALID,NEW -j DROP")
		nat.rules = append(nat.rules, "-o "+tun+" -j MASQUERADE")
	}
	if tun == "" {
		// The router's resolver would ask the uplink's in the LAN's name.
		for _, br := range lanBridges {
			for _, proto := range []string{"udp", "tcp"} {
				in.rules = append(in.rules, "-i "+br+" -p "+proto+" -m "+proto+" --dport 53 -j DROP")
			}
		}
	}
	fwd.rules = append(fwd.rules, "-i "+tailscaleIf+" -j RETURN")
	for _, br := range lanBridges {
		fwd.rules = append(fwd.rules, "-o "+br+" -m conntrack --ctstate INVALID,NEW -j DROP")
	}
	nat.rules = append(nat.rules, "-o "+tailscaleIf+" -j MASQUERADE")
	// Where nftables holds the lock, the firmware's own firewall still judges what is forwarded, and it
	// knows neither interface. Its chain for custom rules comes behind the lock and its list of blocked
	// devices.
	allow := chainRules{table: "filter", hook: "forwarding_rule", chain: chainName + "_A"}
	for _, br := range lanBridges {
		if tun != "" {
			allow.rules = append(allow.rules, "-i "+br+" -o "+tun+" -j ACCEPT")
		}
		allow.rules = append(allow.rules, "-i "+br+" -o "+tailscaleIf+" -j ACCEPT")
	}
	return []chainRules{fwd, in, nat, allow}
}

// restoreScript loads one chain in a single transaction. The jump is only added when it is missing.
func restoreScript(c chainRules, hooked bool) string {
	var b strings.Builder
	b.WriteString("*" + c.table + "\n:" + c.chain + " - [0:0]\n")
	for _, r := range c.rules {
		b.WriteString("-A " + c.chain + " " + r + "\n")
	}
	if !hooked {
		b.WriteString("-I " + c.hook + " 1 -j " + c.chain + "\n")
	}
	b.WriteString("COMMIT\n")
	return b.String()
}

// dnsmasqConf makes the router's resolver ask the VPN's. Lines naming a domain, such as the one the
// firmware writes for the tailnet, still win over these.
func dnsmasqConf(servers []string) string {
	if len(servers) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("# Written by pangea-router while the VPN is on.\nno-resolv\n")
	for _, s := range servers {
		b.WriteString("server=" + s + "\n")
	}
	return b.String()
}

// tunnelOf finds the tunnel in a listing of the daemon's table. Its other routes go to one address
// each, by the uplink.
func tunnelOf(table string) string {
	for _, line := range strings.Split(table, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || slices.Contains(f, "via") {
			continue
		}
		wide := f[0] == "default" || strings.Contains(f[0], "/")
		if i := slices.Index(f, "dev"); wide && i >= 0 && i+1 < len(f) {
			return f[i+1]
		}
	}
	return ""
}
