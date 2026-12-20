package flow

// styles.css "5 · POSTER": each row backed by its own flag, blurred and
// darkened under the text; the picker a grid of posters.
func init() {
	p := func(sel string) string { return rs("poster", sel) }
	Register(
		Rule{Sel: p(".region-row"), L: Layout{MinHeight: 54, Clip: true}},
		// The flag under the content (z-index: -1 in an isolated row):
		// 130% of the row wide from -15%, 30:21, centred down it.
		Rule{Sel: p(".region-row .region-flag"), L: Layout{Abs: true, Behind: true, FracX: -0.15, FracW: 1.3, Aspect: 30.0 / 21, MidY: true, Radius: Zero, NoRing: true}},
		// Over it, under the content, the darkening gradient.
		Rule{Sel: p(".region-row::after"), L: Layout{Content: Str(""), Abs: true, Inset: "0,0,0,0", Behind: true}},
		// The figure over a 38x3 bar, at the end.
		Rule{Sel: p(".region-row .server-picker-overlay-item-load"), L: Layout{Column: true, Reverse: true, Align: End, Gap: 3}},
		Rule{Sel: p(".load-bar"), L: Layout{Width: 38, Height: 3}},

		// The picker: posters in columns at least 240px wide; an open
		// region spans them, its servers in a wrapping row of 200px tiles.
		Rule{Sel: p(".region-group"), L: Layout{Display: Grid, Tracks: "fill 240", Gap: 10}},
		Rule{Sel: p(".server-picker-overlay-list .region-row"), L: Layout{MinHeight: 76}},
		Rule{Sel: p(".region-wrap:has(.region-nodes:not([hidden]))"), L: Layout{GridCol: "1 / -1"}},
		Rule{Sel: p(".region-head"), L: Layout{Display: Block}},
		Rule{Sel: p(".region-head .region-row"), L: Layout{NoGrow: true}},
		// A 30px round chevron 12px from the right, centred down the row
		// (top: 38px when open is the middle of the 76px row).
		Rule{Sel: p(".region-expand"), L: Layout{Abs: true, Inset: ",12,,", MidY: true, Width: 30, Height: 30}},
		// right: 12px, which stays on the right right to left.
		Rule{Sel: `[dir="rtl"]` + p(".region-expand"), L: Layout{Inset: ",,,12"}},
		Rule{Sel: p(".region-nodes"), L: Layout{Display: Flex, Row: true, Wrap: true, Gap: 6}},
		Rule{Sel: p(".region-node"), L: Layout{MinWidth: 200, Grow: true}},
	)
}
