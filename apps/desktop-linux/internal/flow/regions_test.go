package flow

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// heroDoc is index.html's #serverPanel as render.go fills it, under an
// <html> in the region style: a current row (nid 10) and another (30),
// or with multihop the entry slot (10, with its role) and the exit (30,
// current);
// then the actions (#serverPickerBtn 50, #multihopBtn 60, rotate 70).
func heroDoc(t *testing.T, style string, multihop bool) *uitree.Document {
	t.Helper()
	slots := []string{"region-slots"}
	first := dom.NodeJSON{NID: 10, Tag: "button", Classes: []string{"region-row"}, Attrs: map[string]string{"aria-current": "true", "data-key": "us-east"}, Children: []int64{11, 12, 17}}
	exit := "false"
	if multihop {
		exit = "true"
		slots = append(slots, "is-multihop")
		first = dom.NodeJSON{NID: 10, Tag: "button", Classes: []string{"region-row", "region-entry-slot"}, Children: []int64{11, 12, 17, 22}}
	}
	return doc(t,
		dom.NodeJSON{NID: 1, Tag: "html", Attrs: map[string]string{"data-region-style": style}, Style: map[string]string{
			"--region-current-label": `"Your location"`, "--region-column-location": `"Location"`, "--region-column-load": `"Load"`,
		}, Children: []int64{2}},
		dom.NodeJSON{NID: 2, Tag: "div", ID: "serverPanel", Classes: []string{"hero-server"}, Children: []int64{3, 5, 6}},
		dom.NodeJSON{NID: 3, Tag: "span", ID: "heroServerLabel", Classes: []string{"hero-server-label"}, Children: []int64{4}},
		text(4, "Region"),
		dom.NodeJSON{NID: 5, Tag: "div", ID: "regionSlots", Classes: slots, Children: []int64{10, 30}},
		el(6, "div", []string{"hero-server-actions"}, 50, 60, 70),

		first,
		svgEl(11, "region-flag"),
		el(12, "span", []string{"region-text"}, 13, 15),
		el(13, "span", []string{"region-name"}, 14),
		text(14, "New Jersey"),
		el(15, "span", []string{"region-sub"}, 16),
		text(16, "us-east-1"),
		el(17, "div", []string{"server-picker-overlay-item-load", "load-low"}, 18, 20),
		el(18, "span", []string{"load-bar"}, 19),
		dom.NodeJSON{NID: 19, Tag: "span", Classes: []string{"load-fill"}, Style: map[string]string{"width": "20%"}},
		el(20, "span", []string{"load-pct"}, 21),
		text(21, "20%"),
		el(22, "span", []string{"region-role"}, 23),
		text(23, "Entry"),

		dom.NodeJSON{NID: 30, Tag: "button", Classes: []string{"region-row"}, Attrs: map[string]string{"aria-current": exit, "data-key": "uk"}, Children: []int64{31, 32, 37}},
		svgEl(31, "region-flag"),
		el(32, "span", []string{"region-text"}, 33, 35),
		el(33, "span", []string{"region-name"}, 34),
		text(34, "London"),
		el(35, "span", []string{"region-sub"}, 36),
		text(36, "eu-west-1"),
		el(37, "div", []string{"server-picker-overlay-item-load", "load-low"}, 38, 40),
		el(38, "span", []string{"load-bar"}, 39),
		dom.NodeJSON{NID: 39, Tag: "span", Classes: []string{"load-fill"}, Style: map[string]string{"width": "10%"}},
		el(40, "span", []string{"load-pct"}, 41),
		text(41, "10%"),

		dom.NodeJSON{NID: 50, Tag: "button", ID: "serverPickerBtn", Classes: []string{"region-more"}, Children: []int64{51, 53, 55}},
		el(51, "span", []string{"region-more-icon"}, 52),
		svgEl(52),
		dom.NodeJSON{NID: 53, Tag: "span", ID: "serverPickerLabel", Classes: []string{"region-more-label"}, Children: []int64{54}},
		text(54, "All regions"),
		dom.NodeJSON{NID: 55, Tag: "span", ID: "regionMoreCount", Classes: []string{"region-more-count"}, Children: []int64{56}},
		text(56, "1 more"),
		dom.NodeJSON{NID: 60, Tag: "button", ID: "multihopBtn", Classes: []string{"btn-icon", "multihop-btn"}, Attrs: map[string]string{"aria-pressed": "false"}, Children: []int64{61, 62}},
		svgEl(61),
		el(62, "span", nil, 63),
		text(63, "Multihop"),
		dom.NodeJSON{NID: 70, Tag: "button", ID: "serverRotateBtn", Classes: []string{"btn-icon"}, Children: []int64{71}},
		svgEl(71),
	)
}

