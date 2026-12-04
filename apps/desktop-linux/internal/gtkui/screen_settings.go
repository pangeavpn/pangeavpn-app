//go:build linux

package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/flow"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// Settings (z-index 1500): #settingsOverlay shows while index.ts keeps
// .visible on it. The rail and the pane scroll on their own; the
// presenter's nav jumps and scroll spy read the pane's layout back
// (flowscroll.go).
func init() {
	registerScreen(screenSpec{ID: "settingsOverlay", Z: 1500, Shown: shownWithClass("visible"), Update: updateSettings})
}

// updateSettings gives the pane the tail room sizeSettingsTail asked for
// (padding-bottom, written inline): a margin under the pane's box, inside
// its scroller, adds the same scroll room as the padding would.
func updateSettings(s *Shell, _ *gtk.Box, d *uitree.Document) {
	n := d.Get("settingsPane")
	if n == nil {
		return
	}
	w := s.flow.nodes[n.NID]
	if w == nil {
		return
	}
	if extra := flow.SettingsTail(n.CSS("padding-bottom")); w.main.MarginBottom() != extra {
		w.main.SetMarginBottom(extra)
	}
}
