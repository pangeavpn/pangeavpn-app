package flow

// #toastContainer (styles.css "Toast notifications"): a column of pills
// centred along the window's top edge. A pill is as wide as its line; one
// too long for a line (the inspection notice) wraps, its lines from the
// start edge: .toast has no text-align.
func init() {
	Register(
		Rule{Sel: ".toast-container", L: Layout{Display: Flex, Column: true, Align: Center, Gap: 6}},
		Rule{Sel: ".toast", L: Layout{TextAlign: Start}},
	)
}
