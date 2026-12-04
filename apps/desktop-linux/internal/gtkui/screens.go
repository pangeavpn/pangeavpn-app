//go:build linux

package gtkui

import (
	"sort"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/flow"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// screenSpec is a part of index.html the shell draws with the flow view:
// its root element, when it shows, where it sits and its stacking order
// (styles.css's z-index; the shell's own layers take theirs in newShell).
type screenSpec struct {
	// ID is the root element's id.
	ID string
	// Z is the z-index: layers stack by it, equal ones in registration order.
	Z int
	// Shown reports whether the root is drawn (nil: not hidden and not
	// display: none).
	Shown func(n *uitree.Node, d *uitree.Document) bool
	// Place positions the slot in the window (nil: the whole window).
	Place func(s *Shell, slot *gtk.Box)
	// Update runs after the root is drawn, for what the flow view cannot
	// say (positions read from other widgets).
	Update func(s *Shell, slot *gtk.Box, d *uitree.Document)
	// Backdrop: a press on the root itself (not inside a child) clicks the
	// root element, as a click on a modal's dim reaches index.ts.
	Backdrop bool
	// Inline: the slot flows inside another view, where Place packs it,
	// rather than on the window's overlay.
	Inline bool
	// Blur is the root's backdrop-filter: blur(px) while it shows. GTK has
	// no backdrop filter, so everything beneath blurs itself instead.
	Blur int
}

var screenSpecs []screenSpec

// registerScreen adds a screen; the screen files call it from init.
func registerScreen(s screenSpec) { screenSpecs = append(screenSpecs, s) }

// shownByDefault is the root present, not hidden and not display: none.
func shownByDefault(n *uitree.Node, _ *uitree.Document) bool {
	return n != nil && !n.Hidden && n.CSS("display") != "none" && !flow.LayoutOf(n).Hidden
}

// shownWithClass is a root index.ts reveals by adding a class (.visible).
func shownWithClass(cls string) func(*uitree.Node, *uitree.Document) bool {
	return func(n *uitree.Node, d *uitree.Document) bool { return shownByDefault(n, d) && n.Has(cls) }
}

// screen is a registered screen's slot.
type screen struct {
	spec screenSpec
	slot *gtk.Box
	cur  gtk.Widgetter
}

// layer is something on the window's overlay, in z order.
type layer struct {
	z int
	w gtk.Widgetter
}

// addLayers puts the shell's own layers and the screens' slots on the
// overlay in z order.
func (s *Shell) addLayers(own ...layer) {
	all := append([]layer(nil), own...)
	for _, spec := range screenSpecs {
		sc := &screen{spec: spec, slot: box(true, 0)}
		sc.slot.SetVisible(false)
		if spec.Place != nil {
			spec.Place(s, sc.slot)
		}
		if spec.Backdrop {
			s.wireBackdrop(sc)
		}
		s.screens = append(s.screens, sc)
		if !spec.Inline {
			all = append(all, layer{spec.Z, sc.slot})
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].z < all[j].z })
	for _, l := range all {
		s.root.AddOverlay(l.w)
	}
	s.layers = all
}

// blurClasses are the stylesheet's filter classes, by radius in px.
var blurClasses = map[int]string{6: "backdrop-blur-6"}

// applyBackdropBlur blurs the background and every layer under the
// topmost shown screen that has a backdrop-filter, and nothing otherwise.
func (s *Shell) applyBackdropBlur() {
	z, cls := 0, ""
	for _, sc := range s.screens {
		if sc.spec.Blur > 0 && !sc.spec.Inline && sc.slot.Visible() && sc.spec.Z >= z {
			z, cls = sc.spec.Z, blurClasses[sc.spec.Blur]
		}
	}
	set := func(w gtk.Widgetter, on bool) {
		for _, c := range blurClasses {
			if on && c == cls {
				gtk.BaseWidget(w).AddCSSClass(c)
			} else {
				gtk.BaseWidget(w).RemoveCSSClass(c)
			}
		}
	}
	set(s.bg, cls != "")
	for _, l := range s.layers {
		set(l.w, cls != "" && l.z < z)
	}
}

// wireBackdrop clicks the root element when a press lands on the root's
// own widget, not on anything inside it.
func (s *Shell) wireBackdrop(sc *screen) {
	g := gtk.NewGestureClick()
	g.ConnectReleased(func(_ int, x, y float64) {
		if sc.cur == nil {
			return
		}
		hit := sc.slot.Pick(x, y, gtk.PickDefault)
		if hit == nil || same(hit, sc.cur) || same(hit, sc.slot) {
			if n := s.sess.Document().Get(sc.spec.ID); n != nil {
				s.sess.Click(n)
			}
		}
	})
	sc.slot.AddController(g)
}

// same reports two wrappers of one GTK widget.
func same(a, b gtk.Widgetter) bool {
	return coreglib.InternObject(a).Native() == coreglib.InternObject(b).Native()
}

// updateScreens draws every registered screen from the document.
func (s *Shell) updateScreens(d *uitree.Document) {
	s.flow.begin()
	for _, sc := range s.screens {
		n := d.Get(sc.spec.ID)
		shown := sc.spec.Shown
		if shown == nil {
			shown = shownByDefault
		}
		var w gtk.Widgetter
		if shown(n, d) {
			if it, ok := flow.Build(n); ok {
				w = s.flow.render(it)
			}
		}
		if w == nil {
			sc.slot.SetVisible(false)
			continue
		}
		if sc.cur == nil || !same(sc.cur, w) {
			if sc.cur != nil && gtk.BaseWidget(sc.cur).Parent() != nil {
				sc.slot.Remove(sc.cur)
			}
			if r := s.flow.nodes[n.NID]; r != nil {
				s.flow.detach(r)
				r.in = sc.slot
			}
			gtk.BaseWidget(w).SetVExpand(!sc.spec.Inline)
			sc.slot.Append(w)
			sc.cur = w
		}
		sc.slot.SetVisible(true)
		if sc.spec.Update != nil {
			sc.spec.Update(s, sc.slot, d)
		}
	}
	s.flow.end()
	for _, sc := range s.screens {
		if sc.cur != nil && gtk.BaseWidget(sc.cur).Parent() == nil {
			// Swept: the root element left the document or changed kind.
			sc.cur = nil
		}
	}
	s.applyBackdropBlur()
}
