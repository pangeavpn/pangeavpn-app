//go:build linux

package gtkui

/*
#cgo pkg-config: gtk4 gtk4-x11 x11
// GTK 4.22 deprecates its X11 calls (GNOME is Wayland-only); X11 sessions
// still need them, so keep the build quiet.
#cgo CFLAGS: -Wno-deprecated-declarations
#include <stdint.h>
#include <stdlib.h>
#include <gtk/gtk.h>
#include <gdk/x11/gdkx.h>
#include <X11/Xlib.h>

// GTK 4 has no API to place a window or read the pointer outside it; on
// X11 these go to Xlib. On Wayland none of this is possible, and every
// function here reports that it did nothing.

static int pv_minimized(uintptr_t s) {
	if (!s || !GDK_IS_TOPLEVEL((GdkSurface *)s)) return 0;
	return (gdk_toplevel_get_state(GDK_TOPLEVEL((GdkSurface *)s)) & GDK_TOPLEVEL_STATE_MINIMIZED) != 0;
}

static int pv_surface_x11(uintptr_t s) {
	return s && GDK_IS_X11_SURFACE((GdkSurface *)s);
}

static Display *pv_xdisplay(GdkSurface *s) {
	return gdk_x11_display_get_xdisplay(gdk_surface_get_display(s));
}

static int pv_move(uintptr_t s, int x, int y) {
	if (!pv_surface_x11(s)) return 0;
	GdkSurface *gs = (GdkSurface *)s;
	Display *d = pv_xdisplay(gs);
	XMoveWindow(d, gdk_x11_surface_get_xid(gs), x, y);
	XFlush(d);
	return 1;
}

static int pv_position(uintptr_t s, int *x, int *y) {
	if (!pv_surface_x11(s)) return 0;
	GdkSurface *gs = (GdkSurface *)s;
	Display *d = pv_xdisplay(gs);
	Window child;
	return XTranslateCoordinates(d, gdk_x11_surface_get_xid(gs), DefaultRootWindow(d), 0, 0, x, y, &child);
}

// _NET_WM_STATE_ABOVE, as a client message to the root window (EWMH).
static int pv_above(uintptr_t s, int on) {
	if (!pv_surface_x11(s)) return 0;
	GdkSurface *gs = (GdkSurface *)s;
	Display *d = pv_xdisplay(gs);
	XEvent ev = {0};
	ev.xclient.type = ClientMessage;
	ev.xclient.window = gdk_x11_surface_get_xid(gs);
	ev.xclient.message_type = XInternAtom(d, "_NET_WM_STATE", False);
	ev.xclient.format = 32;
	ev.xclient.data.l[0] = on ? 1 : 0;
	ev.xclient.data.l[1] = XInternAtom(d, "_NET_WM_STATE_ABOVE", False);
	ev.xclient.data.l[3] = 1;
	XSendEvent(d, DefaultRootWindow(d), False, SubstructureRedirectMask | SubstructureNotifyMask, &ev);
	XFlush(d);
	return 1;
}

static int pv_skip_taskbar(uintptr_t s, int on) {
	if (!pv_surface_x11(s)) return 0;
	gdk_x11_surface_set_skip_taskbar_hint((GdkSurface *)s, on);
	gdk_x11_surface_set_skip_pager_hint((GdkSurface *)s, on);
	return 1;
}

static int pv_sticky(uintptr_t s, int on) {
	if (!pv_surface_x11(s)) return 0;
	if (on) gdk_x11_surface_move_to_desktop((GdkSurface *)s, 0xFFFFFFFF);
	else gdk_x11_surface_move_to_current_desktop((GdkSurface *)s);
	return 1;
}

static int pv_pointer(uintptr_t display, int *x, int *y) {
	if (!display || !GDK_IS_X11_DISPLAY((GdkDisplay *)display)) return 0;
	Display *d = gdk_x11_display_get_xdisplay((GdkDisplay *)display);
	Window root, child;
	int wx, wy;
	unsigned int mask;
	return XQueryPointer(d, DefaultRootWindow(d), &root, &child, x, y, &wx, &wy, &mask);
}

static int pv_workarea(uintptr_t monitor, int *x, int *y, int *w, int *h) {
	if (!monitor || !GDK_IS_X11_MONITOR((GdkMonitor *)monitor)) return 0;
	GdkRectangle r;
	gdk_x11_monitor_get_workarea((GdkMonitor *)monitor, &r);
	*x = r.x; *y = r.y; *w = r.width; *h = r.height;
	return 1;
}

static uintptr_t pv_primary_monitor(uintptr_t display) {
	if (!display || !GDK_IS_X11_DISPLAY((GdkDisplay *)display)) return 0;
	return (uintptr_t)gdk_x11_display_get_primary_monitor((GdkDisplay *)display);
}

// Global shortcuts: XGrabKey on a connection of our own, polled from one
// locked thread. Errors on it (BadAccess: another client holds the key)
// mark the grab failed; errors on GDK's connection go to GDK's handler.
static Display *pv_grab_display;
static int pv_grab_failed;
static int (*pv_old_handler)(Display *, XErrorEvent *);

static int pv_on_error(Display *d, XErrorEvent *e) {
	if (d == pv_grab_display) { pv_grab_failed = 1; return 0; }
	return pv_old_handler ? pv_old_handler(d, e) : 0;
}

static int pv_grab_open(void) {
	if (pv_grab_display) return 1;
	pv_grab_display = XOpenDisplay(NULL);
	if (!pv_grab_display) return 0;
	pv_old_handler = XSetErrorHandler(pv_on_error);
	return 1;
}

static int pv_keycode(const char *keysym) {
	KeySym ks = XStringToKeysym(keysym);
	if (ks == NoSymbol) return 0;
	return XKeysymToKeycode(pv_grab_display, ks);
}

// Each grab is repeated with Caps Lock and Num Lock, which X counts as
// modifiers.
static int pv_grab(int keycode, unsigned int mods, int on) {
	static const unsigned int locks[] = {0, LockMask, Mod2Mask, LockMask | Mod2Mask};
	Window root = DefaultRootWindow(pv_grab_display);
	pv_grab_failed = 0;
	for (int i = 0; i < 4; i++) {
		if (on) XGrabKey(pv_grab_display, keycode, mods | locks[i], root, True, GrabModeAsync, GrabModeAsync);
		else XUngrabKey(pv_grab_display, keycode, mods | locks[i], root);
	}
	XSync(pv_grab_display, False);
	return !pv_grab_failed;
}

static int pv_next_key(int *keycode, unsigned int *state) {
	while (XPending(pv_grab_display)) {
		XEvent ev;
		XNextEvent(pv_grab_display, &ev);
		if (ev.type == KeyPress) {
			*keycode = ev.xkey.keycode;
			*state = ev.xkey.state;
			return 1;
		}
	}
	return 0;
}
*/
import "C"

