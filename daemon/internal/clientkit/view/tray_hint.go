package view

// Port of src/main/trayHint.ts.
//
// One-shot "we're still in the tray" hint. The window is a frameless popover
// with no taskbar entry, so a first-time user reads a hide as a quit.

// TrayHintConditions is what decides whether a hide shows the hint.
type TrayHintConditions struct {
	AlreadyShown  bool `json:"alreadyShown"`
	FromTrayClick bool `json:"fromTrayClick"`
	// Supported: the OS can show notifications.
	Supported bool `json:"supported"`
}

// ShouldShowTrayHint is true on the first hide of a fresh install, unless
// the user hid the window from the tray icon itself.
func ShouldShowTrayHint(conditions TrayHintConditions) bool {
	return conditions.Supported && !conditions.AlreadyShown && !conditions.FromTrayClick
}

// TrayHintBodyKey is the hint's i18n key: menu bar wording on macOS
// (platform "darwin", as Node names it) and tray wording elsewhere.
func TrayHintBodyKey(platform string) string {
	if platform == "darwin" {
		return "notify.menuBarBody"
	}
	return "notify.trayBody"
}
