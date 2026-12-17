package flow

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// The subtrees below are cut from uidump 'state=CONNECTED&platform=linux'
// settingsOverlay (menuBtn, menuSettingsBtn, then transportPickerBtn).

func attrs(nid int64, tag string, classes []string, a map[string]string, children ...int64) dom.NodeJSON {
	return dom.NodeJSON{NID: nid, Tag: tag, Classes: classes, Attrs: a, Children: children}
}

func svgNode(nid int64, viewBox string) dom.NodeJSON {
	s := "<path d='M0 0'/>"
	return dom.NodeJSON{NID: nid, Tag: "svg", Attrs: map[string]string{"viewBox": viewBox}, SVG: &s}
}

func TestSettingsRailAndNavItem(t *testing.T) {
	d := doc(t,
		el(1, "div", []string{"settings-overlay", "visible"}, 2, 40),
		el(2, "aside", []string{"settings-rail"}, 3, 8, 30),
		el(3, "div", []string{"settings-rail-head"}, 4, 6),
		el(4, "h2", []string{"settings-rail-title"}, 5),
		text(5, "Settings"),
		el(6, "button", []string{"settings-overlay-close"}, 7),
		text(7, "×"),
		el(8, "nav", []string{"settings-nav"}, 9),
		attrs(9, "button", []string{"settings-nav-item", "is-active"}, map[string]string{"aria-current": "true", "data-settings-target": "secTransport"}, 10, 12),
		el(10, "span", []string{"set-icon"}, 11),
		svgNode(11, "0 0 24 24"),
		el(12, "span", []string{"settings-nav-copy"}, 13, 15),
		el(13, "span", []string{"set-title"}, 14),
		text(14, "Censorship Bypass"),
		el(15, "span", []string{"set-value"}, 16),
		text(16, "Automatic (recommended)"),
		el(30, "div", []string{"settings-actions"}, 31),
		el(31, "button", []string{"settings-action"}, 32),
		text(32, "Devices"),
		el(40, "div", []string{"settings-pane"}),
	)
	it, ok := Build(d.ByNID(1))
	if !ok || !it.Layout.IsRow() || len(it.Children) != 2 {
		t.Fatalf("overlay: %+v", it)
	}
	rail, pane := it.Children[0], it.Children[1]
	if rail.Layout.Width != 228 || rail.Layout.IsRow() || rail.Layout.Gap != 10 {
		t.Errorf("rail: %+v", rail.Layout)
	}
	if !pane.Layout.Grow || !pane.Layout.Scroll {
		t.Errorf("pane: %+v", pane.Layout)
	}
	head := rail.Children[0]
	if head.Layout.Justify != Between || head.Children[1].Special != "close-x" || head.Children[1].Layout.Width != 28 {
		t.Errorf("head: %+v", head)
	}
	nav := rail.Children[1]
	if !nav.Layout.Scroll || !nav.Layout.Grow || nav.Layout.Gap != 2 {
		t.Errorf("nav: %+v", nav.Layout)
	}
	item := nav.Children[0]
	if item.Kind != Button || !item.Layout.IsRow() || item.Layout.Gap != 9 || !item.Has("is-active") || !item.Has("aria-current") || !item.Has("data-settings-target-secTransport") {
		t.Fatalf("nav item: %+v", item)
	}
	if ic := item.Children[0]; ic.Kind != Box || ic.Layout.Width != 18 || ic.Children[0].Kind != Icon || ic.Children[0].Layout.IconSize != 18 {
		t.Errorf("icon: %+v", ic)
	}
	cp := item.Children[1]
	if cp.Kind != Box || !cp.Layout.FitWidth || len(cp.Children) != 2 {
		t.Fatalf("copy: %+v", cp)
	}
	if v := cp.Children[1]; v.Kind != Text || !v.Layout.NoWrap || !v.Layout.Ellipsis || v.Plain() != "Automatic (recommended)" {
		t.Errorf("value: %+v", v)
	}
	action := rail.Children[2].Children[0]
	if action.Kind != Button || action.Layout.IsRow() || action.Layout.TextAlign != Start || action.Children[0].Plain() != "Devices" {
		t.Errorf("action: %+v", action)
	}
}

