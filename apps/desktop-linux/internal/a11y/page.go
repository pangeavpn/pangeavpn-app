package a11y

import (
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// Page parses the presenter's page (ui.IndexHTML) as the shell holds a
// snapshot of it: the document before the presenter has run. A shell reads
// the roles of the page's own elements off it while it builds the widgets
// that draw them, which is before the first snapshot arrives and the only
// time a toolkit takes a role. Names and states are read off the live
// document, which the presenter translates and keeps current.
func Page(html string) (*uitree.Document, error) {
	src, err := dom.Parse(html)
	if err != nil {
		return nil, err
	}
	d := uitree.New()
	d.Apply(src.Snapshot(), true)
	return d, nil
}
