package a11y

import (
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uisession"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// page is a document the shell holds and the presenter's own behind it,
// so a test changes the page as the presenter would and the shell's copy
// follows by patch.
type page struct {
	t   *testing.T
	src *dom.Document
	d   *uitree.Document
}

func newPage(t *testing.T, body string) *page {
	t.Helper()
	src, err := dom.Parse("<!doctype html><html><head></head><body>" + body + "</body></html>")
	if err != nil {
		t.Fatal(err)
	}
	p := &page{t: t, src: src, d: uitree.New()}
	p.d.Apply(src.Snapshot(), true)
	return p
}

// el is the presenter's element, to change.
func (p *page) el(id string) *dom.Node {
	p.t.Helper()
	n := p.src.GetElementByID(id)
	if n == nil {
		p.t.Fatalf("no #%s", id)
	}
	return n
}

// flush sends the changes to the shell's document.
func (p *page) flush() { p.d.Apply(p.src.Flush(), false) }

// of reads #id off the shell's document.
func (p *page) of(id string) Props {
	p.t.Helper()
	n := p.d.Get(id)
	if n == nil {
		p.t.Fatalf("no #%s", id)
	}
	var r Reader
	return r.Of(p.d, n)
}

func TestRole(t *testing.T) {
	for _, c := range []struct {
		name, html string
		want       Role
	}{
		{"a button is the widget's own", `<button id="x">Go</button>`, RoleDefault},
		{"aria-pressed makes a toggle", `<button id="x" aria-pressed="false">Go</button>`, RoleToggleButton},
		{"role=button with aria-pressed too", `<span id="x" role="button" aria-pressed="true">Go</span>`, RoleToggleButton},
		{"role attribute", `<div id="x" role="dialog"></div>`, RoleDialog},
		{"role on a button", `<button id="x" role="radio" aria-checked="true">A</button>`, RoleRadio},
		{"the first role that is one", `<div id="x" role="frobnicate Status"></div>`, RoleStatus},
		{"an abstract role is none", `<div id="x" role="widget"></div>`, RoleDefault},
		{"switch, option and tab pass through", `<div id="x" role="switch"></div>`, "switch"},
		{"role=none", `<span id="x" role="none">x</span>`, RolePresentation},
		{"aria-hidden", `<svg id="x" aria-hidden="true"></svg>`, RolePresentation},
		{"aria-hidden wins over a role", `<div id="x" role="dialog" aria-hidden="true"></div>`, RolePresentation},
		{"aria-hidden=false", `<div id="x" role="dialog" aria-hidden="false"></div>`, RoleDialog},
		{"what an image holds", `<span role="img" aria-label="PQ"><i><span id="x">PQ</span></i></span>`, RolePresentation},
		{"checkbox", `<input id="x" type="checkbox">`, RoleCheckbox},
		{"radio", `<input id="x" type="radio">`, RoleRadio},
		{"a text input is the entry's own", `<input id="x" type="text">`, RoleDefault},
		{"link", `<a id="x" href="https://example.org">site</a>`, RoleLink},
		{"an anchor without href", `<a id="x">site</a>`, RoleDefault},
		{"nav", `<nav id="x"></nav>`, RoleNavigation},
		{"heading", `<h3 id="x">Title</h3>`, RoleHeading},
		{"a labelled select", `<label for="x">Language</label><select id="x"><option>English</option></select>`, RoleComboBox},
		{"an unlabelled select keeps its option as its name", `<select id="x"><option>English</option></select>`, RoleDefault},
		{"a named div is a group", `<div id="x" aria-label="Regions"></div>`, RoleGroup},
		{"a named section is a region", `<section id="x" aria-label="Regions"></section>`, RoleRegion},
		{"a named span stays what it is", `<span id="x" aria-label="Regions"></span>`, RoleDefault},
		{"a named div with a role keeps it", `<div id="x" role="radiogroup" aria-label="Entry"></div>`, RoleRadioGroup},
		{"a plain div", `<div id="x">text</div>`, RoleDefault},
	} {
		if got := newPage(t, c.html).of("x").Role; got != c.want {
			t.Errorf("%s: role %q, want %q", c.name, got, c.want)
		}
	}
}

func TestHeadingLevel(t *testing.T) {
	p := newPage(t, `<h1 id="a">A</h1><h4 id="b">B</h4><div id="c" role="heading" aria-level="5">C</div><div id="d" role="heading">D</div><p id="e">E</p>`)
	for id, want := range map[string]int{"a": 1, "b": 4, "c": 5, "d": 2, "e": 0} {
		if got := p.of(id).Level; got != want {
			t.Errorf("#%s: level %d, want %d", id, got, want)
		}
	}
}

func TestLabel(t *testing.T) {
	for _, c := range []struct {
		name, html, want string
	}{
		{"aria-label", `<button id="x" aria-label="  Close  the
			dialog ">×</button>`, "Close the dialog"},
		{"aria-labelledby wins", `<h2 id="t">Send   Diagnostics</h2><div id="x" role="dialog" aria-labelledby="t" aria-label="other"></div>`, "Send Diagnostics"},
		{"aria-labelledby, several, in its order", `<span id="b">two</span><span id="a">one</span><button id="x" aria-labelledby="a missing b"></button>`, "one two"},
		{"aria-labelledby to a hidden element", `<span id="a" hidden>Excluded apps</span><button id="x" aria-labelledby="a"></button>`, "Excluded apps"},
		{"aria-labelledby to a labelled element", `<span id="a" aria-label="Spoken">Shown</span><button id="x" aria-labelledby="a"></button>`, "Spoken"},
		{"aria-labelledby to nothing falls to aria-label", `<button id="x" aria-labelledby="gone" aria-label="Menu"></button>`, "Menu"},
		{"label for", `<label for="x">Custom <b>DNS</b></label><input id="x" type="text">`, "Custom DNS"},
		{"two labels for", `<label for="x">Tunnel</label><input id="x" type="number"><label for="x">MTU</label>`, "Tunnel MTU"},
		{"the label a control sits in", `<label><span>Allow LAN</span><span>Lets local traffic skip the tunnel.</span><input id="x" type="checkbox"></label>`, "Allow LAN Lets local traffic skip the tunnel."},
		{"a label's hidden parts", `<label><span>Allow LAN</span><span aria-hidden="true">›</span><span hidden>no</span><span style="display: none">no</span><input id="x" type="checkbox"></label>`, "Allow LAN"},
		{"aria-label beats the label", `<label for="x">Shown</label><input id="x" type="text" aria-label="Account number">`, "Account number"},
		{"a control with no label", `<input id="x" type="text" placeholder="1.1.1.1">`, ""},
		{"a button's text is the widget's", `<button id="x">Sign <b>In</b></button>`, ""},
		{"a button's aria-hidden glyph", `<button id="x"><span>Logs</span><span aria-hidden="true">▾</span></button>`, "Logs"},
		{"a button's labelled icon", `<button id="x"><span role="img" aria-label="Warning">!</span> Remove</button>`, "Warning Remove"},
		{"an icon is not text", `<button id="x"><svg aria-hidden="true"></svg><span>Multihop</span></button>`, ""},
		{"a toggle is named outright", `<button id="x" aria-pressed="true"><svg aria-hidden="true"></svg><span>Multihop</span></button>`, "Multihop"},
		{"a radio's text is the widget's", `<button id="x" role="radio"><span>Cards</span></button>`, ""},
		{"a radio's aria-hidden glyph", `<button id="x" role="radio"><span aria-hidden="true">▦</span><span>Cards</span></button>`, "Cards"},
		{"a div's text is not its name", `<div id="x"><span aria-hidden="true">▦</span><span>Cards</span></div>`, ""},
		{"an image", `<span id="x" role="img" aria-label="PangeaVPN"></span>`, "PangeaVPN"},
	} {
		if got := newPage(t, c.html).of("x").Label; got != c.want {
			t.Errorf("%s: label %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDescription(t *testing.T) {
	p := newPage(t, `<input id="x" type="text" aria-describedby="hint err">
		<span id="hint">IPv4 addresses or ranges, <b>separated</b> by commas.</span>
		<span id="err" hidden>Not an address.</span>
		<input id="y" type="text" title="A tooltip">`)
	if got, want := p.of("x").Description, "IPv4 addresses or ranges, separated by commas. Not an address."; got != want {
		t.Errorf("description %q, want %q", got, want)
	}
	// The title is the widget's tooltip, which the toolkit describes it by.
	if got := p.of("y").Description; got != "" {
		t.Errorf("a title is not ours to set: %q", got)
	}
}

func TestStates(t *testing.T) {
	p := newPage(t, `
		<button id="menu" aria-haspopup="true" aria-expanded="false">Menu</button>
		<button id="open" aria-haspopup="dialog" aria-expanded="true">Menu</button>
		<button id="plain" aria-haspopup="false" aria-invalid="false" aria-busy="false">Plain</button>
		<button id="theme" aria-pressed="true">☽</button>
		<button id="mixed" aria-pressed="mixed" aria-expanded="mixed">x</button>
		<div id="radio" role="radio" aria-checked="true">A</div>
		<div id="tab" role="tab" aria-selected="false">A</div>
		<input id="on" type="checkbox" checked aria-checked="false">
		<input id="off" type="checkbox">
		<input id="bad" type="text" aria-invalid="true">
		<input id="spell" type="text" aria-invalid="spelling">
		<div id="list" aria-busy="true"></div>
		<div id="dlg" role="dialog" aria-modal="true"></div>
		<div id="gone" role="dialog" aria-modal="true" aria-hidden="true" aria-busy="true"></div>`)
	for id, want := range map[string]Props{
		"menu":  {HasPopup: true, Expanded: False},
		"open":  {HasPopup: true, Expanded: True},
		"plain": {},
		"theme": {Role: RoleToggleButton, Label: "☽", Pressed: True},
		// aria-expanded has no "mixed".
		"mixed": {Role: RoleToggleButton, Label: "x", Pressed: Mixed},
		"radio": {Role: RoleRadio, Checked: True},
		"tab":   {Role: "tab", Selected: False},
		// A checkbox's own state, not the attribute.
		"on":    {Role: RoleCheckbox, Checked: True},
		"off":   {Role: RoleCheckbox, Checked: False},
		"bad":   {Invalid: true},
		"spell": {Invalid: true},
		"list":  {Busy: true},
		"dlg":   {Role: RoleDialog, Modal: true},
		// Not presented: nothing else is said of it.
		"gone": {Role: RolePresentation},
	} {
		if got := p.of(id); got != want {
			t.Errorf("#%s: %+v, want %+v", id, got, want)
		}
	}
}

// What the presenter changes arrives by patch, and the reader sees it.
func TestPatched(t *testing.T) {
	p := newPage(t, `<label for="c">Allow LAN</label><input id="c" type="checkbox">
		<button id="b" aria-expanded="false" aria-label="Show servers in Europe"></button>
		<span id="t">One</span><div id="d" role="dialog" aria-labelledby="t"></div>`)
	var r Reader
	of := func(id string) Props { return r.Of(p.d, p.d.Get(id)) }
	if got := of("c"); got.Checked != False || got.Label != "Allow LAN" {
		t.Fatalf("before: %+v", got)
	}
	if got := of("d").Label; got != "One" {
		t.Fatalf("before: %q", got)
	}
	p.el("c").SetChecked(true)
	p.el("b").SetAttribute("aria-expanded", "true")
	p.el("b").SetAttribute("aria-label", "Show servers in Asia")
	p.el("t").SetTextContent("Two")
	p.src.QuerySelector("label").SetTextContent("Allow local network")
	p.flush()
	if got := of("c"); got.Checked != True || got.Label != "Allow local network" {
		t.Errorf("checkbox after: %+v", got)
	}
	if got := of("b"); got.Expanded != True || got.Label != "Show servers in Asia" {
		t.Errorf("button after: %+v", got)
	}
	if got := of("d").Label; got != "Two" {
		t.Errorf("dialog after: %q", got)
	}
}

func TestOfNothing(t *testing.T) {
	p := newPage(t, `<p id="x">text</p>`)
	var r Reader
	if got := r.Of(nil, nil); got != (Props{}) {
		t.Errorf("nil document: %+v", got)
	}
	if got := r.Of(p.d, nil); got != (Props{}) {
		t.Errorf("nil node: %+v", got)
	}
	if got := r.Of(p.d, p.d.Get("x").Children()[0]); got != (Props{}) {
		t.Errorf("text node: %+v", got)
	}
}

func TestAway(t *testing.T) {
	p := newPage(t, `<main id="shell" class="shell"><button id="b">Menu</button></main>
		<div id="login" hidden></div>
		<div id="settings" aria-hidden="true"></div>
		<div id="glyph" aria-hidden="false"></div>`)
	away := func(id string) bool { return Away(p.d.Get(id)) }
	if away("shell") {
		t.Error("a plain element is away")
	}
	if !away("login") {
		t.Error("[hidden] is not away")
	}
	if !away("settings") {
		t.Error(`aria-hidden="true" is not away`)
	}
	if away("glyph") {
		t.Error(`aria-hidden="false" is away`)
	}
	if Away(nil) {
		t.Error("no element is away")
	}

	// An overlay opens over the shell, as activateOverlay does, and closes.
	p.el("shell").SetAttribute("inert", "")
	p.flush()
	if !away("shell") {
		t.Error("inert is not away")
	}
	p.el("shell").RemoveAttribute("inert")
	p.el("settings").SetAttribute("aria-hidden", "false")
	p.flush()
	if away("shell") || away("settings") {
		t.Error("still away after the page gave them back")
	}
}

func TestFind(t *testing.T) {
	p := newPage(t, `<nav class="header-menu"><button id="menuBtn"><svg id="ico"></svg><span id="badge" class="menu-badge">!</span></button></nav>
		<div id="chooser"><div id="or" class="login-or"></div></div><div id="or2" class="login-or"></div>`)
	for sel, want := range map[string]string{
		"menuBtn":             "menuBtn",
		"menuBtn svg":         "ico",
		"menuBtn .menu-badge": "badge",
		".menu-badge":         "badge",
		".login-or":           "or",
		"chooser .login-or":   "or",
		".header-menu span":   "badge",
		"missing":             "",
		"missing svg":         "",
		"menuBtn h1":          "",
		".missing":            "",
		"chooser .menu-badge": "",
	} {
		got := ""
		if n := Find(p.d, sel); n != nil {
			got = n.ID
		}
		if got != want {
			t.Errorf("Find(%q) = #%s, want #%s", sel, got, want)
		}
	}
	if Find(nil, "menuBtn") != nil {
		t.Error("Find on no document")
	}
}

func said(as []Announcement) string {
	var parts []string
	for _, a := range as {
		s := a.Text
		if a.Assertive {
			s += "!"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, " | ")
}

func TestLive(t *testing.T) {
	p := newPage(t, `
		<div id="toasts" role="status" aria-live="polite"></div>
		<p id="err" role="alert" aria-live="assertive"></p>
		<div id="hero" aria-live="polite"><span><i aria-hidden="true">●</i><strong id="state">DISCONNECTED</strong><span id="pq" role="img" aria-label="Post-quantum protected tunnel" hidden><svg></svg><span>PQ</span></span></span><h2 id="headline">Not <b>connected</b></h2></div>
		<p id="quiet" aria-live="off" role="status"></p>
		<span id="result" role="status" hidden></span>
		<div id="settings" aria-hidden="true"><p id="inner" role="status">Saved</p></div>
		<div id="facts"><span id="rx">0 B</span></div>`)
	var l Live
	step := func(what, want string) {
		t.Helper()
		p.flush()
		if got := said(l.Update(p.d, false)); got != want {
			t.Errorf("%s: said %q, want %q", what, got, want)
		}
	}
	// The page as loaded says nothing, whatever its regions hold.
	if got := said(l.Update(p.d, true)); got != "" {
		t.Fatalf("snapshot: said %q", got)
	}
	step("nothing changed", "")

	p.el("state").SetTextContent("CONNECTING")
	p.el("rx").SetTextContent("12 kB")
	step("text changed; what is outside a region is not news", "CONNECTING")

	p.el("state").SetTextContent("CONNECTED")
	p.el("headline").SetInnerHTML("The world is <b>whole</b>")
	p.el("pq").SetHidden(false)
	step("several in one region, in document order, a labelled image by its label",
		"CONNECTED Post-quantum protected tunnel The world is whole")

	p.el("headline").SetInnerHTML("The world is <b>whole</b>")
	p.el("state").SetTextContent("CONNECTED")
	step("drawn again with the same words", "")

	toast := p.src.CreateElement("div")
	toast.SetInnerHTML(`<span aria-hidden="true">✓</span><span>Copied</span>`)
	p.el("toasts").Append(toast)
	p.el("err").SetTextContent("Wrong account number")
	step("an element added; an alert interrupts", "Copied | Wrong account number!")

	again := p.src.CreateElement("div")
	again.SetInnerHTML(`<span>Copied</span>`)
	p.el("toasts").Append(again)
	step("a second toast with the same words is a second toast", "Copied")

	toast.Remove()
	p.el("err").SetTextContent("")
	step("removed or emptied", "")

	p.el("err").SetTextContent("Wrong account number")
	step("the same alert again, after it cleared", "Wrong account number!")

	p.el("quiet").SetTextContent("ignored")
	step("aria-live=off", "")

	p.el("result").SetTextContent("Reachable")
	step("changed while hidden", "")
	p.el("result").SetHidden(false)
	step("revealed", "Reachable")
	p.el("result").SetHidden(true)
	step("hidden", "")
	p.el("result").SetHidden(false)
	step("revealed again", "Reachable")

	p.el("inner").SetTextContent("Saving")
	step("changed under something hidden", "")
	p.el("settings").SetAttribute("aria-hidden", "false")
	step("what covers it opened: it only came into view", "")
	p.el("inner").SetTextContent("Saved")
	step("changed in view", "Saved")

	fresh := p.src.CreateElement("p")
	fresh.SetAttribute("role", "alert")
	fresh.SetTextContent("Device limit reached")
	p.el("facts").Append(fresh)
	step("an alert added with its text", "Device limit reached!")

	// A new snapshot is the page loaded again.
	p.el("state").SetTextContent("DISCONNECTED")
	p.src.Flush()
	p.d.Apply(p.src.Snapshot(), true)
	if got := said(l.Update(p.d, true)); got != "" {
		t.Errorf("second snapshot: said %q", got)
	}
	p.el("state").SetTextContent("CONNECTING")
	step("after a second snapshot", "CONNECTING")

	var none Live
	if got := none.Update(nil, false); len(got) != 0 {
		t.Errorf("no document: %v", got)
	}
}

// A tracker that first sees the document by patch has nothing to compare
// it with, and stays quiet as for a snapshot.
func TestLiveFirstUpdate(t *testing.T) {
	p := newPage(t, `<p id="m" role="status">Ready</p>`)
	var l Live
	if got := said(l.Update(p.d, false)); got != "" {
		t.Errorf("first update: said %q", got)
	}
	p.el("m").SetTextContent("Done")
	p.flush()
	if got := said(l.Update(p.d, false)); got != "Done" {
		t.Errorf("second update: said %q", got)
	}
}

func indexPage(t *testing.T) *uitree.Document {
	t.Helper()
	d, err := Page(ui.IndexHTML)
	if err != nil {
		t.Fatal(err)
	}
	if d.Root() == nil || d.Get("themeToggleBtn") == nil {
		t.Fatal("index.html did not parse into a page")
	}
	return d
}

func elements(d *uitree.Document, match func(*uitree.Node) bool) []*uitree.Node {
	return d.Root().FindAll(func(n *uitree.Node) bool { return !n.IsText() && match(n) })
}

func describe(n *uitree.Node) string {
	return "<" + n.Tag + " id=" + n.ID + " class=" + strings.Join(n.Classes, ".") + ">"
}

// index.html, as the shell reads it: what the renderer's accessibility
// tree named, the shell has a name for.
func TestIndexHTML(t *testing.T) {
	d := indexPage(t)
	var r Reader

	for id, want := range map[string]Props{
		"themeToggleBtn":       {Role: RoleToggleButton, Label: "Toggle theme", Pressed: False},
		"menuBtn":              {Label: "Menu", HasPopup: true, Expanded: False},
		"serverRotateBtn":      {Label: "Switch to another server"},
		"serverPickerBtn":      {HasPopup: true, Expanded: False},
		"multihopBtn":          {Role: RoleToggleButton, Label: "Multihop", Pressed: False},
		"heroPq":               {Role: RoleImg, Label: "Post-quantum protected tunnel"},
		"heroHeadline":         {Role: RoleHeading, Level: 2},
		"loginTokenInput":      {Label: "Account number"},
		"loginScreenMessage":   {Role: RoleAlert},
		"toastContainer":       {Role: RoleStatus},
		"menuBadge":            {Role: RolePresentation},
		"loginMapHost":         {Role: RolePresentation},
		"settingsOverlay":      {Role: RolePresentation}, // aria-hidden until it opens
		"multihopEntryChips":   {Role: RoleRadioGroup, Label: "Entry"},
		"languageSelect":       {Role: RoleComboBox, Label: "Language"},
		"devicesModalCloseBtn": {Label: "Close"},
	} {
		n := d.Get(id)
		if n == nil {
			t.Errorf("#%s is not in index.html", id)
			continue
		}
		if got := r.Of(d, n); got != want {
			t.Errorf("#%s: %+v, want %+v", id, got, want)
		}
	}
	if got := r.Of(d, Find(d, "heroPq .hero-pq-label")).Role; got != RolePresentation {
		t.Errorf("the PQ chip's text is the image's: role %q", got)
	}
	if got := r.Of(d, Find(d, ".header-menu")); got != (Props{Role: RoleNavigation, Label: "Account and settings"}) {
		t.Errorf("nav.header-menu: %+v", got)
	}

	// Every form control but the hidden <select> the picker mirrors.
	for _, n := range elements(d, func(n *uitree.Node) bool {
		return (n.Tag == "input" && n.Attr("type") != "hidden") || n.Tag == "select" || n.Tag == "textarea"
	}) {
		if n.ID == "serverSelect" {
			continue
		}
		if r.Of(d, n).Label == "" {
			t.Errorf("%s has no accessible name", describe(n))
		}
	}
	// Every dialog, and every named group.
	for _, n := range elements(d, func(n *uitree.Node) bool { return n.HasAttr("role") }) {
		p := r.Of(d, n)
		// A dialog that is closed is aria-hidden: read what it says open.
		if n.Attr("aria-hidden") == "true" {
			p.Role, _ = explicitRole(n)
			p.Label = r.label(n, p.Role)
		}
		switch p.Role {
		case RoleDialog, RoleAlertDialog, RoleRadioGroup, RoleGroup:
			if p.Label == "" {
				t.Errorf("%s (role %s) has no accessible name", describe(n), p.Role)
			}
		case RoleImg:
			// #heroInspect's is the issuer's name, written when it shows.
			if p.Label == "" && n.ID != "heroInspect" {
				t.Errorf("%s (role img) has no accessible name", describe(n))
			}
		}
	}
	// Every button that shows only an icon: nothing in it but <svg> and
	// what is aria-hidden (a button with an empty <span> is filled later).
	iconOnly := func(n *uitree.Node) bool {
		for _, c := range n.Children() {
			switch {
			case c.IsText():
				if strings.TrimSpace(c.Text) != "" {
					return false
				}
			case c.Tag != "svg" && c.Attr("aria-hidden") != "true":
				return false
			}
		}
		return n.FindTag("svg") != nil
	}
	icons := 0
	for _, n := range elements(d, func(n *uitree.Node) bool { return n.Tag == "button" && iconOnly(n) }) {
		icons++
		if r.Of(d, n).Label == "" {
			t.Errorf("%s shows only an icon and has no accessible name", describe(n))
		}
	}
	if icons < 5 {
		t.Errorf("found %d icon-only buttons in index.html", icons)
	}
}

// The GTK shell binds its hand-built widgets to elements by selector
// (gtkui/a11y.go). It only builds on Linux, so its selectors are read from
// the source here: one that names nothing in index.html would bind nothing
// and say so nowhere.
func TestShellSelectors(t *testing.T) {
	src, err := os.ReadFile("../gtkui/a11y.go")
	if err != nil {
		t.Fatal(err)
	}
	d := indexPage(t)
	binds := regexp.MustCompile(`(?m)\.bind\(.+, "([^"]+)"\)$`).FindAllSubmatch(src, -1)
	if len(binds) < 30 {
		t.Fatalf("found %d bind calls in gtkui/a11y.go; the pattern no longer matches", len(binds))
	}
	if n := strings.Count(string(src), ".bind("); n != len(binds) {
		t.Fatalf("matched %d of %d bind calls in gtkui/a11y.go", len(binds), n)
	}
	for _, m := range binds {
		if Find(d, string(m[1])) == nil {
			t.Errorf("bind %q: no such element in index.html", m[1])
		}
	}
}

// preview runs the presenter on a preview query and returns the tree it
// holds once until says it has settled.
func preview(t *testing.T, query string, until func(*uitree.Document) bool) *uitree.Document {
	t.Helper()
	core := desktopcore.New(desktopcore.Options{DaemonURL: "http://127.0.0.1:1", UserData: t.TempDir()})
	defer core.Close()
	start := map[string]any{"platform": "linux", "preview": query, "osLocale": "en-US"}
	if err := uisession.Call(core, "ui.start", start, nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		var snap dom.Patch
		if err := uisession.Call(core, "ui.snapshot", nil, &snap); err != nil {
			t.Fatal(err)
		}
		d := uitree.New()
		d.Apply(snap, true)
		if until(d) {
			return d
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: the tree never settled", query)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// The names are the presenter's, in the user's language, and what it
// builds as it runs (region rows) carries its aria attributes too.
func TestPresenter(t *testing.T) {
	rows := func(d *uitree.Document) []*uitree.Node {
		slots := d.Get("regionSlots")
		if slots == nil {
			return nil
		}
		return slots.FindAll(func(n *uitree.Node) bool { return n.Tag == "button" })
	}
	d := preview(t, "state=CONNECTED&lang=es", func(d *uitree.Document) bool {
		pq := d.Get("heroPq")
		return pq != nil && !pq.Hidden && len(rows(d)) > 0
	})
	var r Reader
	if got := r.Of(d, d.Get("themeToggleBtn")); got.Role != RoleToggleButton || got.Label != "Cambiar tema" || got.Pressed == Unset {
		t.Errorf("#themeToggleBtn: %+v", got)
	}
	en, _ := Page(ui.IndexHTML)
	for _, id := range []string{"heroPq", "menuBtn", "serverRotateBtn", "loginTokenInput", "settingsNav"} {
		got, was := r.Of(d, d.Get(id)), r.Of(en, en.Get(id))
		if got.Label == "" || got.Label == was.Label {
			t.Errorf("#%s: label %q is not translated (index.html has %q)", id, got.Label, was.Label)
		}
		if got.Role != was.Role {
			t.Errorf("#%s: role %q, index.html has %q: the shell takes the page's", id, got.Role, was.Role)
		}
	}
	for _, row := range rows(d) {
		flag := row.FindClass("region-flag")
		if flag == nil {
			t.Fatalf("a region row without a flag: %s", describe(row))
		}
		if got := r.Of(d, flag).Role; got != RolePresentation {
			t.Errorf("a region row's flag: role %q", got)
		}
		if got := r.Of(d, row); got.Role != RoleDefault {
			t.Errorf("a region row: %+v", got)
		}
	}
}
