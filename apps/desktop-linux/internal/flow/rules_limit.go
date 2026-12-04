package flow

// #deviceLimitScreen (styles.css "Device limit / management screen"): a
// page over everything below the loading screen, its content a centred
// column at most 420px wide that scrolls when it outgrows the window.
func init() {
	Register(
		// display: flex; align-items: safe center; justify-content: center;
		// overflow-y: auto.
		Rule{Sel: ".device-limit-screen", L: Layout{Display: Flex, Justify: Center, Align: Center, Scroll: true}},
		// width: 100%; max-width: 420px.
		Rule{Sel: ".device-limit-content", L: Layout{Display: Flex, Column: true, Align: Center, Gap: 10, Grow: true, MaxWidth: 420, TextAlign: Center}},
		Rule{Sel: ".device-limit-content > .device-list", L: Layout{AlignSelf: Fill}},
		Rule{Sel: ".device-limit-actions", L: Layout{Display: Flex, Column: true, Align: Center, Gap: 8, AlignSelf: Fill}},
		Rule{Sel: ".login-message", L: Layout{Keep: true}},
	)
}
