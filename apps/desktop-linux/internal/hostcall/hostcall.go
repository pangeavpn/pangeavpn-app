// Package hostcall carries out desktopcore/host's calls on an OS
// implementation: it decodes a "host.call" event, calls the matching
// host.Host method and, for calls with an id, answers with "host.reply".
//
// It has no GTK dependency; the Linux OS behind it lives in the GTK shell.
package hostcall

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

// Call is one "host.call" event with its arguments still raw.
type Call struct {
	ID     uint64            `json:"id,omitempty"`
	Method string            `json:"method"`
	Args   []json.RawMessage `json:"args,omitempty"`
}

// ErrUnknownMethod is a call no Host method matches.
var ErrUnknownMethod = errors.New("hostcall: unknown method")

// Dispatcher runs calls on an OS, one at a time in the order they come,
// except showOpenDialog: a file dialog waits on the user, and Electron's
// was asynchronous, so it runs on its own goroutine.
type Dispatcher struct {
	os    host.Host
	reply func(id uint64, result any, err error)
	logf  func(format string, args ...any)
}

// New returns a dispatcher that answers through reply (uisession.Session.Reply).
func New(os host.Host, reply func(id uint64, result any, err error)) *Dispatcher {
	return &Dispatcher{os: os, reply: reply, logf: func(string, ...any) {}}
}

// SetLogger sets where failed calls are reported.
func (d *Dispatcher) SetLogger(logf func(format string, args ...any)) { d.logf = logf }

// Handle decodes and runs one "host.call" event's data.
func (d *Dispatcher) Handle(raw json.RawMessage) {
	var c Call
	if err := json.Unmarshal(raw, &c); err != nil {
		d.logf("hostcall: malformed call: %v", err)
		return
	}
	if c.Method == "showOpenDialog" {
		go d.Run(c)
		return
	}
	d.Run(c)
}

// Run runs one decoded call and answers it if it has an id.
func (d *Dispatcher) Run(c Call) {
	result, err := d.invoke(c)
	if err != nil {
		d.logf("hostcall: %s: %v", c.Method, err)
	}
	if c.ID != 0 {
		d.reply(c.ID, result, err)
	}
}

func (d *Dispatcher) invoke(c Call) (result any, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("%s panicked: %v\n%s", c.Method, p, debug.Stack())
		}
	}()
	m, ok := methods[c.Method]
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrUnknownMethod, c.Method)
	}
	return m(d.os, args(c.Args))
}

// args decodes positional arguments; a missing or mistyped one is the zero
// value, as the Electron calls tolerated.
type args []json.RawMessage

func (a args) into(i int, out any) error {
	if i >= len(a) {
		return nil
	}
	if err := json.Unmarshal(a[i], out); err != nil {
		return fmt.Errorf("argument %d: %w", i, err)
	}
	return nil
}

func (a args) str(i int) (s string, err error)  { err = a.into(i, &s); return }
func (a args) num(i int) (n float64, err error) { err = a.into(i, &n); return }
func (a args) flag(i int) (b bool, err error)   { err = a.into(i, &b); return }

type method func(os host.Host, a args) (any, error)

func void(fn func(os host.Host, a args) error) method {
	return func(os host.Host, a args) (any, error) { return nil, fn(os, a) }
}

func oneString(fn func(os host.Host, s string)) method {
	return void(func(os host.Host, a args) error {
		s, err := a.str(0)
		if err != nil {
			return err
		}
		fn(os, s)
		return nil
	})
}

func oneBool(fn func(os host.Host, b bool)) method {
	return void(func(os host.Host, a args) error {
		b, err := a.flag(0)
		if err != nil {
			return err
		}
		fn(os, b)
		return nil
	})
}

func none(fn func(os host.Host)) method {
	return void(func(os host.Host, _ args) error { fn(os); return nil })
}

