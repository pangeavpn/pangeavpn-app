package dbusos

import (
	"fmt"
	"os"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/linuxos"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

const (
	sniIface     = "org.kde.StatusNotifierItem"
	sniPath      = dbus.ObjectPath("/StatusNotifierItem")
	menuIface    = "com.canonical.dbusmenu"
	menuPath     = dbus.ObjectPath("/MenuBar")
	watcherName  = "org.kde.StatusNotifierWatcher"
	watcherPath  = dbus.ObjectPath("/StatusNotifierWatcher")
	watcherIface = "org.kde.StatusNotifierWatcher"
)

// pixmap is one IconPixmap entry, (iiay).
type pixmap struct {
	W, H int32
	Data []byte
}

// toolTip is the ToolTip property, (sa(iiay)ss).
type toolTip struct {
	IconName string
	Pixmaps  []pixmap
	Title    string
	Text     string
}

// Tray is Electron's Tray on Linux: a StatusNotifierItem registered with
// the session's StatusNotifierWatcher, its context menu a dbusmenu. A
// left click (Activate) is "tray.click"; a menu item is "tray.menu" {id}.
type Tray struct {
	router *Router
	name   string
	props  *prop.Properties
	menu   *dbusMenu
	events Events
	cancel []func()

	mu     sync.Mutex
	closed bool
}

// sniObject carries the StatusNotifierItem methods (only those: Export
// exports every method of the value).
type sniObject struct{ t *Tray }

func (o sniObject) Activate(x, y int32) *dbus.Error {
	o.t.events(host.EventTrayClick, map[string]any{})
	return nil
}

func (o sniObject) SecondaryActivate(x, y int32) *dbus.Error { return nil }

// ContextMenu is a host asking the item to show its own menu; ours is the
// dbusmenu, which hosts show themselves.
func (o sniObject) ContextMenu(x, y int32) *dbus.Error { return nil }

func (o sniObject) Scroll(delta int32, orientation string) *dbus.Error { return nil }

func (o sniObject) ProvideXdgActivationToken(token string) *dbus.Error { return nil }

// NewTray creates the tray icon (Electron: new Tray(image) + setToolTip).
func NewTray(router *Router, iconPath, tip string, events Events) (*Tray, error) {
	conn := router.Conn()
	t := &Tray{router: router, events: events, name: fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())}
	// An unreadable image leaves the icon empty, as new Tray(path) did.
	pix, _ := loadPixmaps(iconPath)
	var err error
	t.menu = newDBusMenu(conn, t.events)
	if err := conn.Export(sniObject{t}, sniPath, sniIface); err != nil {
		return nil, err
	}
	if err := conn.Export(t.menu.object(), menuPath, menuIface); err != nil {
		return nil, err
	}
	str := func(v string) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitFalse} }
	t.props, err = prop.Export(conn, sniPath, prop.Map{
		sniIface: {
			"Category":            str("ApplicationStatus"),
			"Id":                  str("pangeavpn"),
			"Title":               str("PangeaVPN"),
			"Status":              str("Active"),
			"WindowId":            {Value: int32(0), Emit: prop.EmitFalse},
			"IconThemePath":       str(""),
			"IconName":            str(""),
			"IconPixmap":          {Value: pix, Emit: prop.EmitFalse},
			"OverlayIconName":     str(""),
			"OverlayIconPixmap":   {Value: []pixmap{}, Emit: prop.EmitFalse},
			"AttentionIconName":   str(""),
			"AttentionIconPixmap": {Value: []pixmap{}, Emit: prop.EmitFalse},
			"AttentionMovieName":  str(""),
			"ToolTip":             {Value: toolTip{Pixmaps: []pixmap{}, Title: tip}, Emit: prop.EmitFalse},
			"ItemIsMenu":          {Value: false, Emit: prop.EmitFalse},
			"Menu":                {Value: menuPath, Emit: prop.EmitFalse},
		},
	})
	if err != nil {
		return nil, err
	}
	if _, err := prop.Export(conn, menuPath, prop.Map{
		menuIface: {
			"Version":       {Value: uint32(3), Emit: prop.EmitFalse},
			"TextDirection": {Value: "ltr", Emit: prop.EmitFalse},
			"Status":        {Value: "normal", Emit: prop.EmitFalse},
			"IconThemePath": {Value: []string{}, Emit: prop.EmitFalse},
		},
	}); err != nil {
		return nil, err
	}
	if err := exportIntrospection(conn, sniPath, sniIntrospection, t.props.Introspection(sniIface)); err != nil {
		return nil, err
	}
	if err := exportIntrospection(conn, menuPath, menuIntrospection, nil); err != nil {
		return nil, err
	}
	if _, err := conn.RequestName(t.name, dbus.NameFlagDoNotQueue); err != nil {
		return nil, err
	}
	// Register now, and again whenever a watcher (re)appears: a panel
	// restarting drops every item it knew.
	cancel, err := router.Handle("/org/freedesktop/DBus", "org.freedesktop.DBus", "NameOwnerChanged", func(s *dbus.Signal) {
		if len(s.Body) == 3 && s.Body[0] == watcherName && s.Body[2] != "" {
			t.register()
		}
	})
	if err == nil {
		t.cancel = append(t.cancel, cancel)
	}
	t.register()
	return t, nil
}

