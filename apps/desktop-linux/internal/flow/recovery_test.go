package flow

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

func TestRecoverySpinnerShowsWhileDisabled(t *testing.T) {
	button := func(disabled bool) Item {
		d := doc(t,
			dom.NodeJSON{NID: 1, Tag: "button", Classes: []string{"daemon-recovery-button"}, Children: []int64{2, 4}, Disabled: disabled},
			el(2, "span", []string{"daemon-recovery-button-label"}, 3),
			text(3, "Restart service"),
			el(4, "span", []string{"spinner", "daemon-recovery-spinner"}),
		)
		it, _ := Build(d.ByNID(1))
		return it
	}
	if b := button(false); len(b.Children) != 1 || b.Layout.MinWidth != 164 {
		t.Errorf("idle: %d children, %+v", len(b.Children), b.Layout)
	}
	b := button(true)
	if len(b.Children) != 2 {
		t.Fatalf("working: %d children", len(b.Children))
	}
	if s := b.Children[1]; s.Kind != Special || s.Special != "spinner" || s.Layout.Width != 16 {
		t.Errorf("spinner: %+v", s)
	}
}
