package api

import (
	"time"

	corehub "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/hub"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// clockSlack: a Date header counts whole seconds and has a round trip behind it. Nothing sets a clock for so
// little.
const clockSlack = 10 * time.Second

// noteHubTime keeps the time of a reply of the hub, refusals included: a clock more than a day off gets nothing
// else from it. The direct path checks no certificate, so one that would move this machine's clock has to prove
// it is the hub's here. Called with the loop held; res may be nil.
func (c *Client) noteHubTime(res *corehub.Response) {
	if res == nil {
		return
	}
	date, now := res.Date(), c.now()
	if date.IsZero() || date.Sub(now).Abs() > clockSlack && !res.CameFrom(hub.HubHostname, c.hubRoots) {
		return
	}
	c.hubTime, c.hubTimeAt = date, now
}

// HubTime is the time now by the hub's clock, zero before the hub has answered.
func (c *Client) HubTime() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.hubTime.IsZero() {
		return time.Time{}
	}
	return c.hubTime.Add(c.now().Sub(c.hubTimeAt))
}
