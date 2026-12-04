//go:build linux

package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// The pages and layers the presenter shows over the shell, at
// styles.css's z-index: each shows while its root is not hidden.
func init() {
	// #deviceLimitScreen: z-index 950, above the sign-in screen (900).
	registerScreen(screenSpec{ID: "deviceLimitScreen", Z: 950})
	// #daemonRecoveryScreen: z-index 5000, over the modals.
	registerScreen(screenSpec{ID: "daemonRecoveryScreen", Z: 5000})
	// #logsSection: in the shell, below the stage.
	registerScreen(screenSpec{ID: "logsSection", Inline: true, Place: func(s *Shell, slot *gtk.Box) {
		s.main.root.Append(slot)
	}})
	// #toastContainer: z-index 9999 at the top, pointer-events: none so
	// the UI underneath stays clickable.
	registerScreen(screenSpec{ID: "toastContainer", Z: 9999, Place: func(_ *Shell, slot *gtk.Box) {
		slot.SetCanTarget(false)
		slot.SetVAlign(gtk.AlignStart)
	}})
	// #expiredScreen: z-index 50, inset var(--header-h) 0 0 0, so the
	// header and its menu stay usable above it.
	registerScreen(screenSpec{ID: "expiredScreen", Z: 50, Place: func(_ *Shell, slot *gtk.Box) {
		slot.SetMarginTop(headerHeight)
	}})
}

// headerHeight is styles.css's --header-h; shellPadding is .shell's
// padding.
const headerHeight, shellPadding = 46, 14
