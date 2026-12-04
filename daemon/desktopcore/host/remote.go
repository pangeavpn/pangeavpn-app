package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"
)

// CallTimeout bounds how long a call that needs an answer waits for the
// shell. A shell that never answers must not hang the main process.
var CallTimeout = 10 * time.Second

// ErrNoAnswer is a call the shell did not answer within CallTimeout.
var ErrNoAnswer = errors.New("host: the shell did not answer")

// Call is one "host.call" event: Method is the Host method's name with a
// lower-case first letter ("setWindowBounds"); ID is 0 for fire-and-forget
// calls, which the shell must not answer.
type Call struct {
	ID     uint64 `json:"id,omitempty"`
	Method string `json:"method"`
	Args   []any  `json:"args,omitempty"`
}

// Reply is the shell's answer to a call with an ID.
type Reply struct {
	ID     uint64          `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Remote is a Host carried out by a shell over the event queue.
type Remote struct {
	emit func(Call)

	mu        sync.Mutex
	nextID    uint64
	pending   map[uint64]chan Reply
	listeners []func(Event)
}

// NewRemote returns a Remote that sends calls with emit (the core's event
// queue, as a "host.call" event).
func NewRemote(emit func(Call)) *Remote {
	return &Remote{emit: emit, pending: map[uint64]chan Reply{}}
}

// Answer delivers the shell's reply to the waiting call. An unknown or
// late ID is ignored.
func (r *Remote) Answer(rep Reply) {
	r.mu.Lock()
	ch := r.pending[rep.ID]
	delete(r.pending, rep.ID)
	r.mu.Unlock()
	if ch != nil {
		ch <- rep
	}
}

// Dispatch hands an event from the shell to every listener, in order.
func (r *Remote) Dispatch(ev Event) {
	r.mu.Lock()
	ls := slices.Clone(r.listeners)
	r.mu.Unlock()
	for _, l := range ls {
		l(ev)
	}
}

// OnEvent subscribes to the shell's events.
func (r *Remote) OnEvent(fn func(Event)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.listeners = append(r.listeners, fn)
}

func (r *Remote) send(method string, args ...any) {
	r.emit(Call{Method: method, Args: args})
}

func (r *Remote) ask(out any, method string, args ...any) error {
	return r.askWithin(CallTimeout, out, method, args...)
}

// askWithin waits up to timeout for the answer; 0 waits as long as it takes.
func (r *Remote) askWithin(timeout time.Duration, out any, method string, args ...any) error {
	ch := make(chan Reply, 1)
	r.mu.Lock()
	r.nextID++
	id := r.nextID
	r.pending[id] = ch
	r.mu.Unlock()
	r.emit(Call{ID: id, Method: method, Args: args})
	var expired <-chan time.Time
	if timeout > 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		expired = t.C
	}
	select {
	case rep := <-ch:
		if rep.Error != "" {
			return errors.New(rep.Error)
		}
		if out != nil && len(rep.Result) > 0 {
			if err := json.Unmarshal(rep.Result, out); err != nil {
				return fmt.Errorf("host: %s answer: %w", method, err)
			}
		}
		return nil
	case <-expired:
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrNoAnswer, method)
	}
}

func (r *Remote) CreateWindow(opts WindowOptions)       { r.send("createWindow", opts) }
func (r *Remote) SetWindowBounds(b Rect)                { r.send("setWindowBounds", b) }
func (r *Remote) SetWindowPosition(x, y int)            { r.send("setWindowPosition", x, y) }
func (r *Remote) SetWindowOpacity(opacity float64)      { r.send("setWindowOpacity", opacity) }
func (r *Remote) ShowWindow()                           { r.send("showWindow") }
func (r *Remote) HideWindow()                           { r.send("hideWindow") }
func (r *Remote) FocusWindow()                          { r.send("focusWindow") }
func (r *Remote) RestoreWindow()                        { r.send("restoreWindow") }
func (r *Remote) SetVisibleOnAllWorkspaces(v bool)      { r.send("setVisibleOnAllWorkspaces", v) }
func (r *Remote) CreateTray(iconPath, toolTip string)   { r.send("createTray", iconPath, toolTip) }
func (r *Remote) SetTrayImage(iconPath string)          { r.send("setTrayImage", iconPath) }
func (r *Remote) SetTrayToolTip(text string)            { r.send("setTrayToolTip", text) }
func (r *Remote) SetTrayMenu(items []MenuItem)          { r.send("setTrayMenu", items) }
func (r *Remote) DestroyTray()                          { r.send("destroyTray") }
func (r *Remote) ShowNotification(n Notification)       { r.send("showNotification", n) }
func (r *Remote) UnregisterShortcut(accelerator string) { r.send("unregisterShortcut", accelerator) }
func (r *Remote) SetAppUserModelID(id string)           { r.send("setAppUserModelId", id) }
func (r *Remote) FocusApp()                             { r.send("focusApp") }
func (r *Remote) Quit()                                 { r.send("quit") }
func (r *Remote) Relaunch(args []string)                { r.send("relaunch", args) }
func (r *Remote) SetDockVisible(visible bool)           { r.send("setDockVisible", visible) }
func (r *Remote) SetDockIcon(iconPath string)           { r.send("setDockIcon", iconPath) }
func (r *Remote) DestroyWindow()                        { r.send("destroyWindow") }
func (r *Remote) InstallSecurityGuards()                { r.send("installSecurityGuards") }

// SetApplicationMenu sends null for no menu.
func (r *Remote) SetApplicationMenu(items []MenuItem) {
	if items == nil {
		r.send("setApplicationMenu", nil)
		return
	}
	r.send("setApplicationMenu", items)
}

func (r *Remote) DockVisible() (ok bool) {
	_ = r.ask(&ok, "dockVisible")
	return ok
}

func (r *Remote) SetOpenAtLogin(enabled bool) error {
	return r.ask(nil, "setOpenAtLogin", enabled)
}

func (r *Remote) OpenAtLogin() (enabled bool, err error) {
	err = r.ask(&enabled, "openAtLogin")
	return enabled, err
}

func (r *Remote) OpenedAtLogin() (opened bool) {
	_ = r.ask(&opened, "openedAtLogin")
	return opened
}

func (r *Remote) WindowPosition() (p Point) {
	_ = r.ask(&p, "windowPosition")
	return p
}

func (r *Remote) WindowState() (s WindowState) {
	_ = r.ask(&s, "windowState")
	return s
}

func (r *Remote) CursorScreenPoint() (p Point) {
	_ = r.ask(&p, "cursorScreenPoint")
	return p
}

func (r *Remote) PrimaryDisplay() (d Display) {
	_ = r.ask(&d, "primaryDisplay")
	return d
}

func (r *Remote) AllDisplays() (ds []Display) {
	_ = r.ask(&ds, "allDisplays")
	return ds
}

func (r *Remote) TrayBounds() (b Rect) {
	_ = r.ask(&b, "trayBounds")
	return b
}

func (r *Remote) NotificationsSupported() (ok bool) {
	_ = r.ask(&ok, "notificationsSupported")
	return ok
}

func (r *Remote) RegisterShortcut(accelerator string) (ok bool) {
	_ = r.ask(&ok, "registerShortcut", accelerator)
	return ok
}

func (r *Remote) IsShortcutRegistered(accelerator string) (ok bool) {
	_ = r.ask(&ok, "isShortcutRegistered", accelerator)
	return ok
}

func (r *Remote) ShowOpenDialog(opts OpenDialogOptions) OpenDialogResult {
	res := OpenDialogResult{Canceled: true}
	// A file dialog waits on the user, not the shell: no timeout.
	if err := r.askWithin(0, &res, "showOpenDialog", opts); err != nil {
		return OpenDialogResult{Canceled: true}
	}
	return res
}

func (r *Remote) OpenExternal(url string) error {
	return r.ask(nil, "openExternal", url)
}

func (r *Remote) OpenPath(path string) (errText string) {
	if err := r.ask(&errText, "openPath", path); err != nil {
		return err.Error()
	}
	return errText
}

func (r *Remote) ReadShortcutLink(path string) (l ShortcutLink, err error) {
	err = r.ask(&l, "readShortcutLink", path)
	return l, err
}

func (r *Remote) FileIcon(path, size string) (dataURL string, err error) {
	err = r.ask(&dataURL, "fileIcon", path, size)
	return dataURL, err
}

func (r *Remote) Locale() (tag string) {
	_ = r.ask(&tag, "locale")
	return tag
}

var _ Host = (*Remote)(nil)
