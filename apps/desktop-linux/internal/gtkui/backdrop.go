//go:build linux

package gtkui

import (
	"log"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/graphene"
	"github.com/diamondburned/gotk4/pkg/gsk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// backdrop is a modal's backdrop-filter: blur(6px). GTK has no backdrop
// filter. A filter: blur() on the layers beneath re-blurred the whole
// window on every frame anything moved (the modal's own spinner), which
// on the cairo renderer held the main loop up long enough that the
// devices and diagnostics modals were drawn a step behind. So when a
// blurring screen shows, what lies beneath it is captured once and blurred
// once into a texture, drawn as a picture just under the screen, and the
// layers it covers stop drawing until it goes.
type backdrop struct {
	pic *gtk.Picture
	// z is the screen it lies under; 0 when none shows.
	z int
	// retry is set while a capture waits for the window to be drawn.
	retry bool
	// tries counts captures in a row that found nothing drawn.
	tries  int
	gaveUp bool
}

func newBackdrop() *backdrop {
	p := gtk.NewPicture()
	p.SetCanTarget(false)
	p.SetCanShrink(true)
	p.SetVisible(false)
	return &backdrop{pic: p}
}

// blurZ is the z of the screens that blur what lies beneath them (the
// backdrop's layer sits just under them), or 0.
func blurZ() int {
	for _, spec := range screenSpecs {
		if spec.Blur > 0 && !spec.Inline {
			return spec.Z
		}
	}
	return 0
}

// applyBackdropBlur shows the blurred backdrop under the topmost shown
// screen that has a backdrop-filter, and takes it away when none does. It
// runs after every patch, and recaptures then, so what changes beneath a
// modal (the status behind it) still shows through as it did.
func (s *Shell) applyBackdropBlur() {
	b := s.backdrop
	if b == nil {
		return
	}
	z, radius := 0, 0
	for _, sc := range s.screens {
		if sc.spec.Blur > 0 && !sc.spec.Inline && sc.slot.Visible() && sc.spec.Z >= z {
			z, radius = sc.spec.Z, sc.spec.Blur
		}
	}
	if b.z != 0 && b.z != z {
		s.coverUnder(b.z, false)
		b.pic.SetVisible(false)
		b.pic.SetPaintable(nil)
		b.z = 0
	}
	if radius == 0 {
		return
	}
	tex := s.blurredUnder(z, radius)
	if tex == nil {
		// Not drawn yet: try again once it has been.
		if !b.retry && b.tries < 50 {
			b.retry = true
			b.tries++
			coreglib.IdleAdd(func() {
				b.retry = false
				s.applyBackdropBlur()
			})
		} else if b.tries >= 50 && !b.gaveUp {
			b.gaveUp = true
			log.Printf("ui: backdrop: no capture after %d tries", b.tries)
		}
		return
	}
	b.tries = 0
	b.pic.SetPaintable(gdk.BaseTexture(tex))
	if b.z == 0 {
		b.pic.SetVisible(true)
		s.coverUnder(z, true)
		b.z = z
		// A screen shown by this patch may not have been laid out yet:
		// capture once more after the next frame.
		coreglib.IdleAdd(func() {
			if b.z == z {
				if tex := s.blurredUnder(z, radius); tex != nil {
					b.pic.SetPaintable(gdk.BaseTexture(tex))
				}
			}
		})
	}
}

// coverUnder stops (or restarts) drawing the background and the layers
// under z, which the opaque backdrop hides.
func (s *Shell) coverUnder(z int, covered bool) {
	opacity := 1.0
	if covered {
		opacity = 0
	}
	s.bg.SetOpacity(opacity)
	for _, l := range s.layers {
		if l.z < z {
			gtk.BaseWidget(l.w).SetOpacity(opacity)
		}
	}
}

// blurredUnder renders the window without the layers at or above z,
// blurred by radius px (CSS's standard deviation: GSK's radius is twice
// it), over the same image sharp so the blurred edges do not fade to
// nothing. nil when the window has no size yet.
func (s *Shell) blurredUnder(z, radius int) gdk.Texturer {
	w, h := s.root.Width(), s.root.Height()
	r := s.win.Renderer()
	if w <= 0 || h <= 0 || r == nil {
		return nil
	}
	// Draw just what lies beneath: the background and the layers under z
	// (uncovered for the moment if the backdrop already hides them), not
	// the backdrop itself or what is above it. Nothing is drawn in between.
	type saved struct {
		w *gtk.Widget
		o float64
	}
	var restore []saved
	set := func(w *gtk.Widget, o float64) {
		if cur := w.Opacity(); cur != o {
			restore = append(restore, saved{w, cur})
			w.SetOpacity(o)
		}
	}
	set(gtk.BaseWidget(s.bg), 1)
	set(gtk.BaseWidget(s.backdrop.pic), 0)
	for _, l := range s.layers {
		if l.z < z {
			set(gtk.BaseWidget(l.w), 1)
		} else {
			set(gtk.BaseWidget(l.w), 0)
		}
	}
	// The root drawn now, by its parent, as it would be in a frame: a
	// WidgetPaintable gives only the node of the last frame drawn, which a
	// patch has just thrown away.
	var sharp gsk.RenderNoder
	parent := s.root.Parent()
	if parent != nil {
		snap := gtk.NewSnapshot()
		gtk.BaseWidget(parent).SnapshotChild(s.root, snap)
		sharp = snap.ToNode()
	}
	for _, r := range restore {
		r.w.SetOpacity(r.o)
	}
	if sharp == nil {
		return nil
	}
	// Where the root is in its parent's coordinates, which the node is in.
	rect, ok := s.root.ComputeBounds(parent)
	if !ok {
		return nil
	}
	snap := gtk.NewSnapshot()
	snap.PushClip(rect)
	snap.AppendNode(sharp)
	snap.PushBlur(float64(2 * radius))
	snap.AppendNode(sharp)
	snap.Pop()
	snap.Pop()
	node := snap.ToNode()
	if node == nil {
		return nil
	}
	return gsk.BaseRenderer(r).RenderTexture(node, rect)
}