func TestSettingsSectionRows(t *testing.T) {
	on := true
	d := doc(t,
		el(1, "section", []string{"settings-section"}, 2, 4, 6, 12, 30, 40),
		el(2, "h3", []string{"settings-section-title"}, 3),
		text(3, "Network"),
		el(4, "p", []string{"settings-description"}, 5),
		text(5, "Tunnel settings and fixes for restrictive Wi-Fi."),
		attrs(6, "button", []string{"settings-picker"}, map[string]string{"aria-expanded": "false"}, 7, 9),
		el(7, "span", []string{"settings-picker-value"}, 8),
		text(8, "Automatic (recommended)"),
		el(9, "span", []string{"settings-picker-chevron"}, 10),
		svgNode(10, "0 0 24 24"),
		el(12, "div", []string{"settings-toggles"}, 13),
		el(13, "label", []string{"toggle-label"}, 14, 19),
		el(14, "span", []string{"toggle-copy"}, 15, 17),
		el(15, "span", []string{"toggle-title"}, 16),
		text(16, "Allow LAN"),
		el(17, "span", []string{"toggle-hint"}, 18),
		text(18, "Lets local traffic skip the tunnel."),
		dom.NodeJSON{NID: 19, Tag: "input", Classes: []string{"toggle-switch"}, Attrs: map[string]string{"type": "checkbox"}, Checked: &on},
		el(30, "div", []string{"settings-field"}, 31, 33),
		attrs(31, "label", []string{"settings-field-label"}, map[string]string{"for": "dnsPresetSelect"}, 32),
		text(32, "DNS Provider"),
		el(33, "div", []string{"select-wrap"}, 34, 37),
		dom.NodeJSON{NID: 34, Tag: "select", ID: "dnsPresetSelect", Classes: []string{"language-select"}, Children: []int64{35}},
		attrs(35, "option", nil, map[string]string{"value": "automatic"}, 36),
		text(36, "Automatic (VPN default)"),
		el(37, "span", []string{"select-chevron"}, 38),
		svgNode(38, "0 0 24 24"),
		attrs(40, "button", []string{"btn-ghost"}, map[string]string{"type": "button"}, 41),
		text(41, "Check for Updates"),
	)
	it, ok := Build(d.ByNID(1))
	if !ok || it.Kind != Box || len(it.Children) != 6 {
		t.Fatalf("section: %+v", it)
	}
	if h := it.Children[0]; h.Kind != Text || h.Plain() != "Network" {
		t.Errorf("title: %+v", h)
	}
	pk := it.Children[2]
	if pk.Kind != Button || !pk.Layout.IsRow() || pk.Layout.Align != Center || !pk.Children[0].Layout.Grow || pk.Children[1].Layout.Width != 15 {
		t.Errorf("picker: %+v", pk)
	}
	row := it.Children[3].Children[0]
	if row.Kind != Box || !row.Layout.IsRow() || row.Layout.Gap != 12 || !row.Has("has-checked") {
		t.Fatalf("toggle row: %+v", row)
	}
	cp := row.Children[0]
	if cp.Kind != Box || !cp.Layout.Grow || len(cp.Children) != 2 || cp.Children[0].Plain() != "Allow LAN" || cp.Children[1].Kind != Text {
		t.Errorf("toggle copy: %+v", cp)
	}
	if sw := row.Children[1]; sw.Kind != Check || !sw.Checked || sw.Layout.Width != 38 || sw.Layout.Height != 22 {
		t.Errorf("switch: %+v", sw)
	}
	field := it.Children[4]
	if field.Layout.Display != Grid || field.Layout.Gap != 4 || field.Children[0].Kind != Text {
		t.Errorf("field: %+v", field.Layout)
	}
	wrap := field.Children[1]
	if !wrap.Children[1].Layout.Abs || !wrap.Children[1].Layout.MidY || !wrap.Children[1].Layout.NoPointer {
		t.Errorf("chevron: %+v", wrap.Children[1].Layout)
	}
	if sel := wrap.Children[0]; sel.Kind != Select || len(sel.Options) != 1 || sel.Options[0].Label != "Automatic (VPN default)" {
		t.Errorf("select: %+v", sel)
	}
	if b := it.Children[5]; b.Kind != Button || b.Layout.AlignSelf != Start {
		t.Errorf("ghost button: %+v", b.Layout)
	}
}

