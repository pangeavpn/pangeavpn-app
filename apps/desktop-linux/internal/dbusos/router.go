// Package dbusos is the part of the Linux host that talks D-Bus, as
// Electron did on Linux: the tray as a StatusNotifierItem with a
// com.canonical.dbusmenu menu, notifications through
// org.freedesktop.Notifications, global shortcuts through the XDG
// GlobalShortcuts portal, and sleep/resume from logind's PrepareForSleep.
//
// It has no GTK dependency. Tests that need a bus run under
// dbus-run-session on CI and skip without one.
package dbusos

import (
	"slices"
	"sync"

	"github.com/godbus/dbus/v5"
)

// Events receives what the OS did, as host.Event kinds and data.
type Events func(kind string, data map[string]any)

// Router fans a connection's signals out to handlers by interface and member.
type Router struct {
	conn *dbus.Conn
	mu   sync.Mutex
	next int
	subs map[int]sub
}

type sub struct {
	path   dbus.ObjectPath // "" matches any
	iface  string
	member string
	fn     func(*dbus.Signal)
}

// NewRouter starts routing conn's signals.
func NewRouter(conn *dbus.Conn) *Router {
	r := &Router{conn: conn, subs: map[int]sub{}}
	ch := make(chan *dbus.Signal, 64)
	conn.Signal(ch)
	go func() {
		for s := range ch {
			r.dispatch(s)
		}
	}()
	return r
}

// Conn is the routed connection.
func (r *Router) Conn() *dbus.Conn { return r.conn }

func (r *Router) dispatch(s *dbus.Signal) {
	iface, member := splitName(s.Name)
	r.mu.Lock()
	var fns []func(*dbus.Signal)
	keys := make([]int, 0, len(r.subs))
	for k := range r.subs {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		sb := r.subs[k]
		if sb.iface == iface && sb.member == member && (sb.path == "" || sb.path == s.Path) {
			fns = append(fns, sb.fn)
		}
	}
	r.mu.Unlock()
	for _, fn := range fns {
		fn(s)
	}
}

// Handle subscribes fn to a signal (adding the bus match rule) and returns
// a function that cancels it.
func (r *Router) Handle(path dbus.ObjectPath, iface, member string, fn func(*dbus.Signal)) (func(), error) {
	opts := []dbus.MatchOption{dbus.WithMatchInterface(iface), dbus.WithMatchMember(member)}
	if path != "" {
		opts = append(opts, dbus.WithMatchObjectPath(path))
	}
	if err := r.conn.AddMatchSignal(opts...); err != nil {
		return func() {}, err
	}
	r.mu.Lock()
	id := r.next
	r.next++
	r.subs[id] = sub{path, iface, member, fn}
	r.mu.Unlock()
	return func() {
		r.mu.Lock()
		delete(r.subs, id)
		r.mu.Unlock()
		_ = r.conn.RemoveMatchSignal(opts...)
	}, nil
}

func splitName(name string) (iface, member string) {
	for i := len(name) - 1; i >= 0; i-- {
		if name[i] == '.' {
			return name[:i], name[i+1:]
		}
	}
	return "", name
}
