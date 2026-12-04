package dbusos

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/linuxos"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

const (
	portalName      = "org.freedesktop.portal.Desktop"
	portalPath      = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	shortcutsIface  = "org.freedesktop.portal.GlobalShortcuts"
	requestIface    = "org.freedesktop.portal.Request"
	sessionIface    = "org.freedesktop.portal.Session"
	portalWaitLimit = 9 * time.Second // inside host.CallTimeout
)

// ErrNoPortal is a session without the GlobalShortcuts portal.
var ErrNoPortal = errors.New("dbusos: the GlobalShortcuts portal is not available")

// portalShortcut is one (sa{sv}) entry of BindShortcuts.
type portalShortcut struct {
	ID    string
	Props map[string]dbus.Variant
}

// Shortcuts is globalShortcut through the XDG GlobalShortcuts portal, the
// way Electron registers them on Wayland. The portal binds a whole set per
// session, so every change rebinds the set on a fresh session. An
// activation is "shortcut" {accelerator}.
type Shortcuts struct {
	router *Router
	events Events
	token  atomic.Uint64

	// op serialises Register/Unregister, which wait on the portal; mu
	// guards the state the Activated handler reads, briefly, so a signal
	// arriving mid-rebind never waits on the portal.
	op      sync.Mutex
	mu      sync.Mutex
	session dbus.ObjectPath
	bound   map[string]string // portal id -> accelerator
}

// NewShortcuts checks for the portal and listens for activations.
func NewShortcuts(router *Router, events Events) (*Shortcuts, error) {
	conn := router.Conn()
	v, err := conn.Object(portalName, portalPath).GetProperty(shortcutsIface + ".version")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoPortal, err)
	}
	if ver, ok := v.Value().(uint32); !ok || ver < 1 {
		return nil, ErrNoPortal
	}
	s := &Shortcuts{router: router, events: events, bound: map[string]string{}}
	if _, err := router.Handle(portalPath, shortcutsIface, "Activated", func(sig *dbus.Signal) {
		if len(sig.Body) < 2 {
			return
		}
		session, _ := sig.Body[0].(dbus.ObjectPath)
		id, _ := sig.Body[1].(string)
		s.mu.Lock()
		acc, ok := s.bound[id]
		current := session == s.session
		s.mu.Unlock()
		if ok && current {
			s.events(host.EventShortcut, map[string]any{"accelerator": acc})
		}
	}); err != nil {
		return nil, err
	}
	return s, nil
}

// requestPath is where the portal will put a request's object (the
// sender's unique name without ':' and with '.' as '_').
func requestPath(unique, token string) dbus.ObjectPath {
	sender := strings.ReplaceAll(strings.TrimPrefix(unique, ":"), ".", "_")
	return dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + sender + "/" + token)
}

// request calls a portal method that answers through a Request object and
// waits for its Response.
func (s *Shortcuts) request(method string, options map[string]dbus.Variant, args ...any) (map[string]dbus.Variant, error) {
	conn := s.router.Conn()
	names := conn.Names()
	if len(names) == 0 {
		return nil, errors.New("dbusos: no unique name")
	}
	token := fmt.Sprintf("pangeavpn%d", s.token.Add(1))
	options["handle_token"] = dbus.MakeVariant(token)
	type response struct {
		code    uint32
		results map[string]dbus.Variant
	}
	ch := make(chan response, 1)
	// Subscribe before calling: the Response can come before the reply.
	cancel, err := s.router.Handle(requestPath(names[0], token), requestIface, "Response", func(sig *dbus.Signal) {
		if len(sig.Body) != 2 {
			return
		}
		code, _ := sig.Body[0].(uint32)
		results, _ := sig.Body[1].(map[string]dbus.Variant)
		select {
		case ch <- response{code, results}:
		default:
		}
	})
	if err != nil {
		return nil, err
	}
	defer cancel()
	var handle dbus.ObjectPath
	if err := conn.Object(portalName, portalPath).Call(shortcutsIface+"."+method, 0, append(args, options)...).Store(&handle); err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		if r.code != 0 {
			return nil, fmt.Errorf("dbusos: %s: the portal answered %d", method, r.code)
		}
		return r.results, nil
	case <-time.After(portalWaitLimit):
		_ = conn.Object(portalName, handle).Call(requestIface+".Close", 0).Err
		return nil, fmt.Errorf("dbusos: %s: no answer from the portal", method)
	}
}