func TestSettingsTransportOptionRow(t *testing.T) {
	d := doc(t,
		attrs(1, "div", []string{"option-list"}, map[string]string{"role": "radiogroup"}, 2),
		attrs(2, "button", []string{"option-row"}, map[string]string{"aria-checked": "true", "data-value": "auto", "role": "radio"}, 3, 8),
		el(3, "span", []string{"option-copy"}, 4, 6),
		el(4, "span", []string{"option-title"}, 5),
		text(5, "Automatic (recommended)"),
		el(6, "span", []string{"option-desc"}, 7),
		text(7, "Picks the disguise that gets through."),
		el(8, "span", []string{"option-check"}, 9),
		svgNode(9, "0 0 24 24"),
	)
	it, _ := Build(d.ByNID(1))
	if it.Layout.IsRow() || it.Layout.Gap != 6 {
		t.Errorf("list: %+v", it.Layout)
	}
	row := it.Children[0]
	if row.Kind != Button || !row.Layout.IsRow() || row.Layout.Align != Start || !row.Has("aria-checked") || !row.Has("data-value-auto") {
		t.Fatalf("row: %+v", row)
	}
	if cp := row.Children[0]; !cp.Layout.Grow || len(cp.Children) != 2 || cp.Children[1].Plain() != "Picks the disguise that gets through." {
		t.Errorf("copy: %+v", cp)
	}
	if ck := row.Children[1]; ck.Layout.Width != 17 || ck.Children[0].Layout.IconSize != 17 {
		t.Errorf("check: %+v", ck)
	}
}

func TestSettingsAppearanceAndHub(t *testing.T) {
	d := doc(t,
		el(1, "div", nil, 2, 4, 8, 12),
		el(2, "div", []string{"accent-swatches"}, 3),
		attrs(3, "button", []string{"accent-swatch"}, map[string]string{"aria-pressed": "true", "data-accent": "terra"}),
		el(4, "div", []string{"region-style-options"}, 5),
		attrs(5, "button", []string{"region-style-option"}, map[string]string{"aria-checked": "true", "data-style": "tiles"}, 6, 7),
		svgNode(6, "0 0 40 28"),
		el(7, "span", []string{"region-style-name"}, 13),
		el(8, "div", []string{"hub-active"}, 9, 10),
		attrs(9, "span", []string{"hub-active-dot"}, map[string]string{"data-state": "live"}),
		el(10, "span", []string{"hub-active-text"}, 11),
		text(11, "In use: Direct IP"),
		el(12, "span", []string{"hub-badge"}, 14),
		text(13, "Tiles"),
		text(14, "In use"),
	)
	it, _ := Build(d.ByNID(1))
	sw := it.Children[0].Children[0]
	if sw.Kind != Button || sw.Layout.Width != 30 || !sw.Has("aria-pressed") || !sw.Has("data-accent-terra") {
		t.Errorf("swatch: %+v", sw)
	}
	grid := it.Children[1]
	if grid.Layout.Display != Grid || grid.Layout.Cols != 4 || grid.Layout.Gap != 8 {
		t.Errorf("styles grid: %+v", grid.Layout)
	}
	opt := grid.Children[0]
	if opt.Layout.IsRow() || opt.Layout.Align != Center || opt.Children[0].Layout.Width != 40 || opt.Children[0].Layout.Height != 28 {
		t.Errorf("style option: %+v", opt)
	}
	if name := opt.Children[1]; name.Layout.TextAlign != Center || name.Plain() != "Tiles" {
		t.Errorf("style name: %+v", name)
	}
	dot := it.Children[2].Children[0]
	if dot.Kind != Special || dot.Layout.Width != 7 || !dot.Has("data-state-live") {
		t.Errorf("dot: %+v", dot)
	}
	if b := it.Children[3]; !b.Layout.Upper {
		t.Errorf("badge: %+v", b.Layout)
	}
}