// heroPlan builds #serverPanel and returns it with its items by nid.
func heroPlan(t *testing.T, style string, multihop bool) (Item, map[int64]Item) {
	t.Helper()
	it, ok := Build(heroDoc(t, style, multihop).ByNID(2))
	if !ok {
		t.Fatal("no plan")
	}
	by := map[int64]Item{}
	var walk func(Item)
	walk = func(i Item) {
		by[i.NID] = i
		for _, c := range i.Children {
			walk(c)
		}
	}
	walk(it)
	return it, by
}

func TestClassicHero(t *testing.T) {
	it, by := heroPlan(t, "classic", false)
	if it.Layout.IsRow() || len(it.Children) != 3 || !by[3].Layout.Upper {
		t.Fatalf("panel: %+v", it)
	}
	if s := by[5].Layout; s.IsRow() || s.Gap != 7 {
		t.Errorf("slots: %+v", s)
	}
	if r := by[10].Layout; !r.IsRow() || r.Align != Center || r.Gap != 8 {
		t.Errorf("row: %+v", r)
	}
	if f := by[11]; f.Special != "flag" || f.Layout.Width != 25 || f.Layout.Height != 18 {
		t.Errorf("flag: %+v", f.Layout)
	}
	if l := by[17].Layout; !l.MarginStartAuto {
		t.Errorf("load: %+v", l)
	}
	if a := by[6].Layout; !a.IsRow() || a.Align != Center || a.Gap != 7 {
		t.Errorf("actions: %+v", a)
	}
	if m := by[50].Layout; !m.Grow || m.Gap != 10 || !by[55].Layout.MarginStartAuto || by[51].Layout.Width != 25 || by[52].Layout.IconSize != 16 {
		t.Errorf("more: %+v", m)
	}
	if mh, rot := by[60].Layout, by[70].Layout; mh.Width != 0 || mh.Height != 30 || mh.Gap != 6 || by[61].Layout.IconSize != 16 || rot.Width != 30 || by[71].Layout.IconSize != 17 {
		t.Errorf("multihop %+v rotate %+v", mh, rot)
	}

	_, by = heroPlan(t, "classic", true)
	if _, ok := by[17]; ok {
		t.Error("multihop: the load shows")
	}
	if r := by[22]; !r.Layout.MarginStartAuto || !r.Layout.Upper {
		t.Errorf("role: %+v", r.Layout)
	}
}

