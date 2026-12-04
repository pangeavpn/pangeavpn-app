package dbusos

import (
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

// recorder collects host events.
type recorder struct {
	mu  sync.Mutex
	got []string
	ch  chan struct{}
}

func newRecorder() *recorder { return &recorder{ch: make(chan struct{}, 64)} }

func (r *recorder) events(kind string, data map[string]any) {
	r.mu.Lock()
	s := kind
	if id, ok := data["id"]; ok {
		s += " " + id.(string)
	}
	if acc, ok := data["accelerator"]; ok {
		s += " " + acc.(string)
	}
	r.got = append(r.got, s)
	r.mu.Unlock()
	r.ch <- struct{}{}
}

func (r *recorder) wait(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		r.mu.Lock()
		ok := slices.Contains(r.got, want)
		r.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-r.ch:
		case <-deadline:
			t.Fatalf("no %q among %q", want, r.got)
		}
	}
}

func TestMenuLayoutAndClicks(t *testing.T) {
	rec := newRecorder()
	m := newDBusMenu(nil, rec.events)
	m.set([]host.MenuItem{
		{ID: "show", Label: "Show PangeaVPN", Enabled: true},
		{Separator: true},
		{ID: "connect", Label: "Connect_now", Enabled: false},
		{ID: "quit", Label: "Quit", Enabled: true},
	})
	rev, root := m.layout(0, -1, nil)
	if rev != 2 || root.ID != 0 || len(root.Children) != 4 {
		t.Fatalf("rev %d root %+v", rev, root)
	}
	third := root.Children[2].Value().(menuLayout)
	if third.ID != 3 || third.Props["label"].Value() != "Connect__now" || third.Props["enabled"].Value() != false {
		t.Fatalf("item %+v", third)
	}
	if sep := root.Children[1].Value().(menuLayout); sep.Props["type"].Value() != "separator" {
		t.Fatalf("separator %+v", sep)
	}
	if _, only := m.layout(0, -1, []string{"label"}); len(only.Children[0].Value().(menuLayout).Props) != 1 {
		t.Fatal("property filter ignored")
	}
	obj := m.object()
	if ids, _ := obj.EventGroup([]menuEvent{{ID: 4, EventID: "clicked"}, {ID: 3, EventID: "clicked"}, {ID: 9, EventID: "clicked"}}); !slices.Equal(ids, []int32{9}) {
		t.Fatalf("id errors %v", ids)
	}
	if err := obj.Event(1, "hovered", dbus.MakeVariant(""), 0); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rec.got, []string{"tray.menu quit"}) {
		t.Fatalf("events %q (a disabled item and a hover must not fire)", rec.got)
	}
}

func TestNotifyArgs(t *testing.T) {
	n := &Notifier{appName: "PangeaVPN", DesktopEntry: "pangeavpn"}
	args := n.NotifyArgs(host.Notification{ID: "n1", Title: "Connected", Body: "via Stealth", Silent: true, IconPath: "/opt/PangeaVPN/icon.png"})
	if len(args) != 8 || args[0] != "PangeaVPN" || args[2] != "/opt/PangeaVPN/icon.png" || args[3] != "Connected" || args[7] != int32(-1) {
		t.Fatalf("args %v", args)
	}
	hints := args[6].(map[string]dbus.Variant)
	if hints["suppress-sound"].Value() != true || hints["desktop-entry"].Value() != "pangeavpn" {
		t.Fatalf("hints %v", hints)
	}
	if !slices.Equal(args[5].([]string), []string{"default", "Open"}) {
		t.Fatalf("actions %v", args[5])
	}
}

func TestSleepEvent(t *testing.T) {
	if k, ok := SleepEvent([]any{true}); !ok || k != host.EventPowerSuspend {
		t.Fatal("suspend")
	}
	if k, ok := SleepEvent([]any{false}); !ok || k != host.EventPowerResume {
		t.Fatal("resume")
	}
	if _, ok := SleepEvent([]any{"x"}); ok {
		t.Fatal("junk")
	}
}

func TestShortcutListAndRequestPath(t *testing.T) {
	list, err := ShortcutList(map[string]string{"pangeavpn-x": "CommandOrControl+Alt+Shift+F12"})
	if err != nil || len(list) != 1 || list[0].Props["preferred_trigger"].Value() != "CTRL+ALT+SHIFT+F12" {
		t.Fatalf("%+v %v", list, err)
	}
	if p := requestPath(":1.42", "tok"); p != "/org/freedesktop/portal/desktop/request/1_42/tok" {
		t.Fatalf("path %s", p)
	}
}

// ── On a real session bus (CI runs these under dbus-run-session) ──────

func sessionBus(t *testing.T) *dbus.Conn {
	t.Helper()
	if os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("no session bus")
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Skip("no session bus:", err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn
}

type fakeWatcher struct {
	mu    sync.Mutex
	items []string
}

func (w *fakeWatcher) RegisterStatusNotifierItem(service string) *dbus.Error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.items = append(w.items, service)
	return nil
}

