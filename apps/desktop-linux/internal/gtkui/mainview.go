//go:build linux

package gtkui

import (
	"fmt"
	"strings"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/views"
)

// mainView is index.html's <main class="shell">: the header, then the
// stage, a 268px column the drift map shows through and the hero. The
// map itself is drawn by the window's background layer.
//
// The shell scrolls (overflow-y: auto, no scrollbar) so the logs panel
// can sit below the stage, which keeps a full window's height
// (min-height: calc(100% - var(--header-h))).
type mainView struct {
	s     *Shell
	root  *gtk.Box
	outer *gtk.ScrolledWindow
	stage *gtk.Box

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
	inspect   *gtk.Box
	inspIcon  *icon
	inspLabel *gtk.Label
	tsDNS     *gtk.Box
	tsDNSIcon *icon
	tsDNSLbl  *gtk.Label
	headline  *gtk.Label
	detail    *gtk.Label
	facts     *gtk.Box
	factBoxes []factWidgets

	server      *gtk.Box
	regionLabel *gtk.Label
	regions     *gtk.Grid
	hopArrow    *gtk.Label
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

	// Header: brand, version, then the tools at the end; gap 10.
	header := box(false, 10, "header")
	header.Append(named(brandLogo(28), "BrandLogo"))
	v.version = named(label("", "app-version"), "AppVersion")
	v.version.SetVAlign(gtk.AlignCenter)
	// The presenter listens on the version, as index.ts did: five clicks,
	// each within 1.5s of the last, turn the verbose errors and the logs
	// under the stage on or off. The page gives it cursor: pointer.
	versionTap := gtk.NewGestureClick()
	versionTap.ConnectReleased(func(int, float64, float64) { s.sess.ClickID("appVersion") })
	v.version.AddController(versionTap)
	v.version.SetCursorFromName("pointer")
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
	v.themeToggle = named(button(v.themeGlyph, "btn-icon", "theme-toggle"), "ThemeToggleBtn")
	s.wireClick(v.themeToggle, "themeToggleBtn")
	tools.Append(v.themeToggle)
	v.menuIcon = newIcon(17, 17)
	v.menu = named(button(v.menuIcon, "btn-icon"), "MenuBtn")
	s.wireClick(v.menu, "menuBtn")
	menuWrap := gtk.NewOverlay()
	menuWrap.SetChild(v.menu)
	v.menuBadge = gtk.NewLabel("")
	v.menuBadge.AddCSSClass("menu-badge")
	v.menuBadge.SetHAlign(gtk.AlignEnd)
	v.menuBadge.SetVAlign(gtk.AlignStart)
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
	v.stage = stage
	mapCol := box(false, 0)
	mapCol.SetSizeRequest(268, -1)
	mapCol.SetCanTarget(false)
	stage.Append(mapCol)
	v.hero = named(box(true, 0, "hero-card"), "HeroCard")
	v.hero.SetHExpand(true)
	stage.Append(v.hero)
	v.root.Append(stage)

	v.outer = gtk.NewScrolledWindow()
	v.outer.SetPolicy(gtk.PolicyNever, gtk.PolicyExternal)
	v.outer.SetHExpand(true)
	v.outer.SetVExpand(true)
	v.outer.SetChild(v.root)
	adj := v.outer.VAdjustment()
	adj.ConnectChanged(func() {
		// The stage is the viewport's height less the shell's padding
		// and the header, whatever follows it.
		h := max(int(adj.PageSize())-2*shellPadding-headerHeight, 0)
		if _, cur := stage.SizeRequest(); cur != h {
			coreglib.IdleAdd(func() { stage.SetSizeRequest(-1, h) })
		}
	})
	// The map is painted behind the shell: it moves with the scroll.
	adj.ConnectValueChanged(func() { s.bg.QueueDraw() })

	top := box(true, 5)
	// As tall as its tallest item: 12 for the label, 18 with a chip.
	kicker := box(false, 0, "hero-kicker")
	v.dot = named(box(false, 0, "hero-dot"), "HeroDot")
	v.dot.SetVAlign(gtk.AlignCenter)
	v.dot.SetMarginEnd(4)
	kicker.Append(v.dot)
	v.kicker = named(label("", "hero-kicker-label"), "StateText")
	v.kicker.SetMarginStart(3)
	v.kicker.SetVAlign(gtk.AlignCenter)
	kicker.Append(v.kicker)
	v.pq, v.pqIcon, v.pqLabel = chip("hero-pq", "hero-pq-label", 13)
	named(v.pq, "HeroPq")
	named(v.pqLabel, "HeroPqLabel")
	kicker.Append(v.pq)
	v.split, v.splitIcon, v.splitLbl = chip("hero-split", "hero-split-label", 12)
	kicker.Append(v.split)
	// #heroInspect: .hero-split.hero-inspect, the split chip in the warning colour.
	v.inspect, v.inspIcon, v.inspLabel = chip("hero-split", "hero-split-label", 12)
	v.inspect.AddCSSClass("hero-inspect")
	named(v.inspect, "HeroInspect")
	named(v.inspLabel, "HeroInspectLabel")
	kicker.Append(v.inspect)
	// #heroTailscaleDns: .hero-split.hero-dns, the split chip in grey.
	v.tsDNS, v.tsDNSIcon, v.tsDNSLbl = chip("hero-split", "hero-split-label", 12)
	v.tsDNS.AddCSSClass("hero-dns")
	named(v.tsDNS, "HeroTailscaleDns")
	named(v.tsDNSLbl, "HeroTailscaleDnsLabel")
	kicker.Append(v.tsDNS)
	top.Append(kicker)
	v.headline = named(label("", "hero-headline"), "HeroHeadline")
	v.headline.SetWrap(true)
	top.Append(v.headline)
	v.detail = named(ellipsize(label("", "hero-detail")), "HeroDetail")
	top.Append(v.detail)
	v.hero.Append(top)

	v.facts = named(box(false, 0, "hero-facts"), "FactsBox")
	v.hero.Append(v.facts)

	v.server = box(true, 0, "hero-server")
	v.regionLabel = named(label("", "hero-server-label"), "HeroServerLabel")
	v.server.Append(v.regionLabel)
	v.regions = named(gtk.NewGrid(), "RegionSlots")
	v.regions.AddCSSClass("region-slots")
	v.regions.SetColumnHomogeneous(true)
	v.regions.SetColumnSpacing(8)
	v.regions.SetRowSpacing(8)
	// .region-slots.is-multihop::after: an accent arrow centred between the
	// entry and exit tiles.
	slots := gtk.NewOverlay()
	slots.SetChild(v.regions)
	v.hopArrow = label("→", "region-hop-arrow")
	v.hopArrow.SetHAlign(gtk.AlignCenter)
	v.hopArrow.SetVAlign(gtk.AlignCenter)
	v.hopArrow.SetCanTarget(false)
	slots.AddOverlay(v.hopArrow)
	v.server.Append(slots)
	actions := named(box(false, 7, "hero-server-actions"), "ServerActions")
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
	v.picker = named(button(pick, "region-more"), "ServerPickerBtn")
	v.picker.SetHExpand(true)
	s.wireClick(v.picker, "serverPickerBtn")
	actions.Append(v.picker)
	mh := box(false, 6)
	v.multiIcon = newIcon(16, 16)
	mh.Append(v.multiIcon)
	v.multiLabel = label("")
	v.multiLabel.SetVAlign(gtk.AlignCenter)
	mh.Append(v.multiLabel)
	v.multihop = named(button(mh, "btn-icon", "multihop-btn"), "MultihopBtn")
	v.multihop.SetVAlign(gtk.AlignCenter)
	s.wireClick(v.multihop, "multihopBtn")
	actions.Append(v.multihop)
	v.rotateIcon = newIcon(17, 17)
	v.rotate = named(button(v.rotateIcon, "btn-icon"), "ServerRotateBtn")
	v.rotate.SetVAlign(gtk.AlignCenter)
	s.wireClick(v.rotate, "serverRotateBtn")
	actions.Append(v.rotate)
	v.server.Append(actions)
	v.hero.Append(v.server)

	acts := box(true, 8, "hero-actions")
	v.connectLabel = gtk.NewLabel("")
	v.connect = named(button(v.connectLabel, "btn-lg", "btn-primary"), "ServerConnectBtn")
	s.wireClick(v.connect, "serverConnectBtn")
	acts.Append(v.connect)
	v.disconnectLabel = gtk.NewLabel("")
	v.disconnect = named(button(v.disconnectLabel, "btn-lg", "btn-quiet"), "ServerDisconnectBtn")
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
	s.acc.bindMain(v, header, tools)
	return v
}

