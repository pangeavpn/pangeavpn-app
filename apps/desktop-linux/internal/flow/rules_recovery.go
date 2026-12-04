package flow

// #daemonRecoveryScreen (styles.css "Daemon recovery"): a 230px visual
// column (the brand, the signal and its rings, the code) beside the copy
// and the restart button, over everything.
func init() {
	Register(
		// display: grid; grid-template-columns: 230px minmax(0, 1fr).
		Rule{Sel: ".daemon-recovery-screen", L: Layout{Display: Flex}},
		Rule{Sel: ".daemon-recovery-visual", L: Layout{Display: Flex, Column: true, Align: Center, Justify: Center, Gap: 24, Width: 230}},
		// position: absolute; inset-block-start 22; inset-inline-start 22.
		Rule{Sel: ".daemon-recovery-brand", L: Layout{Abs: true, Inset: "22,,,22", Special: "brand-mark", Width: 28, Height: 28}},
		Rule{Sel: ".daemon-recovery-signal", L: Layout{Display: Flex, Align: Center, Justify: Center, Width: 104, Height: 104}},
		Rule{Sel: ".daemon-recovery-signal svg", L: Layout{IconSize: 72}},
		Rule{Sel: ".daemon-recovery-code", L: Layout{NoWrap: true}},
		// align-self: center; max-height: 100vh; overflow-y: auto.
		Rule{Sel: ".daemon-recovery-content", L: Layout{Display: Block, Grow: true, AlignSelf: Center, Scroll: true, MaxHeight: 440}},
		Rule{Sel: ".daemon-recovery-kicker", L: Layout{Display: Block, Upper: true}},
		// max-width: 12ch of 32px Arial ("0" is 0.556em).
		Rule{Sel: ".daemon-recovery-content h1", L: Layout{MaxWidth: 214}},
		// max-width: 38ch of 14.4px DejaVu Sans ("0" is 0.636em).
		Rule{Sel: ".daemon-recovery-description", L: Layout{MaxWidth: 348}},
		// display: flex; align-items: flex-start; gap 9; 40ch of 11.84px.
		Rule{Sel: ".daemon-recovery-permission", L: Layout{Display: Flex, Align: Start, Gap: 9, MaxWidth: 301}},
		Rule{Sel: ".daemon-recovery-permission svg", L: Layout{IconSize: 17}},
		// display: inline-flex, centred, gap 10; min 164 x 44.
		Rule{Sel: ".daemon-recovery-button", L: Layout{Display: Flex, Align: Center, Justify: Center, Gap: 10, MinWidth: 164, MinHeight: 44, AlignSelf: Start}},
		Rule{Sel: ".daemon-recovery-button-label", L: Layout{NoWrap: true}},
		// Shown only while the button is disabled (a restart under way).
		Rule{Sel: ".daemon-recovery-button:not(:disabled) .daemon-recovery-spinner", L: Layout{Hidden: true}},
		Rule{Sel: ".daemon-recovery-spinner", L: Layout{Width: 16, Height: 16}},
		// min-height: 2.8em of 11.84px; 42ch.
		Rule{Sel: ".daemon-recovery-message", L: Layout{Keep: true, MaxWidth: 316}},
	)
}
