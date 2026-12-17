package flow

import (
	"math"
	"strconv"
	"strings"
)

// Settings (styles.css "Full-screen settings", "Account header", "Account
// actions", "Settings", "Full-pane option picker", "Language picker" and
// the split tunnelling block): #settingsOverlay, a rail beside a scrolling
// pane, and the transport, provisioning and split tunnel sub-panes that
// take the pane's place. stylesheet/settings.css carries the rest.
func init() {
	Register(
		// position: fixed; inset: 0; display: flex; a row.
		Rule{Sel: ".settings-overlay", L: Layout{Display: Flex}},

		// ── Rail ──
		// A 228px column (border-box, flex: none), gap 10.
		Rule{Sel: ".settings-rail", L: Layout{Display: Flex, Column: true, Width: 228, Gap: 10}},
		Rule{Sel: ".settings-rail-head", L: Layout{Display: Flex, Align: Center, Justify: Between, Gap: 8}},
		// 28px, an X of two 14x2 bars.
		Rule{Sel: ".settings-overlay-close", L: Layout{Special: "close-x", Width: 28, Height: 28}},
		// flex: 1; min-height: 0; overflow-y: auto; gap 2.
		Rule{Sel: ".settings-nav", L: Layout{Display: Flex, Column: true, Gap: 2, Grow: true, Scroll: true}},
		Rule{Sel: ".settings-nav-item", L: Layout{Display: Flex, Align: Center, Gap: 9, TextAlign: Start}},
		Rule{Sel: ".set-icon", L: Layout{Width: 18, Height: 18}},
		Rule{Sel: ".set-icon svg", L: Layout{IconSize: 18}},
		// display: grid; min-width: 0: as wide as its text, shrunk to the row.
		Rule{Sel: ".settings-nav-copy", L: Layout{Display: Grid, FitWidth: true}},
		Rule{Sel: ".set-value", L: Layout{NoWrap: true, Ellipsis: true}},
		// The account actions at the foot (margin-top: auto: the nav grows).
		Rule{Sel: ".settings-actions", L: Layout{Display: Flex, Column: true}},
		Rule{Sel: ".settings-action", L: Layout{Display: Flex, Column: true, Gap: 1, TextAlign: Start}},
		Rule{Sel: ".settings-action-value:not(.revealed)", L: Layout{NoWrap: true, Ellipsis: true}},

		// ── Pane ──
		// flex: 1; overflow-y: auto. The sub-panes are .settings-pane too.
		Rule{Sel: ".settings-pane", L: Layout{Grow: true, Scroll: true}},
		Rule{Sel: ".settings-account-bar", L: Layout{Display: Flex, Column: true}},
		Rule{Sel: ".settings-account-bar .settings-account-sub", L: Layout{Row: true, Align: Center, Gap: 8}},
		Rule{Sel: ".settings-account-sub-copy", L: Layout{Display: Flex, Grow: true, Align: Baseline, Justify: Between, Gap: 10}},
		Rule{Sel: ".settings-account-sub-icon", L: Layout{Width: 13, Height: 13}},
		Rule{Sel: ".settings-account-sub-icon svg", L: Layout{IconSize: 13}},
		// The later .settings-field (display: grid; gap: 4px) over the
		// account header's (flex column, gap 2).
		Rule{Sel: ".settings-field", L: Layout{Display: Grid, Gap: 4}},
		// flex-wrap: wrap; the label and its buttons fit one line here.
		Rule{Sel: ".settings-field-head", L: Layout{Display: Flex, Align: Center, Justify: Between, Gap: 6}},
		Rule{Sel: ".settings-field-label", L: Layout{NoWrap: true}},
		Rule{Sel: ".settings-field-btns", L: Layout{Display: Flex, Gap: 4}},
		Rule{Sel: ".settings-icon-btn", L: Layout{Display: Flex, Align: Center}},
		Rule{Sel: ".settings-icon-btn svg", L: Layout{IconSize: 12}},

		// A button in a section's flow is inline-block: as wide as its text.
		Rule{Sel: ".settings-section > .btn-ghost", L: Layout{AlignSelf: Start}},
		// The row that opens a sub-pane: value, then a 15px chevron.
		Rule{Sel: ".settings-picker", L: Layout{Display: Flex, Align: Center, Gap: 10, TextAlign: Start}},
		Rule{Sel: ".settings-picker-value", L: Layout{Grow: true}},
		Rule{Sel: ".settings-picker-chevron", L: Layout{Width: 15, Height: 15}},
		Rule{Sel: ".settings-picker-chevron svg", L: Layout{IconSize: 15}},
		Rule{Sel: ".settings-toggles", L: Layout{Display: Grid}},
		// A switch row: copy (flex: 1), then the switch.
		Rule{Sel: ".toggle-label", L: Layout{Display: Flex, Align: Center, Gap: 12}},
		Rule{Sel: ".toggle-copy", L: Layout{Grow: true}},
		Rule{Sel: ".toggle-title", L: Layout{Display: Block}},
		Rule{Sel: ".toggle-hint", L: Layout{Display: Block}},
		// 38x21 with border-box, but its 10px 14px form padding and 1px
		// border make it 22 tall.
		Rule{Sel: ".toggle-switch", L: Layout{Width: 38, Height: 22}},
		// The language and DNS selects: the chevron sits over the select's
		// end, 12px in, centred, and lets presses through.
		Rule{Sel: ".select-chevron", L: Layout{Abs: true, Inset: ",12,,", MidY: true, NoPointer: true, Width: 15, Height: 15}},
		Rule{Sel: ".select-chevron svg", L: Layout{IconSize: 15}},
		// Appearance: the accent swatches (wrap: five fit one line) and the
		// region list styles, repeat(auto-fill, minmax(78px, 1fr)) in the
		// pane's 346px: four columns of 80.5.
		Rule{Sel: ".accent-swatches", L: Layout{Display: Flex, Gap: 10}},
		Rule{Sel: ".accent-swatch", L: Layout{Width: 30, Height: 30}},
		Rule{Sel: ".region-style-options", L: Layout{Display: Grid, Cols: 4, Gap: 8}},
		Rule{Sel: ".region-style-option", L: Layout{Display: Flex, Column: true, Align: Center, Gap: 6}},
		Rule{Sel: ".region-style-option svg", L: Layout{Width: 40, Height: 28}},
		Rule{Sel: ".region-style-name", L: Layout{TextAlign: Center}},

		// ── Sub-panes ──
		Rule{Sel: ".subpane-head", L: Layout{Display: Flex, Align: Center, Gap: 6}},
		// 26px, display: grid; place-items: center; a 17px arrow.
		Rule{Sel: ".subpane-back", L: Layout{Display: Flex, Align: Center, Justify: Center, Width: 26, Height: 26}},
		Rule{Sel: ".subpane-back svg", L: Layout{IconSize: 17}},
		Rule{Sel: ".option-list", L: Layout{Display: Flex, Column: true, Gap: 6}},
		Rule{Sel: ".option-row", L: Layout{Display: Flex, Align: Start, Gap: 10, TextAlign: Start}},
		Rule{Sel: ".option-row-toggle", L: Layout{Align: Center, Gap: 12}},
		Rule{Sel: ".option-copy", L: Layout{Grow: true}},
		Rule{Sel: ".option-title", L: Layout{Display: Block}},
		Rule{Sel: ".option-desc", L: Layout{Display: Block}},
		Rule{Sel: ".option-title-line", L: Layout{Display: Flex, Align: Center, Gap: 6}},
		Rule{Sel: ".option-check", L: Layout{Width: 17, Height: 17}},
		Rule{Sel: ".option-check svg", L: Layout{IconSize: 17}},
		Rule{Sel: ".hub-active", L: Layout{Display: Flex, Align: Center, Gap: 7}},
		// An empty 7px dot.
		Rule{Sel: ".hub-active-dot", L: Layout{Special: "box", Width: 7, Height: 7}},
		Rule{Sel: ".hub-badge", L: Layout{Upper: true}},
		// display: block beats [hidden]: with no result yet it is an empty
		// block, its 4px margin-top all that shows.
		Rule{Sel: ".hub-test-result", L: Layout{Display: Block, HiddenHeight: 4}},

		// ── Split tunnelling ──
		// flex-wrap: wrap; the button follows the text when it shows.
		Rule{Sel: ".split-state", L: Layout{Display: Flex, Align: Center, Gap: 10}},
		Rule{Sel: ".split-hints", L: Layout{Display: Grid, Gap: 4}},
		Rule{Sel: ".split-pane", L: Layout{Display: Flex, Column: true}},
		Rule{Sel: ".split-pane-note", L: Layout{Display: Flex, Align: Center, Gap: 10}},
		Rule{Sel: ".split-list", L: Layout{Display: Flex, Column: true, Gap: 6}},
		Rule{Sel: ".split-group-title", L: Layout{Upper: true}},
		Rule{Sel: ".split-empty", L: Layout{Display: Flex, Align: Center, Gap: 8}},
		Rule{Sel: ".split-app-row", L: Layout{Align: Center}},
		Rule{Sel: ".split-app-icon", L: Layout{Display: Flex, Align: Center, Justify: Center, Width: 24, Height: 24}},
		Rule{Sel: ".split-app-icon svg", L: Layout{IconSize: 20}},
		// The app's own icon, once the presenter has fetched it: 24px, contained.
		Rule{Sel: ".split-app-icon img", L: Layout{Width: 24, Height: 24}},
		Rule{Sel: ".split-app-name", L: Layout{NoWrap: true, Ellipsis: true}},
		Rule{Sel: ".split-app-path", L: Layout{Display: Block, NoWrap: true, Ellipsis: true, TextAlign: Start}},
		Rule{Sel: ".split-app-note", L: Layout{Display: Block}},
		Rule{Sel: ".split-browse", L: Layout{AlignSelf: Start}},
		// The live region is clipped to nothing.
		Rule{Sel: ".split-live", L: Layout{Hidden: true}},
	)
}

// SettingsTail is the room below the settings pane's sections beyond its
// stylesheet padding (24px): index.ts's sizeSettingsTail writes the
// pane's padding-bottom inline so the last section can scroll to the top.
func SettingsTail(paddingBottom string) int {
	px, ok := Px(paddingBottom)
	if !ok || px <= 24 {
		return 0
	}
	return int(math.Round(px)) - 24
}

// Px reads a CSS length in px ("330px", "12.5px").
func Px(s string) (float64, bool) {
	v, ok := strings.CutSuffix(strings.TrimSpace(s), "px")
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	return f, err == nil
}
