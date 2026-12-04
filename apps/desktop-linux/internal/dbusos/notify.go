package dbusos

import (
	"slices"
	"sync"

	"github.com/godbus/dbus/v5"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

const (
	notifyName  = "org.freedesktop.Notifications"
	notifyPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyIface = "org.freedesktop.Notifications"
)

// Notifier is Electron's Notification on Linux (libnotify, which speaks
// org.freedesktop.Notifications). A click on the notification (its
// "default" action) is "notification.click" {id}.
type Notifier struct {
	router  *Router
	events  Events
	appName string
	// DesktopEntry names the .desktop file, so the server shows the app's icon and name.
	DesktopEntry string

	mu   sync.Mutex
	open map[uint32]string // server id -> host notification id
}

// NewNotifier listens for the server's ActionInvoked and NotificationClosed.
func NewNotifier(router *Router, appName string, events Events) *Notifier {
	n := &Notifier{router: router, events: events, appName: appName, DesktopEntry: "pangeavpn", open: map[uint32]string{}}
	_, _ = router.Handle(notifyPath, notifyIface, "ActionInvoked", func(s *dbus.Signal) {
		if len(s.Body) != 2 {
			return
		}
		id, _ := s.Body[0].(uint32)
		action, _ := s.Body[1].(string)
		n.mu.Lock()
		hostID, ok := n.open[id]
		n.mu.Unlock()
		if ok && action == "default" {
			n.events(host.EventNotificationClick, map[string]any{"id": hostID})
		}
	})
	_, _ = router.Handle(notifyPath, notifyIface, "NotificationClosed", func(s *dbus.Signal) {
		if len(s.Body) >= 1 {
			if id, ok := s.Body[0].(uint32); ok {
				n.mu.Lock()
				delete(n.open, id)
				n.mu.Unlock()
			}
		}
	})
	return n
}

// Supported is Notification.isSupported(): a notification server owns the
// name or can be started for it.
func (n *Notifier) Supported() bool {
	conn := n.router.Conn()
	var owned bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, notifyName).Store(&owned); err == nil && owned {
		return true
	}
	var activatable []string
	if err := conn.BusObject().Call("org.freedesktop.DBus.ListActivatableNames", 0).Store(&activatable); err == nil {
		return slices.Contains(activatable, notifyName)
	}
	return false
}

// NotifyArgs are the Notify call's arguments for a notification.
func (n *Notifier) NotifyArgs(note host.Notification) []any {
	hints := map[string]dbus.Variant{
		"urgency": dbus.MakeVariant(byte(1)),
	}
	if n.DesktopEntry != "" {
		hints["desktop-entry"] = dbus.MakeVariant(n.DesktopEntry)
	}
	if note.Silent {
		hints["suppress-sound"] = dbus.MakeVariant(true)
	}
	return []any{
		n.appName,
		uint32(0),     // replaces_id
		note.IconPath, // app_icon: a file path or icon name
		note.Title,
		note.Body,
		[]string{"default", "Open"},
		hints,
		int32(-1), // the server's default timeout
	}
}

// Show is new Notification({title, body, silent, icon}).show().
func (n *Notifier) Show(note host.Notification) error {
	var id uint32
	err := n.router.Conn().Object(notifyName, notifyPath).Call(notifyIface+".Notify", 0, n.NotifyArgs(note)...).Store(&id)
	if err != nil {
		return err
	}
	n.mu.Lock()
	n.open[id] = note.ID
	n.mu.Unlock()
	return nil
}
