//go:build linux

package gtkui

import (
	"log"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/a11y"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui"
)

// What a screen reader is told about a widget is what the presenter's
// element says (package a11y reads it): its role, name, description and
// states. This file only carries that to GTK. Nothing here changes what is
// drawn, focused or clicked.

// gtkRoles are ARIA's roles as GTK names them.
var gtkRoles = map[a11y.Role]gtk.AccessibleRole{
	a11y.RolePresentation: gtk.AccessibleRolePresentation,
	a11y.RoleToggleButton: gtk.AccessibleRoleToggleButton,
	a11y.RoleAlert:        gtk.AccessibleRoleAlert,
	a11y.RoleAlertDialog:  gtk.AccessibleRoleAlertDialog,
	a11y.RoleButton:       gtk.AccessibleRoleButton,
	a11y.RoleCheckbox:     gtk.AccessibleRoleCheckbox,
	a11y.RoleComboBox:     gtk.AccessibleRoleComboBox,
	a11y.RoleDialog:       gtk.AccessibleRoleDialog,
	a11y.RoleGroup:        gtk.AccessibleRoleGroup,
	a11y.RoleHeading:      gtk.AccessibleRoleHeading,
	a11y.RoleImg:          gtk.AccessibleRoleImg,
	a11y.RoleLink:         gtk.AccessibleRoleLink,
	a11y.RoleNavigation:   gtk.AccessibleRoleNavigation,
	a11y.RoleRadio:        gtk.AccessibleRoleRadio,
	a11y.RoleRadioGroup:   gtk.AccessibleRoleRadioGroup,
	a11y.RoleRegion:       gtk.AccessibleRoleRegion,
	a11y.RoleStatus:       gtk.AccessibleRoleStatus,
	"article":             gtk.AccessibleRoleArticle,
	"form":                gtk.AccessibleRoleForm,
	"list":                gtk.AccessibleRoleList,
	"listbox":             gtk.AccessibleRoleListBox,
	"listitem":            gtk.AccessibleRoleListItem,
	"log":                 gtk.AccessibleRoleLog,
	"main":                gtk.AccessibleRoleMain,
	"menu":                gtk.AccessibleRoleMenu,
	"menuitem":            gtk.AccessibleRoleMenuItem,
	"menuitemcheckbox":    gtk.AccessibleRoleMenuItemCheckbox,
	"menuitemradio":       gtk.AccessibleRoleMenuItemRadio,
	"note":                gtk.AccessibleRoleNote,
	"option":              gtk.AccessibleRoleOption,
	"search":              gtk.AccessibleRoleSearch,
	"searchbox":           gtk.AccessibleRoleSearchBox,
	"separator":           gtk.AccessibleRoleSeparator,
	"switch":              gtk.AccessibleRoleSwitch,
	"tab":                 gtk.AccessibleRoleTab,
	"tablist":             gtk.AccessibleRoleTabList,
	"tabpanel":            gtk.AccessibleRoleTabPanel,
	"textbox":             gtk.AccessibleRoleTextBox,
	"timer":               gtk.AccessibleRoleTimer,
	"toolbar":             gtk.AccessibleRoleToolbar,
	"tooltip":             gtk.AccessibleRoleTooltip,
}

// labelRoles are the roles a GtkLabel takes. Its text is its accessible
// name (GtkLabel keeps the label property itself), so it stays a piece of
// text: a heading, a status line, an alert, or nothing at all.
var labelRoles = map[a11y.Role]bool{
	a11y.RolePresentation: true, a11y.RoleHeading: true, a11y.RoleStatus: true,
	a11y.RoleAlert: true, "log": true, "note": true, "timer": true,
}

// accState is what one widget was last told, so a patch that changes
// nothing accessible makes no GTK call.
type accState struct {
	done bool
	p    a11y.Props
	// tip is the widget's tooltip when the description was last written:
	// GTK rewrites the description property from the tooltip (the
	// element's title) whenever that changes.
	tip string
}

// setAccessibleRole gives a widget its element's role. GTK takes a role
// only until the widget's accessible context is realized (the first time
// assistive technology reaches it), so this is for a widget just built, or
// one in a window not shown yet.
func setAccessibleRole(w *gtk.Widget, role a11y.Role, isLabel bool) {
	r, ok := gtkRoles[role]
	if !ok || (isLabel && !labelRoles[role]) {
		return
	}
	// The GtkAccessible:accessible-role property, an enum: GObject
	// converts the int.
	coreglib.InternObject(w).SetObjectProperty("accessible-role", int32(r))
}

// The GValue types below are the ones GTK reads each attribute with
// (gtkaccessiblevalue.c): a string, a gboolean, or a gint for tristates,
// tokens, levels and the booleans that can be undefined.

