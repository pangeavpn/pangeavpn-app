package flow

// styles.css "4 · SHEET": a grouped inset list, round flags, the load a
// coloured dot and its figure; the full list rises as a bottom sheet
// (gtkui/screen_sheet.go). The hairlines between rows are the stylesheet's
// (region-sheet.css), drawn on the rows.
func init() {
	s := func(sel string) string { return rs("sheet", sel) }
	Register(
		Rule{Sel: s(".region-slots"), L: Layout{Gap: Zero, Clip: true}},
		Rule{Sel: s(".region-row"), L: Layout{Gap: 12}},
		// The flag 40x28 cropped to a 26px circle, margin -2px -6px.
		Rule{Sel: s(".region-flag"), L: Layout{Width: 40, Height: 28, Bleed: [2]int{2, 6}, ClipCircle: 13, NoRing: true}},
		Rule{Sel: s(".load-bar"), L: Layout{Hidden: true}},
		// The figure after a 6px dot in the load's colour.
		Rule{Sel: s(".load-pct"), L: Layout{Display: Flex, Align: Center, Gap: 5}},
		Rule{Sel: s(".load-pct::before"), L: Layout{Content: Str(""), Width: 6, Height: 6}},
		Rule{Sel: s(".region-more-icon"), L: Layout{Hidden: true}},
		Rule{Sel: s(".region-more-count::after"), L: Layout{Content: Str(" ›")}},

		// The sheet: a grabber over the header, inset groups.
		Rule{Sel: s(".server-picker-overlay-header::before"), L: Layout{Content: Str(""), Abs: true, Inset: "8,,,", MidX: true, Width: 38, Height: 5}},
		Rule{Sel: s(".server-picker-overlay-close"), L: Layout{Width: 30, Height: 30}},
		Rule{Sel: s(".region-group"), L: Layout{Gap: Zero, Clip: true}},
		Rule{Sel: s(".server-picker-overlay-list .region-flag"), L: Layout{Width: 44, Height: 31, ClipCircle: 14.5}},
		Rule{Sel: s(".region-expand"), L: Layout{Width: 40}},
	)
}