func (t *Tray) register() {
	t.mu.Lock()
	closed := t.closed
	t.mu.Unlock()
	if closed {
		return
	}
	obj := t.router.Conn().Object(watcherName, watcherPath)
	// No watcher (GNOME without the AppIndicator extension) means no tray,
	// as it did for Electron; the item stays exported for when one comes.
	_ = obj.Call(watcherIface+".RegisterStatusNotifierItem", 0, t.name).Err
}

func loadPixmaps(path string) ([]pixmap, error) {
	if path == "" {
		return []pixmap{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return []pixmap{}, err
	}
	pms, err := linuxos.PixmapsFromPNG(raw, 16, 22, 24, 32, 48, 64)
	if err != nil {
		return []pixmap{}, err
	}
	out := make([]pixmap, len(pms))
	for i, p := range pms {
		out[i] = pixmap{p.Width, p.Height, p.Data}
	}
	return out, nil
}

// SetImage is tray.setImage.
func (t *Tray) SetImage(iconPath string) error {
	pix, err := loadPixmaps(iconPath)
	if err != nil {
		return err
	}
	t.props.SetMust(sniIface, "IconPixmap", pix)
	return t.router.Conn().Emit(sniPath, sniIface+".NewIcon")
}

// SetToolTip is tray.setToolTip.
func (t *Tray) SetToolTip(text string) error {
	t.props.SetMust(sniIface, "ToolTip", toolTip{Pixmaps: []pixmap{}, Title: text})
	return t.router.Conn().Emit(sniPath, sniIface+".NewToolTip")
}

// SetMenu is tray.setContextMenu(Menu.buildFromTemplate(items)).
func (t *Tray) SetMenu(items []host.MenuItem) { t.menu.set(items) }

// Close is tray.destroy: the item leaves the bus.
func (t *Tray) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	t.mu.Unlock()
	for _, c := range t.cancel {
		c()
	}
	conn := t.router.Conn()
	_, _ = conn.ReleaseName(t.name)
	_ = conn.Export(nil, sniPath, sniIface)
	_ = conn.Export(nil, menuPath, menuIface)
	_ = conn.Export(nil, sniPath, "org.freedesktop.DBus.Properties")
	_ = conn.Export(nil, menuPath, "org.freedesktop.DBus.Properties")
	_ = conn.Export(nil, sniPath, "org.freedesktop.DBus.Introspectable")
	_ = conn.Export(nil, menuPath, "org.freedesktop.DBus.Introspectable")
}

func exportIntrospection(conn *dbus.Conn, path dbus.ObjectPath, iface introspect.Interface, props []introspect.Property) error {
	if props != nil {
		iface.Properties = props
	}
	node := &introspect.Node{
		Name: string(path),
		Interfaces: []introspect.Interface{
			introspect.IntrospectData,
			prop.IntrospectData,
			iface,
		},
	}
	return conn.Export(introspect.NewIntrospectable(node), path, "org.freedesktop.DBus.Introspectable")
}

func arg(name, typ, dir string) introspect.Arg {
	return introspect.Arg{Name: name, Type: typ, Direction: dir}
}

var sniIntrospection = introspect.Interface{
	Name: sniIface,
	Methods: []introspect.Method{
		{Name: "Activate", Args: []introspect.Arg{arg("x", "i", "in"), arg("y", "i", "in")}},
		{Name: "SecondaryActivate", Args: []introspect.Arg{arg("x", "i", "in"), arg("y", "i", "in")}},
		{Name: "ContextMenu", Args: []introspect.Arg{arg("x", "i", "in"), arg("y", "i", "in")}},
		{Name: "Scroll", Args: []introspect.Arg{arg("delta", "i", "in"), arg("orientation", "s", "in")}},
		{Name: "ProvideXdgActivationToken", Args: []introspect.Arg{arg("token", "s", "in")}},
	},
	Signals: []introspect.Signal{
		{Name: "NewTitle"}, {Name: "NewIcon"}, {Name: "NewAttentionIcon"},
		{Name: "NewOverlayIcon"}, {Name: "NewToolTip"},
		{Name: "NewStatus", Args: []introspect.Arg{arg("status", "s", "")}},
	},
}
