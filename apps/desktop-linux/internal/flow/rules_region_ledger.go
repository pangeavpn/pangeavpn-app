package flow

// styles.css "2 · LEDGER": a dense monospace table, hairline rules, no
// cards; the current row marked by a square at its start, the meter in
// ten cells, the picker's groups headed by LOCATION and LOAD columns.
func init() {
	l := func(sel string) string { return rs("ledger", sel) }
	Register(
		Rule{Sel: l(".region-slots"), L: Layout{Gap: Zero}},
		// The marker: a 6px square 2px from the left, centred down the row.
		Rule{Sel: l(".region-row::before"), L: Layout{Content: Str(""), Abs: true, Inset: ",,,2", MidY: true, Width: 6, Height: 6}},
		// left: 2px, which stays on the left right to left.
		Rule{Sel: `[dir="rtl"]` + l(".region-row::before"), L: Layout{Inset: ",2,,"}},
		Rule{Sel: l(".region-flag"), L: Layout{Width: 18, Height: 13, Radius: 1}},
		Rule{Sel: l(".region-text"), L: Layout{Row: true, Align: Baseline, Gap: 10, Grow: true}},
		Rule{Sel: l(".region-name"), L: Layout{Upper: true}},
		Rule{Sel: l(".load-bar"), L: Layout{Width: 50, Height: 8}},
		Rule{Sel: l(".region-more-icon"), L: Layout{Hidden: true}},
		Rule{Sel: l(".region-more-label"), L: Layout{Upper: true}},
		Rule{Sel: l(".region-more-label::before"), L: Layout{Content: Str("→ ")}},

		// The picker.
		Rule{Sel: l(".server-picker-overlay-title"), L: Layout{Upper: true}},
		Rule{Sel: l(".server-picker-overlay-title::before"), L: Layout{Content: Str("$ ")}},
		Rule{Sel: l(".server-picker-overlay-close"), L: Layout{Width: 28, Height: 28}},
		Rule{Sel: l(".region-group"), L: Layout{Gap: Zero}},
		// The column heads: LOCATION in the flow over the rows, LOAD over
		// the load column at the end.
		Rule{Sel: l(".region-group::before"), L: Layout{Content: Var("--region-column-location"), Upper: true, NoWrap: true}},
		Rule{Sel: l(".region-group::after"), L: Layout{Content: Var("--region-column-load"), Abs: true, Inset: "0,0,,", Upper: true, NoWrap: true}},
		Rule{Sel: l(".region-group-heading::before"), L: Layout{Content: Str("# ")}},
		Rule{Sel: l(".server-picker-overlay-list .region-row"), L: Layout{Gap: 12}},
		Rule{Sel: l(".server-picker-overlay-list .region-flag"), L: Layout{Width: 18, Height: 13}},
		Rule{Sel: l(".region-expand"), L: Layout{Width: 32}},
	)
}
