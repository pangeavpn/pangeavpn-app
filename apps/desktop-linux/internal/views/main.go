package views

import (
	"strconv"
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
)

// Main is the main screen (main.shell) as index.ts left it.
type Main struct {
	// Shown is false while the sign-in screen or the loading screen covers it.
	Shown bool
	// State is body[data-state]; Offline is body[data-offline].
	State   string
	Offline bool

	Version     string // #appVersion
	ThemeToggle Button // #themeToggleBtn: its label is the sun or moon glyph
	Menu        Button // #menuBtn
	MenuBadge   bool   // #menuBadge
	LoginBtn    Button // #loginBtn (signed out with the shell showing)

	// The hero.
	Kicker     string // #state, uppercased
	PQ         bool   // #heroPq
	PQLabel    string
	Split      bool // #heroSplit
	SplitLabel string
	// Inspect is #heroInspect, the chip syncInspectedNotice shows while a
	// TLS-inspecting filter carries the session; InspectTitle is its title.
	Inspect      bool
	InspectLabel string
	InspectTitle string
	// TailscaleDNS is #heroTailscaleDns, the chip syncTailscaleDnsNotice shows
	// while the user's own Tailscale answers DNS; its title says so in full.
	TailscaleDNS      bool
	TailscaleDNSLabel string
	TailscaleDNSTitle string

	Headline []Run  // #heroHeadline
	Detail   string // #detail
	Facts    []Fact // .hero-facts

	// The region tiles.
	ServerPanel bool   // #serverPanel
	RegionLabel string // #heroServerLabel, uppercased
	Regions     []Region
	// RegionsMultihop is .region-slots.is-multihop: Entry → Exit, the role
	// tag where the load figure sat.
	RegionsMultihop bool
	Picker          Button // #serverPickerBtn
	PickerLabel     string // #serverPickerLabel
	MoreCount       string // #regionMoreCount
	Multihop        Button // #multihopBtn; Label is the span's text
	Rotate          Button // #serverRotateBtn

	Connect    Button // #serverConnectBtn
	Disconnect Button // #serverDisconnectBtn
	Message    string // #uiMessage

	Expired bool // #expiredScreen covers the stage
}

// Fact is one .fact: its key (uppercased) and value.
type Fact struct {
	ID    string
	Key   string
	Value string
}

// Region is one .region-row as buildRegionRow() made it.
type Region struct {
	// NID is the row's node, for sending its click back.
	NID      int64
	Key      string // data-key
	Name     string
	Sub      string
	Current  bool // aria-current="true"
	Disabled bool
	Title    string
	// Flag is the .region-flag <svg> as standalone markup.
	Flag       string
	Load       *Load
	EntryBadge string // .region-entry-badge, uppercased
	// Role is the multihop .region-role tag (Entry, Exit), uppercased.
	Role string
	// EntrySlot is .region-entry-slot (a dashed border); Missing is its
	// .is-missing (the name in the warning colour).
	EntrySlot, Missing bool
}

// Load is buildLoadIndicator(): a percentage, its level (low/mid/high),
// the label and the tooltip.
type Load struct {
	Pct   float64
	Level string
	Label string
	Title string
}

