package flow

// The hero's region list (#serverPanel) in every style but tiles, which
// gtkui/mainview.go builds by hand: styles.css "Region list" (the classic
// style, unscoped) and the styles under :root[data-region-style] that
// restyle it and the picker (region*.go).
func init() {
	Register(
		Rule{Sel: ".hero-server", L: Layout{Display: Flex, Column: true}},
		Rule{Sel: ".hero-server-label", L: Layout{Upper: true, NoWrap: true}},
		Rule{Sel: ".region-slots", L: Layout{Display: Flex, Column: true, Gap: 7}},
		Rule{Sel: ".hero-server-actions", L: Layout{Display: Flex, Align: Center, Gap: 7}},

		// The door to the full list: flex: 1, the icon in a 25px cell, the
		// count pushed to the end.
		Rule{Sel: ".region-more", L: Layout{Display: Flex, Align: Center, Gap: 10, Grow: true}},
		Rule{Sel: ".region-more-icon", L: Layout{Display: Flex, Align: Center, Justify: Center, Width: 25}},
		Rule{Sel: ".region-more-icon svg", L: Layout{IconSize: 16}},
		Rule{Sel: ".region-more-label", L: Layout{NoWrap: true}},
		Rule{Sel: ".region-more-count", L: Layout{MarginStartAuto: true, NoWrap: true}},

		// .btn-icon: a 30px circle, its svg 17px; the multihop toggle as
		// wide as its icon and word.
		Rule{Sel: ".hero-server-actions .btn-icon", L: Layout{Display: Flex, Align: Center, Justify: Center, Width: 30, Height: 30}},
		Rule{Sel: ".hero-server-actions .btn-icon svg", L: Layout{IconSize: 17}},
		Rule{Sel: ".hero-server-actions .btn-icon.multihop-btn", L: Layout{Width: Zero, Justify: Start, Gap: 6}},
		Rule{Sel: ".hero-server-actions .btn-icon.multihop-btn svg", L: Layout{IconSize: 16}},
		Rule{Sel: ".multihop-btn span", L: Layout{NoWrap: true}},

		// Multihop: the Entry / Exit tag at the row's end, the load gone.
		Rule{Sel: ".region-role", L: Layout{MarginStartAuto: true, Upper: true, NoWrap: true}},
		Rule{Sel: ".region-slots.is-multihop .server-picker-overlay-item-load", L: Layout{Hidden: true}},
		Rule{Sel: ".region-row.is-entry .region-text", L: Layout{Grow: true}},
	)
}

// rs scopes a selector to a region style, as styles.css does.
func rs(style, sel string) string {
	return `:root[data-region-style="` + style + `"] ` + sel
}
