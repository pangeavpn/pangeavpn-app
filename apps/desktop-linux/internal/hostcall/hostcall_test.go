package hostcall

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uisession"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

// fakeOS records every call and answers with canned values.
type fakeOS struct {
	mu    sync.Mutex
	calls []string
	args  map[string][]any
}

func (f *fakeOS) rec(name string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
	if f.args == nil {
		f.args = map[string][]any{}
	}
	f.args[name] = args
}

func (f *fakeOS) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeOS) arg(name string) []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.args[name]
}

func (f *fakeOS) CreateWindow(o host.WindowOptions)    { f.rec("CreateWindow", o) }
func (f *fakeOS) SetWindowBounds(r host.Rect)          { f.rec("SetWindowBounds", r) }
func (f *fakeOS) SetWindowPosition(x, y int)           { f.rec("SetWindowPosition", x, y) }
func (f *fakeOS) WindowPosition() host.Point           { f.rec("WindowPosition"); return host.Point{X: 3, Y: 4} }
func (f *fakeOS) SetWindowOpacity(o float64)           { f.rec("SetWindowOpacity", o) }
func (f *fakeOS) ShowWindow()                          { f.rec("ShowWindow") }
func (f *fakeOS) HideWindow()                          { f.rec("HideWindow") }
func (f *fakeOS) FocusWindow()                         { f.rec("FocusWindow") }
func (f *fakeOS) RestoreWindow()                       { f.rec("RestoreWindow") }
func (f *fakeOS) SetVisibleOnAllWorkspaces(v bool)     { f.rec("SetVisibleOnAllWorkspaces", v) }
func (f *fakeOS) CreateTray(icon, tip string)          { f.rec("CreateTray", icon, tip) }
func (f *fakeOS) SetTrayImage(icon string)             { f.rec("SetTrayImage", icon) }
func (f *fakeOS) SetTrayToolTip(text string)           { f.rec("SetTrayToolTip", text) }
func (f *fakeOS) SetTrayMenu(items []host.MenuItem)    { f.rec("SetTrayMenu", items) }
func (f *fakeOS) DestroyTray()                         { f.rec("DestroyTray") }
func (f *fakeOS) NotificationsSupported() bool         { f.rec("NotificationsSupported"); return true }
func (f *fakeOS) ShowNotification(n host.Notification) { f.rec("ShowNotification", n) }
func (f *fakeOS) UnregisterShortcut(acc string)        { f.rec("UnregisterShortcut", acc) }
func (f *fakeOS) SetAppUserModelID(id string)          { f.rec("SetAppUserModelID", id) }
func (f *fakeOS) FocusApp()                            { f.rec("FocusApp") }
func (f *fakeOS) Quit()                                { f.rec("Quit") }
func (f *fakeOS) Relaunch(argv []string)               { f.rec("Relaunch", argv) }
func (f *fakeOS) SetDockVisible(v bool)                { f.rec("SetDockVisible", v) }
func (f *fakeOS) SetDockIcon(icon string)              { f.rec("SetDockIcon", icon) }
func (f *fakeOS) DockVisible() bool                    { f.rec("DockVisible"); return false }
func (f *fakeOS) DestroyWindow()                       { f.rec("DestroyWindow") }
func (f *fakeOS) InstallSecurityGuards()               { f.rec("InstallSecurityGuards") }
func (f *fakeOS) SetApplicationMenu(items []host.MenuItem) {
	f.rec("SetApplicationMenu", len(items))
}
func (f *fakeOS) SetOpenAtLogin(on bool) error { f.rec("SetOpenAtLogin", on); return nil }
func (f *fakeOS) OpenAtLogin() (bool, error)   { f.rec("OpenAtLogin"); return false, nil }
func (f *fakeOS) OpenedAtLogin() bool          { f.rec("OpenedAtLogin"); return false }
func (f *fakeOS) Locale() string               { f.rec("Locale"); return "en-GB" }
func (f *fakeOS) TrayBounds() host.Rect        { f.rec("TrayBounds"); return host.Rect{} }
func (f *fakeOS) CursorScreenPoint() host.Point {
	f.rec("CursorScreenPoint")
	return host.Point{X: 10, Y: 20}
}
func (f *fakeOS) IsShortcutRegistered(acc string) bool {
	f.rec("IsShortcutRegistered", acc)
	return acc == "Alt+P"
}
func (f *fakeOS) RegisterShortcut(acc string) bool {
	f.rec("RegisterShortcut", acc)
	return acc == "Alt+P"
}
func (f *fakeOS) OpenPath(p string) string     { f.rec("OpenPath", p); return "" }
func (f *fakeOS) PrimaryDisplay() host.Display { f.rec("PrimaryDisplay"); return display }
func (f *fakeOS) AllDisplays() []host.Display  { f.rec("AllDisplays"); return []host.Display{display} }
func (f *fakeOS) WindowState() host.WindowState {
	f.rec("WindowState")
	return host.WindowState{Exists: true, Visible: true}
}
func (f *fakeOS) FileIcon(p, size string) (string, error) {
	f.rec("FileIcon", p, size)
	return "data:image/png;base64,AA==", nil
}
func (f *fakeOS) ReadShortcutLink(p string) (host.ShortcutLink, error) {
	f.rec("ReadShortcutLink", p)
	return host.ShortcutLink{}, errors.New("shortcut links are a Windows feature")
}
func (f *fakeOS) OpenExternal(url string) error {
	f.rec("OpenExternal", url)
	if strings.HasPrefix(url, "bad:") {
		return errors.New("no handler for the scheme")
	}
	return nil
}
func (f *fakeOS) ShowOpenDialog(o host.OpenDialogOptions) host.OpenDialogResult {
	f.rec("ShowOpenDialog", o)
	return host.OpenDialogResult{FilePaths: []string{"/usr/share/applications/firefox.desktop"}}
}

