package flow

// styles.css "3 · CHIPS": a cloud of pills, round flags, the load as a
// coloured dot; the picker a centred cloud under a big title.
func init() {
	c := func(sel string) string { return rs("chips", sel) }
	Register(
		Rule{Sel: c(".region-slots"), L: Layout{Row: true, Wrap: true, Gap: 6}},
		// The flag 36x25 cropped to a 23px circle, margin -2px -5px.
		Rule{Sel: c(".region-flag"), L: Layout{Width: 36, Height: 25, Bleed: [2]int{2, 5}, ClipCircle: 11.5, NoRing: true}},
		Rule{Sel: c(".region-sub"), L: Layout{Hidden: true}},
		Rule{Sel: c(".load-pct"), L: Layout{Hidden: true}},
		// The load is its 7px dot, last in the pill.
		Rule{Sel: c(".region-row .server-picker-overlay-item-load"), L: Layout{NoMarginAuto: true, Order: 9}},
		Rule{Sel: c(".load-bar"), L: Layout{Width: 7, Height: 7}},
		Rule{Sel: c(".region-more"), L: Layout{NoGrow: true}},
		Rule{Sel: c(".region-more-icon"), L: Layout{Hidden: true}},
		Rule{Sel: c(".region-more-count"), L: Layout{NoMarginAuto: true}},
		Rule{Sel: c(".region-more-count:not(:empty)::before"), L: Layout{Content: Str("· ")}},

		// The picker: the title centred, the close button in the corner.
		Rule{Sel: c(".server-picker-overlay-header"), L: Layout{Justify: Center}},
		Rule{Sel: c(".server-picker-overlay-close"), L: Layout{Abs: true, Inset: "22,22,,"}},
		// right: 22px, which stays on the right right to left.
		Rule{Sel: `[dir="rtl"]` + c(".server-picker-overlay-close"), L: Layout{Inset: "22,,,22"}},
		Rule{Sel: c(".server-picker-overlay-list"), L: Layout{TextAlign: Center}},
		Rule{Sel: c(".region-group-heading"), L: Layout{TextAlign: Center}},
		Rule{Sel: c(".region-group"), L: Layout{Row: true, Wrap: true, Justify: Center, Gap: 8}},
		// The rows keep text-align: left (base), under the centred list.
		Rule{Sel: c(".server-picker-overlay-list .region-row"), L: Layout{Gap: 10, TextAlign: Start}},
		Rule{Sel: c(".region-node"), L: Layout{TextAlign: Start}},
		Rule{Sel: c(".server-picker-overlay-list .region-flag"), L: Layout{Width: 42, Height: 29, ClipCircle: 14}},
		Rule{Sel: c(".region-expand"), L: Layout{Width: 32}},
		// Open, a region takes a line of its own, at most 420px, its
		// servers a centred cloud under it.
		Rule{Sel: c(".region-wrap:has(.region-nodes:not([hidden]))"), L: Layout{FullLine: true, MaxWidth: 420, Class: "is-open"}},
		Rule{Sel: c(".region-nodes"), L: Layout{Display: Flex, Row: true, Wrap: true, Justify: Center, Gap: 6}},
	)
}
