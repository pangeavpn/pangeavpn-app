//go:build linux

package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// wrapLayout lays children out as display: flex; flex-wrap: wrap does:
// each at its natural width, left to right, onto a new line when the next
// would overflow, lines gap apart and their items stretched to the line's
// height. GTK's FlowBox lines its children up in columns, which moved the
// multihop chips off their places.
type wrapLayout struct {
	gtk.LayoutManager
	colGap, rowGap int
}

var wrapLayoutType = coreglib.RegisterSubclass[*wrapLayout](
	coreglib.WithOverrides(func(l *wrapLayout) gtk.LayoutManagerOverrides {
		return gtk.LayoutManagerOverrides{
			RequestMode: func(gtk.Widgetter) gtk.SizeRequestMode { return gtk.SizeRequestHeightForWidth },
			Measure:     l.measure,
			Allocate:    l.allocate,
		}
	}),
)

// newWrapBox is a box whose children wrap as flex-wrap: wrap.
func newWrapBox(colGap, rowGap int) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	lm := wrapLayoutType.New()
	lm.colGap, lm.rowGap = colGap, rowGap
	b.SetLayoutManager(lm)
	return b
}

// wrapItem is one child placed on a line.
type wrapItem struct {
	w              *gtk.Widget
	x, line, width int
}

// lines places the children for a width (<0: one line) and returns them
// with each line's height.
func (l *wrapLayout) lines(w gtk.Widgetter, width int) ([]wrapItem, []int) {
	var items []wrapItem
	var heights []int
	x, line := 0, 0
	for _, p := range inlineParts(w) {
		_, nat, _, _ := p.Measure(gtk.OrientationHorizontal, -1)
		if width >= 0 {
			nat = min(nat, width)
		}
		if x > 0 && width >= 0 && x+l.colGap+nat > width {
			x, line = 0, line+1
		} else if x > 0 {
			x += l.colGap
		}
		_, h, _, _ := p.Measure(gtk.OrientationVertical, nat)
		if line == len(heights) {
			heights = append(heights, 0)
		}
		heights[line] = max(heights[line], h)
		items = append(items, wrapItem{w: p, x: x, line: line, width: nat})
		x += nat
	}
	return items, heights
}

func (l *wrapLayout) measure(w gtk.Widgetter, o gtk.Orientation, forSize int) (minimum, natural, minBaseline, natBaseline int) {
	if o == gtk.OrientationHorizontal {
		// The least is the widest item alone on its line; the most, all
		// of them on one.
		for i, p := range inlineParts(w) {
			lo, hi, _, _ := p.Measure(o, -1)
			minimum = max(minimum, lo)
			if i > 0 {
				natural += l.colGap
			}
			natural += hi
		}
		return minimum, natural, -1, -1
	}
	_, heights := l.lines(w, forSize)
	for i, h := range heights {
		if i > 0 {
			natural += l.rowGap
		}
		natural += h
	}
	return natural, natural, -1, -1
}

func (l *wrapLayout) allocate(w gtk.Widgetter, width, height, baseline int) {
	items, heights := l.lines(w, width)
	tops := make([]int, len(heights))
	for i := 1; i < len(heights); i++ {
		tops[i] = tops[i-1] + heights[i-1] + l.rowGap
	}
	rtl := gtk.BaseWidget(w).Direction() == gtk.TextDirRTL
	for _, it := range items {
		x := it.x
		if rtl {
			x = width - it.x - it.width
		}
		// align-items: stretch: every item takes its line's height.
		a := gdk.NewRectangle(x, tops[it.line], it.width, heights[it.line])
		it.w.SizeAllocate(&a, -1)
	}
}
