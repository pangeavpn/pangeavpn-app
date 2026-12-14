//go:build linux

package gtkui

import (
	"context"
	"encoding/base64"
	"errors"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/godbus/dbus/v5"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/dbusos"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/linuxos"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

// linuxHost is host.Host on GTK, D-Bus and (where it runs) X11. Calls come
// from the session's pump goroutine; window work hops to the UI thread.
type linuxHost struct {
	app    *adw.Application
	s      *Shell
	events dbusos.Events

	// active is set once the main-process port has made a host call: the
	// window's close button is then its to handle.
	active atomic.Bool

	mu        sync.Mutex
	session   *dbusos.Router
	tray      *dbusos.Tray
	notifier  *dbusos.Notifier
	shortcuts *dbusos.Shortcuts
	portalErr error
	grabber   *x11Grabber
	grabTried bool
	stopSleep func()
	relaunch  []string

	opener linuxos.Opener
}

var _ host.Host = (*linuxHost)(nil)

func newLinuxHost(app *adw.Application, s *Shell, events dbusos.Events) *linuxHost {
	h := &linuxHost{app: app, s: s, events: events, opener: linuxos.Opener{Run: linuxos.ExecRunner, Timeout: 10 * time.Second}}
	if conn, err := dbus.ConnectSessionBus(); err == nil {
		h.session = dbusos.NewRouter(conn)
	} else {
		s.logf("session bus: %v", err)
	}
	if conn, err := dbus.ConnectSystemBus(); err == nil {
		if cancel, err := dbusos.WatchSleep(dbusos.NewRouter(conn), events); err == nil {
			h.stopSleep = cancel
		} else {
			s.logf("login1 PrepareForSleep: %v", err)
		}
	}
	return h
}

// onUI runs fn on the GTK thread and waits for its answer.
func onUI[T any](fn func() T) T {
	ch := make(chan T, 1)
	coreglib.IdleAdd(func() { ch <- fn() })
	return <-ch
}

// later runs fn on the GTK thread, in call order, without waiting.
func later(fn func()) { coreglib.IdleAdd(fn) }

func (h *linuxHost) win() *gtk.ApplicationWindow { return h.s.win }

func (h *linuxHost) surface() gdk.Surfacer {
	n := gtk.BaseWidget(h.win()).Native()
	if n == nil {
		return nil
	}
	return n.Surface()
}

// ── BrowserWindow ──────────────────────────────────────────────

func (h *linuxHost) CreateWindow(o host.WindowOptions) {
	h.active.Store(true)
	later(func() {
		w := h.win()
		w.SetDecorated(o.Frame)
		w.SetResizable(o.Resizable)
		if o.Width > 0 && o.Height > 0 {
			h.s.root.SetSizeRequest(o.Width, o.Height)
		}
		if o.IconPath != "" {
			w.SetIconName(strings.TrimSuffix(filepath.Base(o.IconPath), filepath.Ext(o.IconPath)))
		}
		apply := func() {
			if s := h.surface(); s != nil {
				x11SkipTaskbar(s, o.SkipTaskbar)
				x11Above(s, o.AlwaysOnTop)
				if o.X != nil && o.Y != nil {
					x11Move(s, *o.X, *o.Y)
				}
			}
		}
		if w.Realized() {
			apply()
		} else {
			w.ConnectRealize(apply)
		}
	})
}

func (h *linuxHost) SetWindowBounds(r host.Rect) {
	later(func() {
		if r.Width > 0 && r.Height > 0 {
			h.s.root.SetSizeRequest(r.Width, r.Height)
		}
		if s := h.surface(); s != nil {
			x11Move(s, r.X, r.Y)
		}
	})
}

func (h *linuxHost) SetWindowPosition(x, y int) {
	later(func() {
		if s := h.surface(); s != nil {
			x11Move(s, x, y)
		}
	})
}

func (h *linuxHost) WindowPosition() host.Point {
	return onUI(func() host.Point {
		if s := h.surface(); s != nil {
			if x, y, ok := x11Position(s); ok {
				return host.Point{X: x, Y: y}
			}
		}
		return host.Point{}
	})
}

func (h *linuxHost) SetWindowOpacity(opacity float64) { later(func() { h.win().SetOpacity(opacity) }) }
func (h *linuxHost) ShowWindow()                      { later(func() { h.win().Present() }) }
func (h *linuxHost) HideWindow()                      { later(func() { h.win().SetVisible(false) }) }
func (h *linuxHost) FocusWindow()                     { later(func() { h.win().Present() }) }
func (h *linuxHost) RestoreWindow()                   { later(func() { h.win().Unminimize(); h.win().Present() }) }

func (h *linuxHost) WindowState() host.WindowState {
	return onUI(func() host.WindowState {
		w := h.win()
		st := host.WindowState{Exists: true, Visible: w.Visible(), Focused: w.IsActive()}
		if s := h.surface(); s != nil {
			st.Minimized = minimized(s)
		}
		return st
	})
}

func (h *linuxHost) SetVisibleOnAllWorkspaces(visible bool) {
	later(func() {
		if s := h.surface(); s != nil {
			x11Sticky(s, visible)
		}
	})
}

// ── screen ─────────────────────────────────────────────────────

func (h *linuxHost) CursorScreenPoint() host.Point {
	return onUI(func() host.Point {
		if x, y, ok := x11Pointer(gdk.DisplayGetDefault()); ok {
			return host.Point{X: x, Y: y}
		}
		// Wayland keeps the pointer from clients: the primary display's
		// centre stands in.
		d := h.primary()
		return host.Point{X: d.Bounds.X + d.Bounds.Width/2, Y: d.Bounds.Y + d.Bounds.Height/2}
	})
}

func (h *linuxHost) PrimaryDisplay() host.Display { return onUI(h.primary) }

func (h *linuxHost) AllDisplays() []host.Display { return onUI(h.displays) }

func (h *linuxHost) primary() host.Display {
	all := h.displays()
	if len(all) == 0 {
		return host.Display{ScaleFactor: 1, Bounds: host.Rect{Width: 1920, Height: 1080}, WorkArea: host.Rect{Width: 1920, Height: 1080}}
	}
	if p := x11PrimaryMonitor(gdk.DisplayGetDefault()); p != 0 {
		for i, m := range monitors() {
			if coreglib.InternObject(m).Native() == p {
				return all[i]
			}
		}
	}
	return all[0]
}

func monitors() []*gdk.Monitor {
	list := gdk.DisplayGetDefault().Monitors()
	var out []*gdk.Monitor
	for i := uint(0); i < list.NItems(); i++ {
		if m, ok := list.Item(i).Cast().(*gdk.Monitor); ok {
			out = append(out, m)
		}
	}
	return out
}

func (h *linuxHost) displays() []host.Display {
	var out []host.Display
	for _, m := range monitors() {
		g := m.Geometry()
		d := host.Display{
			Bounds:      host.Rect{X: g.X(), Y: g.Y(), Width: g.Width(), Height: g.Height()},
			ScaleFactor: float64(m.ScaleFactor()),
		}
		d.WorkArea = d.Bounds
		if x, y, w, hh, ok := x11Workarea(m); ok {
			d.WorkArea = host.Rect{X: x, Y: y, Width: w, Height: hh}
		}
		id := fnv.New64a()
		id.Write([]byte(m.Connector()))
		d.ID = int64(id.Sum64() >> 1)
		out = append(out, d)
	}
	return out
}

// ── Tray ───────────────────────────────────────────────────────

func (h *linuxHost) CreateTray(iconPath, toolTip string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.session == nil || h.tray != nil {
		return
	}
	t, err := dbusos.NewTray(h.session, iconPath, toolTip, h.events)
	if err != nil {
		h.s.logf("tray: %v", err)
		return
	}
	h.tray = t
}

func (h *linuxHost) withTray(fn func(t *dbusos.Tray)) {
	h.mu.Lock()
	t := h.tray
	h.mu.Unlock()
	if t != nil {
		fn(t)
	}
}

func (h *linuxHost) SetTrayImage(iconPath string) {
	h.withTray(func(t *dbusos.Tray) {
		if err := t.SetImage(iconPath); err != nil {
			h.s.logf("tray image: %v", err)
		}
	})
}

func (h *linuxHost) SetTrayToolTip(text string) {
	h.withTray(func(t *dbusos.Tray) { _ = t.SetToolTip(text) })
}

func (h *linuxHost) SetTrayMenu(items []host.MenuItem) {
	h.withTray(func(t *dbusos.Tray) { t.SetMenu(items) })
}

// TrayBounds: StatusNotifierItem does not tell an item where it is drawn,
// as Electron's tray.getBounds() on Linux reports zeros.
func (h *linuxHost) TrayBounds() host.Rect { return host.Rect{} }

func (h *linuxHost) DestroyTray() {
	h.mu.Lock()
	t := h.tray
	h.tray = nil
	h.mu.Unlock()
	if t != nil {
		t.Close()
	}
}

// ── Notification ───────────────────────────────────────────────

func (h *linuxHost) notify() *dbusos.Notifier {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.notifier == nil && h.session != nil {
		h.notifier = dbusos.NewNotifier(h.session, "PangeaVPN", h.events)
	}
	return h.notifier
}

func (h *linuxHost) NotificationsSupported() bool {
	n := h.notify()
	return n != nil && n.Supported()
}

func (h *linuxHost) ShowNotification(note host.Notification) {
	if n := h.notify(); n != nil {
		if err := n.Show(note); err != nil {
			h.s.logf("notification: %v", err)
		}
	}
}

// ── globalShortcut ─────────────────────────────────────────────

// keys picks the shortcut backend once: the XDG GlobalShortcuts portal,
// else XGrabKey on X11. A Wayland session without the portal has none.
func (h *linuxHost) keys() (*dbusos.Shortcuts, *x11Grabber) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.shortcuts == nil && h.portalErr == nil && h.session != nil {
		h.shortcuts, h.portalErr = dbusos.NewShortcuts(h.session, h.events)
		if h.portalErr != nil {
			h.s.logf("global shortcuts portal: %v", h.portalErr)
		}
	}
	if h.shortcuts == nil && !h.grabTried {
		h.grabTried = true
		h.grabber = newX11Grabber(func(acc string) {
			h.events(host.EventShortcut, map[string]any{"accelerator": acc})
		})
	}
	return h.shortcuts, h.grabber
}