import (
	"runtime"
	"sync"
	"time"
	"unsafe"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/linuxos"
)

func native(obj coreglib.Objector) C.uintptr_t {
	if obj == nil {
		return 0
	}
	return C.uintptr_t(coreglib.InternObject(obj).Native())
}

// minimized reads the toplevel's state (any backend).
func minimized(surface coreglib.Objector) bool { return C.pv_minimized(native(surface)) != 0 }

func x11Move(surface coreglib.Objector, x, y int) bool {
	return C.pv_move(native(surface), C.int(x), C.int(y)) != 0
}

func x11Position(surface coreglib.Objector) (int, int, bool) {
	var x, y C.int
	ok := C.pv_position(native(surface), &x, &y) != 0
	return int(x), int(y), ok
}

func x11Above(surface coreglib.Objector, on bool) bool {
	return C.pv_above(native(surface), cbool(on)) != 0
}

func x11SkipTaskbar(surface coreglib.Objector, on bool) bool {
	return C.pv_skip_taskbar(native(surface), cbool(on)) != 0
}

func x11Sticky(surface coreglib.Objector, on bool) bool {
	return C.pv_sticky(native(surface), cbool(on)) != 0
}

func x11Pointer(display coreglib.Objector) (int, int, bool) {
	var x, y C.int
	ok := C.pv_pointer(native(display), &x, &y) != 0
	return int(x), int(y), ok
}

