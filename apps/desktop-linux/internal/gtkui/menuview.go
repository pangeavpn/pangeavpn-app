//go:build linux

package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
)

// menuView is the header's #menuDropdown: Settings, and Update Available
// when an update waits. index.ts opens and closes it (the "open" class);
// a press outside it and the menu button is the document click that
// closes it.
type menuView struct {
	s                   *Shell
	root                *gtk.Box
	settings, updateBtn *gtk.Button
	settingsLbl         *gtk.Label
	updateLbl           *gtk.Label
}

func newMenuView(s *Shell) *menuView {
	v := &menuView{s: s, root: named(box(true, 0, "menu-dropdown"), "MenuDropdown")}
	v.root.SetHAlign(gtk.AlignEnd)
	v.root.SetVAlign(gtk.AlignStart)
	// Under the menu button: the shell's 14px padding, the 46px header's
	// centred 30px button, then 6px; flush with the header's 18px padding.
	v.root.SetMarginTop(14 + 8 + 30 + 6)
	v.root.SetMarginEnd(14 + 18)
	v.root.SetVisible(false)
	v.settingsLbl = label("")
	v.settings = named(button(v.settingsLbl, "menu-item"), "MenuSettingsBtn")
	s.wireClick(v.settings, "menuSettingsBtn")
	v.root.Append(v.settings)
	v.updateLbl = label("")
	v.updateBtn = named(button(v.updateLbl, "menu-item", "menu-update-item"), "MenuUpdateBtn")
	s.wireClick(v.updateBtn, "menuUpdateBtn")
	v.root.Append(v.updateBtn)

	press := gtk.NewGestureClick()
	press.SetPropagationPhase(gtk.PhaseCapture)
	press.ConnectPressed(func(_ int, x, y float64) {
		if !v.root.Visible() || v.inside(v.root, x, y) || v.inside(s.main.menu, x, y) {
			return
		}
		if body := s.sess.Document().Body(); body != nil {
			s.sess.Click(body)
		}
	})
	s.root.AddController(press)
	s.acc.bindMenu(v)
	return v
}

// inside reports whether the root's point (x, y) is within w.
func (v *menuView) inside(w gtk.Widgetter, x, y float64) bool {
	r, ok := gtk.BaseWidget(w).ComputeBounds(v.s.root)
	if !ok {
		return false
	}
	fx, fy := float32(x), float32(y)
	return fx >= r.X() && fy >= r.Y() && fx < r.X()+r.Width() && fy < r.Y()+r.Height()
}

func (v *menuView) update(d *uitree.Document) {
	n := d.Get("menuDropdown")
	open := n != nil && n.Has("open") && views.MainOf(d).Shown
	v.root.SetVisible(open)
	if !open {
		return
	}
	settings := views.ButtonOf(d.Get("menuSettingsBtn"))
	setText(v.settingsLbl, settings.Label)
	applyButton(v.settings, settings)
	update := views.ButtonOf(d.Get("menuUpdateBtn"))
	setText(v.updateLbl, update.Label)
	applyButton(v.updateBtn, update)
}
