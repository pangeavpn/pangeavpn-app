package egress

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// mirrorStaleGrace outlasts a configd reconfiguration, which takes over a demoted interface's key.
	mirrorStaleGrace = 2 * time.Second
	mirrorAddBackoff = 30 * time.Second
)

// routeMirror keeps a scoped copy of the primary default route for IP_BOUND_IF sockets: with the
// tunnel's 0.0.0.0/1 installed, XNU's last-resort unscoped-default lookup resolves to that /1 instead.
// The table has room for one copy, so all who need it share one mirror, each with a mirrorHold.
type routeMirror struct {
	fetch func() ([]ribRoute, error)
	run   func(args ...string) error
	iface func(index int) (name string, up bool)
	now   func() time.Time

	// Its own lock, so setWanted, called under the network lock, never waits behind a sync's route commands.
	wantMu sync.Mutex
	wants  map[*mirrorHold]bool

	mu         sync.Mutex
	staleSince map[scopedDefault]time.Time
	failed     scopedDefault
	retryAt    time.Time
}

func newRouteMirror(fetch func() ([]ribRoute, error), run func(args ...string) error, iface func(int) (string, bool)) *routeMirror {
	return &routeMirror{fetch: fetch, run: run, iface: iface, now: time.Now, wants: make(map[*mirrorHold]bool), staleSince: make(map[scopedDefault]time.Time)}
}

// mirrorHold is one party's say in whether the mirror is there: it goes when nobody wants it.
type mirrorHold struct {
	m      *routeMirror
	log    *rateLog
	closed bool // under m.mu
	owes   bool // under m.mu: letting go left a mirror behind
}

// hold joins the mirror, wanting it from the start.
func (m *routeMirror) hold(log *rateLog) *mirrorHold {
	h := &mirrorHold{m: m, log: log}
	h.setWanted(true)
	return h
}

// setWanted says whether its sockets need the mirror now; the next sync acts on it. It returns
// what it said before.
func (h *mirrorHold) setWanted(wanted bool) bool {
	h.m.wantMu.Lock()
	defer h.m.wantMu.Unlock()
	was := h.m.wants[h]
	if wanted {
		h.m.wants[h] = true
	} else {
		delete(h.m.wants, h)
	}
	return was
}

func (m *routeMirror) wanted() bool {
	m.wantMu.Lock()
	defer m.wantMu.Unlock()
	return len(m.wants) > 0
}

// sync reads the routes and brings the mirror in line with them. Both under one lock: two holders
// acting on the same reading would each add it.
func (h *mirrorHold) sync() ([]ribRoute, error) {
	m := h.m
	m.mu.Lock()
	defer m.mu.Unlock()
	routes, err := m.fetch()
	if err != nil || h.closed {
		return routes, err
	}
	plan := planDarwinMirror(routes, m.iface)
	if !m.wanted() {
		plan.Remove, plan.Add = darwinMirrors(routes, m.iface), nil
	}
	m.removeStale(plan, h.log)
	if plan.Add == nil {
		return routes, nil
	}
	now := m.now()
	if *plan.Add == m.failed && now.Before(m.retryAt) {
		return routes, nil
	}
	if err := m.run(mirrorArgs("add", *plan.Add)...); err != nil {
		m.failed, m.retryAt = *plan.Add, now.Add(mirrorAddBackoff)
		h.log.log("mirror-add", "adding the scoped default route on %s failed: %v", plan.Add.Name, err)
		return routes, nil
	}
	m.failed = scopedDefault{}
	h.log.log("mirror-on", "scoped default route added on %s for sockets tied to it", plan.Add.Name)
	return routes, nil
}

// keep is for a holder without a dialer: it holds the mirror while wanted, and lets go otherwise.
// Called often, as only a sync notices that the default route has moved.
func (h *mirrorHold) keep(wanted bool) {
	was := h.setWanted(wanted)
	if wanted {
		if _, err := h.sync(); err != nil {
			h.log.log("mirror-add", "reading routes to add the scoped default failed: %v", err)
		}
		return
	}
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	if was || h.owes {
		h.owes = !h.release()
	}
}

// removeStale deletes a mirror on the primary at once: configd never scopes the primary's own default.
// Elsewhere it waits for a later sync, as configd may have just replaced it at that key.
func (m *routeMirror) removeStale(plan mirrorPlan, log *rateLog) {
	now := m.now()
	seen := make(map[scopedDefault]bool, len(plan.Remove))
	var due []scopedDefault
	for _, r := range plan.Remove {
		seen[r] = true
		since, ok := m.staleSince[r]
		switch {
		case r.Index == plan.Primary, ok && now.Sub(since) >= mirrorStaleGrace:
			due = append(due, r)
			delete(m.staleSince, r)
		case !ok:
			m.staleSince[r] = now
		}
	}
	for r := range m.staleSince {
		if !seen[r] {
			delete(m.staleSince, r)
		}
	}
	m.remove(due, log)
}

// disable makes the hold inert from the start: its sync only reads, and its close is a no-op.
func (h *mirrorHold) disable() {
	h.setWanted(false)
	h.m.mu.Lock()
	h.closed = true
	h.m.mu.Unlock()
}

// close lets go for good. The last to do so removes every mirror, so a stopped daemon leaves none behind.
func (h *mirrorHold) close() {
	h.setWanted(false)
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	if h.closed {
		return
	}
	h.closed = true
	h.release()
}

// release removes every mirror unless another holder wants it, and says whether that is settled.
// m.mu held.
func (h *mirrorHold) release() bool {
	if h.m.wanted() {
		return true
	}
	routes, err := h.m.fetch()
	if err != nil {
		h.log.log("mirror-del", "reading routes to remove the scoped default failed: %v", err)
		return false
	}
	return h.m.remove(darwinMirrors(routes, h.m.iface), h.log)
}

func (m *routeMirror) remove(mirrors []scopedDefault, log *rateLog) bool {
	ok := true
	for _, r := range mirrors {
		if err := m.run(mirrorArgs("delete", r)...); err != nil {
			log.log("mirror-del", "removing the scoped default route on %s failed: %v", r.Name, err)
			ok = false
		}
	}
	return ok
}

// mirrorArgs always passes -ifscope: without it a delete would take the system's own default route.
func mirrorArgs(op string, r scopedDefault) []string {
	args := []string{"-n", op, "-ifscope", r.Name}
	if op == "add" {
		args = append(args, "-proto2")
	}
	return append(args, "default", r.NextHop.String())
}

// routeResult reads a route(8) run: it exits 0 when the kernel refuses the change, and only its
// "writing to routing socket" warning says so.
func routeResult(out []byte, err error) error {
	text := strings.TrimSpace(string(out))
	if err == nil && strings.Contains(text, "routing socket") {
		err = errors.New("refused")
	}
	if err != nil {
		return fmt.Errorf("%w (%s)", err, text)
	}
	return nil
}
