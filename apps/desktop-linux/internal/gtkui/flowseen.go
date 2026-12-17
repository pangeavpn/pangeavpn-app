//go:build linux

package gtkui

import (
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui"
)

// What index.ts's IntersectionObservers saw, which the presenter's
// stand-ins (desktopcore/ui/split.go) learn from the shell: the split
// tunnelling section coming into the settings pane's view (the app scan
// starts before the picker opens) and each row of the excluded-apps list
// coming into the picker's (the presenter fetches the row's icon and trims
// its path from the middle to the room the row has). Checked with the
// layout report, once GTK has allocated the frame (flowscroll.go).

// splitRootMargin is the list observer's rootMargin, "48px 0px".
const splitRootMargin = 48

// reportSeen tells the presenter what came into view since the last report.
func (f *flowView) reportSeen() {
	d := f.s.sess.Document()
	f.reportSplitSection(d)
	f.reportSplitRows(d)
}

// reportSplitSection: the section's observer has #settingsPane for its
// root and no margin, and reports the section each time it comes into view.
func (f *flowView) reportSplitSection(d *uitree.Document) {
	sec, pane := d.Get("secSplitTunnel"), d.Get("settingsPane")
	in := false
	if sec != nil && pane != nil {
		if top, h, room, ok := f.within(sec.NID, pane.NID); ok {
			in = top < room && top+h > 0
		}
	}
	if in && !f.splitSectionIn {
		f.s.sess.Visible([]int64{sec.NID})
	}
	f.splitSectionIn = in
}

// reportSplitRows sends each row of #splitTunnelList that came within 48px
// of the picker's view, once while the presenter keeps its element: first
// the room its path has (clientWidth) against the whole path's width
// (scrollWidth), which fitSplitPath reads when the row is seen, then the
// rows themselves.
func (f *flowView) reportSplitRows(d *uitree.Document) {
	list, pane := d.Get("splitTunnelList"), d.Get("splitTunnelPane")
	live := map[int64]bool{}
	var seen []int64
	room := map[int64]ui.Geometry{}
	if list != nil && pane != nil {
		for _, row := range list.Elements() {
			if !row.Has("split-app-row") {
				continue
			}
			live[row.NID] = true
			if f.seenRows[row.NID] {
				continue
			}
			top, h, view, ok := f.within(row.NID, pane.NID)
			if !ok || h <= 0 || top+h < -splitRootMargin || top > view+splitRootMargin {
				continue
			}
			if path := row.FindClass("split-app-path"); path != nil {
				if g, ok := f.pathRoom(path); ok {
					room[path.NID] = g
				}
			}
			f.seenRows[row.NID] = true
			seen = append(seen, row.NID)
		}
	}
	for nid := range f.seenRows {
		if !live[nid] {
			// Gone from the list (a search, the next visit): seen anew when it comes back.
			delete(f.seenRows, nid)
		}
	}
	if len(seen) == 0 {
		return
	}
	f.s.sess.Geometry(room)
	f.s.sess.Visible(seen)
}

// within is the element's top and height inside the scroller drawn for
// root, and the scroller's height, while both are on screen and laid out.
func (f *flowView) within(nid, root int64) (top, height, view float64, ok bool) {
	sc, w := f.nodes[root], f.nodes[nid]
	if sc == nil || sc.sw == nil || w == nil || !sc.sw.IsDrawable() || !w.main.IsDrawable() {
		return 0, 0, 0, false
	}
	view = float64(sc.sw.Height())
	if view <= 0 {
		return 0, 0, 0, false
	}
	r, ok := w.main.ComputeBounds(sc.sw)
	if !ok {
		return 0, 0, 0, false
	}
	return float64(r.Y()), float64(r.Height()), view, true
}

// pathRoom is the path's box (it is a block: the copy column's width) and
// the whole path's width in its font, whole pixels as Chromium gives them.
func (f *flowView) pathRoom(path *uitree.Node) (ui.Geometry, bool) {
	w := f.nodes[path.NID]
	if w == nil || w.lbl == nil || w.main.Width() <= 0 {
		return ui.Geometry{}, false
	}
	full := path.Attr("data-full")
	if full == "" {
		full = path.TextContent()
	}
	whole, _ := w.lbl.CreatePangoLayout(full).PixelSize()
	return ui.Geometry{ClientWidth: float64(w.main.Width()), ScrollWidth: float64(whole)}, true
}
