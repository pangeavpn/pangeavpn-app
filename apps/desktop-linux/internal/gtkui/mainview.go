//go:build linux

package gtkui

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
)

// mainView is index.html's <main class="shell">: the header, then the
// stage, a 268px column the drift map shows through and the hero. The
// map itself is drawn by the window's background layer.
type mainView struct {
	s    *Shell
	root *gtk.Box

	version     *gtk.Label
	themeToggle *gtk.Button
	themeGlyph  *gtk.Label
	menu        *gtk.Button
	menuIcon    *icon
	menuBadge   *gtk.Label
	loginBtn    *gtk.Button
	loginLabel  *gtk.Label

	hero      *gtk.Box
	dot       *gtk.Box
	kicker    *gtk.Label
	pq        *gtk.Box
	pqIcon    *icon
	pqLabel   *gtk.Label
	split     *gtk.Box
	splitIcon *icon
	splitLbl  *gtk.Label
	headline  *gtk.Label
	detail    *gtk.Label
	facts     *gtk.Box
	factBoxes []factWidgets

	server      *gtk.Box
	regionLabel *gtk.Label
	regions     *gtk.Grid
	tiles       []*tile
	picker      *gtk.Button
	pickerIcon  *icon
	pickerLabel *gtk.Label
	moreCount   *gtk.Label
	multihop    *gtk.Button
	multiIcon   *icon
	multiLabel  *gtk.Label
	rotate      *gtk.Button
	rotateIcon  *icon

	connect, disconnect *gtk.Button
	connectLabel        *gtk.Label
	disconnectLabel     *gtk.Label

	message *gtk.Label
}

type factWidgets struct {
	box        *gtk.Box
	key, value *gtk.Label
}

