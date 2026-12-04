//go:build linux

package gtkui

// The full-window pages the presenter shows over the shell, at
// styles.css's z-index: each shows while its root is not hidden.
func init() {
	// #deviceLimitScreen: z-index 950, above the sign-in screen (900).
	registerScreen(screenSpec{ID: "deviceLimitScreen", Z: 950})
}