// chip is the kicker's pill: an icon (.hero-pq svg is 13px, .hero-split
// svg 12px) and a short label.
func chip(class, labelClass string, iconSize int) (*gtk.Box, *icon, *gtk.Label) {
	b := box(false, 4, class)
	b.SetVAlign(gtk.AlignCenter)
	b.SetMarginStart(7)
	b.SetVisible(false)
	ic := newIcon(iconSize, iconSize)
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
	v.inspect.SetVisible(m.Inspect)
	v.inspIcon.set(iconOf(d.Get("heroInspect")))
	setText(v.inspLabel, m.InspectLabel)
	// Its title, which syncInspectedNotice writes with the issuer's name.
	if v.inspect.TooltipText() != m.InspectTitle {
		v.inspect.SetTooltipText(m.InspectTitle)
	}
	v.tsDNS.SetVisible(m.TailscaleDNS)
	v.tsDNSIcon.set(iconOf(d.Get("heroTailscaleDns")))
	setText(v.tsDNSLbl, m.TailscaleDNSLabel)
	if v.tsDNS.TooltipText() != m.TailscaleDNSTitle {
		v.tsDNS.SetTooltipText(m.TailscaleDNSTitle)
	}
	setMarkup(v.headline, runsMarkup(m.Headline, "700"))
	setText(v.detail, m.Detail)
	// Empty until there is something to say (the kill switch's line, a
	// status detail): room on the page, and to a screen reader a text
	// with nothing in it that its cursor still stopped on. Every time:
	// a value that is already there costs nothing (accBinder.apply).
	accState1(gtk.BaseWidget(v.detail), gtk.AccessibleStateHidden, strings.TrimSpace(m.Detail) == "")

	v.updateFacts(m.Facts)

	// The other styles' list is the flow view's (screen_hero.go).
	v.server.SetVisible(m.ServerPanel && tilesStyle(v.s.theme))
	setText(v.regionLabel, m.RegionLabel)
	v.updateRegions(m.Regions, m.RegionsMultihop)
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
		f := factWidgets{box: named(box(true, 0, "fact"), "fact"), key: named(ellipsize(label("", "fact-key")), "fact-key"), value: ellipsize(label("", "fact-value"))}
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
		if facts[i].ID != "" && f.value.Name() != facts[i].ID {
			f.value.SetName(facts[i].ID)
		}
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
	role      *gtk.Label
	nid       int64
	// What the button and the flag were last told for a screen reader.
	acc, flagAcc tileAcc
}

