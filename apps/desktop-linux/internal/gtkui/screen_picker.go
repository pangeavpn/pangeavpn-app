//go:build linux

package gtkui

import (
	"math"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

func init() {
	// The full-screen server picker: z-index 1500, shown with .visible.
	// In the sheet and drawer styles it slides in over a scrim
	// (screen_sheet.go).
	registerScreen(screenSpec{ID: "serverPickerOverlay", Z: 1500, Shown: shownWithClass("visible"), Place: placePicker, Motion: pickerMotion})
	// The multihop entry popover (z-index 40), opened from the Entry tile.
	// It is the hero card's child in index.html; the shell draws the card
	// by hand, so the popover sits on the window's overlay where
	// openEntryPop would put it.
	registerScreen(screenSpec{ID: "multihopEntryPop", Z: 40, Place: placeEntryPop, Update: updateEntryPop})
}

// placeEntryPop sizes the popover's slot to the popover, not the window,
// and closes it on a press outside it and its tile, as index.ts's
// document pointerdown listener does.
func placeEntryPop(s *Shell, slot *gtk.Box) {
	// Its width is set, not its content's: both margins fix it
	// (updateEntryPop), as inset-inline does.
	slot.SetHAlign(gtk.AlignFill)
	slot.SetVAlign(gtk.AlignStart)
	g := gtk.NewGestureClick()
	g.SetButton(0)
	g.SetPropagationPhase(gtk.PhaseCapture)
	g.ConnectPressed(func(_ int, x, y float64) {
		if !slot.Visible() || within(s, slot, x, y) {
			return
		}
		if t := s.entryTile(); t != nil && within(s, t, x, y) {
			return
		}
		// Observed, not claimed: the press goes on to what it landed on.
		s.sess.PointerDown(s.sess.Document().Body(), x, y)
	})
	s.root.AddController(g)
}

// updateEntryPop places the popover as openEntryPop does: 6px under the
// Entry tile, from the hero card's start edge to 20px short of its end
// (inset-inline: 0 20px), at most down to 12px above the card's bottom
// and never under 120px.
func updateEntryPop(s *Shell, slot *gtk.Box, d *uitree.Document) {
	card, ok := s.main.hero.ComputeBounds(s.root)
	if !ok {
		return
	}
	var anchor gtk.Widgetter = s.main.regions
	if n := d.Get("regionSlots"); n != nil && !tilesStyle(s.theme) {
		if fw := s.flow.nodes[n.NID]; fw != nil {
			anchor = fw.main
		}
	}
	if t := s.entryTile(); t != nil {
		anchor = t
	}
	a, ok := gtk.BaseWidget(anchor).ComputeBounds(s.root)
	if !ok {
		return
	}
	cx, cy := float64(card.X()), float64(card.Y())
	cw, ch := float64(card.Width()), float64(card.Height())
	top := float64(a.Y()+a.Height()) - cy + 6
	start := cx
	if s.root.Direction() == gtk.TextDirRTL {
		// margin-start is the right margin right to left.
		start = float64(s.root.Width()) - (cx + cw)
	}
	width := max(0, int(math.Round(cw-20)))
	slot.SetMarginStart(int(math.Round(start)))
	slot.SetMarginEnd(max(0, s.root.Width()-int(math.Round(start))-width))
	slot.SetMarginTop(int(math.Round(cy + top)))
	if n := d.Get("multihopEntryPop"); n != nil {
		if fw := s.flow.nodes[n.NID]; fw != nil {
			if sw, ok := fw.outer.(*gtk.ScrolledWindow); ok {
				sw.SetMaxContentHeight(max(120, int(math.Round(ch-top-12))))
				// The overlay sizes the pop at its natural width and takes
				// that width's height: propagated, the chips' one-line
				// width, which cut the pop off below its first row of chips.
				// Its natural width is its real one.
				sw.SetPropagateNaturalWidth(false)
				if sw.MinContentWidth() != width {
					sw.SetMinContentWidth(width)
				}
			}
		}
	}
}

// entryTile is the hero's Entry tile (.region-entry-slot) while multihop
// is on, else nil.
func (s *Shell) entryTile() *gtk.Widget {
	d := s.sess.Document()
	if !tilesStyle(s.theme) {
		// The flow view's row (screen_hero.go).
		if n := d.Get("regionSlots"); n != nil {
			if e := n.FindClass("region-entry-slot"); e != nil {
				if fw := s.flow.nodes[e.NID]; fw != nil && fw.main.IsDrawable() {
					return fw.main
				}
			}
		}
		return nil
	}
	for _, t := range s.main.tiles {
		if !t.btn.Visible() {
			continue
		}
		if n := d.ByNID(t.nid); n != nil && n.Has("region-entry-slot") {
			return gtk.BaseWidget(t.btn)
		}
	}
	return nil
}

// within reports a point in the window's root inside w's box.
func within(s *Shell, w gtk.Widgetter, x, y float64) bool {
	r, ok := gtk.BaseWidget(w).ComputeBounds(s.root)
	if !ok {
		return false
	}
	rx, ry := float64(r.X()), float64(r.Y())
	return x >= rx && y >= ry && x < rx+float64(r.Width()) && y < ry+float64(r.Height())
}