// methods is every host.Host method by its wire name (remote.go).
var methods = map[string]method{
	"createWindow": void(func(os host.Host, a args) error {
		var o host.WindowOptions
		if err := a.into(0, &o); err != nil {
			return err
		}
		os.CreateWindow(o)
		return nil
	}),
	"setWindowBounds": void(func(os host.Host, a args) error {
		var r host.Rect
		if err := a.into(0, &r); err != nil {
			return err
		}
		os.SetWindowBounds(r)
		return nil
	}),
	"setWindowPosition": void(func(os host.Host, a args) error {
		x, err := a.num(0)
		if err != nil {
			return err
		}
		y, err := a.num(1)
		if err != nil {
			return err
		}
		os.SetWindowPosition(int(x), int(y))
		return nil
	}),
	"windowPosition": func(os host.Host, _ args) (any, error) { return os.WindowPosition(), nil },
	"setWindowOpacity": void(func(os host.Host, a args) error {
		v, err := a.num(0)
		if err != nil {
			return err
		}
		os.SetWindowOpacity(v)
		return nil
	}),
	"showWindow":                none(host.Host.ShowWindow),
	"hideWindow":                none(host.Host.HideWindow),
	"focusWindow":               none(host.Host.FocusWindow),
	"restoreWindow":             none(host.Host.RestoreWindow),
	"windowState":               func(os host.Host, _ args) (any, error) { return os.WindowState(), nil },
	"setVisibleOnAllWorkspaces": oneBool(host.Host.SetVisibleOnAllWorkspaces),

	"cursorScreenPoint": func(os host.Host, _ args) (any, error) { return os.CursorScreenPoint(), nil },
	"primaryDisplay":    func(os host.Host, _ args) (any, error) { return os.PrimaryDisplay(), nil },
	"allDisplays": func(os host.Host, _ args) (any, error) {
		ds := os.AllDisplays()
		if ds == nil {
			ds = []host.Display{}
		}
		return ds, nil
	},

	"createTray": void(func(os host.Host, a args) error {
		icon, err := a.str(0)
		if err != nil {
			return err
		}
		tip, err := a.str(1)
		if err != nil {
			return err
		}
		os.CreateTray(icon, tip)
		return nil
	}),
	"setTrayImage":   oneString(host.Host.SetTrayImage),
	"setTrayToolTip": oneString(host.Host.SetTrayToolTip),
	"setTrayMenu": void(func(os host.Host, a args) error {
		var items []host.MenuItem
		if err := a.into(0, &items); err != nil {
			return err
		}
		os.SetTrayMenu(items)
		return nil
	}),
	"trayBounds":  func(os host.Host, _ args) (any, error) { return os.TrayBounds(), nil },
	"destroyTray": none(host.Host.DestroyTray),

	"notificationsSupported": func(os host.Host, _ args) (any, error) { return os.NotificationsSupported(), nil },
	"showNotification": void(func(os host.Host, a args) error {
		var n host.Notification
		if err := a.into(0, &n); err != nil {
			return err
		}
		os.ShowNotification(n)
		return nil
	}),

	"registerShortcut": func(os host.Host, a args) (any, error) {
		acc, err := a.str(0)
		if err != nil {
			return false, err
		}
		return os.RegisterShortcut(acc), nil
	},
	"unregisterShortcut": oneString(host.Host.UnregisterShortcut),
	"isShortcutRegistered": func(os host.Host, a args) (any, error) {
		acc, err := a.str(0)
		if err != nil {
			return false, err
		}
		return os.IsShortcutRegistered(acc), nil
	},

	"showOpenDialog": func(os host.Host, a args) (any, error) {
		var o host.OpenDialogOptions
		if err := a.into(0, &o); err != nil {
			return host.OpenDialogResult{Canceled: true, FilePaths: []string{}}, err
		}
		res := os.ShowOpenDialog(o)
		if res.FilePaths == nil {
			res.FilePaths = []string{}
		}
		return res, nil
	},
	"openExternal": func(os host.Host, a args) (any, error) {
		url, err := a.str(0)
		if err != nil {
			return nil, err
		}
		return nil, os.OpenExternal(url)
	},
	"openPath": func(os host.Host, a args) (any, error) {
		p, err := a.str(0)
		if err != nil {
			return err.Error(), nil
		}
		return os.OpenPath(p), nil
	},
	"readShortcutLink": func(os host.Host, a args) (any, error) {
		p, err := a.str(0)
		if err != nil {
			return nil, err
		}
		return os.ReadShortcutLink(p)
	},

	"fileIcon": func(os host.Host, a args) (any, error) {
		p, err := a.str(0)
		if err != nil {
			return nil, err
		}
		size, err := a.str(1)
		if err != nil {
			return nil, err
		}
		return os.FileIcon(p, size)
	},
	"locale":            func(os host.Host, _ args) (any, error) { return os.Locale(), nil },
	"setAppUserModelId": oneString(host.Host.SetAppUserModelID),
	"focusApp":          none(host.Host.FocusApp),
	"quit":              none(host.Host.Quit),
	"relaunch": void(func(os host.Host, a args) error {
		var argv []string
		if err := a.into(0, &argv); err != nil {
			return err
		}
		os.Relaunch(argv)
		return nil
	}),
	"setDockVisible": oneBool(host.Host.SetDockVisible),
	"setDockIcon":    oneString(host.Host.SetDockIcon),
	"dockVisible":    func(os host.Host, _ args) (any, error) { return os.DockVisible(), nil },

	"destroyWindow":         none(host.Host.DestroyWindow),
	"installSecurityGuards": none(host.Host.InstallSecurityGuards),
	// null removes the menu.
	"setApplicationMenu": void(func(os host.Host, a args) error {
		var items []host.MenuItem
		if err := a.into(0, &items); err != nil {
			return err
		}
		os.SetApplicationMenu(items)
		return nil
	}),
	"setOpenAtLogin": void(func(os host.Host, a args) error {
		on, err := a.flag(0)
		if err != nil {
			return err
		}
		return os.SetOpenAtLogin(on)
	}),
	"openAtLogin":   func(os host.Host, _ args) (any, error) { return os.OpenAtLogin() },
	"openedAtLogin": func(os host.Host, _ args) (any, error) { return os.OpenedAtLogin(), nil },
}

// Methods lists every wire name the dispatcher knows.
func Methods() []string {
	out := make([]string, 0, len(methods))
	for name := range methods {
		out = append(out, name)
	}
	return out
}