func accProperty(w *gtk.Widget, prop gtk.AccessibleProperty, v any) {
	w.UpdateProperty([]gtk.AccessibleProperty{prop}, []coreglib.Value{*coreglib.NewValue(v)})
}

func accState1(w *gtk.Widget, state gtk.AccessibleState, v any) {
	w.UpdateState([]gtk.AccessibleState{state}, []coreglib.Value{*coreglib.NewValue(v)})
}

func accTri(w *gtk.Widget, state gtk.AccessibleState, now, was a11y.Tri) {
	if now == was {
		return
	}
	switch now {
	case a11y.True:
		accState1(w, state, int32(gtk.AccessibleTristateTrue))
	case a11y.False:
		accState1(w, state, int32(gtk.AccessibleTristateFalse))
	case a11y.Mixed:
		accState1(w, state, int32(gtk.AccessibleTristateMixed))
	default:
		w.ResetState(state)
	}
}

func accFlag(w *gtk.Widget, prop gtk.AccessibleProperty, now, was bool) {
	switch {
	case now == was:
	case now:
		accProperty(w, prop, true)
	default:
		w.ResetProperty(prop)
	}
}

// applyAccessible sets p on w, st being what w was told before. isLabel
// is a GtkLabel, whose name is its text.
func applyAccessible(w *gtk.Widget, st *accState, p a11y.Props, isLabel bool) {
	tip := ""
	if p.Description != "" {
		tip = w.TooltipText()
	}
	if st.done && st.p == p && st.tip == tip {
		return
	}
	was := st.p
	wasTip := st.tip
	st.done, st.p, st.tip = true, p, tip
	if p.Role == a11y.RolePresentation {
		// Not presented: nothing to say about it.
		return
	}

	if !isLabel && p.Label != was.Label {
		if p.Label != "" {
			accProperty(w, gtk.AccessiblePropertyLabel, p.Label)
		} else {
			w.ResetProperty(gtk.AccessiblePropertyLabel)
		}
	}
	switch {
	case p.Description != "":
		if p.Description != was.Description || tip != wasTip {
			accProperty(w, gtk.AccessiblePropertyDescription, p.Description)
		}
	case was.Description != "":
		// Back to what GTK keeps there: the tooltip, or nothing.
		if t := w.TooltipText(); t != "" {
			accProperty(w, gtk.AccessiblePropertyDescription, t)
		} else {
			w.ResetProperty(gtk.AccessiblePropertyDescription)
		}
	}
	if p.Level != was.Level && p.Level > 0 {
		accProperty(w, gtk.AccessiblePropertyLevel, int32(p.Level))
	}
	accFlag(w, gtk.AccessiblePropertyHasPopup, p.HasPopup, was.HasPopup)
	accFlag(w, gtk.AccessiblePropertyModal, p.Modal, was.Modal)

	accTri(w, gtk.AccessibleStatePressed, p.Pressed, was.Pressed)
	accTri(w, gtk.AccessibleStateChecked, p.Checked, was.Checked)
	// Expanded and selected are booleans that can be undefined: the same
	// 0 and 1, with reset for neither.
	accTri(w, gtk.AccessibleStateExpanded, p.Expanded, was.Expanded)
	accTri(w, gtk.AccessibleStateSelected, p.Selected, was.Selected)
	if p.Busy != was.Busy {
		accState1(w, gtk.AccessibleStateBusy, p.Busy)
	}
	if p.Invalid != was.Invalid {
		if p.Invalid {
			accState1(w, gtk.AccessibleStateInvalid, int32(gtk.AccessibleInvalidTrue))
		} else {
			w.ResetState(gtk.AccessibleStateInvalid)
		}
	}
}

// accReader reads elements' accessible properties off the document;
// liveRegions follows its live regions.
type (
	accReader   = a11y.Reader
	liveRegions = a11y.Live
)

// flowAcc is a flow widget's accessible side: the role it was built with
// and what it was last told.
type flowAcc struct {
	role a11y.Role
	st   accState
}

// accessible is what the element nid says. An anonymous text run (a
// negative nid) is no element and says nothing.
func (f *flowView) accessible(nid int64) a11y.Props {
	d := f.s.sess.Document()
	return f.acc.Of(d, d.ByNID(nid))
}

// isLabel reports a widget that is a GtkLabel itself (flow.Text).
func (w *flowWidget) isLabel() bool { return w.lbl != nil && w.btn == nil }

// setRole gives a widget just built its element's role, before it is
// packed anywhere.
func (w *flowWidget) setRole(role a11y.Role) {
	w.acc.role = role
	setAccessibleRole(w.main, role, w.isLabel())
}

// accessible tells the widget what its element says now.
func (w *flowWidget) accessible(p a11y.Props) {
	applyAccessible(w.main, &w.acc.st, p, w.isLabel())
}

