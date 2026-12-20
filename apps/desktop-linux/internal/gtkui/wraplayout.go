//go:build linux

package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/flow"
)

// wrapLayout lays children out as display: flex; flex-wrap: wrap does
// (flow.WrapPlan): each at its natural width, left to right, onto a new
// line when the next would overflow, lines gap apart, placed by
// justify-content, and their items stretched to the line's height. An
// item with flex-basis: 100% takes a line of its own. GTK's FlowBox lines
// its children up in columns, which moved the multihop chips off their
// places.
type wrapLayout struct {
	gtk.LayoutManager
	plan flow.WrapPlan
	// full are the children with flex-basis: 100%, grow those with
	// flex-grow, by widget.
	full, grow map[uintptr]bool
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

// newWrapBox is a box whose children wrap as flex-wrap: wrap, each line
// placed by justify (justify-content).
func newWrapBox(colGap, rowGap int, justify flow.Align) (*gtk.Box, *wrapLayout) {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	lm := wrapLayoutType.New()
	lm.plan = flow.WrapPlan{Gap: colGap, RowGap: rowGap, Justify: justify}
	lm.full = map[uintptr]bool{}
	lm.grow = map[uintptr]bool{}
	b.SetLayoutManager(lm)
	return b, lm
}

// wrapItem is one child placed on a line.
type wrapItem struct {
	w              *gtk.Widget
	x, line, width int
}

// lines places the children for a width (<0: one line) and returns them
// with each line's height.
func (l *wrapLayout) lines(w gtk.Widgetter, width int) ([]wrapItem, []int) {
	parts := inlineParts(w)
	in := make([]flow.WrapItem, len(parts))
	for i, p := range parts {
		_, nat, _, _ := p.Measure(gtk.OrientationHorizontal, -1)
		key := coreglib.InternObject(p).Native()
		in[i] = flow.WrapItem{Width: nat, FullLine: l.full[key], Grow: l.grow[key]}
	}
	var items []wrapItem
	var heights []int
	for i, s := range l.plan.Lines(width, in) {
		_, h, _, _ := parts[i].Measure(gtk.OrientationVertical, s.W)
		for len(heights) <= s.Line {
			heights = append(heights, 0)
		}
		heights[s.Line] = max(heights[s.Line], h)
		items = append(items, wrapItem{w: parts[i], x: s.X, line: s.Line, width: s.W})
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
				natural += l.plan.Gap
			}
			natural += hi
		}
		return minimum, natural, -1, -1
	}
	_, heights := l.lines(w, forSize)
	for i, h := range heights {
		if i > 0 {
			natural += l.plan.RowGap
		}
		natural += h
	}
	return natural, natural, -1, -1
}

func (l *wrapLayout) allocate(w gtk.Widgetter, width, height, baseline int) {
	items, heights := l.lines(w, width)
	tops := make([]int, len(heights))
	for i := 1; i < len(heights); i++ {
		tops[i] = tops[i-1] + heights[i-1] + l.plan.RowGap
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
