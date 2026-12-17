//go:build linux

package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui"
)

// Scrolling boxes (overflow: auto) and the layout index.ts read back.
//
// The presenter keeps index.ts's arithmetic (a settings nav jump scrolls
// the pane to a section's offsetTop; the scroll spy lights the rail from
// scrollTop, clientHeight and scrollHeight), so the shell reports, for
// every scroller the flow view draws, the scroller's own geometry and its
// children's offsets, and fires "scroll" when it moves. It carries out
// the presenter's scrollTop and scrollIntoView requests.

// wireScroller reports a scroller's moves and the layout under it.
func (f *flowView) wireScroller(w *flowWidget) {
	adj := w.sw.VAdjustment()
	nid := w.nid
	adj.ConnectValueChanged(func() {
		if n := f.s.sess.Document().ByNID(nid); n != nil {
			g := f.scrollerGeometry(w)
			f.sent[nid] = g
			f.s.sess.Scroll(n, g)
		}
		f.queueGeometry()
	})
	adj.ConnectChanged(func() {
		// The content was laid out (or resized): a scrollTop that arrived
		// before it could not reach its offset then.
		if w.wantTop >= 0 {
			top := w.wantTop
			w.wantTop = -1
			adj.SetValue(top)
		}
		f.queueGeometry()
	})
}

// queueGeometry reports the layout once GTK has allocated this frame, and
// what came into view (flowseen.go).
func (f *flowView) queueGeometry() {
	if f.geomQueued {
		return
	}
	f.geomQueued = true
	coreglib.IdleAdd(func() {
		f.geomQueued = false
		f.reportGeometry()
	})
}

// scrollerGeometry is a scroller's box in the window and its scroll
// extent: scrollTop, scrollHeight and clientHeight are the adjustment's
// value, upper and page size.
func (f *flowView) scrollerGeometry(w *flowWidget) ui.Geometry {
	adj := w.sw.VAdjustment()
	g := ui.Geometry{
		ScrollTop:    adj.Value(),
		ScrollHeight: adj.Upper(),
		ClientHeight: adj.PageSize(),
	}
	if r, ok := w.sw.ComputeBounds(f.s.root); ok {
		g.Left, g.Top = float64(r.X()), float64(r.Y())
		g.Right, g.Bottom = g.Left+float64(r.Width()), g.Top+float64(r.Height())
		g.ClientWidth, g.ScrollWidth = float64(r.Width()), float64(r.Width())
		g.OffsetHeight = float64(r.Height())
	}
	return g
}

// reportGeometry sends what changed since the last report: each drawn
// scroller, and each element child of its box with its offsetTop (from the
// box's padding edge, as the pane is the sections' offsetParent) and its
// rect in the window.
func (f *flowView) reportGeometry() {
	out := map[int64]ui.Geometry{}
	put := func(nid int64, g ui.Geometry) {
		if old, ok := f.sent[nid]; !ok || old != g {
			f.sent[nid] = g
			out[nid] = g
		}
	}
	for nid, w := range f.nodes {
		if w.sw == nil || !w.sw.IsDrawable() {
			continue
		}
		put(nid, f.scrollerGeometry(w))
		for _, kid := range w.kids {
			cw := f.nodes[kid]
			if cw == nil || kid <= 0 || !cw.main.IsDrawable() {
				continue
			}
			var g ui.Geometry
			if r, ok := cw.main.ComputeBounds(w.main); ok {
				g.OffsetTop, g.OffsetHeight = float64(r.Y()), float64(r.Height())
				g.ClientHeight, g.ScrollHeight = float64(r.Height()), float64(r.Height())
				g.ClientWidth, g.ScrollWidth = float64(r.Width()), float64(r.Width())
			}
			if r, ok := cw.main.ComputeBounds(f.s.root); ok {
				g.Left, g.Top = float64(r.X()), float64(r.Y())
				g.Right, g.Bottom = g.Left+float64(r.Width()), g.Top+float64(r.Height())
			}
			put(kid, g)
		}
	}
	if len(out) > 0 {
		f.s.sess.Geometry(out)
	}
	f.reportSeen()
}

// scrollTop carries out a scrollTop request on a scroller the flow view
// drew; false when nid is not one.
func (f *flowView) scrollTop(nid int64, top float64) bool {
	w := f.nodes[nid]
	if w == nil || w.sw == nil {
		return false
	}
	adj := w.sw.VAdjustment()
	if top > adj.Upper()-adj.PageSize() {
		// Not laid out that far yet: try again when it is.
		w.wantTop = top
	}
	adj.SetValue(top)
	return true
}

// scrollIntoView brings an element into view inside the nearest scroller
// the flow view drew around it: block "start" (the default), "center",
// "end" or "nearest", as Element.scrollIntoView.
func (f *flowView) scrollIntoView(nid int64, block string) bool {
	t := f.nodes[nid]
	if t == nil {
		return false
	}
	scrollers := map[uintptr]*flowWidget{}
	for _, w := range f.nodes {
		if w.sw != nil {
			scrollers[coreglib.InternObject(w.sw).Native()] = w
		}
	}
	var sc *flowWidget
	for p := t.main.Parent(); p != nil && sc == nil; p = gtk.BaseWidget(p).Parent() {
		sc = scrollers[coreglib.InternObject(p).Native()]
	}
	if sc == nil {
		return false
	}
	r, ok := t.main.ComputeBounds(sc.main)
	if !ok {
		return false
	}
	adj := sc.sw.VAdjustment()
	y, h, page, v := float64(r.Y()), float64(r.Height()), adj.PageSize(), adj.Value()
	switch block {
	case "center":
		v = y + h/2 - page/2
	case "end":
		v = y + h - page
	case "nearest":
		if y < v {
			v = y
		} else if y+h > v+page {
			v = y + h - page
		}
	default:
		v = y
	}
	adj.SetValue(v)
	return true
}
