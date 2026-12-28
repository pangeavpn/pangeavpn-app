package views

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uisession"
	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uitree"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// preview runs the presenter on a preview query, lets init settle as
// uidump does, and returns the tree it then holds.
func preview(t *testing.T, query string, until func(*uitree.Document) bool) *uitree.Document {
	t.Helper()
	core := desktopcore.New(desktopcore.Options{DaemonURL: "http://127.0.0.1:1", UserData: t.TempDir()})
	defer core.Close()
	start := map[string]any{"platform": "linux", "preview": query, "osLocale": "en-US"}
	// accent=… is not a preview-server option: it seeds localStorage, as
	// choosing an accent in Settings would have.
	if q, accent, ok := strings.Cut(query, "&accent="); ok {
		start["preview"] = q
		start["storage"] = map[string]string{"pangea-vpn-accent": accent}
	}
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

func settledMain(state string) func(*uitree.Document) bool {
	return func(d *uitree.Document) bool {
		m := MainOf(d)
		return m.Shown && m.State == state && len(m.Headline) > 0 && len(m.Regions) > 0 && (state != "CONNECTED" || m.Message != "")
	}
}

func TestMainShowsWhenTailscaleAnswersDNS(t *testing.T) {
	m := MainOf(preview(t, "state=CONNECTED&tsdns=1", settledMain("CONNECTED")))
	if !m.TailscaleDNS || m.TailscaleDNSLabel != "DNS" || !strings.HasPrefix(m.TailscaleDNSTitle, "Tailscale is handling your DNS.") {
		t.Errorf("chip %t %q %q", m.TailscaleDNS, m.TailscaleDNSLabel, m.TailscaleDNSTitle)
	}
	if m := MainOf(preview(t, "state=CONNECTED", settledMain("CONNECTED"))); m.TailscaleDNS {
		t.Error("chip without the override")
	}
}

func TestMainConnected(t *testing.T) {
	m := MainOf(preview(t, "state=CONNECTED", settledMain("CONNECTED")))
	if m.Kicker != "CONNECTED" || !m.PQ || m.PQLabel == "" || m.Split {
		t.Fatalf("kicker %q pq %v %q split %v", m.Kicker, m.PQ, m.PQLabel, m.Split)
	}
	if got := Plain(m.Headline); got != "The world is whole" || !m.Headline[len(m.Headline)-1].Strong {
		t.Fatalf("headline %+v", m.Headline)
	}
	keys := []string{}
	for _, f := range m.Facts {
		keys = append(keys, f.Key)
	}
	if !slices.Equal(keys, []string{"SESSION", "DOWN", "UP", "VIA"}) || m.Facts[3].Value != "Stealth" || m.Facts[0].ID != "factSession" {
		t.Fatalf("facts %+v", m.Facts)
	}
	if m.RegionLabel != "REGION" || len(m.Regions) != 2 {
		t.Fatalf("regions %q %+v", m.RegionLabel, m.Regions)
	}
	r := m.Regions[0]
	if !r.Current || r.Key != "us-east" || r.Name != "New Jersey" || r.Sub != "us-east-1" || r.NID == 0 {
		t.Fatalf("region %+v", r)
	}
	if !strings.HasPrefix(r.Flag, `<svg viewBox="0 0 30 21"`) {
		t.Fatalf("flag %q", r.Flag)
	}
	if r.Load == nil || r.Load.Pct != 20 || r.Load.Level != "low" || r.Load.Label != "20%" {
		t.Fatalf("load %+v", r.Load)
	}
	if m.PickerLabel != "All regions" || m.MoreCount != "1 more" || !m.Multihop.Shown || m.Multihop.Label != "Multihop" {
		t.Fatalf("actions %q %q %+v", m.PickerLabel, m.MoreCount, m.Multihop)
	}
	if m.Connect.Shown || !m.Disconnect.Shown || m.Disconnect.Label != "Disconnect" || m.Message != "Connected." {
		t.Fatalf("buttons %+v %+v %q", m.Connect, m.Disconnect, m.Message)
	}
	if m.Version != "v0.0.0-preview" || m.ThemeToggle.Label != "☀" || m.MenuBadge || m.Expired {
		t.Fatalf("header %q %+v badge %v expired %v", m.Version, m.ThemeToggle, m.MenuBadge, m.Expired)
	}
}

func TestMainDisconnected(t *testing.T) {
	m := MainOf(preview(t, "state=DISCONNECTED", settledMain("DISCONNECTED")))
	if m.Kicker != "DISCONNECTED" || m.PQ || !m.Connect.Shown || m.Disconnect.Shown || !m.Connect.Enabled {
		t.Fatalf("%+v", m)
	}
	for _, f := range m.Facts {
		if f.Value == "" {
			t.Fatalf("empty fact %+v", f)
		}
	}
}

func TestLoginScreen(t *testing.T) {
	d := preview(t, "auth=0", func(d *uitree.Document) bool { return LoginOf(d).Shown && !LoadingOf(d).Shown })
	l := LoginOf(d)
	if MainOf(d).Shown {
		t.Fatal("the shell shows under the login screen")
	}
	if l.Brand != "PangeaVPN" || !l.Chooser || l.Browser.Label != "Sign in with browser" || l.Or != "OR" {
		t.Fatalf("chooser %+v", l)
	}
	if l.Subtitle != "Login with your account code." || l.Link != "Find your account number" || l.LinkHref != "https://pangeavpn.org/app" {
		t.Fatalf("subtitle %q link %q %q", l.Subtitle, l.Link, l.LinkHref)
	}
	if l.Token.Placeholder != "ABCD-EFGH-JKMN-PQRS-TVWX-YZ01" || l.Token.NID == 0 || !l.Token.Enabled || l.CachedToken.Shown {
		t.Fatalf("token %+v cached %+v", l.Token, l.CachedToken)
	}
	if l.SignIn.Label != "Sign In" || l.BrowserPanel || l.Code.MaxLength != 11 || l.Cancel.Label != "Cancel" {
		t.Fatalf("buttons %+v %+v %+v", l.SignIn, l.Code, l.Cancel)
	}
}

func TestThemeLightAndAccent(t *testing.T) {
	d := preview(t, "theme=light&accent=ocean", settledMain("DISCONNECTED"))
	th := ThemeOf(d)
	if !th.Light || th.Accent != (RGB{43, 123, 195}) || th.AccentHover != (RGB{0x22, 0x64, 0x99}) || th.RTL || th.Lang != "en" || th.RegionStyle != "tiles" {
		t.Fatalf("theme %+v", th)
	}
	if m := MainOf(d); m.ThemeToggle.Label != "☽" {
		t.Fatalf("toggle %q", m.ThemeToggle.Label)
	}
	if dark := ThemeOf(preview(t, "state=DISCONNECTED", settledMain("DISCONNECTED"))); dark.Light || dark.Accent != DefaultAccent || dark.AccentHover != DefaultAccentHover {
		t.Fatalf("dark theme %+v", dark)
	}
}

func TestRTL(t *testing.T) {
	th := ThemeOf(preview(t, "lang=ar", settledMain("DISCONNECTED")))
	if !th.RTL || th.Lang != "ar" {
		t.Fatalf("theme %+v", th)
	}
}

func TestParsers(t *testing.T) {
	if c, ok := ParseRGBTriple("13 148 136"); !ok || c != (RGB{13, 148, 136}) || c.Hex() != "#0d9488" {
		t.Fatal("triple")
	}
	if _, ok := ParseRGBTriple("13 148"); ok {
		t.Fatal("short triple")
	}
	if c, ok := ParseHex("#A84A25"); !ok || c != DefaultAccentHover {
		t.Fatal("hex")
	}
	if c, ok := ParseHex("#fff"); !ok || c != (RGB{255, 255, 255}) {
		t.Fatal("short hex")
	}
}

func TestRunsCollapseWhitespace(t *testing.T) {
	d := uitree.New()
	d.Apply(dom.Patch{Rev: 1, Root: 1, Nodes: []dom.NodeJSON{
		{NID: 1, Tag: "h2", ID: "h", Children: []int64{2, 3, 5}},
		{NID: 2, Tag: "#text", Text: "\n  The world   is "},
		{NID: 3, Tag: "strong", Children: []int64{4}},
		{NID: 4, Tag: "#text", Text: " whole"},
		{NID: 5, Tag: "#text", Text: " \n"},
	}}, true)
	got := Runs(d.Get("h"))
	want := []Run{{Text: "The world is "}, {Text: "whole", Strong: true}}
	if !slices.Equal(got, want) {
		t.Fatalf("runs %+v", got)
	}
}
