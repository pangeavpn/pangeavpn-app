package flow

// The device list (styles.css "Device limit / management screen" and
// "Devices modal"), shared by #deviceLimitScreen and #devicesModal.
func init() {
	Register(
		// .spinner: a 14px ring with a 2px border.
		Rule{Sel: ".spinner", L: Layout{Special: "spinner", Width: 14, Height: 14, Gap: 2}},

		Rule{Sel: ".device-list", L: Layout{Display: Flex, Column: true, Gap: 8, MaxHeight: 200, Scroll: true}},
		Rule{Sel: ".devices-modal-card .device-list", L: Layout{MaxHeight: 240}},
		Rule{Sel: ".device-list-loading", L: Layout{Display: Flex, Justify: Center}},
		// A row: the name and date, then the buttons; text-align: left.
		Rule{Sel: ".device-item", L: Layout{Display: Flex, Align: Center, Justify: Between, Gap: 12, TextAlign: Start}},
		Rule{Sel: ".device-info", L: Layout{Display: Flex, Column: true, Gap: 2, Grow: true}},
		// One nowrap line, overflow hidden, ellipsised: the name, then the
		// current device's badge (an inline-block pill). Where they do not
		// both fit, as in the devices modal, the line clips: the badge goes
		// and the name ellipsises.
		Rule{Sel: ".device-name", L: Layout{Display: Flex, Align: Center, InlineLine: true}},
		Rule{Sel: ".device-name > span:not(.device-current-badge)", L: Layout{Ellipsis: true}},
		Rule{Sel: ".device-current-badge", L: Layout{Upper: true, NoWrap: true}},
		Rule{Sel: ".device-actions", L: Layout{Display: Flex, Align: Center, Gap: 6}},
		// flex-shrink: 0: the buttons keep their one line, and the name
		// gives way (min-width: 0) rather than they wrap.
		Rule{Sel: ".device-rename-btn", L: Layout{NoWrap: true}},
		Rule{Sel: ".device-rename-save-btn", L: Layout{NoWrap: true}},
		Rule{Sel: ".device-remove-btn", L: Layout{NoWrap: true}},
		Rule{Sel: ".devices-modal-message", L: Layout{Keep: true}},
	)
}
