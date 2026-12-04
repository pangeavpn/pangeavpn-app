//go:build linux

package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// inlineLineLayout lays out one line of inline content that is
// white-space: nowrap; overflow: hidden; text-overflow: ellipsis, as
// .device-name is: the name, then the current device's inline-block badge.
// When everything fits, each part sits at its natural width, one after
// the other. When it does not, Chrome clips the line where it overflows and
// ellipsises there, so the badge goes and the name takes the width (its
// label ellipsises itself). A box would always keep the badge and squeeze
// the name.
//
// The box it lays out clips (overflow: hidden): the parts that do not fit
// are allocated past its end.
type inlineLineLayout struct {
	gtk.LayoutManager
}

var inlineLineLayoutType = coreglib.RegisterSubclass[*inlineLineLayout](
	coreglib.WithOverrides(func(l *inlineLineLayout) gtk.LayoutManagerOverrides {
		return gtk.LayoutManagerOverrides{
			Measure:  l.measure,
			Allocate: l.allocate,
		}
	}),
)

// newInlineLine is a box laid out as one clipped inline line.
func newInlineLine() *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	b.SetLayoutManager(inlineLineLayoutType.New())
	b.SetOverflow(gtk.OverflowHidden)
	return b
}

// inlineParts are the children laid out: visible ones, in order.
func inlineParts(w gtk.Widgetter) []*gtk.Widget {
	var out []*gtk.Widget
	for c := gtk.BaseWidget(w).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if cw := gtk.BaseWidget(c); cw.ShouldLayout() {
			out = append(out, cw)
		}
	}
	return out
}

func (l *inlineLineLayout) measure(w gtk.Widgetter, o gtk.Orientation, forSize int) (minimum, natural, minBaseline, natBaseline int) {
	for i, p := range inlineParts(w) {
		lo, hi, _, _ := p.Measure(o, -1)
		switch {
		case o == gtk.OrientationVertical:
			minimum, natural = max(minimum, lo), max(natural, hi)
		case i == 0:
			// The line shrinks to the first part's least (its ellipsis);
			// the rest are clipped away.
			minimum, natural = lo, hi
		default:
			natural += hi
		}
	}
	return minimum, natural, -1, -1
}

func (l *inlineLineLayout) allocate(w gtk.Widgetter, width, height, baseline int) {
	parts := inlineParts(w)
	widths := make([]int, len(parts))
	total := 0
	for i, p := range parts {
		_, widths[i], _, _ = p.Measure(gtk.OrientationHorizontal, -1)
		total += widths[i]
	}
	if total > width && len(parts) > 0 {
		// Clipped: the first part takes the line, the rest go past its
		// end, where the box's overflow hides them.
		widths[0] = width
	}
	rtl := gtk.BaseWidget(w).Direction() == gtk.TextDirRTL
	x := 0
	for i, p := range parts {
		pw := widths[i]
		_, ph, _, _ := p.Measure(gtk.OrientationVertical, pw)
		ph = min(ph, height)
		px := x
		if rtl {
			px = width - x - pw
		}
		// vertical-align: middle.
		a := gdk.NewRectangle(px, (height-ph)/2, pw, ph)
		p.SizeAllocate(&a, -1)
		x += pw
	}
}
