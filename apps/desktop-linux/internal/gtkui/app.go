//go:build linux

// Package gtkui is the Linux shell: an Adw.Application whose one window
// mirrors the presenter's element tree with GTK widgets, and the host.Host
// the main-process port drives. Everything here runs on GTK's thread
// unless it says otherwise; the logic lives in the GTK-free packages.
package gtkui

import (
	"encoding/json"
	"log"
	"os"
	"strings"
	"syscall"

	"github.com/diamondburned/gotk4-adwaita/pkg/adw"
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/hostcall"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/linuxos"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uisession"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/host"
)

// AppID is the application's D-Bus name, Electron's build.appId.
const AppID = "com.pangea.pangeavpn"

// Options are the shell's start-up choices.
type Options struct {
	Version string
	// DaemonURL overrides the daemon's address (development).
	DaemonURL string
}

// previewQuery is --ui-preview=<query>: the presenter on the Go mock
// bridge, with the renderer preview server's query.
func previewQuery(argv []string) (string, bool) {
	for _, a := range argv {
		if q, ok := strings.CutPrefix(a, "--ui-preview="); ok {
			return q, true
		}
	}
	return "", false
}

// argValue is --name=<value>.
func argValue(argv []string, name string) string {
	for _, a := range argv {
		if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
			return v
		}
	}
	return ""
}

// Run runs the application until it quits and returns its exit status.
func Run(argv []string, opts Options) int {
	query, preview := previewQuery(argv[1:])
	flags := gio.ApplicationHandlesCommandLine
	if preview {
		// A preview is a throwaway window: never hand it to a running app.
		flags |= gio.ApplicationNonUnique
	}
	app := adw.NewApplication(AppID, flags)

	var (
		core *desktopcore.Core
		sess *uisession.Session
		h    *linuxHost
		stop = make(chan struct{})
	)
	app.ConnectCommandLine(func(cmd *gio.ApplicationCommandLine) int {
		if sess != nil {
			// app.requestSingleInstanceLock's second-instance: main decides.
			args := cmd.Arguments()
			if h != nil && h.active.Load() {
				sess.HostEvent(host.EventSecondInstance, map[string]any{"argv": args})
			} else if w := app.ActiveWindow(); w != nil {
				w.Present()
			}
			return 0
		}
		core = desktopcore.New(desktopcore.Options{Version: opts.Version, DaemonURL: opts.DaemonURL})
		sess = uisession.New(core, func(f func()) { coreglib.IdleAdd(f) })
		sess.SetLogger(log.Printf)

		win := gtk.NewApplicationWindow(&app.Application)
		win.SetTitle("PangeaVPN")
		win.SetIconName("pangeavpn")
		// By its first map the window's renderer has loaded its drivers.
		win.ConnectMap(linuxos.EndVulkanSkip)
		shell := newShell(win, sess, loadMap(core))

		start := uisession.StartOptions{OSLocale: linuxos.Locale(os.Getenv), UserAgent: "Mozilla/5.0 (X11; Linux x86_64)"}
		var clicks []string
		if preview {
			q, ids := uisession.PreviewClicks(query)
			clicks = ids
			q, storage := uisession.PreviewArgs(q)
			start.Preview, start.Storage = &q, storage
			// The renderer's 640x440 page, nothing around it.
			win.SetDecorated(false)
		} else {
			h = attachHost(app, shell, sess)
		}
		watchWindow(win, sess, h)
		if preview {
			if err := sess.Start(start); err != nil {
				log.Printf("ui.start: %v", err)
			}
			go sess.Run(stop)
			win.Present()
			// click=<step>,<step>…: in turn, 700ms apart, as the oracle's
			// --eval (uisession.PreviewStep reads them).
			for i, step := range clicks {
				coreglib.TimeoutAdd(uint(700*(i+1)), func() bool {
					log.Printf("ui: preview step %s", step)
					if name := sess.PreviewStep(step); name != "" {
						shell.scrollToEnd(name)
					}
					return false
				})
			}
			if path := argValue(argv[1:], "dump-layout"); path != "" {
				shell.dumpLayout(path)
			}
			return 0
		}
		// main.ts, in Go: it registers the IPC handlers the page calls and
		// shows the window through the host (or not, with --hidden), so the
		// page starts once it has answered. The pump runs first: boot asks
		// the host things before app.ready returns.
		go sess.Run(stop)
		go func() {
			started := appReady(core, argv)
			coreglib.IdleAdd(func() {
				if err := sess.Start(start); err != nil {
					log.Printf("ui.start: %v", err)
				}
				if !started {
					win.Present()
				}
			})
		}()
		return 0
	})
	app.ConnectShutdown(func() {
		close(stop)
		if sess != nil {
			_ = sess.Close()
		}
		if h != nil {
			h.close()
		}
		if core != nil {
			core.Close()
		}
	})
	code := app.Run(argv)
	if h != nil {
		h.relaunchNow()
	}
	return code
}

