package api

import (
	"context"
	"maps"
	"net"
	"slices"
	"strconv"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// The hub names a node's CDN edge by a hostname of that node's own. The
// daemon has to have its address before the lock goes up, and left to itself
// it asks the network's resolver, which tells the network which node is
// meant; behind a lock that is up already nobody answers at all. So the
// address is looked up here, over DoH, and the daemon gets that.

const (
	// How long a connect waits for an address it has no older copy of.
	cdnEdgeWait = 3000 * time.Millisecond
	// How long it waits only to freshen one, or for the next servers' names.
	cdnEdgeRefreshWait = 1000 * time.Millisecond
	// An address is not looked up again this soon: a fallback to the next
	// server happens under a lock no lookup gets through.
	cdnEdgeFreshMs = 10 * 60 * 1000
	// A name not seen for this long belongs to a node that is gone.
	cdnEdgeKeepMs = 30 * 24 * 60 * 60 * 1000
)

// CdnEdge is where a CDN name was last found, and when.
type CdnEdge struct {
	IP string  `json:"ip"`
	At float64 `json:"at"`
}

// usableEdge reports an address the daemon can be given: it gets a permit
// through the lock, and the daemon's own sockets dial IPv4 only.
func usableEdge(ip string) bool {
	return clientkit.IsIPv4Literal(ip) && clientkit.IsPublicIP(ip)
}

// SetCachedCdnEdges restores the last known edge addresses at startup.
func (c *Client) SetCachedCdnEdges(stored any) {
	c.mu.Lock()
	defer c.mu.Unlock()
	edges := map[string]CdnEdge{}
	decodeLoose(stored, &edges)
	maps.DeleteFunc(edges, func(name string, e CdnEdge) bool { return name == "" || !usableEdge(e.IP) })
	c.cdnEdges = edges
}

// OnCdnEdgesChanged is called when an edge address was looked up, or all of
// them are forgotten, so the caller can persist them.
func (c *Client) OnCdnEdgesChanged(fn func(map[string]CdnEdge)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onCdnEdges = fn
}

func (c *Client) setCdnEdges(edges map[string]CdnEdge) {
	c.cdnEdges = edges
	if fn := c.onCdnEdges; fn != nil {
		c.emit(func() { fn(maps.Clone(edges)) })
	}
}

// cdnName is the name a CDN block has to be looked up by; "" when there is
// none, or the hub gave the address with it.
func cdnName(host, ip string) string {
	host = clientkit.JSTrim(host)
	if clientkit.IsIPLiteral(host) || clientkit.IsIPLiteral(clientkit.JSTrim(ip)) {
		return ""
	}
	return host
}

func serverCdnName(server *clientkit.OrderedJSObject) string {
	var info profile.CDNServerInfo
	decodeLoose(get(server, "cdn"), &info)
	return cdnName(info.RemoteHost, info.RemoteIP)
}

// tectonicCdnEdge is the name and the port Tectonic's CDN lane dials; the
// name is "" when there is nothing to look up.
func tectonicCdnEdge(cdn *profile.TectonicCDN) (string, int) {
	if cdn == nil {
		return "", 0
	}
	edge := profile.SplitNode(clientkit.JSTrim(cdn.Edge))
	if edge.Host == "" {
		edge.Host = cdn.Host
	}
	if edge.Port == 0 {
		edge.Port = 443
	}
	return cdnName(edge.Host, ""), edge.Port
}

// withCdnEdge is the block with the edge's address in it, if it is known.
func (c *Client) withCdnEdge(info profile.CDNServerInfo) profile.CDNServerInfo {
	if name := cdnName(info.RemoteHost, info.RemoteIP); name != "" {
		info.RemoteIP = c.cdnEdges[name].IP
	}
	return info
}

func (c *Client) withTectonicCdnEdge(info profile.TectonicHubBlock) profile.TectonicHubBlock {
	if name, port := tectonicCdnEdge(info.CDN); c.cdnEdges[name].IP != "" {
		cdn := *info.CDN
		cdn.Edge = net.JoinHostPort(c.cdnEdges[name].IP, strconv.Itoa(port))
		info.CDN = &cdn
	}
	return info
}

// findCdnEdges looks up the names this connect dials, then those of the
// other servers. It never fails: what it did not find keeps its last good
// address, or its name.
func (c *Client) findCdnEdges(ctx context.Context, own []string) {
	if !c.dohEnabled {
		return
	}
	var others []string
	for _, server := range c.cachedServers {
		others = append(others, serverCdnName(server))
	}
	wait := cdnEdgeRefreshWait
	for _, name := range own {
		if name != "" && c.cdnEdges[name].IP == "" {
			wait = cdnEdgeWait
		}
	}
	if c.lookUpCdnEdges(ctx, own, wait) {
		c.lookUpCdnEdges(ctx, others, cdnEdgeRefreshWait)
	}
}

// lookUpCdnEdges asks for the names that are due and keeps what it finds;
// false when it asked and nothing answered.
func (c *Client) lookUpCdnEdges(ctx context.Context, names []string, wait time.Duration) bool {
	now := c.nowMs()
	var due []string
	for _, name := range names {
		age := now - c.cdnEdges[name].At
		if name != "" && !slices.Contains(due, name) && !(age >= 0 && age < cdnEdgeFreshMs) {
			due = append(due, name)
		}
	}
	if len(due) == 0 {
		return true
	}
	found := map[string]CdnEdge{}
	c.await(func() {
		ctx, stop := context.WithTimeout(ctx, wait)
		defer stop()
		type answer struct{ name, ip string }
		answers := make(chan answer, len(due))
		for _, name := range due {
			go func() { answers <- answer{name, c.raceDoH(ctx, name)} }()
		}
		for range due {
			select {
			case a := <-answers:
				if usableEdge(a.ip) {
					found[a.name] = CdnEdge{IP: a.ip, At: now}
				}
			case <-ctx.Done():
				return
			}
		}
	})
	c.logf("[CDN] Found %d of %d edge addresses over DoH", len(found), len(due))
	if len(found) == 0 {
		return false
	}
	edges := maps.Clone(c.cdnEdges)
	maps.DeleteFunc(edges, func(_ string, e CdnEdge) bool { return now-e.At > cdnEdgeKeepMs })
	maps.Copy(edges, found)
	c.setCdnEdges(edges)
	return true
}
