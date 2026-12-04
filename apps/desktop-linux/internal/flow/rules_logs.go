package flow

// #logsSection (styles.css "Logs" and the collapsible panel): below the
// stage, reached by scrolling the shell; its content folds away until
// index.ts adds .is-open.
func init() {
	Register(
		// width: 100%; display: flex; space-between; gap 10; text-align: left.
		Rule{Sel: ".collapse-toggle", L: Layout{Display: Flex, Align: Center, Justify: Between, Gap: 10, TextAlign: Start}},
		Rule{Sel: ".collapse-arrow", L: Layout{NoWrap: true}},
		Rule{Sel: ".collapsible:not(.is-open) .collapse-content", L: Layout{Hidden: true}},
		Rule{Sel: ".logs-actions", L: Layout{Display: Flex, Align: Center, Gap: 6, Wrap: true}},
		// min-height 200, max-height 320, overflow-y: auto, pre-wrap.
		Rule{Sel: ".logs", L: Layout{Pre: true, Keep: true, Scroll: true, MinHeight: 200, MaxHeight: 320, TextAlign: Start}},
	)
}