// appReady starts main (desktopcore's app.ready) with process.argv,
// process.execPath and os.release(), and says whether it started.
func appReady(core *desktopcore.Core, argv []string) bool {
	exe, _ := os.Executable()
	args, _ := json.Marshal(map[string]any{
		"argv": argv, "isPackaged": true, "execPath": exe, "osRelease": osRelease(),
	})
	var reply struct {
		OK     bool `json:"ok"`
		Result struct {
			Started bool `json:"started"`
		} `json:"result"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(core.Call("app.ready", args), &reply); err != nil || !reply.OK {
		log.Printf("app.ready failed: %s", reply.Error)
		return false
	}
	log.Printf("app.ready: started=%v", reply.Result.Started)
	return reply.Result.Started
}

// osRelease is os.release(): the kernel's release, as uname -r prints it.
func osRelease() string {
	var u syscall.Utsname
	if syscall.Uname(&u) != nil {
		return ""
	}
	b := make([]byte, 0, len(u.Release))
	for _, c := range u.Release {
		if c == 0 {
			break
		}
		b = append(b, byte(c))
	}
	return string(b)
}

// attachHost answers the main-process port's host calls with the OS.
func attachHost(app *adw.Application, shell *Shell, sess *uisession.Session) *linuxHost {
	events := func(kind string, data map[string]any) { sess.HostEvent(kind, data) }
	h := newLinuxHost(app, shell, events)
	d := hostcall.New(h, sess.Reply)
	d.SetLogger(log.Printf)
	sess.OnHostCall(func(raw json.RawMessage) {
		h.active.Store(true)
		d.Handle(raw)
	})
	shell.onKey = func(key string, ctrl, shift, alt, meta bool) {
		if h.active.Load() {
			events(host.EventWindowKey, map[string]any{"key": key, "control": ctrl, "shift": shift, "alt": alt, "meta": meta})
		}
	}
	gdk.DisplayGetDefault().Monitors().ConnectItemsChanged(func(_, _, _ uint) {
		if h.active.Load() {
			events(host.EventDisplaysChanged, map[string]any{})
		}
	})
	return h
}

// watchWindow reports the window's focus, visibility and close button to
// the presenter (document visibility, window focus) and to main (window.*).
func watchWindow(win *gtk.ApplicationWindow, sess *uisession.Session, h *linuxHost) {
	event := func(kind string) {
		if h != nil && h.active.Load() {
			sess.HostEvent(kind, map[string]any{})
		}
	}
	// gtk_window_show focuses the first focusable widget; the page focuses
	// nothing until index.ts or a click does (the token field would show
	// its focus ring). Undone once, after the first show.
	unfocused := false
	unfocus := func() {
		if !unfocused {
			unfocused = true
			coreglib.IdleAdd(func() { win.SetFocus(nil) })
		}
	}
	win.NotifyProperty("is-active", func() {
		if win.IsActive() {
			sess.WindowFocus()
			event(host.EventWindowFocus)
		} else {
			event(host.EventWindowBlur)
		}
	})
	// What the app has freed goes back to the system once things settle:
	// after start-up (with --hidden the window may never show), soon after
	// the window hides, and a while after it shows.
	var settling coreglib.SourceHandle
	settle := func(ms uint) {
		if settling != 0 {
			coreglib.SourceRemove(settling)
		}
		settling = coreglib.TimeoutAdd(ms, func() bool {
			settling = 0
			giveBackMemory()
			return false
		})
	}
	settle(15_000)
	win.NotifyProperty("visible", func() {
		visible := win.Visible()
		sess.Visibility(!visible)
		if visible {
			unfocus()
			event(host.EventWindowShow)
			settle(10_000)
		} else {
			event(host.EventWindowHide)
			settle(2_000)
		}
	})
	win.ConnectCloseRequest(func() bool {
		if h != nil && h.active.Load() {
			// main.ts hides to the tray or quits; the window stays.
			event(host.EventWindowClose)
			return true
		}
		return false
	})
}
