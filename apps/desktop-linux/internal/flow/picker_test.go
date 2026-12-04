package flow

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

func svgEl(nid int64, classes ...string) dom.NodeJSON {
	m := "<rect width='30' height='21'/>"
	return dom.NodeJSON{NID: nid, Tag: "svg", Classes: classes, Attrs: map[string]string{"viewBox": "0 0 30 21"}, SVG: &m}
}

func TestPickerPlan(t *testing.T) {
	d := doc(t,
		el(1, "div", []string{"server-picker-overlay", "visible"}, 2, 6),
		dom.NodeJSON{NID: 2, Tag: "header", Classes: []string{"server-picker-overlay-header"}, Children: []int64{3, 5}},
		el(3, "h2", []string{"server-picker-overlay-title"}, 4),
		text(4, "Select region"),
		el(5, "button", []string{"server-picker-overlay-close"}, 50),
		el(6, "div", []string{"server-picker-overlay-list"}, 7, 9),
		el(7, "p", []string{"region-group-heading"}, 8),
		text(8, "All regions"),
		el(9, "div", []string{"region-group"}, 10, 30),
		dom.NodeJSON{NID: 10, Tag: "button", Classes: []string{"region-row"}, Attrs: map[string]string{"aria-current": "true", "data-key": "us-east"}, Children: []int64{11, 12, 17}},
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
		dom.NodeJSON{NID: 30, Tag: "div", Classes: []string{"region-wrap"}, Attrs: map[string]string{"data-current": "false"}, Children: []int64{31, 40}},
		el(31, "div", []string{"region-head"}, 32, 34),
		el(32, "button", []string{"region-row"}, 33),
		svgEl(33, "region-flag"),
		dom.NodeJSON{NID: 34, Tag: "button", Classes: []string{"region-expand"}, Attrs: map[string]string{"aria-expanded": "false"}, Children: []int64{35}},
		svgEl(35),
		dom.NodeJSON{NID: 40, Tag: "div", Classes: []string{"region-nodes"}, Attrs: map[string]string{"hidden": ""}, Hidden: true},
		text(50, "×"),
	)
	it, ok := Build(d.ByNID(1))
	if !ok || it.Layout.IsRow() || len(it.Children) != 2 {
		t.Fatalf("overlay: %+v", it)
	}
	h := it.Children[0]
	if !h.Layout.IsRow() || h.Layout.Justify != Between || h.Children[1].Special != "close-x" || h.Children[1].Layout.Width != 36 {
		t.Errorf("header: %+v", h)
	}
	list := it.Children[1]
	if !list.Layout.Scroll || !list.Layout.Scrollbar || !list.Layout.Grow {
		t.Errorf("list: %+v", list.Layout)
	}
	if hd := list.Children[0]; hd.Kind != Text || !hd.Layout.Upper {
		t.Errorf("heading: %+v", hd)
	}
	g := list.Children[1]
	if g.Layout.IsRow() || g.Layout.Gap != 8 || len(g.Children) != 2 {
		t.Fatalf("group: %+v", g)
	}
	row := g.Children[0]
	if row.Kind != Button || !row.Layout.IsRow() || row.Layout.Gap != 12 || len(row.Children) != 3 || !row.Has("aria-current") {
		t.Fatalf("row: %+v", row)
	}
	if f := row.Children[0]; f.Special != "flag" || f.Layout.Width != 30 || f.Layout.Height != 21 || f.SVG == "" {
		t.Errorf("flag: %+v", f)
	}
	if tx := row.Children[1]; tx.Kind != Box || tx.Layout.IsRow() || !tx.Children[0].Layout.Ellipsis {
		t.Errorf("text: %+v", tx)
	}
	load := row.Children[2]
	if !load.Layout.MarginStartAuto || !load.Layout.IsRow() || load.Layout.Gap != 6 || len(load.Children) != 2 {
		t.Fatalf("load: %+v", load)
	}
	if b := load.Children[0]; b.Special != "bar" || b.Fill != 0.2 || b.Layout.Width != 42 || b.Layout.Height != 5 {
		t.Errorf("bar: %+v", b)
	}
	if p := load.Children[1]; p.Kind != Text || p.Layout.MinWidth != 30 || p.Layout.TextAlign != End {
		t.Errorf("pct: %+v", p)
	}
	wrap := g.Children[1]
	if len(wrap.Children) != 1 {
		t.Fatalf("wrap: hidden nodes drawn: %+v", wrap)
	}
	head := wrap.Children[0]
	if !head.Layout.IsRow() || !head.Children[0].Layout.Grow || head.Children[1].Layout.Width != 42 {
		t.Errorf("head: %+v", head)
	}
	if ic := head.Children[1].Children[0]; ic.Kind != Icon || ic.Layout.IconSize != 15 {
		t.Errorf("chevron: %+v", ic)
	}
}

func TestMultihopPopPlan(t *testing.T) {
	on := true
	d := doc(t,
		el(1, "div", []string{"multihop-pop"}, 2, 4, 20),
		el(2, "span", []string{"multihop-entry-label"}, 3),
		text(3, "Entry"),
		el(4, "div", []string{"multihop-chips"}, 5, 10),
		dom.NodeJSON{NID: 5, Tag: "button", Classes: []string{"multihop-chip"}, Attrs: map[string]string{"aria-checked": "true", "role": "radio"}, Children: []int64{6, 8}},
		el(6, "span", []string{"multihop-chip-auto"}, 7),
		svgEl(7),
		el(8, "span", []string{"multihop-chip-name"}, 9),
		text(9, "Auto"),
		dom.NodeJSON{NID: 10, Tag: "button", Classes: []string{"multihop-chip"}, Attrs: map[string]string{"aria-checked": "false"}, Disabled: on, Children: []int64{11, 12}},
		svgEl(11, "multihop-chip-flag"),
		el(12, "span", []string{"multihop-chip-name"}, 13),
		text(13, "London"),
		el(20, "p", []string{"multihop-entry-hint"}),
	)
	it, ok := Build(d.ByNID(1))
	if !ok || !it.Layout.Scroll || len(it.Children) != 2 {
		t.Fatalf("pop: %+v (the empty hint has no box)", it)
	}
	if l := it.Children[0]; l.Kind != Text || !l.Layout.Upper {
		t.Errorf("label: %+v", l)
	}
	chips := it.Children[1]
	if !chips.Layout.Wrap || chips.Layout.Gap != 6 || len(chips.Children) != 2 {
		t.Fatalf("chips: %+v", chips)
	}
	auto := chips.Children[0]
	if auto.Kind != Button || !auto.Has("aria-checked") || auto.Children[0].Layout.Width != 20 || auto.Children[0].Children[0].Layout.IconSize != 14 {
		t.Errorf("auto chip: %+v", auto)
	}
	c := chips.Children[1]
	if !c.Disabled || c.Has("aria-checked") || c.Children[0].Special != "flag" || c.Children[0].Layout.Width != 20 {
		t.Errorf("chip: %+v", c)
	}
}
