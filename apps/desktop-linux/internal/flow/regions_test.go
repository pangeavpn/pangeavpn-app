package flow

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// heroDoc is index.html's #serverPanel as render.go fills it, under an
// <html> in the region style: a current row (nid 10) and another (30),
// or with multihop the entry slot (10, with its role) and the exit (30);
// then the actions (#serverPickerBtn 50, #multihopBtn 60, rotate 70).
func heroDoc(t *testing.T, style string, multihop bool) *uitree.Document {
	t.Helper()
	slots := []string{"region-slots"}
	first := dom.NodeJSON{NID: 10, Tag: "button", Classes: []string{"region-row"}, Attrs: map[string]string{"aria-current": "true", "data-key": "us-east"}, Children: []int64{11, 12, 17}}
	if multihop {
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

		dom.NodeJSON{NID: 30, Tag: "button", Classes: []string{"region-row"}, Attrs: map[string]string{"aria-current": "false", "data-key": "uk"}, Children: []int64{31, 32, 37}},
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
