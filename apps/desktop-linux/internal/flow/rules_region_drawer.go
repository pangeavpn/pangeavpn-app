package flow

// styles.css "6 · DRAWER": the hero shows the current location (and the
// entry while multihop is on) as one big card; the full list slides in
// from the side (gtkui/screen_sheet.go).
func init() {
	d := func(sel string) string { return rs("drawer", sel) }
	Register(
		Rule{Sel: d(".hero-server-label"), L: Layout{Hidden: true}},
		Rule{Sel: d(`.region-slots .region-row:not([aria-current="true"]):not(.region-entry-slot)`), L: Layout{Hidden: true}},
		// The card: a grid of the flag down the first column, "YOUR
		// LOCATION" over the name and id in the second, the load down the
		// third.
		Rule{Sel: d(".region-slots .region-row"), L: Layout{Display: Grid, Tracks: "auto 1fr auto", Gap: 14, RowGap: 8}},
		Rule{Sel: d(".region-slots .region-row::before"), L: Layout{Content: Var("--region-current-label"), GridCol: "2", GridRow: "1", Upper: true, NoWrap: true}},
		Rule{Sel: d(".region-slots.is-multihop .region-row::before"), L: Layout{Content: NoContent}},
		// 74x52 cropped to a 52px circle, margin 0 -11px.
		Rule{Sel: d(".region-slots .region-flag"), L: Layout{GridRow: "1 / 3", Width: 74, Height: 52, Bleed: [2]int{0, 11}, Radius: Zero, ClipCircle: 26, NoRing: true}},
		Rule{Sel: d(".region-slots .region-text"), L: Layout{GridCol: "2", GridRow: "2"}},
		Rule{Sel: d(".region-slots .server-picker-overlay-item-load"), L: Layout{GridCol: "3", GridRow: "1 / 3", Column: true, Gap: 4}},
		Rule{Sel: d(".region-more"), L: Layout{Justify: Center}},
		Rule{Sel: d(".region-more-icon"), L: Layout{Hidden: true}},
		Rule{Sel: d(".region-more-count"), L: Layout{NoMarginAuto: true}},
		Rule{Sel: d(".region-more-count::after"), L: Layout{Content: Str(" →")}},

		// The drawer: the close button first, the title after it.
		Rule{Sel: d(".server-picker-overlay-header"), L: Layout{Reverse: true, Justify: End}},
		Rule{Sel: d(".server-picker-overlay-close"), L: Layout{Width: 30, Height: 30}},
		Rule{Sel: d(".region-group"), L: Layout{Gap: 1}},
		Rule{Sel: d(".server-picker-overlay-list .region-flag"), L: Layout{Width: 30, Height: 21, ClipCircle: 10, NoRing: true}},
		Rule{Sel: d(".server-picker-overlay-list .load-bar"), L: Layout{Hidden: true}},
		Rule{Sel: d(".server-picker-overlay-list .load-pct"), L: Layout{Display: Flex, Align: Center, Gap: 6}},
		Rule{Sel: d(".server-picker-overlay-list .load-pct::before"), L: Layout{Content: Str(""), Width: 6, Height: 6}},
		Rule{Sel: d(".region-expand"), L: Layout{Width: 34}},
	)
}
