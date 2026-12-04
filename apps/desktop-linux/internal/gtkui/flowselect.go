//go:build linux

package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/flow"
)

// openSelect drops a <select>'s options down under it, as Chromium's
// picker does; choosing one sends "change" with its value, as the
// renderer's select fired it. The list is read from the document when it
// opens, so it is never stale.
func (f *flowView) openSelect(w *flowWidget) {
	nid := w.nid
	n := f.s.sess.Document().ByNID(nid)
	if n == nil || n.Disabled {
		return
	}
	it, ok := flow.Build(n)
	if !ok || len(it.Options) == 0 {
		return
	}
	pop := gtk.NewPopover()
	pop.AddCSSClass("select-popover")
	pop.SetHasArrow(false)
	pop.SetPosition(gtk.PosBottom)
	list := box(true, 0)
	list.SetSizeRequest(w.btn.Width(), -1)
	for _, o := range it.Options {
		value := o.Value
		b := button(label(o.Label), "select-option")
		if value == it.Value {
			b.AddCSSClass("selected")
		}
		b.ConnectClicked(func() {
			pop.Popdown()
			if value != it.Value {
				f.s.sess.Change(f.s.sess.Document().ByNID(nid), value)
			}
		})
		list.Append(b)
	}
	sw := gtk.NewScrolledWindow()
	sw.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	sw.SetPropagateNaturalHeight(true)
	sw.SetPropagateNaturalWidth(true)
	sw.SetMaxContentHeight(260)
	sw.SetChild(list)
	pop.SetChild(sw)
	pop.SetParent(w.btn)
	pop.ConnectClosed(func() {
		// Unparent once GTK is done with the closing popover.
		coreglib.IdleAdd(func() { pop.Unparent() })
	})
	pop.Popup()
}
