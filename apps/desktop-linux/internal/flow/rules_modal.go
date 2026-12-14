package flow

// The modals (styles.css "Update modal"): #updateOverlay, #devicesModal
// and #diagnosticsModal share .update-overlay and .update-modal; the
// diagnostics card's own rules follow, as they do in styles.css.
func init() {
	Register(
		// position: fixed; inset: 0; display: flex; centred.
		Rule{Sel: ".update-overlay", L: Layout{Display: Flex, Align: Center, Justify: Center}},
		// width 340, max-height 100vh - 16, scrolls; a centred column, gap 14.
		Rule{Sel: ".update-modal", L: Layout{Display: Flex, Column: true, Gap: 14, Width: 340, MaxHeight: 424, Scroll: true, TextAlign: Center}},
		// position: absolute; top 8; right 8 (inside the card's 1px
		// border); 32px; an X of two bars.
		Rule{Sel: ".update-close", L: Layout{Abs: true, Inset: "9,9,,", Special: "close-x", Width: 32, Height: 32}},
		Rule{Sel: ".update-versions", L: Layout{Display: Flex, Align: Center, Justify: Center, Gap: 8}},
		// Current and Latest are one word in every language: kept whole, as
		// CSS keeps them, where a wrapping GTK label broke them ("CURREN" over
		// "T") as it did the picker badges.
		Rule{Sel: ".update-version-label", L: Layout{Upper: true, NoWrap: true}},
		Rule{Sel: ".update-message", L: Layout{Keep: true}},
		// .diagnostics-modal-card comes after .update-modal in styles.css:
		// 380px, text-align: start.
		Rule{Sel: ".diagnostics-modal-card", L: Layout{Width: 380, TextAlign: Start}},
		Rule{Sel: "#diagnosticsConfirm", L: Layout{Display: Flex, Column: true, Gap: 14}},
		Rule{Sel: "#diagnosticsResult", L: Layout{Display: Flex, Column: true, Gap: 14}},
		Rule{Sel: ".diagnostics-field", L: Layout{Display: Flex, Column: true, Gap: 6}},
		Rule{Sel: ".diagnostics-actions", L: Layout{Display: Flex, Justify: End, Gap: 8}},
		Rule{Sel: ".diagnostics-code", L: Layout{TextAlign: Center}},
	)
}