// pickerDoc is the picker's list as render.go fills it, under an <html>
// in the region style: a group heading (nid 3), the group (5) with a row
// (10) and an expandable region (30: head 31, row 32, chevron 34, servers
// 40).
func pickerDoc(t *testing.T, style string, open bool) *uitree.Document {
	t.Helper()
	nodes := dom.NodeJSON{NID: 40, Tag: "div", Classes: []string{"region-nodes"}, Attrs: map[string]string{"hidden": ""}, Hidden: true}
	if open {
		nodes = dom.NodeJSON{NID: 40, Tag: "div", Classes: []string{"region-nodes"}, Children: []int64{41}}
	}
	return doc(t,
		dom.NodeJSON{NID: 1, Tag: "html", Attrs: map[string]string{"data-region-style": style}, Style: map[string]string{
			"--region-current-label": `"Your location"`, "--region-column-location": `"Location"`, "--region-column-load": `"Load"`,
		}, Children: []int64{2}},
		dom.NodeJSON{NID: 2, Tag: "div", ID: "serverPickerOverlayList", Classes: []string{"server-picker-overlay-list"}, Children: []int64{3, 5}},
		el(3, "p", []string{"region-group-heading"}, 4),
		text(4, "All regions"),
		el(5, "div", []string{"region-group"}, 10, 30),
		dom.NodeJSON{NID: 10, Tag: "button", Classes: []string{"region-row"}, Attrs: map[string]string{"aria-current": "true", "data-key": "us-east"}, Children: []int64{11, 12, 17}},
		svgEl(11, "region-flag"),
		el(12, "span", []string{"region-text"}, 13),
		el(13, "span", []string{"region-name"}, 14),
		text(14, "New Jersey"),
		el(17, "div", []string{"server-picker-overlay-item-load", "load-low"}, 18, 20),
		el(18, "span", []string{"load-bar"}, 19),
		dom.NodeJSON{NID: 19, Tag: "span", Classes: []string{"load-fill"}, Style: map[string]string{"width": "20%"}},
		el(20, "span", []string{"load-pct"}, 21),
		text(21, "20%"),
		dom.NodeJSON{NID: 30, Tag: "div", Classes: []string{"region-wrap"}, Attrs: map[string]string{"data-current": "false"}, Children: []int64{31, 40}},
		el(31, "div", []string{"region-head"}, 32, 34),
		el(32, "button", []string{"region-row"}, 33),
		svgEl(33, "region-flag"),
		dom.NodeJSON{NID: 34, Tag: "button", Classes: []string{"region-expand"}, Attrs: map[string]string{"aria-expanded": "false"}, Children: []int64{35}},
		svgEl(35),
		nodes,
		el(41, "button", []string{"region-node"}, 42),
		el(42, "span", []string{"region-node-id"}, 43),
		text(43, "lon-1"),
	)
}

// plan builds the element nid and returns it with its items by nid.
func plan(t *testing.T, d *uitree.Document, nid int64) (Item, map[int64]Item) {
	t.Helper()
	it, ok := Build(d.ByNID(nid))
	if !ok {
		t.Fatal("no plan")
	}
	by := map[int64]Item{}
	var walk func(Item)
	walk = func(i Item) {
		by[i.NID] = i
		for _, c := range i.Children {
			walk(c)
		}
	}
	walk(it)
	return it, by
}

func TestLedger(t *testing.T) {
	_, by := heroPlan(t, "ledger", false)
	if by[5].Layout.Gap != 0 {
		t.Errorf("slots gap %d", by[5].Layout.Gap)
	}
	m, ok := by[PseudoNID(10, 1)]
	if !ok || !m.Layout.Abs || !m.Layout.MidY || m.Layout.Inset != ",,,2" || m.Layout.Width != 6 || !m.Has("region-row-before") {
		t.Errorf("marker: %+v", m)
	}
	if f := by[11].Layout; f.Width != 18 || f.Height != 13 || f.Radius != 1 {
		t.Errorf("flag: %+v", f)
	}
	if tx := by[12].Layout; !tx.IsRow() || tx.Align != Baseline || tx.Gap != 10 || !tx.Grow {
		t.Errorf("text: %+v", tx)
	}
	if b := by[18].Layout; b.Width != 50 || b.Height != 8 {
		t.Errorf("bar: %+v", b)
	}
	if _, ok := by[51]; ok {
		t.Error("the door's icon shows")
	}
	if a, tx := by[PseudoNID(53, 1)], by[PseudoNID(53, 3)]; a.Plain() != "→ " || tx.Plain() != "All regions" || !tx.Layout.Upper {
		t.Errorf("door label: %+v", by[53])
	}

	_, by = plan(t, pickerDoc(t, "ledger", false), 2)
	g := by[5]
	if g.Layout.Gap != 0 || len(g.Children) != 4 {
		t.Fatalf("group: %+v", g)
	}
	if loc := g.Children[0]; loc.Plain() != "Location" || !loc.Layout.Upper || loc.Layout.Abs {
		t.Errorf("LOCATION: %+v", loc)
	}
	if load := g.Children[3]; load.Plain() != "Load" || !load.Layout.Abs || load.Layout.Inset != "0,0,," {
		t.Errorf("LOAD: %+v", load)
	}
	if h := by[PseudoNID(3, 1)]; h.Plain() != "# " {
		t.Errorf("heading: %+v", by[3])
	}
	if r := by[10].Layout; r.Gap != 12 || by[11].Layout.Width != 18 || by[34].Layout.Width != 32 {
		t.Errorf("row: %+v", r)
	}

	rtl := pickerDoc(t, "ledger", false)
	rtl.Root().Attrs["dir"] = "rtl"
	if _, by := plan(t, rtl, 2); by[PseudoNID(10, 1)].Layout.Inset != ",2,," {
		t.Errorf("rtl marker: %+v", by[PseudoNID(10, 1)].Layout)
	}
}