func (h *linuxHost) RegisterShortcut(acc string) bool {
	p, g := h.keys()
	switch {
	case p != nil:
		return p.Register(acc)
	case g != nil:
		return g.set(acc, true)
	}
	return false
}

func (h *linuxHost) UnregisterShortcut(acc string) {
	p, g := h.keys()
	switch {
	case p != nil:
		p.Unregister(acc)
	case g != nil:
		g.set(acc, false)
	}
}

func (h *linuxHost) IsShortcutRegistered(acc string) bool {
	p, g := h.keys()
	switch {
	case p != nil:
		return p.IsRegistered(acc)
	case g != nil:
		return g.isHeld(acc)
	}
	return false
}

// ── dialog and shell ───────────────────────────────────────────

func (h *linuxHost) ShowOpenDialog(o host.OpenDialogOptions) host.OpenDialogResult {
	done := make(chan host.OpenDialogResult, 1)
	later(func() {
		d := gtk.NewFileDialog()
		d.SetModal(true)
		if o.Title != "" {
			d.SetTitle(o.Title)
		}
		if o.ButtonLabel != "" {
			d.SetAcceptLabel(o.ButtonLabel)
		}
		if o.DefaultPath != "" {
			dir := o.DefaultPath
			if st, err := os.Stat(dir); err == nil && !st.IsDir() {
				dir = filepath.Dir(dir)
			}
			d.SetInitialFolder(gio.NewFileForPath(dir))
		}
		if len(o.Filters) > 0 {
			store := gio.NewListStore(gtk.GTypeFileFilter)
			for _, f := range o.Filters {
				ff := gtk.NewFileFilter()
				ff.SetName(f.Name)
				for _, ext := range f.Extensions {
					if ext == "*" {
						ff.AddPattern("*")
					} else {
						ff.AddSuffix(ext)
					}
				}
				store.Append(coreglib.InternObject(ff))
			}
			d.SetFilters(store)
		}
		has := func(p string) bool {
			for _, q := range o.Properties {
				if q == p {
					return true
				}
			}
			return false
		}
		one := func(f *gio.File, err error) {
			if err != nil || f == nil || f.Path() == "" {
				done <- host.OpenDialogResult{Canceled: true, FilePaths: []string{}}
				return
			}
			done <- host.OpenDialogResult{FilePaths: []string{f.Path()}}
		}
		parent := &h.win().Window
		switch {
		case has("openDirectory"):
			d.SelectFolder(context.Background(), parent, func(res gio.AsyncResulter) { one(d.SelectFolderFinish(res)) })
		case has("multiSelections"):
			d.OpenMultiple(context.Background(), parent, func(res gio.AsyncResulter) {
				list, err := d.OpenMultipleFinish(res)
				if err != nil || list == nil {
					done <- host.OpenDialogResult{Canceled: true, FilePaths: []string{}}
					return
				}
				paths := []string{}
				for i := uint(0); i < list.NItems(); i++ {
					if f, ok := list.Item(i).Cast().(*gio.File); ok && f.Path() != "" {
						paths = append(paths, f.Path())
					}
				}
				done <- host.OpenDialogResult{Canceled: len(paths) == 0, FilePaths: paths}
			})
		default:
			d.Open(context.Background(), parent, func(res gio.AsyncResulter) { one(d.OpenFinish(res)) })
		}
	})
	return <-done
}

