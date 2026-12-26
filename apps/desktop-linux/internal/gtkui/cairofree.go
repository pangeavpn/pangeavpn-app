//go:build linux

package gtkui

// #cgo pkg-config: cairo
// #include <cairo.h>
// #include <stdint.h>
// static void free_pattern(uintptr_t p) { cairo_pattern_destroy((cairo_pattern_t *)p); }
import "C"

import (
	"runtime"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// The bindings leave cairo's objects to Go's finalizers, which run on a thread
// of their own. A drawing shares its surfaces with the render node GTK paints
// from, and cairo does not allow two threads there: about one start in eighty
// crashed. So whatever draws frees its objects itself, on GTK's thread.

func closeContext(cr *cairo.Context) {
	runtime.SetFinalizer(cr, nil)
	cr.Close()
}

func closeSurface(s *cairo.Surface) {
	runtime.SetFinalizer(s, nil)
	s.Close()
}

func closePattern(p *cairo.Pattern) {
	runtime.SetFinalizer(p, nil)
	C.free_pattern(C.uintptr_t(p.Native()))
}

// setDraw is a's SetDrawFunc, for every drawing area here.
func setDraw(a *gtk.DrawingArea, draw gtk.DrawingAreaDrawFunc) {
	a.SetDrawFunc(func(a *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		defer closeContext(cr)
		draw(a, cr, w, h)
	})
}

// drawInto draws on snap within r.
func drawInto(snap *gtk.Snapshot, r *graphene.Rect, draw func(canvas)) {
	cr := snap.AppendCairo(r)
	defer closeContext(cr)
	draw(canvas{cr})
}