func TestChips(t *testing.T) {
	_, by := heroPlan(t, "chips", false)
	if s := by[5].Layout; !s.IsRow() || !s.Wrap || s.Gap != 6 {
		t.Errorf("slots: %+v", s)
	}
	if f := by[11].Layout; f.Width != 36 || f.Height != 25 || f.Bleed != [2]int{2, 5} || f.ClipCircle != 11.5 || !f.NoRing {
		t.Errorf("flag: %+v", f)
	}
	row := by[10]
	if last := row.Children[len(row.Children)-1]; last.NID != 17 || last.Layout.MarginStartAuto {
		t.Errorf("the load is not last: %+v", last)
	}
	if _, ok := by[15]; ok {
		t.Error("the id shows")
	}
	if b := by[17].Children; len(b) != 1 || b[0].Layout.Width != 7 {
		t.Errorf("dot: %+v", b)
	}
	if m := by[50].Layout; m.Grow || by[55].Layout.MarginStartAuto || plain(by[PseudoNID(55, 1)]) != "· " {
		t.Errorf("door: %+v %+v", m, by[55])
	}

	for _, open := range []bool{false, true} {
		d := pickerDoc(t, "chips", open)
		_, by = plan(t, d, 2)
		if g := by[5].Layout; !g.IsRow() || !g.Wrap || g.Justify != Center || g.Gap != 8 {
			t.Errorf("group: %+v", g)
		}
		if w := by[30]; w.Layout.FullLine != open || w.Has("is-open") != open || open && w.Layout.MaxWidth != 420 {
			t.Errorf("open=%v wrap: %+v", open, w)
		}
	}
	if n := by[40].Layout; !n.IsRow() || !n.Wrap || n.Justify != Center {
		t.Errorf("servers: %+v", n)
	}
}

// plain is an item's text, for one read out of a map.
func plain(it Item) string { return it.Plain() }

func TestSheet(t *testing.T) {
	_, by := heroPlan(t, "sheet", false)
	if s := by[5].Layout; s.Gap != 0 || !s.Clip {
		t.Errorf("slots: %+v", s)
	}
	if f := by[11].Layout; f.Width != 40 || f.Bleed != [2]int{2, 6} || f.ClipCircle != 13 {
		t.Errorf("flag: %+v", f)
	}
	if _, ok := by[18]; ok {
		t.Error("the bar shows")
	}
	pct := by[20]
	if pct.Kind != Box || !pct.Layout.IsRow() || pct.Layout.Align != Center || pct.Layout.Gap != 5 || len(pct.Children) != 2 || pct.Children[0].Layout.Width != 6 || pct.Children[0].Kind != Box {
		t.Errorf("figure: %+v", pct)
	}
	if a := by[PseudoNID(55, 2)]; plain(a) != " ›" {
		t.Errorf("count: %+v", by[55])
	}

	d := doc(t,
		dom.NodeJSON{NID: 1, Tag: "html", Attrs: map[string]string{"data-region-style": "sheet"}, Children: []int64{2}},
		dom.NodeJSON{NID: 2, Tag: "header", Classes: []string{"server-picker-overlay-header"}, Children: []int64{3, 5}},
		el(3, "h2", []string{"server-picker-overlay-title"}, 4),
		text(4, "Select region"),
		el(5, "button", []string{"server-picker-overlay-close"}, 6),
		text(6, "×"),
	)
	h, _ := plan(t, d, 2)
	if g := h.Children[0]; !g.Layout.Abs || !g.Layout.MidX || g.Layout.Inset != "8,,," || g.Layout.Width != 38 {
		t.Errorf("grabber: %+v", g)
	}
	if c := h.Children[2]; c.Layout.Width != 30 || c.Special != "close-x" {
		t.Errorf("close: %+v", c)
	}
}