func newMainView(s *Shell) *mainView {
	v := &mainView{s: s}
	v.root = box(true, 0, "shell")
	v.root.SetHExpand(true)
	v.root.SetVExpand(true)

	// Header: brand, version, then the tools at the end.
	header := box(false, 0, "header")
	header.Append(brandLogo(28))
	v.version = label("", "app-version")
	v.version.SetVAlign(gtk.AlignCenter)
	header.Append(v.version)
	spacer := box(false, 0)
	spacer.SetHExpand(true)
	header.Append(spacer)
	tools := box(false, 4)
	tools.SetVAlign(gtk.AlignCenter)
	v.loginLabel = label("")
	v.loginBtn = button(v.loginLabel, "btn-ghost")
	v.loginBtn.SetVisible(false)
	s.wireClick(v.loginBtn, "loginBtn")
	tools.Append(v.loginBtn)
	v.themeGlyph = gtk.NewLabel("")
	v.themeToggle = button(v.themeGlyph, "btn-icon", "theme-toggle")
	s.wireClick(v.themeToggle, "themeToggleBtn")
	tools.Append(v.themeToggle)
	v.menuIcon = newIcon(17, 17)
	v.menu = button(v.menuIcon, "btn-icon")
	s.wireClick(v.menu, "menuBtn")
	menuWrap := gtk.NewOverlay()
	menuWrap.SetChild(v.menu)
	v.menuBadge = gtk.NewLabel("")
	v.menuBadge.AddCSSClass("menu-badge")
	v.menuBadge.SetHAlign(gtk.AlignEnd)
	v.menuBadge.SetVAlign(gtk.AlignStart)
	v.menuBadge.SetMarginEnd(-2)
	v.menuBadge.SetMarginTop(-2)
	v.menuBadge.SetCanTarget(false)
	v.menuBadge.SetVisible(false)
	menuWrap.AddOverlay(v.menuBadge)
	menuWrap.SetClipOverlay(v.menuBadge, false)
	tools.Append(menuWrap)
	header.Append(tools)
	v.root.Append(header)

	// The stage: the map column, then the hero.
	stage := box(false, 0)
	stage.SetVExpand(true)
	mapCol := box(false, 0)
	mapCol.SetSizeRequest(268, -1)
	mapCol.SetCanTarget(false)
	stage.Append(mapCol)
	v.hero = box(true, 0, "hero-card")
	v.hero.SetHExpand(true)
	stage.Append(v.hero)
	v.root.Append(stage)

	top := box(true, 5)
	kicker := box(false, 0, "hero-kicker")
	kicker.SetSizeRequest(-1, 14)
	v.dot = box(false, 0, "hero-dot")
	v.dot.SetVAlign(gtk.AlignCenter)
	v.dot.SetMarginEnd(4)
	kicker.Append(v.dot)
	v.kicker = label("", "hero-kicker-label")
	v.kicker.SetMarginStart(3)
	v.kicker.SetVAlign(gtk.AlignCenter)
	kicker.Append(v.kicker)
	v.pq, v.pqIcon, v.pqLabel = chip("hero-pq", "hero-pq-label")
	kicker.Append(v.pq)
	v.split, v.splitIcon, v.splitLbl = chip("hero-split", "hero-split-label")
	kicker.Append(v.split)
	top.Append(kicker)
	v.headline = label("", "hero-headline")
	v.headline.SetWrap(true)
	top.Append(v.headline)
	v.detail = ellipsize(label("", "hero-detail"))
	top.Append(v.detail)
	v.hero.Append(top)

	v.facts = box(false, 0, "hero-facts")
	v.hero.Append(v.facts)

	v.server = box(true, 0, "hero-server")
	v.regionLabel = label("", "hero-server-label")
	v.server.Append(v.regionLabel)
	v.regions = gtk.NewGrid()
	v.regions.AddCSSClass("region-slots")
	v.regions.SetColumnHomogeneous(true)
	v.regions.SetColumnSpacing(8)
	v.regions.SetRowSpacing(8)
	v.server.Append(v.regions)
	actions := box(false, 7, "hero-server-actions")
	pick := box(false, 10)
	v.pickerIcon = newIcon(16, 16)
	v.pickerIcon.SetSizeRequest(25, -1)
	pick.Append(v.pickerIcon)
	v.pickerLabel = label("", "region-more-label")
	pick.Append(v.pickerLabel)
	v.moreCount = label("", "region-more-count")
	v.moreCount.SetHExpand(true)
	v.moreCount.SetXAlign(1)
	pick.Append(v.moreCount)
	v.picker = button(pick, "region-more")
	v.picker.SetHExpand(true)
	s.wireClick(v.picker, "serverPickerBtn")
	actions.Append(v.picker)
	mh := box(false, 6)
	v.multiIcon = newIcon(16, 16)
	mh.Append(v.multiIcon)
	v.multiLabel = label("")
	v.multiLabel.SetVAlign(gtk.AlignCenter)
	mh.Append(v.multiLabel)
	v.multihop = button(mh, "btn-icon", "multihop-btn")
	v.multihop.SetVAlign(gtk.AlignCenter)
	s.wireClick(v.multihop, "multihopBtn")
	actions.Append(v.multihop)
	v.rotateIcon = newIcon(17, 17)
	v.rotate = button(v.rotateIcon, "btn-icon")
	v.rotate.SetVAlign(gtk.AlignCenter)
	s.wireClick(v.rotate, "serverRotateBtn")
	actions.Append(v.rotate)
	v.server.Append(actions)
	v.hero.Append(v.server)

	acts := box(true, 8, "hero-actions")
	v.connectLabel = gtk.NewLabel("")
	v.connect = button(v.connectLabel, "btn-lg", "btn-primary")
	s.wireClick(v.connect, "serverConnectBtn")
	acts.Append(v.connect)
	v.disconnectLabel = gtk.NewLabel("")
	v.disconnect = button(v.disconnectLabel, "btn-lg", "btn-quiet")
	s.wireClick(v.disconnect, "serverDisconnectBtn")
	acts.Append(v.disconnect)
	v.hero.Append(acts)

	// #uiMessage sits over the map column's foot.
	v.message = label("", "hero-message")
	v.message.SetWrap(true)
	v.message.SetMaxWidthChars(1)
	v.message.SetSizeRequest(260, -1)
	v.message.SetHAlign(gtk.AlignStart)
	v.message.SetVAlign(gtk.AlignEnd)
	v.message.SetCanTarget(false)
	return v
}

