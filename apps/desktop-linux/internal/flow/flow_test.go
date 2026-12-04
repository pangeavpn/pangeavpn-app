package flow

import (
	"strings"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// doc builds a document from nodes given parent-first: each entry is the
// node and its parent's nid (0 for the root).
func doc(t *testing.T, nodes ...dom.NodeJSON) *uitree.Document {
	t.Helper()
	d := uitree.New()
	d.Apply(dom.Patch{Rev: 1, Root: nodes[0].NID, Nodes: nodes}, true)
	return d
}

func el(nid int64, tag string, classes []string, children ...int64) dom.NodeJSON {
	return dom.NodeJSON{NID: nid, Tag: tag, Classes: classes, Children: children}
}

func text(nid int64, s string) dom.NodeJSON { return dom.NodeJSON{NID: nid, Tag: "#text", Text: s} }

func TestPlansBoxesTextButtonsAndIcons(t *testing.T) {
	svg := "<path d='M0 0'/>"
	d := doc(t,
		el(1, "div", []string{"card"}, 2, 4, 7, 10),
		el(2, "h2", nil, 3),
		text(3, "  Update   ready "),
		el(4, "p", []string{"note"}, 5, 6),
		text(5, "Get it "),
		dom.NodeJSON{NID: 6, Tag: "strong", Children: []int64{11}},
		el(7, "button", []string{"btn-primary"}, 8),
		text(8, "Install"),
		dom.NodeJSON{NID: 10, Tag: "svg", Attrs: map[string]string{"viewBox": "0 0 24 24"}, SVG: &svg},
		text(11, "now"),
	)
	it, ok := Build(d.Get("") /* no id */)
	if ok {
		t.Fatal("nil node built")
	}
	it, ok = Build(d.ByNID(1))
	if !ok || it.Kind != Box || len(it.Children) != 4 {
		t.Fatalf("card: %+v", it)
	}
	if h := it.Children[0]; h.Kind != Text || h.Plain() != "Update ready" {
		t.Errorf("h2: %+v", h)
	}
	p := it.Children[1]
	if p.Kind != Text || len(p.Runs) != 2 || p.Runs[0].Text != "Get it " || !p.Runs[1].Strong || p.Runs[1].Text != "now" {
		t.Errorf("p: %+v", p.Runs)
	}
	if b := it.Children[2]; b.Kind != Button || b.Plain() != "Install" || !b.Has("btn-primary") {
		t.Errorf("button: %+v", b)
	}
	if ic := it.Children[3]; ic.Kind != Icon || ic.SVG == "" {
		t.Errorf("svg: %+v", ic)
	}
	if got := Markup(p.Runs, "700", false); got != `Get it <span weight="700">now</span>` {
		t.Errorf("markup %q", got)
	}
}

func TestRulesCascadeBySpecificityThenOrder(t *testing.T) {
	saved := rules
	defer func() { rules = saved }()
	rules = nil
	Register(
		Rule{Sel: ".row", L: Layout{Display: Flex, Gap: 8, Align: Center}},
		Rule{Sel: ".pane .row", L: Layout{Gap: 12}},
		Rule{Sel: ".row", L: Layout{Gap: 4}},
		Rule{Sel: "#only", L: Layout{Column: true}},
		Rule{Sel: ".gone", L: Layout{Hidden: true}},
		Rule{Sel: ".row:not(.wide)", L: Layout{MaxWidth: 200}},
	)
	d := doc(t,
		el(1, "div", []string{"pane"}, 2, 4),
		dom.NodeJSON{NID: 2, Tag: "div", ID: "only", Classes: []string{"row"}, Children: []int64{3}},
		el(3, "span", []string{"gone"}),
		el(4, "div", []string{"row", "wide"}),
	)
	l := LayoutOf(d.ByNID(2))
	// .pane .row (20) beats both .row (10) whatever the order; #only adds Column.
	if l.Display != Flex || l.Gap != 12 || l.Align != Center || !l.Column || l.IsRow() || l.MaxWidth != 200 {
		t.Errorf("layout %+v", l)
	}
	if l := LayoutOf(d.ByNID(4)); l.MaxWidth != 0 || !l.IsRow() {
		t.Errorf(":not(.wide) matched: %+v", l)
	}
	it, _ := Build(d.ByNID(2))
	if len(it.Children) != 0 {
		t.Errorf("hidden span built: %+v", it.Children)
	}
}

func TestStateClassesAndLinks(t *testing.T) {
	on := true
	d := doc(t,
		el(1, "p", nil, 2, 3),
		text(2, "See "),
		dom.NodeJSON{NID: 3, Tag: "a", Attrs: map[string]string{"href": "#"}, Children: []int64{4}},
		text(4, "help"),
		dom.NodeJSON{NID: 5, Tag: "button", Attrs: map[string]string{"aria-current": "true", "data-tone": "warn", "data-x": "has space"}},
		dom.NodeJSON{NID: 6, Tag: "input", Attrs: map[string]string{"type": "checkbox"}, Checked: &on},
	)
	it, _ := Build(d.ByNID(1))
	if it.Kind != Text || len(it.Runs) != 2 || it.Runs[1].Link != 3 {
		t.Fatalf("link run: %+v", it.Runs)
	}
	if got := Markup(it.Runs, "700", false); got != `See <a href="nid:3">help</a>` {
		t.Errorf("markup %q", got)
	}
	if nid, ok := LinkNID("nid:3"); !ok || nid != 3 {
		t.Error("LinkNID")
	}
	d2 := doc(t, el(9, "div", nil, 5, 6), dom.NodeJSON{NID: 5, Tag: "button", Attrs: map[string]string{"aria-current": "true", "data-tone": "warn", "data-x": "has space"}}, dom.NodeJSON{NID: 6, Tag: "input", Attrs: map[string]string{"type": "checkbox"}, Checked: &on})
	box, _ := Build(d2.ByNID(9))
	b := box.Children[0]
	if !b.Has("aria-current") || !b.Has("data-tone-warn") || b.Has("data-x-has space") {
		t.Errorf("classes %v", b.Classes)
	}
	if c := box.Children[1]; c.Kind != Check || !c.Checked || !c.Has("checked") {
		t.Errorf("check %+v", c)
	}
}

func TestDeviceItemPlan(t *testing.T) {
	d := doc(t,
		el(1, "div", []string{"update-modal", "devices-modal-card"}, 2),
		el(2, "div", []string{"device-list"}, 3),
		el(3, "div", []string{"device-item"}, 4, 12),
		el(4, "div", []string{"device-info"}, 5, 10),
		el(5, "span", []string{"device-name"}, 6, 8),
		el(6, "span", nil, 7),
		text(7, "Swift Fox"),
		el(8, "span", []string{"device-current-badge"}, 9),
		text(9, "This device"),
		el(10, "span", []string{"device-date"}, 11),
		text(11, "Added Sep 10, 2026"),
		el(12, "div", []string{"device-actions"}, 13),
		el(13, "button", []string{"device-rename-btn"}, 14),
		text(14, "Rename"),
	)
	card, _ := Build(d.ByNID(1))
	list := card.Children[0]
	if list.Layout.MaxHeight != 240 || !list.Layout.Scroll {
		t.Errorf("list in the modal: %+v", list.Layout)
	}
	item := list.Children[0]
	if !item.Layout.IsRow() || item.Layout.Justify != Between || item.Layout.TextAlign != Start {
		t.Errorf("item: %+v", item.Layout)
	}
	name := item.Children[0].Children[0]
	if name.Kind != Box || !name.Layout.IsRow() || !name.Layout.InlineLine || len(name.Children) != 2 {
		t.Fatalf("name: %+v", name)
	}
	if n := name.Children[0]; n.Kind != Text || !n.Layout.Ellipsis {
		t.Errorf("name text: %+v", n.Layout)
	}
	if b := name.Children[1]; b.Kind != Text || !b.Layout.Upper || b.Layout.Ellipsis {
		t.Errorf("badge: %+v", b.Layout)
	}
	if a := item.Children[1]; a.Kind != Box || a.Children[0].Kind != Button {
		t.Errorf("actions: %+v", a)
	}
}

func TestUpdateModalPlan(t *testing.T) {
	d := doc(t,
		el(1, "div", []string{"update-overlay", "visible"}, 2),
		el(2, "div", []string{"update-modal"}, 3, 5, 7, 18, 20),
		el(3, "button", []string{"update-close"}, 4),
		text(4, "×"),
		el(5, "h2", []string{"update-title"}, 6),
		text(6, "Update Available"),
		el(7, "p", []string{"update-versions"}, 8, 10, 12, 14, 16),
		el(8, "span", []string{"update-version-label"}, 9),
		text(9, "Current"),
		el(10, "span", []string{"update-version-value"}, 11),
		text(11, "1.0.0"),
		el(12, "span", []string{"update-arrow"}, 13),
		text(13, "→"),
		el(14, "span", []string{"update-version-label"}, 15),
		text(15, "Latest"),
		el(16, "span", []string{"update-version-value"}, 17),
		text(17, "1.1.0"),
		el(18, "button", []string{"login-button", "update-download-btn"}, 19),
		text(19, "Download Update"),
		el(20, "p", []string{"update-message"}),
	)
	it, ok := Build(d.ByNID(1))
	if !ok || it.Kind != Box || !it.Layout.IsRow() || it.Layout.Align != Center || it.Layout.Justify != Center {
		t.Fatalf("overlay: %+v", it.Layout)
	}
	m := it.Children[0]
	if m.Layout.Width != 340 || !m.Layout.Scroll || m.Layout.IsRow() || m.Layout.Gap != 14 || len(m.Children) != 5 {
		t.Fatalf("modal: %+v, %d children", m.Layout, len(m.Children))
	}
	if !strings.HasSuffix(m.Sig(), "|abs") {
		t.Errorf("modal sig %q: the close button is positioned", m.Sig())
	}
	if c := m.Children[0]; c.Kind != Special || c.Special != "close-x" || !c.Layout.Abs {
		t.Errorf("close: %+v", c)
	}
	v := m.Children[2]
	if v.Kind != Box || !v.Layout.IsRow() || len(v.Children) != 5 {
		t.Fatalf("versions: %+v", v)
	}
	if l := v.Children[0]; l.Kind != Text || !l.Layout.Upper || l.Layout.TextAlign != Center {
		t.Errorf("version label: %+v", l.Layout)
	}
	if b := m.Children[3]; b.Kind != Button || b.Plain() != "Download Update" {
		t.Errorf("download: %+v", b)
	}
	if msg := m.Children[4]; msg.Kind != Text || len(msg.Runs) != 0 {
		t.Errorf("message: %+v", msg)
	}
}
