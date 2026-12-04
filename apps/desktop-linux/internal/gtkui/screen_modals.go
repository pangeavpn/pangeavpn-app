//go:build linux

package gtkui

// The modals (z-index 2000): .update-overlay shows with .visible, dims
// and blurs what lies beneath (backdrop-filter: blur(6px)), and a press on
// the dim around the card reaches index.ts as a click on the overlay,
// which closes it.
func init() {
	for _, id := range []string{"updateOverlay", "devicesModal", "diagnosticsModal"} {
		registerScreen(screenSpec{ID: id, Z: 2000, Shown: shownWithClass("visible"), Backdrop: true, Blur: 6})
	}
}