// chip is the kicker's pill: an icon and a short label.
func chip(class, labelClass string) (*gtk.Box, *icon, *gtk.Label) {
	b := box(false, 4, class)
	b.SetVAlign(gtk.AlignCenter)
	b.SetMarginStart(7)
	b.SetVisible(false)
	ic := newIcon(13, 13)
	b.Append(ic)
	l := label("", labelClass)
	l.SetVAlign(gtk.AlignCenter)
	b.Append(l)
	return b, ic, l
}

func (v *mainView) update(d *uitree.Document) {
	m := views.MainOf(d)
	v.root.SetVisible(m.Shown)
	v.message.SetVisible(m.Shown && m.Message != "")
	if !m.Shown {
		return
	}
	setText(v.version, m.Version)
	applyButton(v.themeToggle, m.ThemeToggle)
	setText(v.themeGlyph, m.ThemeToggle.Label)
	applyButton(v.menu, m.Menu)
	v.menuIcon.set(iconOf(d.Get("menuBtn")))
	v.menuBadge.SetVisible(m.MenuBadge)
	if b := d.Get("menuBadge"); b != nil {
		setText(v.menuBadge, b.TrimmedText())
	}
	applyButton(v.loginBtn, m.LoginBtn)
	setText(v.loginLabel, m.LoginBtn.Label)

	for _, st := range []string{"CONNECTED", "CONNECTING", "DISCONNECTING", "DISCONNECTED", "ERROR", "KILL_SWITCH"} {
		setClass(v.hero, "state-"+st, m.State == st)
	}
	setClass(v.hero, "offline", m.Offline)
	setText(v.kicker, m.Kicker)
	v.pq.SetVisible(m.PQ)
	v.pqIcon.set(iconOf(d.Get("heroPq")))
	setText(v.pqLabel, m.PQLabel)
	v.split.SetVisible(m.Split)
	v.splitIcon.set(iconOf(d.Get("heroSplit")))
	setText(v.splitLbl, m.SplitLabel)
	setMarkup(v.headline, runsMarkup(m.Headline, "700"))
	setText(v.detail, m.Detail)

	v.updateFacts(m.Facts)

	v.server.SetVisible(m.ServerPanel)
	setText(v.regionLabel, m.RegionLabel)
	v.updateRegions(m.Regions)
	applyButton(v.picker, m.Picker)
	v.pickerIcon.set(iconOf(d.Get("serverPickerBtn")))
	setText(v.pickerLabel, m.PickerLabel)
	setText(v.moreCount, m.MoreCount)
	applyButton(v.multihop, m.Multihop)
	setClass(v.multihop, "pressed", m.Multihop.Pressed)
	v.multiIcon.set(iconOf(d.Get("multihopBtn")))
	setText(v.multiLabel, m.Multihop.Label)
	applyButton(v.rotate, m.Rotate)
	v.rotateIcon.set(iconOf(d.Get("serverRotateBtn")))

	applyButton(v.connect, m.Connect)
	setText(v.connectLabel, m.Connect.Label)
	applyButton(v.disconnect, m.Disconnect)
	setText(v.disconnectLabel, m.Disconnect.Label)
	setText(v.message, m.Message)
}

