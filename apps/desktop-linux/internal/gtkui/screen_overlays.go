//go:build linux

package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// The full-window pages the presenter shows over the shell, at
// styles.css's z-index: each shows while its root is not hidden.
func init() {
	// #deviceLimitScreen: z-index 950, above the sign-in screen (900).
	registerScreen(screenSpec{ID: "deviceLimitScreen", Z: 950})
	// #daemonRecoveryScreen: z-index 5000, over the modals.
	registerScreen(screenSpec{ID: "daemonRecoveryScreen", Z: 5000})
	// #expiredScreen: z-index 50, inset var(--header-h) 0 0 0, so the
	// header and its menu stay usable above it.
	registerScreen(screenSpec{ID: "expiredScreen", Z: 50, Place: func(_ *Shell, slot *gtk.Box) {
		slot.SetMarginTop(headerHeight)
	}})
}

// headerHeight is styles.css's --header-h.
const headerHeight = 46
