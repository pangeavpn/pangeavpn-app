package flow

import "testing"

func TestLogsKeepLinesAndFoldClosed(t *testing.T) {
	panel := func(open bool) Item {
		classes := []string{"panel", "logs-panel", "collapsible"}
		if open {
			classes = append(classes, "is-open")
		}
		d := doc(t,
			el(1, "section", classes, 2, 4),
			el(2, "button", []string{"collapse-toggle"}, 3),
			text(3, "Logs"),
			el(4, "div", []string{"collapse-content"}, 5),
			el(5, "div", []string{"logs"}, 6),
			text(6, "[9:41] INFO a\n[9:42] WARN  b\n"),
		)
		it, _ := Build(d.ByNID(1))
		return it
	}
	if p := panel(false); len(p.Children) != 1 {
		t.Errorf("closed: %d children", len(p.Children))
	}
	p := panel(true)
	if len(p.Children) != 2 {
		t.Fatalf("open: %d children", len(p.Children))
	}
	logs := p.Children[1].Children[0]
	if logs.Kind != Text || logs.Plain() != "[9:41] INFO a\n[9:42] WARN  b" || !logs.Layout.Scroll {
		t.Errorf("logs %q %+v", logs.Plain(), logs.Layout)
	}
}
