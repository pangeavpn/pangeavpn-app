package flow

// The server picker (styles.css "Full-screen server picker overlay", the
// classic rows of "Region list" and "Region disclosure") and the multihop
// entry popover ("Multihop: toggle beside rotate, entry popover from the
// Entry tile"). The hero's own tiles are hand-built (gtkui/mainview.go) in
// the tiles style; the picker keeps the classic rows, as styles.css says.
func init() {
	Register(
		// position: fixed; inset: 0; a column: the header, then the list.
		Rule{Sel: ".server-picker-overlay", L: Layout{Display: Flex, Column: true}},
		Rule{Sel: ".server-picker-overlay-header", L: Layout{Display: Flex, Align: Center, Justify: Between, Gap: 12}},
		// 36px, the X of two bars (position: relative, in the flow).
		Rule{Sel: ".server-picker-overlay-close", L: Layout{Special: "close-x", Width: 36, Height: 36}},
		// flex: 1; overflow-y: auto, with a 16px ::-webkit-scrollbar.
		Rule{Sel: ".server-picker-overlay-list", L: Layout{Grow: true, Scroll: true, Scrollbar: true}},

		Rule{Sel: ".region-group", L: Layout{Display: Flex, Column: true, Gap: 8}},
		Rule{Sel: ".region-group-heading", L: Layout{Upper: true}},

		// A row: flag, the name over the id, the load pushed to the end.
		Rule{Sel: ".region-row", L: Layout{Display: Flex, Align: Center, Gap: 8}},
		Rule{Sel: ".server-picker-overlay-list .region-row", L: Layout{Gap: 12}},
		Rule{Sel: ".region-flag", L: Layout{Special: "flag", Width: 25, Height: 18, Radius: 2.5}},
		Rule{Sel: ".server-picker-overlay-list .region-flag", L: Layout{Width: 30, Height: 21}},
		Rule{Sel: ".region-text", L: Layout{Display: Flex, Column: true}},
		Rule{Sel: ".region-name", L: Layout{NoWrap: true, Ellipsis: true}},
		Rule{Sel: ".region-sub", L: Layout{NoWrap: true, Ellipsis: true}},

		// The load: a 42x5 bar and the figure, right-aligned in 30px.
		Rule{Sel: ".server-picker-overlay-item-load", L: Layout{Display: Flex, Align: Center, Gap: 6}},
		Rule{Sel: ".region-row .server-picker-overlay-item-load", L: Layout{MarginStartAuto: true}},
		Rule{Sel: ".region-node .server-picker-overlay-item-load", L: Layout{MarginStartAuto: true}},
		Rule{Sel: ".load-bar", L: Layout{Special: "bar", Width: 42, Height: 5}},
		Rule{Sel: ".load-pct", L: Layout{MinWidth: 30, TextAlign: End, NoWrap: true}},

		// A region with several servers: the row and a 42px chevron, then
		// the servers when expanded.
		Rule{Sel: ".region-head", L: Layout{Display: Flex}},
		Rule{Sel: ".region-head .region-row", L: Layout{Grow: true}},
		Rule{Sel: ".region-expand", L: Layout{Display: Flex, Align: Center, Justify: Center, Width: 42}},
		Rule{Sel: ".region-expand svg", L: Layout{IconSize: 15}},
		Rule{Sel: ".region-node", L: Layout{Display: Flex, Align: Center, Gap: 9}},
		// The badges are one word (Best, Pinned, Entry in every language),
		// which CSS never breaks. GTK would: a wrapping label given its
		// natural width, with letter-spacing, has Pango break before its
		// last letter ("BES" over "T"), as the expired kicker and the
		// device badge did.
		Rule{Sel: ".region-node-badge", L: Layout{Upper: true, NoWrap: true}},
		Rule{Sel: ".region-entry-badge", L: Layout{Upper: true, NoWrap: true}},

		// The entry popover: a block that scrolls past its max-height (the
		// shell sets it, as openEntryPop does), chips in wrapping rows.
		Rule{Sel: ".multihop-pop", L: Layout{Scroll: true}},
		Rule{Sel: ".multihop-entry-label", L: Layout{Display: Block, Upper: true}},
		Rule{Sel: ".multihop-chips", L: Layout{Display: Flex, Wrap: true, Gap: 6}},
		Rule{Sel: ".multihop-chip", L: Layout{Display: Flex, Align: Center, Gap: 7}},
		Rule{Sel: ".multihop-chip-flag", L: Layout{Special: "flag", Width: 20, Height: 14, Radius: 2}},
		Rule{Sel: ".multihop-chip-auto", L: Layout{Display: Flex, Align: Center, Justify: Center, Width: 20, Height: 14}},
		Rule{Sel: ".multihop-chip-auto svg", L: Layout{IconSize: 14}},
		Rule{Sel: ".multihop-entry-hint", L: Layout{HideEmpty: true}},
	)
}
