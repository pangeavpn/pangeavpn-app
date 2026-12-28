package platform

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"time"
)

type hostAnswer struct {
	ips []net.IP
	at  time.Time
}

// hostAnswers is each endpoint host's last good lookup, shared by the lock and the route
// pins; hostFailures holds a recent failure so one switch never waits on it twice.
var hostAnswers, hostFailures, hostRefreshing sync.Map

const (
	hostAnswerFresh = 5 * time.Minute
	hostFailureHold = 30 * time.Second
	hostLookupCap   = 4 * time.Second
	// hostAnswerCap is the most addresses one name may open. A node or an edge has a few; the
	// network names the rest of a longer answer to open the lock.
	hostAnswerCap = 8
)

var lookupIPUncached = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// CachedLookupIP answers from the last good lookup at once, refreshing it in the background
// once it is old: mid-switch the old tunnel's DNS is often gone, and these hosts rarely move.
func CachedLookupIP(ctx context.Context, host string) ([]net.IP, error) {
	if v, ok := hostAnswers.Load(host); ok {
		a := v.(hostAnswer)
		if time.Since(a.at) >= hostAnswerFresh {
			refreshHost(host)
		}
		// Asked again: the user may have set a resolver since.
		if ips := permittableAnswer(a.ips); len(ips) > 0 {
			return ips, nil
		}
		return nil, fmt.Errorf("lookup %s returned no address a server can have", host)
	}
	if v, ok := hostFailures.Load(host); ok && time.Since(v.(time.Time)) < hostFailureHold {
		return nil, fmt.Errorf("lookup %s failed moments ago", host)
	}
	return lookupAndStore(ctx, host)
}

func lookupAndStore(ctx context.Context, host string) ([]net.IP, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, hostLookupCap)
	defer cancel()
	ips, err := lookupIPUncached(lookupCtx, host)
	// An answer without a public address is a captive portal or a filter speaking, not the name.
	if ips = permittableAnswer(ips); err == nil && len(ips) > 0 {
		hostAnswers.Store(host, hostAnswer{ips: ips, at: time.Now()})
		hostFailures.Delete(host)
		return ips, nil
	}
	if ctx.Err() == nil {
		hostFailures.Store(host, time.Now())
	}
	if err == nil {
		err = fmt.Errorf("lookup %s returned no public addresses", host)
	}
	return nil, err
}

// RefusedAddress, when set, names what may never get a permit though it is public: the stored
// profiles' own resolvers, whose lookups would then leave in clear. Wired to the service.
var RefusedAddress func(netip.Addr) bool

// PermittableAddr is the one test for an address that is to be opened to every app or routed
// around the tunnel, whether a profile, a lookup or the saved state named it.
func PermittableAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	return DaemonEgressAddr(addr) && (RefusedAddress == nil || !RefusedAddress(addr))
}

// permittableAnswer is what of a lookup's answer may be used, IPv4 first: the lock lets no IPv6 out.
func permittableAnswer(ips []net.IP) []net.IP {
	var v4, v6 []net.IP
	for _, ip := range ips {
		addr, ok := netip.AddrFromSlice(ip)
		switch {
		case !ok || !PermittableAddr(addr):
		case addr.Unmap().Is4():
			v4 = append(v4, ip)
		default:
			v6 = append(v6, ip)
		}
	}
	out := append(v4, v6...)
	return out[:min(len(out), hostAnswerCap)]
}

func refreshHost(host string) {
	if _, busy := hostRefreshing.LoadOrStore(host, struct{}{}); busy {
		return
	}
	go func() {
		defer hostRefreshing.Delete(host)
		_, _ = lookupAndStore(context.Background(), host)
	}()
}

// PrefetchHosts resolves hosts in the background, so a switch to a server never waits on DNS.
func PrefetchHosts(hosts []string) {
	for _, host := range hosts {
		if host == "" || net.ParseIP(host) != nil {
			continue
		}
		if v, ok := hostAnswers.Load(host); ok && time.Since(v.(hostAnswer).at) < hostAnswerFresh {
			continue
		}
		refreshHost(host)
	}
}