func TestDrawer(t *testing.T) {
	it, by := heroPlan(t, "drawer", false)
	if _, ok := by[3]; ok || len(it.Children) != 2 {
		t.Error("the label shows")
	}
	if _, ok := by[30]; ok {
		t.Error("another region shows")
	}
	card := by[10]
	if l := card.Layout; l.Display != Grid || l.Tracks != "auto 1fr auto" || l.Gap != 14 || l.RowGap != 8 || l.Align != Center {
		t.Errorf("card: %+v", l)
	}
	if b := card.Children[0]; plain(b) != "Your location" || b.Layout.GridCol != "2" || b.Layout.GridRow != "1" || !b.Layout.Upper {
		t.Errorf("label: %+v", b)
	}
	if f := by[11].Layout; f.GridRow != "1 / 3" || f.Width != 74 || f.Height != 52 || f.Bleed != [2]int{0, 11} || f.Radius != 0 || f.ClipCircle != 26 {
		t.Errorf("flag: %+v", f)
	}
	if tx, ld := by[12].Layout, by[17].Layout; tx.GridCol != "2" || tx.GridRow != "2" || ld.GridCol != "3" || ld.GridRow != "1 / 3" || ld.IsRow() || ld.Gap != 4 {
		t.Errorf("text %+v load %+v", tx, ld)
	}
	if m := by[50].Layout; m.Justify != Center || by[55].Layout.MarginStartAuto || plain(by[PseudoNID(55, 2)]) != " →" {
		t.Errorf("door: %+v", m)
	}

	_, by = heroPlan(t, "drawer", true)
	if _, ok := by[30]; !ok {
		t.Error("multihop: the exit is hidden")
	}
	if _, ok := by[PseudoNID(10, 1)]; ok {
		t.Error("multihop: the label shows")
	}
	if r := by[22].Layout; !r.MarginStartAuto {
		t.Errorf("role: %+v", r)
	}
}

func TestPoster(t *testing.T) {
	_, by := heroPlan(t, "poster", false)
	row := by[10]
	if !row.Layout.Clip || row.Layout.MinHeight != 54 {
		t.Errorf("row: %+v", row.Layout)
	}
	if f := by[11].Layout; !f.Abs || !f.Behind || f.FracX != -0.15 || f.FracW != 1.3 || f.Aspect != 30.0/21 || !f.MidY || f.Radius != 0 {
		t.Errorf("flag: %+v", f)
	}
	if a := row.Children[len(row.Children)-1]; a.Tag != "::after" || !a.Layout.Abs || !a.Layout.Behind || a.Layout.Inset != "0,0,0,0" {
		t.Errorf("gradient: %+v", a)
	}
	if ld := by[17]; ld.Layout.IsRow() || ld.Layout.Align != End || ld.Layout.Gap != 3 || ld.Children[0].NID != 20 {
		t.Errorf("load: %+v", ld)
	}

	for _, open := range []bool{false, true} {
		_, by = plan(t, pickerDoc(t, "poster", open), 2)
		if g := by[5].Layout; g.Display != Grid || g.Tracks != "fill 240" || g.Gap != 10 {
			t.Errorf("group: %+v", g)
		}
		if w := by[30].Layout; (w.GridCol == "1 / -1") != open {
			t.Errorf("open=%v wrap: %+v", open, w)
		}
		if h, e := by[31].Layout, by[34].Layout; h.IsRow() || !e.Abs || e.Inset != ",12,," || !e.MidY || e.Width != 30 {
			t.Errorf("head %+v chevron %+v", h, e)
		}
	}
	if n := by[41].Layout; !n.Grow || n.MinWidth != 200 || !by[40].Layout.Wrap {
		t.Errorf("server: %+v", n)
	}
}