// accBinding is a hand-built widget and the element it draws.
type accBinding struct {
	w       *gtk.Widget
	sel     string
	isLabel bool
	st      accState
}

// accBinder keeps the hand-built views' widgets (the main and sign-in
// screens, the menu) told what their elements say, as the flow view does
// for the widgets it builds. The zero value is ready to use.
type accBinder struct {
	reader a11y.Reader
	binds  []*accBinding
	layers []*accLayer

	// page is index.html as parsed, for the roles of its own elements: the
	// views are built before the presenter's first snapshot, and the window
	// may be on screen before it too (the host shows it), by when a widget
	// no longer takes a role.
	page     *uitree.Document
	pageRead bool
}

func (b *accBinder) staticPage() *uitree.Document {
	if !b.pageRead {
		b.pageRead = true
		d, err := a11y.Page(ui.IndexHTML)
		if err != nil {
			log.Printf("a11y: index.html: %v", err)
		}
		b.page = d
	}
	return b.page
}

// bind ties w to the element sel names (a11y.Find): w takes the element's
// role now, and from then on apply keeps its accessible name, description
// and states the element's. Call it while the view is being built, before
// its window is shown.
func (b *accBinder) bind(w gtk.Widgetter, sel string) {
	if w == nil {
		return
	}
	_, isLabel := w.(*gtk.Label)
	x := &accBinding{w: gtk.BaseWidget(w), sel: sel, isLabel: isLabel}
	if d := b.staticPage(); d != nil {
		var r a11y.Reader
		setAccessibleRole(x.w, r.Of(d, a11y.Find(d, sel)).Role, isLabel)
	}
	b.binds = append(b.binds, x)
}

// accLayer is one of the window's layers and the element it draws.
type accLayer struct {
	w    *gtk.Widget
	sel  string
	away bool
}

// layer ties a layer of the window to its element. While the page takes
// the element away from assistive technology (a11y.Away: an overlay is
// open over it, or the recovery screen is up), the layer and everything
// in it leave the accessibility tree, as they left Chromium's: a screen
// reader in the settings no longer walks out into the main screen's
// buttons behind them. Nothing drawn or clickable changes; the page's
// inert already keeps the pointer and the focus out.
func (b *accBinder) layer(w gtk.Widgetter, sel string) {
	if w != nil {
		b.layers = append(b.layers, &accLayer{w: gtk.BaseWidget(w), sel: sel})
	}
}

// apply runs after a snapshot or patch is drawn.
func (b *accBinder) apply(d *uitree.Document) {
	for _, x := range b.binds {
		if n := a11y.Find(d, x.sel); n != nil {
			applyAccessible(x.w, &x.st, b.reader.Of(d, n), x.isLabel)
		}
	}
	for _, l := range b.layers {
		away := a11y.Away(a11y.Find(d, l.sel))
		switch {
		case away:
			// Every time, and after the views are drawn: GTK writes this
			// state itself whenever a widget is shown or hidden. A value
			// that is already there costs nothing and tells nobody.
			accState1(l.w, gtk.AccessibleStateHidden, true)
		case l.away:
			// Back to what GTK keeps there.
			accState1(l.w, gtk.AccessibleStateHidden, !l.w.Visible())
		}
		l.away = away
	}
}

// focus moves the keyboard focus to the hand-built widget that draws the
// element nid, when one does and it takes the focus (element.focus()).
func (b *accBinder) focus(d *uitree.Document, nid int64) bool {
	for _, x := range b.binds {
		if !x.w.Focusable() {
			continue
		}
		if n := a11y.Find(d, x.sel); n != nil && n.NID == nid {
			return x.w.GrabFocus()
		}
	}
	return false
}

// The hand-built views name the element each widget draws. An icon is the
// <svg> (or its wrapper) that index.html hides from assistive technology.