func x11Workarea(monitor coreglib.Objector) (x, y, w, h int, ok bool) {
	var cx, cy, cw, ch C.int
	ok = C.pv_workarea(native(monitor), &cx, &cy, &cw, &ch) != 0
	return int(cx), int(cy), int(cw), int(ch), ok
}

// x11PrimaryMonitor is the primary monitor's pointer, 0 when unknown; the
// caller matches it against the monitor list.
func x11PrimaryMonitor(display coreglib.Objector) uintptr {
	return uintptr(C.pv_primary_monitor(native(display)))
}

func cbool(b bool) C.int {
	if b {
		return 1
	}
	return 0
}

// x11Grabber holds XGrabKey grabs for Electron accelerators, on its own
// X connection and OS thread.
type x11Grabber struct {
	cmds  chan grabCmd
	fired func(accelerator string)

	mu   sync.Mutex
	held map[string]bool
}

type grabCmd struct {
	acc   string
	on    bool
	reply chan bool
}

type grab struct {
	keycode C.int
	mods    C.uint
}

// newX11Grabber opens the connection; nil when there is no X display.
func newX11Grabber(fired func(accelerator string)) *x11Grabber {
	ok := make(chan bool)
	g := &x11Grabber{cmds: make(chan grabCmd), fired: fired, held: map[string]bool{}}
	go func() {
		runtime.LockOSThread()
		if C.pv_grab_open() == 0 {
			ok <- false
			return
		}
		ok <- true
		g.loop()
	}()
	if !<-ok {
		return nil
	}
	return g
}

func (g *x11Grabber) loop() {
	grabs := map[string]grab{}
	tick := time.NewTicker(30 * time.Millisecond)
	defer tick.Stop()
	// Shift, Control, Mod1 (Alt), Mod4 (Super): the modifiers a grab names.
	const relevant = 1 | 4 | 8 | 64
	for {
		select {
		case c := <-g.cmds:
			gr, held := grabs[c.acc]
			switch {
			case c.on && held:
				c.reply <- true
			case c.on:
				a, err := linuxos.ParseAccelerator(c.acc)
				if err != nil {
					c.reply <- false
					continue
				}
				cs := C.CString(a.Keysym)
				kc := C.pv_keycode(cs)
				C.free(unsafe.Pointer(cs))
				if kc == 0 {
					c.reply <- false
					continue
				}
				gr = grab{keycode: kc, mods: C.uint(a.Mods)}
				if C.pv_grab(gr.keycode, gr.mods, 1) == 0 {
					C.pv_grab(gr.keycode, gr.mods, 0)
					c.reply <- false
					continue
				}
				grabs[c.acc] = gr
				c.reply <- true
			case held:
				C.pv_grab(gr.keycode, gr.mods, 0)
				delete(grabs, c.acc)
				c.reply <- true
			default:
				c.reply <- false
			}
		case <-tick.C:
			var kc C.int
			var state C.uint
			for C.pv_next_key(&kc, &state) != 0 {
				for acc, gr := range grabs {
					if gr.keycode == kc && gr.mods == state&relevant {
						g.fired(acc)
					}
				}
			}
		}
	}
}

func (g *x11Grabber) set(acc string, on bool) bool {
	reply := make(chan bool, 1)
	g.cmds <- grabCmd{acc: acc, on: on, reply: reply}
	ok := <-reply
	g.mu.Lock()
	defer g.mu.Unlock()
	if on && ok {
		g.held[acc] = true
	} else if !on {
		delete(g.held, acc)
	}
	return ok
}

func (g *x11Grabber) isHeld(acc string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.held[acc]
}