var display = host.Display{ID: 1, Bounds: host.Rect{Width: 1920, Height: 1080}, WorkArea: host.Rect{Y: 32, Width: 1920, Height: 1048}, ScaleFactor: 1}

var _ host.Host = (*fakeOS)(nil)

// remoteOverDispatcher wires a host.Remote straight to a dispatcher, as
// the core and the shell are wired through the event queue.
func remoteOverDispatcher(os host.Host) *host.Remote {
	var r *host.Remote
	d := New(os, func(id uint64, result any, err error) {
		rep := host.Reply{ID: id}
		if err != nil {
			rep.Error = err.Error()
		} else {
			rep.Result, _ = json.Marshal(result)
		}
		r.Answer(rep)
	})
	r = host.NewRemote(func(c host.Call) {
		raw, _ := json.Marshal(c)
		go d.Handle(raw)
	})
	return r
}

// Every Host method, called with zero arguments on a Remote, reaches the
// OS method of the same name: the dispatcher knows every wire name.
func TestEveryHostMethodReachesTheOS(t *testing.T) {
	f := &fakeOS{}
	r := remoteOverDispatcher(f)
	hostType := reflect.TypeFor[host.Host]()
	rv := reflect.ValueOf(r)
	for i := range hostType.NumMethod() {
		m := hostType.Method(i)
		fn := rv.MethodByName(m.Name)
		in := make([]reflect.Value, fn.Type().NumIn())
		for j := range in {
			in[j] = reflect.Zero(fn.Type().In(j))
		}
		fn.Call(in)
	}
	deadline := time.Now().Add(5 * time.Second)
	for len(f.seen()) < hostType.NumMethod() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	for i := range hostType.NumMethod() {
		if name := hostType.Method(i).Name; !slices.Contains(f.seen(), name) {
			t.Errorf("%s never reached the OS", name)
		}
	}
	if len(Methods()) != hostType.NumMethod() {
		t.Errorf("dispatcher knows %d methods, Host has %d", len(Methods()), hostType.NumMethod())
	}
}