func (h *linuxHost) OpenExternal(url string) error { return h.opener.OpenExternal(url) }
func (h *linuxHost) OpenPath(path string) string   { return h.opener.OpenPath(path) }

func (h *linuxHost) ReadShortcutLink(string) (host.ShortcutLink, error) {
	return host.ShortcutLink{}, linuxos.ErrNotWindows
}

// ── app ────────────────────────────────────────────────────────

// FileIcon is the icon theme's icon for a file's content type, as a PNG
// data URL.
func (h *linuxHost) FileIcon(path, size string) (string, error) {
	px := linuxos.IconSize(size)
	type answer struct {
		url string
		err error
	}
	a := onUI(func() answer {
		_, ctype := gio.ContentTypeGuess(path, nil)
		icon := gio.ContentTypeGetIcon(ctype)
		if icon == nil {
			return answer{err: errors.New("no icon for " + path)}
		}
		theme := gtk.IconThemeGetForDisplay(gdk.DisplayGetDefault())
		paintable := theme.LookupByGIcon(icon, px, 1, gtk.TextDirNone, noLookupFlags)
		if paintable == nil || paintable.File() == nil || paintable.File().Path() == "" {
			return answer{err: errors.New("no icon for " + path)}
		}
		tex, err := gdk.NewTextureFromFilename(paintable.File().Path())
		if err != nil {
			return answer{err: err}
		}
		png := tex.SaveToPNGBytes()
		if png == nil {
			return answer{err: errors.New("icon did not encode")}
		}
		return answer{url: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png.Data())}
	})
	return a.url, a.err
}