// rebind replaces the session with one holding exactly accs. Call with s.op held.
func (s *Shortcuts) rebind(accs map[string]string) (map[string]bool, error) {
	conn := s.router.Conn()
	s.mu.Lock()
	old := s.session
	s.session = ""
	s.bound = map[string]string{}
	s.mu.Unlock()
	if old != "" {
		_ = conn.Object(portalName, old).Call(sessionIface+".Close", 0).Err
	}
	if len(accs) == 0 {
		return map[string]bool{}, nil
	}
	results, err := s.request("CreateSession", map[string]dbus.Variant{
		"session_handle_token": dbus.MakeVariant(fmt.Sprintf("pangeavpn_session%d", s.token.Add(1))),
	})
	if err != nil {
		return nil, err
	}
	var session dbus.ObjectPath
	switch h := results["session_handle"].Value().(type) {
	case string:
		session = dbus.ObjectPath(h)
	case dbus.ObjectPath:
		session = h
	}
	if session == "" {
		return nil, errors.New("dbusos: CreateSession returned no session")
	}
	s.mu.Lock()
	s.session = session
	s.mu.Unlock()
	shortcuts, err := ShortcutList(accs)
	if err != nil {
		return nil, err
	}
	results, err = s.request("BindShortcuts", map[string]dbus.Variant{}, session, shortcuts, "")
	if err != nil {
		return nil, err
	}
	ok := map[string]bool{}
	if v, has := results["shortcuts"]; has {
		var got []portalShortcut
		if err := dbus.Store([]any{v.Value()}, &got); err == nil {
			for _, sc := range got {
				ok[sc.ID] = true
			}
		}
	}
	s.mu.Lock()
	for id, acc := range accs {
		if ok[id] {
			s.bound[id] = acc
		}
	}
	s.mu.Unlock()
	return ok, nil
}

// ShortcutList is BindShortcuts' a(sa{sv}) for a set of id -> accelerator.
func ShortcutList(accs map[string]string) ([]portalShortcut, error) {
	out := make([]portalShortcut, 0, len(accs))
	for id, acc := range accs {
		a, err := linuxos.ParseAccelerator(acc)
		if err != nil {
			return nil, err
		}
		out = append(out, portalShortcut{ID: id, Props: map[string]dbus.Variant{
			"description":       dbus.MakeVariant("PangeaVPN: " + acc),
			"preferred_trigger": dbus.MakeVariant(a.PortalTrigger()),
		}})
	}
	return out, nil
}

func (s *Shortcuts) wanted() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]string{}
	for id, acc := range s.bound {
		out[id] = acc
	}
	return out
}

// Register is globalShortcut.register.
func (s *Shortcuts) Register(acc string) bool {
	if _, err := linuxos.ParseAccelerator(acc); err != nil {
		return false
	}
	id := linuxos.ShortcutID(acc)
	s.op.Lock()
	defer s.op.Unlock()
	if s.IsRegistered(acc) {
		return true
	}
	want := s.wanted()
	want[id] = acc
	ok, err := s.rebind(want)
	return err == nil && ok[id]
}

// Unregister is globalShortcut.unregister.
func (s *Shortcuts) Unregister(acc string) {
	id := linuxos.ShortcutID(acc)
	s.op.Lock()
	defer s.op.Unlock()
	if !s.IsRegistered(acc) {
		return
	}
	want := s.wanted()
	delete(want, id)
	_, _ = s.rebind(want)
}

// IsRegistered is globalShortcut.isRegistered.
func (s *Shortcuts) IsRegistered(acc string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.bound[linuxos.ShortcutID(acc)]
	return ok
}
