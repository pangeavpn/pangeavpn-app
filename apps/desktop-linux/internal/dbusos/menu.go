package dbusos

import (
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

// menuLayout is one dbusmenu node, (ia{sv}av); children are variants of
// the same structure.
type menuLayout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

// itemProps is one entry of GetGroupProperties, (ia{sv}).
type itemProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

// menuEvent is one entry of EventGroup, (isvu).
type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

// dbusMenu is the tray's context menu as com.canonical.dbusmenu. Item n
// (1-based) is items[n-1]; id 0 is the root.
type dbusMenu struct {
	conn   *dbus.Conn
	events Events

	mu       sync.Mutex
	items    []host.MenuItem
	revision uint32
}

func newDBusMenu(conn *dbus.Conn, events Events) *dbusMenu {
	return &dbusMenu{conn: conn, events: events, revision: 1}
}

func (m *dbusMenu) set(items []host.MenuItem) {
	m.mu.Lock()
	m.items = append([]host.MenuItem(nil), items...)
	m.revision++
	rev := m.revision
	m.mu.Unlock()
	if m.conn != nil {
		_ = m.conn.Emit(menuPath, menuIface+".LayoutUpdated", rev, int32(0))
	}
}

// itemProperties are one item's dbusmenu properties. Labels escape "_",
// which dbusmenu reads as a mnemonic marker, as Electron's did.
func itemProperties(it host.MenuItem) map[string]dbus.Variant {
	if it.Separator {
		return map[string]dbus.Variant{
			"type":    dbus.MakeVariant("separator"),
			"visible": dbus.MakeVariant(true),
		}
	}
	label := make([]rune, 0, len(it.Label))
	for _, r := range it.Label {
		if r == '_' {
			label = append(label, '_')
		}
		label = append(label, r)
	}
	return map[string]dbus.Variant{
		"label":   dbus.MakeVariant(string(label)),
		"enabled": dbus.MakeVariant(it.Enabled),
		"visible": dbus.MakeVariant(true),
	}
}

func filterProps(p map[string]dbus.Variant, names []string) map[string]dbus.Variant {
	if len(names) == 0 {
		return p
	}
	out := map[string]dbus.Variant{}
	for _, n := range names {
		if v, ok := p[n]; ok {
			out[n] = v
		}
	}
	return out
}

func (m *dbusMenu) props(id int32) (map[string]dbus.Variant, bool) {
	if id == 0 {
		return map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, true
	}
	if id < 1 || int(id) > len(m.items) {
		return nil, false
	}
	return itemProperties(m.items[id-1]), true
}

// layout is GetLayout for the root (the only parent: the menu is flat).
func (m *dbusMenu) layout(parent int32, depth int32, names []string) (uint32, menuLayout) {
	m.mu.Lock()
	defer m.mu.Unlock()
	props, ok := m.props(parent)
	if !ok {
		return m.revision, menuLayout{ID: parent, Props: map[string]dbus.Variant{}, Children: []dbus.Variant{}}
	}
	root := menuLayout{ID: parent, Props: filterProps(props, names), Children: []dbus.Variant{}}
	if parent == 0 && depth != 0 {
		for i := range m.items {
			id := int32(i + 1)
			p, _ := m.props(id)
			root.Children = append(root.Children, dbus.MakeVariant(menuLayout{ID: id, Props: filterProps(p, names), Children: []dbus.Variant{}}))
		}
	}
	return m.revision, root
}

func (m *dbusMenu) event(id int32, eventID string) bool {
	m.mu.Lock()
	var item *host.MenuItem
	if id >= 1 && int(id) <= len(m.items) {
		it := m.items[id-1]
		item = &it
	}
	m.mu.Unlock()
	if item == nil {
		return false
	}
	if eventID == "clicked" && !item.Separator && item.Enabled {
		m.events(host.EventTrayMenu, map[string]any{"id": item.ID})
	}
	return true
}

func (m *dbusMenu) object() menuObject { return menuObject{m} }

// menuObject carries the dbusmenu methods only.
type menuObject struct{ m *dbusMenu }

func (o menuObject) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, menuLayout, *dbus.Error) {
	rev, l := o.m.layout(parentID, recursionDepth, propertyNames)
	return rev, l, nil
}