func (h *linuxHost) Locale() string           { return linuxos.Locale(os.Getenv) }
func (h *linuxHost) SetAppUserModelID(string) {}
func (h *linuxHost) FocusApp()                { later(func() { h.win().Present() }) }
func (h *linuxHost) SetDockVisible(bool)      {}
func (h *linuxHost) SetDockIcon(string)       {}
func (h *linuxHost) DockVisible() bool        { return false }

// DestroyWindow hides the window for good. Destroying the GtkApplication's
// only window would end the app, which Electron's destroy did not: the
// tray kept it running.
func (h *linuxHost) DestroyWindow() { later(func() { h.win().SetVisible(false) }) }

// InstallSecurityGuards: the lockdown was for Chromium's web contents.
// Native widgets do not navigate, open windows or ask for permissions;
// links already go out through OpenExternal.
func (h *linuxHost) InstallSecurityGuards() {}

// SetApplicationMenu: Electron on Linux showed no menu bar for the
// frameless window, and main.ts only removes it here.
func (h *linuxHost) SetApplicationMenu([]host.MenuItem) {}

// The login item is macOS's (SMAppService); on Linux the core writes the
// XDG autostart entry itself and never calls these.
func (h *linuxHost) SetOpenAtLogin(bool) error  { return errMacOnly }
func (h *linuxHost) OpenAtLogin() (bool, error) { return false, errMacOnly }
func (h *linuxHost) OpenedAtLogin() bool        { return false }

var errMacOnly = errors.New("the login item is macOS-only")

func (h *linuxHost) Quit() {
	h.events(host.EventBeforeQuit, map[string]any{})
	later(func() { h.app.Quit() })
}

// Relaunch quits, and starts the app again with args once this instance
// has let go of its bus name (else the new one would only hand its
// arguments to this one, as a second instance).
func (h *linuxHost) Relaunch(args []string) {
	h.mu.Lock()
	h.relaunch = append([]string{}, args...)
	if h.relaunch == nil {
		h.relaunch = []string{}
	}
	h.mu.Unlock()
	h.Quit()
}

// relaunchNow runs after the application has quit.
func (h *linuxHost) relaunchNow() {
	h.mu.Lock()
	args := h.relaunch
	h.mu.Unlock()
	if args == nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		h.s.logf("relaunch: %v", err)
		return
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = linuxos.ChildEnv()
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		h.s.logf("relaunch: %v", err)
		return
	}
	_ = cmd.Process.Release()
}

func (h *linuxHost) close() {
	h.DestroyTray()
	if h.stopSleep != nil {
		h.stopSleep()
	}
}

// noLookupFlags is IconLookupFlags 0 (the type is C-backed).
var noLookupFlags gtk.IconLookupFlags