func TestArgumentsAndAnswersSurviveTheWire(t *testing.T) {
	f := &fakeOS{}
	r := remoteOverDispatcher(f)
	x := 40
	r.CreateWindow(host.WindowOptions{Width: 640, Height: 440, X: &x, Frame: false, UseContentSize: true})
	r.SetWindowPosition(-12, 30)
	r.SetTrayMenu([]host.MenuItem{{ID: "quit", Label: "Quit", Enabled: true}, {Separator: true}})
	r.Relaunch([]string{"--hidden"})
	if p := r.CursorScreenPoint(); p != (host.Point{X: 10, Y: 20}) {
		t.Fatalf("cursor %+v", p)
	}
	if ds := r.AllDisplays(); len(ds) != 1 || ds[0] != display {
		t.Fatalf("displays %+v", ds)
	}
	if !r.RegisterShortcut("Alt+P") || r.RegisterShortcut("Alt+Q") || !r.IsShortcutRegistered("Alt+P") {
		t.Fatal("shortcuts")
	}
	if err := r.OpenExternal("bad:x"); err == nil || err.Error() != "no handler for the scheme" {
		t.Fatalf("openExternal %v", err)
	}
	if err := r.OpenExternal("https://pangeavpn.org"); err != nil {
		t.Fatalf("openExternal %v", err)
	}
	if _, err := r.ReadShortcutLink("x.lnk"); err == nil {
		t.Fatal("readShortcutLink should fail")
	}
	if res := r.ShowOpenDialog(host.OpenDialogOptions{Properties: []string{"openFile"}}); res.Canceled || len(res.FilePaths) != 1 {
		t.Fatalf("dialog %+v", res)
	}
	if u, err := r.FileIcon("/bin/sh", "normal"); err != nil || u != "data:image/png;base64,AA==" {
		t.Fatalf("fileIcon %q %v", u, err)
	}
	if loc := r.Locale(); loc != "en-GB" {
		t.Fatalf("locale %q", loc)
	}
	// Fire-and-forget calls have no answer to wait for: let them land, all
	// four. Each is handled on a goroutine of its own here, so the last one
	// sent may land first.
	landed := func() bool {
		for _, name := range []string{"CreateWindow", "SetWindowPosition", "SetTrayMenu", "Relaunch"} {
			if f.arg(name) == nil {
				return false
			}
		}
		return true
	}
	deadline := time.Now().Add(5 * time.Second)
	for !landed() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !landed() {
		t.Fatal("the fire-and-forget calls did not all land")
	}
	if o := f.arg("CreateWindow")[0].(host.WindowOptions); o.Width != 640 || o.X == nil || *o.X != 40 || !o.UseContentSize {
		t.Fatalf("window options %+v", o)
	}
	if a := f.arg("SetWindowPosition"); a[0] != -12 || a[1] != 30 {
		t.Fatalf("position %v", a)
	}
	if items := f.arg("SetTrayMenu")[0].([]host.MenuItem); len(items) != 2 || items[0].ID != "quit" || !items[1].Separator {
		t.Fatalf("menu %+v", items)
	}
	if argv := f.arg("Relaunch")[0].([]string); !slices.Equal(argv, []string{"--hidden"}) {
		t.Fatalf("relaunch %v", argv)
	}
}

func TestUnknownAndBrokenCallsAreAnswered(t *testing.T) {
	var got []string
	d := New(&fakeOS{}, func(id uint64, result any, err error) {
		got = append(got, err.Error())
	})
	d.Handle(json.RawMessage(`{"id":1,"method":"teleport"}`))
	d.Handle(json.RawMessage(`{"id":2,"method":"registerShortcut","args":[42]}`))
	d.Handle(json.RawMessage(`{"method":"teleport"}`)) // no id: no answer
	if len(got) != 2 || !strings.Contains(got[0], "unknown method") || !strings.Contains(got[1], "argument 0") {
		t.Fatalf("answers %q", got)
	}
}

type panicOS struct{ fakeOS }

func (p *panicOS) WindowState() host.WindowState { panic("boom") }

func TestAPanickingOSAnswersWithAnError(t *testing.T) {
	var gotErr error
	d := New(&panicOS{}, func(id uint64, result any, err error) { gotErr = err })
	d.Handle(json.RawMessage(`{"id":9,"method":"windowState"}`))
	if gotErr == nil || !strings.Contains(gotErr.Error(), "boom") {
		t.Fatalf("err %v", gotErr)
	}
}

// The whole path: the core's host.Remote emits "host.call" on its event
// queue, the session's pump hands it to the dispatcher, the fake OS runs
// it and the answer goes back through "host.reply". OS events go the
// other way through "host.event".
func TestRoundTripThroughTheCore(t *testing.T) {
	core := desktopcore.New(desktopcore.Options{DaemonURL: "http://127.0.0.1:1", UserData: t.TempDir()})
	defer core.Close()
	s := uisession.New(core, func(fn func()) { fn() })
	f := &fakeOS{}
	d := New(f, s.Reply)
	s.OnHostCall(d.Handle)
	stop := make(chan struct{})
	defer close(stop)
	go s.Run(stop)

	if st := core.Host().WindowState(); !st.Exists || !st.Visible {
		t.Fatalf("window state %+v", st)
	}
	if p := core.Host().PrimaryDisplay(); p != display {
		t.Fatalf("primary display %+v", p)
	}
	if err := core.Host().OpenExternal("bad:x"); err == nil {
		t.Fatal("openExternal error lost")
	}

	events := make(chan host.Event, 2)
	core.Host().OnEvent(func(e host.Event) { events <- e })
	s.HostEvent(host.EventTrayMenu, map[string]any{"id": "quit"})
	select {
	case e := <-events:
		if e.Kind != host.EventTrayMenu || e.Data["id"] != "quit" {
			t.Fatalf("event %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host.event never reached the core")
	}
}