func TestSettingsTail(t *testing.T) {
	for in, want := range map[string]int{"": 0, "24px": 0, "12px": 0, "330px": 306, "100.4px": 76, " 50 px": 26, "2em": 0} {
		if got := SettingsTail(in); got != want {
			t.Errorf("SettingsTail(%q) = %d, want %d", in, got, want)
		}
	}
}

// .hub-test-result's display: block beats its [hidden]: with no result it
// is still an empty 4px block (its margin), not gone.
func TestHiddenTestResultKeepsItsMargin(t *testing.T) {
	result := el(4, "span", []string{"hub-test-result"})
	result.Hidden = true
	d := doc(t,
		el(1, "span", []string{"option-copy"}, 2, 4),
		el(2, "span", []string{"option-desc"}, 3),
		text(3, "Connects by IP."),
		result,
	)
	copy, _ := Build(d.ByNID(1))
	if len(copy.Children) != 2 {
		t.Fatalf("children %+v", copy.Children)
	}
	if r := copy.Children[1]; r.Kind != Box || r.Layout.Height != 4 || len(r.Children) != 0 {
		t.Errorf("hidden result %+v", r)
	}
	d.ByNID(4).Hidden = false
	copy, _ = Build(d.ByNID(1))
	if r := copy.Children[1]; r.Kind == Box && r.Layout.Height == 4 {
		t.Errorf("shown result drawn as the hidden box: %+v", r)
	}
}

// An excluded-apps row whose icon the presenter has fetched: the <img> in
// .split-app-icon is an image of its data URL, 24px, where the glyph was.
func TestSplitAppIconImage(t *testing.T) {
	src := "data:image/png;base64,iVBORw0KGgo="
	d := doc(t,
		el(1, "div", []string{"option-row", "option-row-toggle", "split-app-row"}, 2, 4),
		el(2, "span", []string{"split-app-icon"}, 3),
		attrs(3, "img", nil, map[string]string{"alt": "", "width": "24", "height": "24", "src": src}),
		el(4, "span", []string{"option-copy"}, 5),
		el(5, "span", []string{"option-desc", "split-app-path"}, 6),
		text(6, "/usr/bin/firefox"),
	)
	row, ok := Build(d.ByNID(1))
	if !ok || len(row.Children) != 2 {
		t.Fatalf("row: %+v", row)
	}
	cell := row.Children[0]
	if cell.Layout.Width != 24 || len(cell.Children) != 1 {
		t.Fatalf("icon cell: %+v", cell)
	}
	img := cell.Children[0]
	if img.Kind != Image || img.Src != src || img.Layout.Width != 24 || img.Layout.Height != 24 {
		t.Errorf("img: %+v", img)
	}

	// Outside the picker, the element's own size attributes size it.
	d = doc(t,
		el(1, "div", nil, 2),
		attrs(2, "img", nil, map[string]string{"width": "16", "height": "12", "src": src}),
	)
	box, _ := Build(d.ByNID(1))
	if img := box.Children[0]; img.Kind != Image || img.Layout.Width != 16 || img.Layout.Height != 12 {
		t.Errorf("sized by attributes: %+v", img)
	}
}
