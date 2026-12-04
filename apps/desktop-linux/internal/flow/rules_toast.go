package flow

// #toastContainer (styles.css "Toast notifications"): a column of pills
// centred along the window's top edge.
func init() {
	Register(
		Rule{Sel: ".toast-container", L: Layout{Display: Flex, Column: true, Align: Center, Gap: 6}},
		Rule{Sel: ".toast", L: Layout{TextAlign: Center}},
	)
}