// MainOf reads the main screen.
func MainOf(d *uitree.Document) Main {
	r := reader{d}
	m := Main{State: "DISCONNECTED"}
	if b := d.Body(); b != nil {
		if s := b.Attr("data-state"); s != "" {
			m.State = s
		}
		m.Offline = b.Attr("data-offline") == "true"
	}
	shell := d.Root()
	if shell != nil {
		shell = shell.Find(func(n *uitree.Node) bool { return n.Tag == "main" && n.Has("shell") })
	}
	m.Shown = shell != nil && !shell.Hidden && !r.shown("loginScreen") && !LoadingOf(d).Shown

	m.Version = r.text("appVersion")
	m.ThemeToggle = r.button("themeToggleBtn")
	m.Menu = r.button("menuBtn")
	m.MenuBadge = r.shown("menuBadge")
	m.LoginBtn = r.button("loginBtn")

	m.Kicker = Upper(r.text("state"))
	m.PQ = r.shown("heroPq")
	if n := r.node("heroPq"); n != nil {
		if l := n.FindClass("hero-pq-label"); l != nil {
			m.PQLabel = l.TrimmedText()
		}
	}
	m.Split = r.shown("heroSplit")
	if n := r.node("heroSplit"); n != nil {
		if l := n.FindClass("hero-split-label"); l != nil {
			m.SplitLabel = l.TrimmedText()
		}
	}
	m.Inspect = r.shown("heroInspect")
	if n := r.node("heroInspect"); n != nil {
		if l := n.FindClass("hero-split-label"); l != nil {
			m.InspectLabel = l.TrimmedText()
		}
		m.InspectTitle = n.Attr("title")
	}
	m.TailscaleDNS = r.shown("heroTailscaleDns")
	if n := r.node("heroTailscaleDns"); n != nil {
		if l := n.FindClass("hero-split-label"); l != nil {
			m.TailscaleDNSLabel = l.TrimmedText()
		}
		m.TailscaleDNSTitle = n.Attr("title")
	}
	m.Headline = Runs(r.node("heroHeadline"))
	m.Detail = r.text("detail")
	if hero := r.node("heroCard"); hero != nil {
		for _, f := range hero.FindAll(func(n *uitree.Node) bool { return n.Has("fact") }) {
			fact := Fact{}
			if k := f.FindClass("fact-key"); k != nil {
				fact.Key = Upper(k.TrimmedText())
			}
			if v := f.FindClass("fact-value"); v != nil {
				fact.ID = v.ID
				fact.Value = v.TrimmedText()
			}
			m.Facts = append(m.Facts, fact)
		}
	}

	m.ServerPanel = r.shown("serverPanel")
	m.RegionLabel = Upper(r.text("heroServerLabel"))
	m.Regions = RegionsOf(r.node("regionSlots"))
	if slots := r.node("regionSlots"); slots != nil {
		m.RegionsMultihop = slots.Has("is-multihop")
	}
	m.Picker = r.button("serverPickerBtn")
	m.PickerLabel = r.text("serverPickerLabel")
	m.MoreCount = r.text("regionMoreCount")
	m.Multihop = r.button("multihopBtn")
	m.Rotate = r.button("serverRotateBtn")

	m.Connect = r.button("serverConnectBtn")
	m.Disconnect = r.button("serverDisconnectBtn")
	m.Message = r.text("uiMessage")
	m.Expired = r.shown("expiredScreen")
	return m
}

// RegionsOf reads the .region-row buttons under a container.
func RegionsOf(slots *uitree.Node) []Region {
	if slots == nil {
		return nil
	}
	var out []Region
	for _, row := range slots.Elements() {
		if !row.Has("region-row") || row.Hidden {
			continue
		}
		reg := Region{
			NID:      row.NID,
			Key:      row.Attr("data-key"),
			Current:  row.Attr("aria-current") == "true",
			Disabled: row.Disabled,
			Title:    row.Attr("title"),
		}
		if reg.Key == "" {
			reg.Key = row.Key
		}
		if n := row.FindClass("region-name"); n != nil {
			reg.Name = n.TrimmedText()
		}
		if n := row.FindClass("region-sub"); n != nil {
			reg.Sub = n.TrimmedText()
		}
		if n := row.FindClass("region-flag"); n != nil {
			reg.Flag = n.SVGMarkup()
		}
		if n := row.FindClass("region-entry-badge"); n != nil && !n.Hidden {
			reg.EntryBadge = Upper(n.TrimmedText())
		}
		reg.Load = LoadOf(row.FindClass("server-picker-overlay-item-load"))
		if n := row.FindClass("region-role"); n != nil && !n.Hidden {
			reg.Role = Upper(n.TrimmedText())
		}
		reg.EntrySlot = row.Has("region-entry-slot")
		reg.Missing = row.Has("is-missing")
		out = append(out, reg)
	}
	return out
}

// LoadOf reads buildLoadIndicator()'s element:
// div.load-{level}[title] > span.load-bar > span.load-fill[width], span.load-pct.
func LoadOf(el *uitree.Node) *Load {
	if el == nil {
		return nil
	}
	l := &Load{Level: "low", Title: el.Attr("title")}
	for _, c := range el.Classes {
		if lv, ok := strings.CutPrefix(c, "load-"); ok && (lv == "low" || lv == "mid" || lv == "high") {
			l.Level = lv
		}
	}
	if f := el.FindClass("load-fill"); f != nil {
		if pct, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(f.CSS("width")), "%"), 64); err == nil {
			l.Pct = pct
		}
	}
	if p := el.FindClass("load-pct"); p != nil {
		l.Label = p.TrimmedText()
	}
	return l
}

// Loading is #loadingScreen, which covers everything until init settles.
type Loading struct {
	Shown   bool
	Title   string
	Message string
}

// LoadingOf reads the loading screen; index.ts hides it with display:none.
func LoadingOf(d *uitree.Document) Loading {
	n := d.Get("loadingScreen")
	if n == nil {
		return Loading{}
	}
	l := Loading{Shown: !n.Hidden && n.CSS("display") != "none"}
	if h := n.FindTag("h1"); h != nil {
		l.Title = h.TrimmedText()
	}
	if m := d.Get("loadingMessage"); m != nil {
		l.Message = m.TrimmedText()
	}
	return l
}
