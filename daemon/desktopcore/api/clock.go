package api

import (
	"slices"
	"time"

	corehub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// noteHubTime keeps the last reply that says it is from the hub, refusals included: a clock more than a day off
// gets nothing else from it. Whether it is, HubTime finds out: that can take the system long, and only the router
// asks. Called with the loop held; res may be nil.
func (c *Client) noteHubTime(res *corehub.Response) {
	if res == nil || res.TLS == nil || len(res.TLS.PeerCertificates) == 0 || res.Date().IsZero() {
		return
	}
	leaf := res.TLS.PeerCertificates[0]
	if slices.ContainsFunc(hub.NormalHubHosts(), func(host string) bool { return leaf.VerifyHostname(host) == nil }) {
		c.timeReply, c.timeReplyAt = &corehub.Response{Headers: res.Headers, TLS: res.TLS}, c.now()
	}
}

// HubTime is the time now by the hub's clock, zero before the hub has answered. The direct path checks no
// certificate, so a reply has to prove here that it was the hub's.
func (c *Client) HubTime() time.Time {
	c.mu.Lock()
	reply, at, roots := c.timeReply, c.timeReplyAt, c.hubRoots
	c.mu.Unlock()
	if reply == nil || !slices.ContainsFunc(hub.NormalHubHosts(), func(host string) bool { return reply.CameFrom(host, roots) }) {
		return time.Time{}
	}
	return reply.Date().Add(c.now().Sub(at))
}