func (v *mainView) newTile() *tile {
	t := &tile{}
	body := box(true, 10)
	body.SetVAlign(gtk.AlignEnd)
	// Named like the picker's flags, so the parity dump counts .region-flag
	// in document order across both.
	t.flag = named(newFlag(38, 27, 5), "region-flag")
	body.Append(t.flag)
	text := named(box(true, 0, "region-text"), "region-text")
	t.name = named(ellipsize(label("", "region-name")), "region-name")
	t.sub = named(ellipsize(label("", "region-sub")), "region-sub")
	text.Append(t.name)
	text.Append(t.sub)
	body.Append(text)

	over := gtk.NewOverlay()
	over.SetChild(body)
	// buildLoadIndicator appends the bar, then the label; the tiles stack
	// them (flex-direction: column, align-items: flex-end, gap 4).
	t.load = box(true, 4, "server-picker-overlay-item-load")
	t.load.SetHAlign(gtk.AlignEnd)
	t.load.SetVAlign(gtk.AlignStart)
	t.bar = named(box(false, 0, "load-bar"), "load-bar")
	t.bar.SetHAlign(gtk.AlignEnd)
	t.bar.SetSizeRequest(34, 4)
	t.fill = box(false, 0, "load-fill")
	t.fill.SetHAlign(gtk.AlignStart)
	t.bar.Append(t.fill)
	t.load.Append(t.bar)
	t.pct = named(label("", "load-pct"), "load-pct")
	t.pct.SetXAlign(1)
	t.pct.SetHAlign(gtk.AlignEnd)
	t.load.Append(t.pct)
	over.AddOverlay(t.load)
	t.badge = label("", "region-entry-badge")
	t.badge.SetHAlign(gtk.AlignEnd)
	t.badge.SetVAlign(gtk.AlignStart)
	over.AddOverlay(t.badge)
	// .region-role: absolute, top 12 and inline-end 12, where the load sat.
	t.role = named(label("", "region-role"), "region-role")
	t.role.SetHAlign(gtk.AlignEnd)
	t.role.SetVAlign(gtk.AlignStart)
	over.AddOverlay(t.role)

	t.btn = named(button(over, "region-row"), "region-row")
	t.btn.SetHExpand(true)
	t.btn.ConnectClicked(func() { v.s.sess.Click(v.s.sess.Document().ByNID(t.nid)) })
	return t
}

func (v *mainView) updateRegions(regions []views.Region, multihop bool) {
	// column-gap: 22px in multihop, room for the arrow.
	if multihop {
		v.regions.SetColumnSpacing(22)
	} else {
		v.regions.SetColumnSpacing(8)
	}
	v.hopArrow.SetVisible(multihop && len(regions) > 1)
	for len(v.tiles) < len(regions) {
		t := v.newTile()
		i := len(v.tiles)
		// Its row's accessible roles, before it is in the window.
		v.s.acc.bindTile(t, v.s.sess.Document(), regions[i].NID)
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
		v.s.acc.bindTile(t, v.s.sess.Document(), r.NID)
		setClass(t.btn, "current", r.Current)
		t.flag.set(r.Flag)
		setText(t.name, r.Name)
		setText(t.sub, r.Sub)
		// .region-slots.is-multihop hides the load figure.
		t.load.SetVisible(r.Load != nil && !multihop)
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
		t.role.SetVisible(r.Role != "")
		setText(t.role, r.Role)
		setClass(t.btn, "region-entry-slot", r.EntrySlot)
		setClass(t.btn, "is-missing", r.Missing)
	}
	v.regions.SetVisible(len(regions) > 0)
}

func (v *mainView) String() string { return fmt.Sprintf("mainView(%d tiles)", len(v.tiles)) }
