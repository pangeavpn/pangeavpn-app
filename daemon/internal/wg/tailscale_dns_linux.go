package wg

import (
	"context"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
)

// tailscaleResolvers are where Tailscale's own resolver answers. A network with IPv6 alone has only
// the second.
var tailscaleResolvers = []string{"100.100.100.100", "fd7a:115c:a1e0::53"}

// TailscaleAnswersDNS reports whether the user's Tailscale network has "Override DNS servers" on, so
// that public names go to a server of its choice. False also where that can't be told.
func TailscaleAnswersDNS() bool {
	iface, err := net.InterfaceByName(platform.TailscaleInterface)
	if err != nil {
		return false
	}
	if resolvConfOwnerOf(resolvConfPath) == resolvConfTailscale {
		return tailscaleFileShowsOverride()
	}
	domains, err := resolvedDomains()
	return err == nil && linkTakesAllNames(domains, iface.Index)
}

// resolvedDomain is an entry of systemd-resolved's Domains property.
type resolvedDomain struct {
	Link        int32
	Name        string
	RoutingOnly bool
}

// resolvedDomains never starts systemd-resolved where it isn't running.
func resolvedDomains() ([]resolvedDomain, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	conn, err := dbus.ConnectSystemBus(dbus.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var value dbus.Variant
	err = conn.Object("org.freedesktop.resolve1", "/org/freedesktop/resolve1").
		CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", dbus.FlagNoAutoStart, "org.freedesktop.resolve1.Manager", "Domains").
		Store(&value)
	if err != nil {
		return nil, err
	}
	var domains []resolvedDomain
	return domains, value.Store(&domains)
}

// linkTakesAllNames looks for the root domain, which resolvectl shows as "~.". A network with
// MagicDNS alone has only its own suffixes on the link.
func linkTakesAllNames(domains []resolvedDomain, link int) bool {
	return slices.ContainsFunc(domains, func(d resolvedDomain) bool {
		return int(d.Link) == link && (d.Name == "." || d.Name == "")
	})
}

func tailscaleFileShowsOverride() bool {
	current, err := os.ReadFile(resolvConfPath)
	if err != nil {
		return false
	}
	var setAside []byte
	if resolvConfOwnerOf(tailscaleResolvConfBackup) == resolvConfOurs {
		setAside, _ = os.ReadFile(tailscaleResolvConfBackup)
	}
	return resolvConfShowsOverride(string(current), string(setAside))
}

// resolvConfShowsOverride judges the resolv.conf Tailscale wrote by the one it set aside. Both kinds
// of network name its own resolver there. But one with MagicDNS alone forwards to the resolvers of
// the file set aside, and takes over that file's search domains too: one that is missing gives the
// override away. Without search domains there is no telling, and then it is false.
func resolvConfShowsOverride(current, setAside string) bool {
	servers, search := resolvConfEntries(current)
	if len(servers) == 0 {
		return false
	}
	if !slices.ContainsFunc(servers, func(s string) bool { return slices.Contains(tailscaleResolvers, s) }) {
		return true
	}
	_, before := resolvConfEntries(setAside)
	return slices.ContainsFunc(before, func(domain string) bool { return !slices.Contains(search, domain) })
}

// resolvConfEntries reads a file the way Tailscale does: every search line counts, domain lines don't.
func resolvConfEntries(data string) (servers, search []string) {
	for line := range strings.Lines(data) {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "nameserver":
			servers = append(servers, fields[1])
		case "search":
			for _, domain := range fields[1:] {
				// Tailscale writes the root domain as nothing at all.
				if domain = strings.ToLower(strings.TrimSuffix(domain, ".")); domain != "" {
					search = append(search, domain)
				}
			}
		}
	}
	return servers, search
}