func TestTrayOnTheBus(t *testing.T) {
	panel := sessionBus(t)
	w := &fakeWatcher{}
	if err := panel.Export(w, watcherPath, watcherIface); err != nil {
		t.Fatal(err)
	}
	if reply, err := panel.RequestName(watcherName, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skipf("cannot own the watcher name: %v %v", reply, err)
	}
	app := sessionBus(t)
	rec := newRecorder()
	tray, err := NewTray(NewRouter(app), "../../../desktop/build/PangeaVPN_linux.png", "PangeaVPN", rec.events)
	if err != nil {
		t.Fatal(err)
	}
	defer tray.Close()
	w.mu.Lock()
	items := slices.Clone(w.items)
	w.mu.Unlock()
	if len(items) != 1 || items[0] != tray.name {
		t.Fatalf("registered %v", items)
	}

	item := panel.Object(tray.name, sniPath)
	pix, err := item.GetProperty(sniIface + ".IconPixmap")
	if err != nil {
		t.Fatal(err)
	}
	var pms []pixmap
	if err := dbus.Store([]any{pix.Value()}, &pms); err != nil || len(pms) == 0 {
		t.Fatalf("pixmaps %d %v", len(pms), err)
	}
	if err := item.Call(sniIface+".Activate", 0, int32(5), int32(5)).Err; err != nil {
		t.Fatal(err)
	}
	rec.wait(t, "tray.click")

	tray.SetMenu([]host.MenuItem{{ID: "quit", Label: "Quit", Enabled: true}})
	menu := panel.Object(tray.name, menuPath)
	var rev uint32
	var layout menuLayout
	if err := menu.Call(menuIface+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&rev, &layout); err != nil {
		t.Fatal(err)
	}
	if len(layout.Children) != 1 {
		t.Fatalf("layout %+v", layout)
	}
	if err := menu.Call(menuIface+".Event", 0, int32(1), "clicked", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
		t.Fatal(err)
	}
	rec.wait(t, "tray.menu quit")

	if err := tray.SetToolTip("PangeaVPN (Connected)"); err != nil {
		t.Fatal(err)
	}
	tip, err := item.GetProperty(sniIface + ".ToolTip")
	if err != nil {
		t.Fatal(err)
	}
	var tt toolTip
	if err := dbus.Store([]any{tip.Value()}, &tt); err != nil || tt.Title != "PangeaVPN (Connected)" {
		t.Fatalf("tooltip %+v %v", tt, err)
	}
}

type fakeNotifications struct {
	conn *dbus.Conn
	mu   sync.Mutex
	got  []string
}

func (f *fakeNotifications) Notify(app string, replaces uint32, icon, summary, body string, actions []string, hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
	f.mu.Lock()
	f.got = append(f.got, summary)
	f.mu.Unlock()
	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = f.conn.Emit(notifyPath, notifyIface+".ActionInvoked", uint32(42), "default")
	}()
	return 42, nil
}

func TestNotificationsOnTheBus(t *testing.T) {
	server := sessionBus(t)
	f := &fakeNotifications{conn: server}
	if err := server.Export(f, notifyPath, notifyIface); err != nil {
		t.Fatal(err)
	}
	if reply, err := server.RequestName(notifyName, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skipf("cannot own the notifications name: %v %v", reply, err)
	}
	rec := newRecorder()
	n := NewNotifier(NewRouter(sessionBus(t)), "PangeaVPN", rec.events)
	if !n.Supported() {
		t.Fatal("a server owns the name, yet notifications are unsupported")
	}
	if err := n.Show(host.Notification{ID: "status-1", Title: "Connected"}); err != nil {
		t.Fatal(err)
	}
	rec.wait(t, "notification.click status-1")
}

// fakePortal answers CreateSession and BindShortcuts through Request
// objects, as xdg-desktop-portal does.
type fakePortal struct {
	conn *dbus.Conn
	mu   sync.Mutex
	n    int
	last []portalShortcut
}

func (p *fakePortal) respond(sender dbus.Sender, options map[string]dbus.Variant, results map[string]dbus.Variant) dbus.ObjectPath {
	token, _ := options["handle_token"].Value().(string)
	path := requestPath(string(sender), token)
	go func() {
		time.Sleep(20 * time.Millisecond)
		_ = p.conn.Emit(path, requestIface+".Response", uint32(0), results)
	}()
	return path
}

func (p *fakePortal) CreateSession(sender dbus.Sender, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	p.mu.Lock()
	p.n++
	session := "/org/freedesktop/portal/desktop/session/test/s" + string(rune('0'+p.n))
	p.mu.Unlock()
	return p.respond(sender, options, map[string]dbus.Variant{"session_handle": dbus.MakeVariant(session)}), nil
}

func (p *fakePortal) BindShortcuts(sender dbus.Sender, session dbus.ObjectPath, shortcuts []portalShortcut, parent string, options map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	p.mu.Lock()
	p.last = shortcuts
	p.mu.Unlock()
	go func() {
		time.Sleep(100 * time.Millisecond)
		if len(shortcuts) > 0 {
			_ = p.conn.Emit(portalPath, shortcutsIface+".Activated", session, shortcuts[0].ID, uint64(1), map[string]dbus.Variant{})
		}
	}()
	return p.respond(sender, options, map[string]dbus.Variant{"shortcuts": dbus.MakeVariant(shortcuts)}), nil
}

func TestPortalShortcutsOnTheBus(t *testing.T) {
	server := sessionBus(t)
	p := &fakePortal{conn: server}
	if err := server.Export(p, portalPath, shortcutsIface); err != nil {
		t.Fatal(err)
	}
	if _, err := prop.Export(server, portalPath, prop.Map{shortcutsIface: {"version": {Value: uint32(1)}}}); err != nil {
		t.Fatal(err)
	}
	if reply, err := server.RequestName(portalName, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skipf("cannot own the portal name: %v %v", reply, err)
	}
	rec := newRecorder()
	s, err := NewShortcuts(NewRouter(sessionBus(t)), rec.events)
	if err != nil {
		t.Fatal(err)
	}
	const acc = "CommandOrControl+Alt+Shift+F12"
	if !s.Register(acc) || !s.IsRegistered(acc) {
		t.Fatal("register")
	}
	rec.wait(t, "shortcut "+acc)
	s.Unregister(acc)
	if s.IsRegistered(acc) {
		t.Fatal("still registered")
	}
	if s.Register("Ctrl+Nope") {
		t.Fatal("a bad accelerator registered")
	}
}
