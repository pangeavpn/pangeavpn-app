package flow

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

func TestHasCheckedMarksTheSwitchRow(t *testing.T) {
	on, off := true, false
	d := doc(t,
		el(1, "div", nil, 2, 4),
		el(2, "div", []string{"option-row"}, 3),
		dom.NodeJSON{NID: 3, Tag: "input", Attrs: map[string]string{"type": "checkbox"}, Checked: &on},
		el(4, "div", []string{"option-row"}, 5),
		dom.NodeJSON{NID: 5, Tag: "input", Attrs: map[string]string{"type": "checkbox"}, Checked: &off},
	)
	it, _ := Build(d.ByNID(1))
	if !it.Children[0].Has("has-checked") {
		t.Errorf("checked row: %v", it.Children[0].Classes)
	}
	if it.Children[1].Has("has-checked") {
		t.Errorf("unchecked row: %v", it.Children[1].Classes)
	}
}

func TestMergeKeepsPlacementFlags(t *testing.T) {
	var l Layout
	l.merge(Layout{Abs: true, Inset: ",12,,", MidY: true, NoPointer: true})
	l.merge(Layout{FitWidth: true, Align: Baseline})
	if !l.Abs || !l.MidY || !l.NoPointer || !l.FitWidth || l.Align != Baseline {
		t.Errorf("merged %+v", l)
	}
	if v, set := l.Insets(); !set[1] || v[1] != 12 || set[0] || set[2] || set[3] {
		t.Errorf("insets %v %v", v, set)
	}
}