func (o menuObject) GetGroupProperties(ids []int32, propertyNames []string) ([]itemProps, *dbus.Error) {
	o.m.mu.Lock()
	defer o.m.mu.Unlock()
	out := []itemProps{}
	if len(ids) == 0 {
		for i := 0; i <= len(o.m.items); i++ {
			ids = append(ids, int32(i))
		}
	}
	for _, id := range ids {
		if p, ok := o.m.props(id); ok {
			out = append(out, itemProps{ID: id, Props: filterProps(p, propertyNames)})
		}
	}
	return out, nil
}

func (o menuObject) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	o.m.mu.Lock()
	defer o.m.mu.Unlock()
	p, ok := o.m.props(id)
	if !ok {
		return dbus.MakeVariant(""), dbus.MakeFailedError(errUnknownItem)
	}
	v, ok := p[name]
	if !ok {
		return dbus.MakeVariant(""), dbus.MakeFailedError(errUnknownProperty)
	}
	return v, nil
}

func (o menuObject) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if !o.m.event(id, eventID) && id != 0 {
		return dbus.MakeFailedError(errUnknownItem)
	}
	return nil
}

func (o menuObject) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	idErrors := []int32{}
	for _, e := range events {
		if !o.m.event(e.ID, e.EventID) && e.ID != 0 {
			idErrors = append(idErrors, e.ID)
		}
	}
	return idErrors, nil
}

func (o menuObject) AboutToShow(id int32) (bool, *dbus.Error) { return false, nil }

func (o menuObject) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

type menuError string

func (e menuError) Error() string { return string(e) }

const (
	errUnknownItem     = menuError("unknown menu item")
	errUnknownProperty = menuError("unknown property")
)

var menuIntrospection = introspect.Interface{
	Name: menuIface,
	Methods: []introspect.Method{
		{Name: "GetLayout", Args: []introspect.Arg{arg("parentId", "i", "in"), arg("recursionDepth", "i", "in"), arg("propertyNames", "as", "in"), arg("revision", "u", "out"), arg("layout", "(ia{sv}av)", "out")}},
		{Name: "GetGroupProperties", Args: []introspect.Arg{arg("ids", "ai", "in"), arg("propertyNames", "as", "in"), arg("properties", "a(ia{sv})", "out")}},
		{Name: "GetProperty", Args: []introspect.Arg{arg("id", "i", "in"), arg("name", "s", "in"), arg("value", "v", "out")}},
		{Name: "Event", Args: []introspect.Arg{arg("id", "i", "in"), arg("eventId", "s", "in"), arg("data", "v", "in"), arg("timestamp", "u", "in")}},
		{Name: "EventGroup", Args: []introspect.Arg{arg("events", "a(isvu)", "in"), arg("idErrors", "ai", "out")}},
		{Name: "AboutToShow", Args: []introspect.Arg{arg("id", "i", "in"), arg("needUpdate", "b", "out")}},
		{Name: "AboutToShowGroup", Args: []introspect.Arg{arg("ids", "ai", "in"), arg("updatesNeeded", "ai", "out"), arg("idErrors", "ai", "out")}},
	},
	Signals: []introspect.Signal{
		{Name: "ItemsPropertiesUpdated", Args: []introspect.Arg{arg("updatedProps", "a(ia{sv})", ""), arg("removedProps", "a(ias)", "")}},
		{Name: "LayoutUpdated", Args: []introspect.Arg{arg("revision", "u", ""), arg("parent", "i", "")}},
		{Name: "ItemActivationRequested", Args: []introspect.Arg{arg("id", "i", ""), arg("timestamp", "u", "")}},
	},
	Properties: []introspect.Property{
		{Name: "Version", Type: "u", Access: "read"},
		{Name: "TextDirection", Type: "s", Access: "read"},
		{Name: "Status", Type: "s", Access: "read"},
		{Name: "IconThemePath", Type: "as", Access: "read"},
	},
}
