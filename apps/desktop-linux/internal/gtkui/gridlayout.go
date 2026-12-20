//go:build linux

package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/flow"
)

// gridLayout lays children out as a CSS grid (flow.GridPlan: explicit
// columns, auto rows, line placement and spans), which GtkGrid cannot: it
// sizes columns by its children alone, so an empty column takes no gap,
// and it has no auto-fill.
type gridLayout struct {
	gtk.LayoutManager
	plan flow.GridPlan
	// items are the children's placement, by widget (packChildren).
	items map[uintptr]flow.Layout
}

var gridLayoutType = coreglib.RegisterSubclass[*gridLayout](
	coreglib.WithOverrides(func(l *gridLayout) gtk.LayoutManagerOverrides {
		return gtk.LayoutManagerOverrides{
			RequestMode: func(gtk.Widgetter) gtk.SizeRequestMode { return gtk.SizeRequestHeightForWidth },
			Measure:     l.measure,
			Allocate:    l.allocate,
		}
	}),
)

// newGridBox is a box laid out as a CSS grid.
func newGridBox(plan flow.GridPlan) (*gtk.Box, *gridLayout) {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	lm := gridLayoutType.New()
	lm.plan = plan
	lm.items = map[uintptr]flow.Layout{}
	b.SetLayoutManager(lm)
	return b, lm
}

// gridItems are the children laid out and what the plan needs of each.
func (l *gridLayout) gridItems(w gtk.Widgetter) ([]*gtk.Widget, []flow.GridItem) {
	parts := inlineParts(w)
	items := make([]flow.GridItem, len(parts))
	for i, p := range parts {
		il := l.items[coreglib.InternObject(p).Native()]
		_, nat, _, _ := p.Measure(gtk.OrientationHorizontal, -1)
		items[i] = flow.GridItem{
			Col: il.GridCol, Row: il.GridRow, Width: nat, Align: il.AlignSelf,
			FixedW: il.Width > 0, FixedH: il.Height > 0,
			Height: func(width int) int {
				_, h, _, _ := p.Measure(gtk.OrientationVertical, width)
				return h
			},
		}
	}
	return parts, items
}

func (l *gridLayout) measure(w gtk.Widgetter, o gtk.Orientation, forSize int) (minimum, natural, minBaseline, natBaseline int) {
	_, items := l.gridItems(w)
	if o == gtk.OrientationHorizontal {
		// Its columns shrink to nothing but their gaps and fixed widths:
		// the parent's width is what it lays out in.
		return 0, l.plan.Width(items), -1, -1
	}
	width := forSize
	if width < 0 {
		width = l.plan.Width(items)
	}
	_, h := l.plan.Arrange(width, items)
	return h, h, -1, -1
}

func (l *gridLayout) allocate(w gtk.Widgetter, width, height, baseline int) {
	parts, items := l.gridItems(w)
	cells, _ := l.plan.Arrange(width, items)
	rtl := gtk.BaseWidget(w).Direction() == gtk.TextDirRTL
	for i, c := range cells {
		x := c.X
		if rtl {
			x = width - c.X - c.W
		}
		a := gdk.NewRectangle(x, c.Y, c.W, c.H)
		parts[i].SizeAllocate(&a, -1)
	}
}

// bleedLayout is a negative margin (margin: -v -h) on its one child: the
// box asks for that much less than the child does and lays the child out
// past its edges, which it draws over (a drawer card's flag is a 74px box
// in a 52px column).
type bleedLayout struct {
	gtk.LayoutManager
	v, h int
}

var bleedLayoutType = coreglib.RegisterSubclass[*bleedLayout](
	coreglib.WithOverrides(func(l *bleedLayout) gtk.LayoutManagerOverrides {
		return gtk.LayoutManagerOverrides{
			Measure:  l.measure,
			Allocate: l.allocate,
		}
	}),
)

// newBleed holds child in a box margin: -v -h smaller.
func newBleed(child gtk.Widgetter, v, h int) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationHorizontal, 0)
	lm := bleedLayoutType.New()
	lm.v, lm.h = v, h
	b.SetLayoutManager(lm)
	b.Append(child)
	b.SetCanTarget(false)
	return b
}

func (l *bleedLayout) measure(w gtk.Widgetter, o gtk.Orientation, forSize int) (minimum, natural, minBaseline, natBaseline int) {
	c := gtk.BaseWidget(w).FirstChild()
	if c == nil {
		return 0, 0, -1, -1
	}
	d := l.h
	if o == gtk.OrientationVertical {
		d = l.v
	}
	lo, hi, _, _ := gtk.BaseWidget(c).Measure(o, -1)
	return max(lo-2*d, 0), max(hi-2*d, 0), -1, -1
}

func (l *bleedLayout) allocate(w gtk.Widgetter, width, height, baseline int) {
	c := gtk.BaseWidget(w).FirstChild()
	if c == nil {
		return
	}
	a := gdk.NewRectangle(-l.h, -l.v, width+2*l.h, height+2*l.v)
	gtk.BaseWidget(c).SizeAllocate(&a, -1)
}