func (v *mainView) updateFacts(facts []views.Fact) {
	for len(v.factBoxes) < len(facts) {
		f := factWidgets{box: box(true, 0, "fact"), key: ellipsize(label("", "fact-key")), value: ellipsize(label("", "fact-value"))}
		f.box.SetHExpand(true)
		f.box.Append(f.key)
		f.box.Append(f.value)
		v.facts.Append(f.box)
		v.factBoxes = append(v.factBoxes, f)
	}
	for i, f := range v.factBoxes {
		shown := i < len(facts)
		f.box.SetVisible(shown)
		if !shown {
			continue
		}
		setClass(f.box, "first-fact", i == 0)
		setClass(f.box, "last-fact", i == len(facts)-1)
		setText(f.key, facts[i].Key)
		setText(f.value, facts[i].Value)
	}
	v.facts.SetVisible(len(facts) > 0)
}

// tile is one .region-row in the tiles style.
type tile struct {
	btn       *gtk.Button
	flag      *flag
	name, sub *gtk.Label
	load      *gtk.Box
	pct       *gtk.Label
	bar, fill *gtk.Box
	badge     *gtk.Label
	nid       int64
}

func (v *mainView) newTile() *tile {
	t := &tile{}
	body := box(true, 10)
	body.SetVAlign(gtk.AlignEnd)
	t.flag = newFlag(38, 27, 5)
	body.Append(t.flag)
	text := box(true, 0, "region-text")
	t.name = ellipsize(label("", "region-name"))
	t.sub = ellipsize(label("", "region-sub"))
	text.Append(t.name)
	text.Append(t.sub)
	body.Append(text)

	over := gtk.NewOverlay()
	over.SetChild(body)
	t.load = box(true, 4, "server-picker-overlay-item-load")
	t.load.SetHAlign(gtk.AlignEnd)
	t.load.SetVAlign(gtk.AlignStart)
	t.pct = label("", "load-pct")
	t.pct.SetXAlign(1)
	t.load.Append(t.pct)
	t.bar = box(false, 0, "load-bar")
	t.bar.SetHAlign(gtk.AlignEnd)
	t.bar.SetSizeRequest(34, 4)
	t.fill = box(false, 0, "load-fill")
	t.fill.SetHAlign(gtk.AlignStart)
	t.bar.Append(t.fill)
	t.load.Append(t.bar)
	over.AddOverlay(t.load)
	t.badge = label("", "region-entry-badge")
	t.badge.SetHAlign(gtk.AlignEnd)
	t.badge.SetVAlign(gtk.AlignStart)
	over.AddOverlay(t.badge)

	t.btn = button(over, "region-row")
	t.btn.SetHExpand(true)
	t.btn.ConnectClicked(func() { v.s.sess.Click(v.s.sess.Document().ByNID(t.nid)) })
	return t
}

func (v *mainView) updateRegions(regions []views.Region) {
	for len(v.tiles) < len(regions) {
		t := v.newTile()
		i := len(v.tiles)
		v.regions.Attach(t.btn, i%2, i/2, 1, 1)
		v.tiles = append(v.tiles, t)
	}
	for i, t := range v.tiles {
		shown := i < len(regions)
		t.btn.SetVisible(shown)
		if !shown {
			continue
		}
		r := regions[i]
		t.nid = r.NID
		t.btn.SetSensitive(!r.Disabled)
		t.btn.SetTooltipText(r.Title)
		setClass(t.btn, "current", r.Current)
		t.flag.set(r.Flag)
		setText(t.name, r.Name)
		setText(t.sub, r.Sub)
		t.load.SetVisible(r.Load != nil)
		if r.Load != nil {
			setText(t.pct, r.Load.Label)
			t.load.SetTooltipText(r.Load.Title)
			w := int(34*r.Load.Pct/100 + 0.5)
			t.fill.SetSizeRequest(max(0, min(34, w)), 4)
			for _, lv := range []string{"low", "mid", "high"} {
				setClass(t.bar, "load-"+lv, r.Load.Level == lv)
			}
		}
		t.badge.SetVisible(r.EntryBadge != "")
		setText(t.badge, r.EntryBadge)
	}
	v.regions.SetVisible(len(regions) > 0)
}

func (v *mainView) String() string { return fmt.Sprintf("mainView(%d tiles)", len(v.tiles)) }