// bindMain is <main class="shell">: the header and the hero.
func (b *accBinder) bindMain(v *mainView, header, tools gtk.Widgetter) {
	b.bind(findNamed(header, "BrandLogo"), ".brand-logo")
	b.bind(tools, ".header-menu")
	b.bind(v.loginBtn, "loginBtn")
	b.bind(v.themeToggle, "themeToggleBtn")
	b.bind(v.menu, "menuBtn")
	b.bind(v.menuIcon, "menuBtn svg")
	b.bind(v.menuBadge, "menuBadge")

	b.bind(v.dot, "heroCard .hero-dot")
	b.bind(v.pq, "heroPq")
	b.bind(v.pqIcon, "heroPq svg")
	b.bind(v.pqLabel, "heroPq .hero-pq-label")
	b.bind(v.split, "heroSplit")
	b.bind(v.splitIcon, "heroSplit svg")
	b.bind(v.splitLbl, "heroSplit .hero-split-label")
	b.bind(v.inspect, "heroInspect")
	b.bind(v.inspIcon, "heroInspect svg")
	b.bind(v.inspLabel, "heroInspect .hero-split-label")
	b.bind(v.tsDNS, "heroTailscaleDns")
	b.bind(v.tsDNSIcon, "heroTailscaleDns svg")
	b.bind(v.tsDNSLbl, "heroTailscaleDns .hero-split-label")
	b.bind(v.headline, "heroHeadline")

	b.bind(v.picker, "serverPickerBtn")
	b.bind(v.pickerIcon, "serverPickerBtn .region-more-icon")
	b.bind(v.multihop, "multihopBtn")
	b.bind(v.multiIcon, "multihopBtn svg")
	b.bind(v.rotate, "serverRotateBtn")
	b.bind(v.rotateIcon, "serverRotateBtn svg")
	b.bind(v.connect, "serverConnectBtn")
	b.bind(v.disconnect, "serverDisconnectBtn")
}

// tileAcc is one of a region tile's widgets, as accBinding is a static one.
type tileAcc struct {
	role bool // the widget was offered a role
	st   accState
}

// bindTile is a region tile showing the row nid: its button and its flag.
// The rows are the presenter's, made as regions arrive, so a tile takes
// its row's roles on the first call, which is before it goes in the grid:
// a widget in a window on screen may no longer take one.
func (b *accBinder) bindTile(t *tile, d *uitree.Document, nid int64) {
	if d == nil {
		return
	}
	n := d.ByNID(nid)
	if n == nil {
		return
	}
	b.tilePart(gtk.BaseWidget(t.btn), &t.acc, d, n)
	if f := n.FindClass("region-flag"); f != nil {
		b.tilePart(gtk.BaseWidget(t.flag), &t.flagAcc, d, f)
	}
}

func (b *accBinder) tilePart(w *gtk.Widget, a *tileAcc, d *uitree.Document, n *uitree.Node) {
	p := b.reader.Of(d, n)
	if !a.role {
		a.role = true
		if w.Root() == nil {
			setAccessibleRole(w, p.Role, false)
		}
	}
	applyAccessible(w, &a.st, p, false)
}

// bindMenu is the header's #menuDropdown.
func (b *accBinder) bindMenu(v *menuView) {
	b.bind(v.settings, "menuSettingsBtn")
	b.bind(v.updateBtn, "menuUpdateBtn")
}

// bindLogin is #loginScreen.
func (b *accBinder) bindLogin(v *loginView, wordmark, or gtk.Widgetter) {
	b.bind(v.aside, "loginMapHost")
	b.bind(findNamed(wordmark, "LoginBrand"), ".login-brand")
	b.bind(v.brand, "loginScreen h1")
	b.bind(v.themeToggle, "loginThemeToggleBtn")
	b.bind(v.settings, "loginSettingsBtn")
	b.bind(v.settingsIco, "loginSettingsBtn svg")

	b.bind(v.browser, "browserSignInBtn")
	b.bind(or, "loginChooser .login-or")
	b.bind(v.token.e, "loginTokenInput")
	b.bind(v.cached, "cachedTokenBtn")
	b.bind(v.signIn, "loginScreenBtn")

	b.bind(v.code.e, "browserSignInCodeInput")
	b.bind(v.codeBtn, "browserSignInCodeBtn")
	b.bind(v.enterCode, "browserSignInEnterCodeBtn")
	b.bind(v.cancel, "browserSignInCancelBtn")
	b.bind(v.message, "loginScreenMessage")
}

// nameLink gives a label's link its text as its accessible name, as an
// <a> is named from its content. GTK presents a link in a label as a child
// of the label with the link role and the range of text it covers, but no
// name, so a screen reader listing the window's links read an empty one.
func nameLink(l *gtk.Label, text string) {
	if text == "" {
		return
	}
	if link := gtk.BaseWidget(l).FirstAccessibleChild(); link != nil {
		link.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(text)})
	}
}

// findNamed is the first widget under root with that name (see named).
func findNamed(root gtk.Widgetter, name string) gtk.Widgetter {
	for c := gtk.BaseWidget(root).FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		if gtk.BaseWidget(c).Name() == name {
			return c
		}
		if hit := findNamed(c, name); hit != nil {
			return hit
		}
	}
	return nil
}

// announce speaks what the document's live regions gained.
func (s *Shell) announce(as []a11y.Announcement) {
	for _, a := range as {
		priority := gtk.AccessibleAnnouncementPriorityMedium
		if a.Assertive {
			priority = gtk.AccessibleAnnouncementPriorityHigh
		}
		gtk.BaseWidget(s.win).Announce(a.Text, priority)
	}
}
