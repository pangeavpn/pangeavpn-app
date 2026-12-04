package flow

// #expiredScreen (styles.css "Covers the stage but not the header"): from
// the header's foot to the window's, a 340px column centred in it.
func init() {
	Register(
		// display: grid; place-items: safe center; overflow-y: auto.
		Rule{Sel: ".expired-screen", L: Layout{Display: Flex, Column: true, Align: Center, Justify: Center, Scroll: true}},
		// width: 100%; max-width: 340px.
		Rule{Sel: ".expired-content", L: Layout{Display: Flex, Column: true, Align: Center, Gap: 8, AlignSelf: Fill, MaxWidth: 340, TextAlign: Center}},
		Rule{Sel: ".expired-mark", L: Layout{Display: Flex, Align: Center, Justify: Center, Width: 40, Height: 40}},
		Rule{Sel: ".expired-mark svg", L: Layout{IconSize: 20}},
		Rule{Sel: ".expired-kicker", L: Layout{Upper: true, NoWrap: true}},
		Rule{Sel: ".expired-actions", L: Layout{Display: Flex, Column: true, Gap: 7, AlignSelf: Fill}},
		// Folded (no .is-shown), its -8px margin cancels the column gap:
		// as if it were not there.
		Rule{Sel: ".expired-message:not(.is-shown)", L: Layout{Hidden: true}},
	)
}
