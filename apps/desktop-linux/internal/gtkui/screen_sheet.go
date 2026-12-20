//go:build linux

package gtkui

import (
	"math"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/mapdraw"
)

// pickerSlide is the server picker's motion in the sheet and drawer
// region styles (styles.css "The sheet.", "The drawer."): a bottom sheet
// 84% of the window tall that rises in 340ms, or a drawer 380px wide at
// the right that slides in in 300ms (from the left right to left, as the
// renderer's [dir="rtl"] translateX(-100%) has it), both on
// cubic-bezier(0.32, 0.72, 0, 1), over a scrim, the overlay's 100vmax
// box-shadow, that fades in and out on ease. While it leaves it is still
// drawn and takes no presses (visibility goes at the end). The other
// styles' picker covers the window and comes and goes at once.
type pickerSlide struct {
	root  *gtk.Overlay
	slot  *gtk.Box
	scrim *gtk.Box
	style string
	// p is how far in the panel is (1: in place), q the scrim's opacity
	// (1: its full alpha); they run from p0, q0 to the target over dur.
	p, q, p0, q0, to float64
	start            time.Time
	dur              time.Duration
	tick             uint
}

var (
	slideEase = mapdraw.Bezier{X1: 0.32, Y1: 0.72, X2: 0, Y2: 1}
	scrimEase = mapdraw.Bezier{X1: 0.25, Y1: 0.1, X2: 0.25, Y2: 1}
)

// newScrim is the layer under the picker that dims the window: the
// region styles' sheets give it its colour (box.picker-scrim). Presses go
// through it, as they go through a box-shadow.
func newScrim() *gtk.Box {
	b := box(false, 0, "picker-scrim")
	b.SetCanTarget(false)
	b.SetVisible(false)
	return b
}

// placePicker keeps the picker's slot and has the window's overlay place
// it while it slides.
func placePicker(s *Shell, slot *gtk.Box) {
	s.slide.root = s.root
	s.slide.slot = slot
	s.slide.scrim = s.scrim
	s.root.ConnectGetChildPosition(func(child gtk.Widgetter) (*gdk.Rectangle, bool) {
		if s.slide.style != "" && same(child, slot) {
			r := s.slide.rect(s.root.Width(), s.root.Height(), s.root.Direction() == gtk.TextDirRTL)
			return &r, true
		}
		r := gdk.NewRectangle(0, 0, 0, 0)
		return &r, false
	})
}

// rect is the panel's box in a w x h window.
func (m *pickerSlide) rect(w, h int, rtl bool) gdk.Rectangle {
	if m.style == "drawer" {
		// width: min(380px, 100%), right: 0 (left: auto), in either
		// direction; out by its width.
		dw := min(380, w)
		off := int(math.Round((1 - m.p) * float64(dw)))
		if rtl {
			off = -off
		}
		return gdk.NewRectangle(w-dw+off, 0, dw, h)
	}
	// inset: auto 0 0 0; height: 84%; out by its height.
	sh := int(math.Round(0.84 * float64(h)))
	return gdk.NewRectangle(0, h-sh+int(math.Round((1-m.p)*float64(sh))), w, sh)
}

// pickerMotion runs the slide toward shown and reports whether the
// picker is still to be drawn.
func pickerMotion(s *Shell, sc *screen, shown bool) bool {
	m := &s.slide
	style := regionStyleOf(s.theme)
	if style != "sheet" && style != "drawer" {
		style = ""
	}
	target := 0.0
	if shown {
		target = 1
	}
	if style != m.style {
		// Another style: no slide from the old one's place.
		m.style = style
		m.p, m.q, m.to = target, target, target
		m.stop()
		s.root.QueueAllocate()
	}
	sc.slot.SetCanTarget(shown)
	if style == "" {
		m.scrim.SetVisible(false)
		return false
	}
	if target != m.to {
		m.p0, m.q0, m.to = m.p, m.q, target
		m.start = time.Now()
		m.dur = 340 * time.Millisecond
		if style == "drawer" {
			m.dur = 300 * time.Millisecond
		}
		m.run(s)
	}
	m.show()
	return m.p > 0 || m.to > 0
}

// show puts the scrim at q and hides both once the panel is out.
func (m *pickerSlide) show() {
	in := m.p > 0 || m.to > 0
	m.scrim.SetVisible(in && m.style != "")
	m.scrim.SetOpacity(m.q)
	if !in {
		m.slot.SetVisible(false)
	}
}

// run steps the slide each frame until it arrives.
func (m *pickerSlide) run(s *Shell) {
	if m.tick != 0 {
		return
	}
	// The window ticks while it is shown; the slot may be hidden yet.
	m.tick = s.root.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		t := min(1, float64(time.Since(m.start))/float64(m.dur))
		m.p = m.p0 + (m.to-m.p0)*slideEase.At(t)
		m.q = m.q0 + (m.to-m.q0)*scrimEase.At(t)
		m.show()
		s.root.QueueAllocate()
		if t >= 1 {
			m.tick = 0
			return false
		}
		return true
	})
}

func (m *pickerSlide) stop() {
	if m.tick != 0 {
		m.root.RemoveTickCallback(m.tick)
	}
	m.tick = 0
}
