//go:build linux

package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
)

func init() {
	// #serverPanel, the hero's region list, in every style but tiles: the
	// flow view draws it where the hand-built tiles sit (mainview.go hides
	// them), so the other styles' rules lay it out. Its slot has the class
	// flow-hero, which region-base.css scopes the classic look to.
	registerScreen(screenSpec{ID: "serverPanel", Inline: true, Shown: heroListShown, Place: func(s *Shell, slot *gtk.Box) {
		slot.AddCSSClass("flow-hero")
		slot.InsertAfter(s.main.hero, s.main.server)
	}})
}

// heroListShown: the panel shows, in a style the flow view draws.
func heroListShown(n *uitree.Node, d *uitree.Document) bool {
	return shownByDefault(n, d) && !tilesStyle(views.ThemeOf(d))
}

// tilesStyle is the region list the shell builds by hand: tiles, and
// what the presenter has not named yet.
func tilesStyle(t views.Theme) bool { return t.RegionStyle == "tiles" || t.RegionStyle == "" }

// regionStyles are the window's region-<style> classes, which the
// region-*.css rules are scoped to (GTK CSS has no attribute selectors).
var regionStyles = []string{"classic", "ledger", "chips", "sheet", "poster", "drawer"}

// regionStyleOf is the style the flow view draws: one of regionStyles,
// classic (the unscoped rules) for one it does not know, "" for tiles.
func regionStyleOf(t views.Theme) string {
	if tilesStyle(t) {
		return ""
	}
	for _, st := range regionStyles {
		if st == t.RegionStyle {
			return st
		}
	}
	return "classic"
}
