package flow

import (
	"reflect"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// withRules runs f with only rs registered.
func withRules(t *testing.T, rs []Rule, f func()) {
	t.Helper()
	saved, savedPseudo := rules, pseudoRules
	defer func() { rules, pseudoRules = saved, savedPseudo }()
	rules, pseudoRules = nil, nil
	Register(rs...)
	f()
}

func TestSelectorsOfTheRegionStyles(t *testing.T) {
	d := doc(t,
		dom.NodeJSON{NID: 1, Tag: "html", Attrs: map[string]string{"data-region-style": "drawer", "dir": "rtl"}, Children: []int64{2}},
		dom.NodeJSON{NID: 2, Tag: "div", Classes: []string{"region-slots"}, Children: []int64{3, 4, 5}},
		dom.NodeJSON{NID: 3, Tag: "button", Classes: []string{"region-row"}, Attrs: map[string]string{"aria-current": "true"}},
		dom.NodeJSON{NID: 4, Tag: "button", Classes: []string{"region-row"}, Attrs: map[string]string{"aria-current": "false"}},
		dom.NodeJSON{NID: 5, Tag: "div", Classes: []string{"region-wrap"}, Children: []int64{6, 7}},
		dom.NodeJSON{NID: 6, Tag: "span", Classes: []string{"region-more-count"}},
		dom.NodeJSON{NID: 7, Tag: "div", Classes: []string{"region-nodes"}, Attrs: map[string]string{"hidden": ""}, Hidden: true},
	)
	cases := []struct {
		sel  string
		nid  int64
		want bool
	}{
		{`:root[data-region-style="drawer"] .region-row`, 3, true},
		{`:root[data-region-style="ledger"] .region-row`, 3, false},
		{`[dir="rtl"]:root .region-slots`, 2, true},
		{`.region-row:not([aria-current="true"])`, 3, false},
		{`.region-row:not([aria-current="true"])`, 4, true},
		{`.region-row + .region-row`, 4, true},
		{`.region-row + .region-row`, 3, false},
		{`.region-slots > * + *`, 5, true},
		{`.region-wrap:has(.region-nodes:not([hidden]))`, 5, false},
		{`.region-wrap:has(.region-nodes[hidden])`, 5, true},
		{`.region-more-count:empty`, 6, true},
		{`.region-more-count:not(:empty)`, 6, false},
		{`:root .region-slots > .region-row`, 3, true},
		{`.region-wrap .region-row`, 3, false},
	}
	for _, c := range cases {
		s, err := parseSelector(c.sel)
		if err != nil {
			t.Fatalf("%s: %v", c.sel, err)
		}
		if got := s.match(d.ByNID(c.nid)); got != c.want {
			t.Errorf("%s on %d: %v, want %v", c.sel, c.nid, got, c.want)
		}
	}
	for sel, spec := range map[string]int{
		`:root[data-region-style="x"] .a`:       30,
		`.a:not([aria-current="true"]):not(.b)`: 30,
		`.a:has(.b:not([hidden]))`:              30,
		`* + *`:                                 0,
		`button.a`:                              11,
	} {
		if s, _ := parseSelector(sel); s.spec != spec {
			t.Errorf("%s: specificity %d, want %d", sel, s.spec, spec)
		}
	}
	if s, err := parseSelector(".a::before"); err != nil || s.pseudo != "before" {
		t.Errorf("::before: %+v %v", s, err)
	}
	for _, bad := range []string{".a::marker", ".a::before .b", ":hover", ".a:not(.b"} {
		if _, err := parseSelector(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func TestPseudoElementsAndOrder(t *testing.T) {
	rs := []Rule{
		{Sel: ".title::before", L: Layout{Content: Str("$ ")}},
		{Sel: ".row", L: Layout{Display: Flex, Align: Center, Gap: 8}},
		{Sel: ".row::before", L: Layout{Content: Str(""), Abs: true, Inset: ",,,2", MidY: true, Width: 6, Height: 6}},
		{Sel: ".row::after", L: Layout{Content: Var("--label"), Upper: true}},
		{Sel: ".multi .row::after", L: Layout{Content: NoContent}},
		{Sel: ".load", L: Layout{Order: 9}},
		{Sel: ".count:not(:empty)::before", L: Layout{Content: Str("· ")}},
		{Sel: ".head", L: Layout{Display: Flex, Reverse: true, Justify: End}},
	}
	withRules(t, rs, func() {
		d := doc(t,
			dom.NodeJSON{NID: 1, Tag: "html", Style: map[string]string{"--label": `"Your location"`}, Children: []int64{2, 4, 12, 13, 15}},
			el(2, "h2", []string{"title"}, 3),
			text(3, "Select region"),
			el(4, "button", []string{"row"}, 5, 6, 8),
			svgEl(5, "flag"),
			el(6, "span", []string{"load"}, 7),
			text(7, "20%"),
			el(8, "span", []string{"name"}, 9),
			text(9, "London"),
			el(12, "span", []string{"count"}),
			el(13, "span", []string{"count"}, 14),
			text(14, "1 more"),
			el(15, "div", []string{"head"}, 16, 17),
			el(16, "h2", nil, 18),
			el(17, "button", []string{"close"}, 19),
			text(18, "Title"),
			text(19, "x"),
		)
		title, _ := Build(d.ByNID(2))
		if title.Kind != Box || !title.Layout.IsRow() || title.Layout.Align != Baseline || len(title.Children) != 2 {
			t.Fatalf("title: %+v", title)
		}
		if b := title.Children[0]; b.Kind != Text || b.Plain() != "$ " || !b.Has("pseudo-before") || !b.Has("title-before") || b.NID >= 0 {
			t.Errorf("$: %+v", b)
		}
		if tx := title.Children[1]; tx.Kind != Text || tx.Plain() != "Select region" || tx.NID != PseudoNID(2, 3) {
			t.Errorf("text: %+v", tx)
		}

		row, _ := Build(d.ByNID(4))
		var tags []string
		for _, c := range row.Children {
			tags = append(tags, c.Tag)
		}
		// ::before first, ::after last, then .load (order: 9) moves to the end.
		if want := []string{"::before", "svg", "span", "::after", "span"}; !reflect.DeepEqual(tags, want) {
			t.Fatalf("row children %v, want %v", tags, want)
		}
		if b := row.Children[0]; b.Kind != Box || !b.Layout.Abs || b.Layout.Width != 6 || !b.Has("row-before") {
			t.Errorf("marker: %+v", b)
		}
		if a := row.Children[3]; a.Kind != Text || a.Plain() != "Your location" || !a.Layout.Upper {
			t.Errorf("label from var(): %+v", a)
		}
		if row.Children[4].Children != nil || row.Children[4].Plain() != "20%" {
			t.Errorf("load: %+v", row.Children[4])
		}

		if empty, ok := Build(d.ByNID(12)); ok {
			t.Errorf(":empty count drawn: %+v", empty)
		}
		if c, _ := Build(d.ByNID(13)); c.Kind != Box || c.Children[0].Plain() != "· " || c.Children[1].Plain() != "1 more" {
			t.Errorf("count: %+v", c)
		}

		head, _ := Build(d.ByNID(15))
		if head.Children[0].Tag != "button" || head.Layout.Justify != Start {
			t.Errorf("row-reverse, flex-end: %+v", head)
		}
	})
}

func TestExplicitZeroAndUnset(t *testing.T) {
	rs := []Rule{
		{Sel: ".slots", L: Layout{Display: Flex, Column: true, Gap: 7}},
		{Sel: ".ledger .slots", L: Layout{Gap: Zero}},
		{Sel: ".more", L: Layout{Grow: true}},
		{Sel: ".chips .more", L: Layout{NoGrow: true}},
		{Sel: ".load", L: Layout{MarginStartAuto: true}},
		{Sel: ".chips .load", L: Layout{NoMarginAuto: true}},
	}
	withRules(t, rs, func() {
		d := doc(t,
			el(1, "div", []string{"ledger"}, 2),
			el(2, "div", []string{"slots"}),
			el(3, "div", []string{"chips"}, 4, 5),
			el(4, "button", []string{"more"}),
			el(5, "div", []string{"load"}),
		)
		if l := LayoutOf(d.ByNID(2)); l.Gap != 0 {
			t.Errorf("gap: %d", l.Gap)
		}
		if l := LayoutOf(d.ByNID(4)); l.Grow {
			t.Error("flex: none kept flex: 1")
		}
		if l := LayoutOf(d.ByNID(5)); l.MarginStartAuto {
			t.Error("margin-left: 0 kept auto")
		}
	})
}

func TestGridArrange(t *testing.T) {
	fixed := func(w, h int) GridItem {
		return GridItem{Width: w, Height: func(int) int { return h }, FixedW: true, FixedH: true}
	}
	text := func(w, h int) GridItem { return GridItem{Width: w, Height: func(int) int { return h }} }

	// The drawer's hero card: auto 1fr auto, column-gap 14, row-gap 8,
	// align-items: center. The flag spans both rows, the label sits over
	// the name, the load spans both rows in the last column.
	g := GridPlan{Tracks: "auto 1fr auto", ColGap: 14, RowGap: 8, Align: Center}
	flag := fixed(52, 52)
	flag.Row = "1 / 3"
	label := text(80, 10)
	label.Col, label.Row = "2", "1"
	name := text(100, 34)
	name.Col, name.Row = "2", "2"
	load := text(42, 24)
	load.Col, load.Row = "3", "1 / 3"
	cells, h := g.Arrange(290, []GridItem{flag, label, name, load})
	want := []GridCell{
		{X: 0, Y: 0, W: 52, H: 52},
		{X: 66, Y: 0, W: 168, H: 10},
		{X: 66, Y: 18, W: 168, H: 34},
		{X: 248, Y: 14, W: 42, H: 24},
	}
	if h != 52 || !reflect.DeepEqual(cells, want) {
		t.Errorf("drawer card: h %d, %+v", h, cells)
	}
	if w := g.Width([]GridItem{flag, label, name, load}); w != 52+14+100+14+42 {
		t.Errorf("max-content width %d", w)
	}

	// Multihop: no label, no load; the role tag is auto-placed in the
	// first free cell (row 1, column 2), and the empty third column keeps
	// its gap.
	role := text(31, 10)
	cells, _ = g.Arrange(290, []GridItem{flag, name, role})
	if cells[2].X != 66 || cells[2].Y != 0 || cells[2].W != 290-66-14 {
		t.Errorf("role: %+v", cells[2])
	}

	// The poster's groups: repeat(auto-fill, minmax(240px, 1fr)), gap 10;
	// an expanded region spans every column and starts a row.
	p := GridPlan{Tracks: "fill 240", ColGap: 10, RowGap: 10}
	card := text(100, 76)
	open := text(100, 140)
	open.Col = "1 / -1"
	cells, h = p.Arrange(574, []GridItem{card, card, card, open, card})
	want = []GridCell{
		{X: 0, Y: 0, W: 282, H: 76},
		{X: 292, Y: 0, W: 282, H: 76},
		{X: 0, Y: 86, W: 282, H: 76},
		{X: 0, Y: 172, W: 574, H: 140},
		{X: 0, Y: 322, W: 282, H: 76},
	}
	if h != 398 || !reflect.DeepEqual(cells, want) {
		t.Errorf("poster: h %d, %+v", h, cells)
	}
	if cells, _ := p.Arrange(200, []GridItem{card, card}); cells[1].Y != 86 || cells[0].W != 200 {
		t.Errorf("one column when narrow: %+v", cells)
	}
}

func TestWrapLines(t *testing.T) {
	w := WrapPlan{Gap: 8, Justify: Center}
	slots := w.Lines(100, []WrapItem{{Width: 40}, {Width: 40}, {Width: 30}, {Width: 50, FullLine: true}, {Width: 20}})
	want := []WrapSlot{
		{X: 6, Line: 0, W: 40}, {X: 54, Line: 0, W: 40},
		{X: 35, Line: 1, W: 30},
		{X: 0, Line: 2, W: 100},
		{X: 40, Line: 3, W: 20},
	}
	if !reflect.DeepEqual(slots, want) {
		t.Errorf("centred lines: %+v", slots)
	}
	start := WrapPlan{Gap: 6}.Lines(-1, []WrapItem{{Width: 40}, {Width: 40}})
	if start[1].X != 46 || start[1].Line != 0 {
		t.Errorf("unbounded: %+v", start)
	}
}

// flex: 1 1 200px in a 574px wrapping row (a poster region's servers):
// two to a line, each growing to half of it.
func TestWrapGrow(t *testing.T) {
	g := WrapItem{Width: 200, Grow: true}
	slots := WrapPlan{Gap: 6}.Lines(574, []WrapItem{g, g, g, {Width: 50}})
	want := []WrapSlot{{X: 0, Line: 0, W: 284}, {X: 290, Line: 0, W: 284}, {X: 0, Line: 1, W: 518}, {X: 524, Line: 1, W: 50}}
	if !reflect.DeepEqual(slots, want) {
		t.Errorf("grown: %+v", slots)
	}
}
