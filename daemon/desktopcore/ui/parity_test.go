package ui

// The differential harness: scripts/parity/dom-oracle.mjs recorded the
// Electron renderer's DOM in headless Chrome, against the preview mock
// bridge, at checkpoints through the scenarios in
// testdata/parity/scenarios.json. This test replays every scenario against
// the Go presenter and the Go port of the mock, on a virtual clock, and
// compares the same records.
//
// Re-record (after a renderer change):
//
//	cd apps/desktop && node scripts/preview/serve.mjs --port=5301 &
//	node scripts/parity/dom-oracle.mjs --port=5301
//
// Timing: the presenter starts at t0 (the page's load event). A wait step
// advances the clock by its length; before a checkpoint the clock is
// advanced to the checkpoint's recorded atMs if it is behind, so every
// timer that had fired in Chrome has fired here too.
//
// Normalised, because they cannot match:
//   - #factSession's text when it is a running clock (h:mm:ss/mm:ss): it
//     counts real seconds since the mock's connect time.
//   - #multihopEntryPop's inline top and max-height, and #settingsPane's
//     inline padding-bottom: index.ts computes them from layout, which a
//     headless Go run does not have (the shell reports it at run time).
//   - The settings rail's active item after a step whose focus() scrolled
//     the settings pane in Chrome (layoutScrolled below): the pane's scroll
//     listener re-marks the rail from real geometry. A shell sends that
//     scroll, with geometry, as a "scroll" event; a headless run has none.

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge/mock"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
)

var (
	parityOnly    = flag.String("parity.only", "", "comma-separated scenarios to run")
	parityVerbose = flag.Bool("parity.v", false, "print every mismatch, not the first few")
)

type parityScenario struct {
	Name    string            `json:"name"`
	Query   string            `json:"query"`
	Storage map[string]string `json:"storage"`
	Steps   []map[string]any  `json:"steps"`
}

type parityCheckpoint struct {
	Name    string       `json:"name"`
	AtMs    float64      `json:"atMs"`
	Focus   string       `json:"focus"`
	Full    []dom.Record `json:"full"`
	Changed []dom.Record `json:"changed"`
	Removed []string     `json:"removed"`
	Order   []string     `json:"order"`
}

type parityFixture struct {
	Scenario    string             `json:"scenario"`
	Query       string             `json:"query"`
	UserAgent   string             `json:"userAgent"`
	Checkpoints []parityCheckpoint `json:"checkpoints"`
	Error       string             `json:"error"`
}

type paritySnap struct {
	name    string
	atMs    float64
	focus   string
	records []dom.Record
}

// reconstruct is dom-oracle.mjs's reconstruct().
func (f *parityFixture) reconstruct() []paritySnap {
	var out []paritySnap
	var order []string
	byPath := map[string]dom.Record{}
	for _, cp := range f.Checkpoints {
		if cp.Full != nil {
			order = nil
			byPath = map[string]dom.Record{}
			for _, r := range cp.Full {
				order = append(order, r.Path)
				byPath[r.Path] = r
			}
		} else {
			removed := map[string]bool{}
			for _, p := range cp.Removed {
				removed[p] = true
			}
			var added []string
			for _, r := range cp.Changed {
				if _, ok := byPath[r.Path]; !ok {
					added = append(added, r.Path)
				}
			}
			if cp.Order != nil {
				order = cp.Order
			} else {
				var next []string
				for _, p := range order {
					if !removed[p] {
						next = append(next, p)
					}
				}
				order = append(next, added...)
			}
			nb := make(map[string]dom.Record, len(byPath))
			for k, v := range byPath {
				if !removed[k] {
					nb[k] = v
				}
			}
			for _, r := range cp.Changed {
				nb[r.Path] = r
			}
			byPath = nb
		}
		recs := make([]dom.Record, len(order))
		for i, p := range order {
			recs[i] = byPath[p]
		}
		out = append(out, paritySnap{cp.Name, cp.AtMs, cp.Focus, recs})
	}
	return out
}

var clockText = regexp.MustCompile(`^\d+(:\d\d){1,2}$`)

// layoutScrolled names, per scenario, the first checkpoint after which
// Chrome's settings pane had scrolled on its own (a focus() into a field
// further down), so the rail's active item came from layout.
var layoutScrolled = map[string]string{
	"settings": "dns-custom", // dnsPresetSelect → custom focuses #customDnsInput
}

// dropRailState removes the settings rail's active marking from records.
func dropRailState(recs []dom.Record) []dom.Record {
	out := make([]dom.Record, len(recs))
	for i, r := range recs {
		if strings.HasPrefix(r.Path, "#settingsNav>") {
			r.Cls = slices.DeleteFunc(slices.Clone(r.Cls), func(c string) bool { return c == "is-active" })
			r.Attrs = dropKeys(r.Attrs, "aria-current")
		}
		out[i] = r
	}
	return out
}

func normaliseRecords(recs []dom.Record) []dom.Record {
	out := make([]dom.Record, len(recs))
	for i, r := range recs {
		switch r.Path {
		case "#factSession":
			if clockText.MatchString(r.Text) {
				r.Text = "<clock>"
			}
		case "#multihopEntryPop":
			r.Style = dropKeys(r.Style, "top", "max-height")
		case "#settingsPane":
			r.Style = dropKeys(r.Style, "padding-bottom")
		}
		out[i] = r
	}
	return out
}

func dropKeys(m map[string]string, keys ...string) map[string]string {
	if m == nil {
		return nil
	}
	out := map[string]string{}
	for k, v := range m {
		if !slices.Contains(keys, k) {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func loadParity(t *testing.T) ([]parityScenario, string) {
	t.Helper()
	dir := filepath.Join("testdata", "parity")
	raw, err := os.ReadFile(filepath.Join(dir, "scenarios.json"))
	if err != nil {
		t.Fatal(err)
	}
	var scs []parityScenario
	if err := json.Unmarshal(raw, &scs); err != nil {
		t.Fatal(err)
	}
	return scs, dir
}

// parityRun is one scenario replayed against the presenter.
type parityRun struct {
	t   *testing.T
	l   *loop.Loop
	p   *Presenter
	t0  time.Time
	err []string
}

func (r *parityRun) elapsedMs() float64 {
	return float64(r.l.Now().Sub(r.t0)) / float64(time.Millisecond)
}

func (r *parityRun) advanceTo(ms float64) {
	if d := ms - r.elapsedMs(); d > 0 {
		r.l.Advance(time.Duration(d * float64(time.Millisecond)))
	}
}

func (r *parityRun) find(sel string) *dom.Node {
	n := r.p.doc.QuerySelector(sel)
	if n == nil {
		r.err = append(r.err, "no element matches "+sel)
	}
	return n
}

// step is dom-oracle.mjs's stepInPage, run as one macrotask.
func (r *parityRun) step(st map[string]any) {
	str := func(k string) string { s, _ := st[k].(string); return s }
	r.l.Post(func() {
		switch {
		case st["click"] != nil:
			if n := r.find(str("click")); n != nil {
				n.Click()
			}
		case st["input"] != nil:
			if n := r.find(str("input")); n != nil {
				n.SetValue(str("value"))
				n.DispatchEvent(dom.NewEvent("input", true))
			}
		case st["change"] != nil:
			if n := r.find(str("change")); n != nil {
				n.SetValue(str("value"))
				n.DispatchEvent(dom.NewEvent("input", true))
				n.DispatchEvent(dom.NewEvent("change", true))
			}
		case st["key"] != nil:
			var target *dom.Node
			if sel := str("target"); sel != "" {
				target = r.find(sel)
			} else {
				target = r.p.doc.ActiveElement()
			}
			if target != nil {
				e := dom.NewEvent("keydown", true)
				e.Key = str("key")
				target.DispatchEvent(e)
			}
		case st["focus"] != nil:
			if n := r.find(str("focus")); n != nil {
				n.Focus()
			}
		case st["pointerdown"] != nil:
			if n := r.find(str("pointerdown")); n != nil {
				n.DispatchEvent(dom.NewEvent("pointerdown", true))
			}
		default:
			r.err = append(r.err, fmt.Sprintf("unknown step %v", st))
		}
	})
	r.l.RunPending()
}

func startParity(t *testing.T, sc parityScenario, userAgent string) *parityRun {
	t.Helper()
	pv, err := mock.Parse(sc.Query)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	l := loop.NewVirtual(t0)
	pv.Now = l.Now
	bus := bridge.NewBus()
	if err := pv.Register(bus); err != nil {
		t.Fatal(err)
	}
	seed := map[string]string{}
	for k, v := range sc.Storage {
		seed[k] = v
	}
	for k, v := range pv.Storage {
		seed[k] = v
	}
	mac := strings.Contains(userAgent, "Mac")
	p, err := New(Options{
		Platform:     pv.Platform,
		Bus:          bus,
		Storage:      NewMapStorage(seed),
		Loop:         l,
		SyncBridge:   true,
		OSLocale:     "en-US",
		UserAgentMac: &mac,
		UserAgent:    userAgent,
		Random:       func() float64 { return 0.5 },
		TimeZone:     time.UTC,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := &parityRun{t: t, l: l, p: p, t0: t0}
	l.OnPanic = func(v any, stack []byte) {
		r.err = append(r.err, fmt.Sprintf("panic: %v\n%s", v, stack))
	}
	p.Start()
	l.Post(func() {
		for _, c := range pv.LoadClicks {
			id := c.ID
			l.SetTimeout(func() {
				if n := p.byID(id); n != nil {
					n.Click()
				}
			}, float64(c.DelayMs))
		}
	})
	l.RunPending()
	return r
}

func TestParity(t *testing.T) {
	scs, dir := loadParity(t)
	var only []string
	if *parityOnly != "" {
		only = strings.Split(*parityOnly, ",")
	}
	for _, sc := range scs {
		if only != nil && !slices.Contains(only, sc.Name) {
			continue
		}
		t.Run(sc.Name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(dir, sc.Name+".json"))
			if err != nil {
				t.Fatalf("no fixture: %v", err)
			}
			var fx parityFixture
			if err := json.Unmarshal(raw, &fx); err != nil {
				t.Fatal(err)
			}
			if fx.Error != "" {
				t.Skipf("fixture recorded an error: %s", fx.Error)
			}
			want := fx.reconstruct()
			r := startParity(t, sc, fx.UserAgent)
			slack := stepSlack(sc.Steps, want)
			cp := 0
			railFromLayout := false
			for i, st := range sc.Steps {
				if d := slack[i]; d > 0 {
					r.l.Advance(time.Duration(d * float64(time.Millisecond)))
				}
				switch {
				case st["wait"] != nil:
					ms, _ := st["wait"].(float64)
					r.l.Advance(time.Duration(ms * float64(time.Millisecond)))
				case st["checkpoint"] != nil:
					if cp >= len(want) {
						t.Fatalf("more checkpoints than the fixture has")
					}
					w := want[cp]
					cp++
					r.advanceTo(w.atMs)
					got, focus := r.p.doc.ParitySnapshot()
					wantRecs, gotRecs := normaliseRecords(w.records), normaliseRecords(got)
					if w.name == layoutScrolled[sc.Name] {
						railFromLayout = true
					}
					if railFromLayout {
						wantRecs, gotRecs = dropRailState(wantRecs), dropRailState(gotRecs)
					}
					diffs := diffRecords(wantRecs, gotRecs)
					if focus != w.focus {
						diffs = append(diffs, fmt.Sprintf("focus: want %q, got %q", w.focus, focus))
					}
					if len(diffs) > 0 {
						limit := 12
						if *parityVerbose {
							limit = len(diffs)
						}
						t.Errorf("checkpoint %q (%gms): %d mismatches\n  %s", w.name, w.atMs, len(diffs),
							strings.Join(diffs[:min(limit, len(diffs))], "\n  "))
					}
				default:
					r.step(st)
				}
				for _, e := range r.err {
					t.Errorf("%s", e)
				}
				r.err = nil
			}
		})
	}
}

// stepSlack spreads the time Chrome spent beyond the waits between two
// checkpoints (each step is a DevTools round trip) evenly over that
// segment's action steps, so an action lands about when it did in Chrome
// and timers it starts expire at the same point relative to checkpoints.
func stepSlack(steps []map[string]any, want []paritySnap) []float64 {
	slack := make([]float64, len(steps))
	start, prevAt, cp := 0, 0.0, 0
	for i, st := range steps {
		if st["checkpoint"] == nil {
			continue
		}
		if cp >= len(want) {
			break
		}
		var waits float64
		var actions []int
		for j := start; j < i; j++ {
			if ms, ok := steps[j]["wait"].(float64); ok {
				waits += ms
			} else {
				actions = append(actions, j)
			}
		}
		if extra := want[cp].atMs - prevAt - waits; extra > 0 && len(actions) > 0 {
			share := extra / float64(len(actions)+1)
			for _, j := range actions {
				slack[j] = share
			}
		}
		prevAt, start = want[cp].atMs, i+1
		cp++
	}
	return slack
}

// diffRecords lists the differences between two record lists, by path, then
// order.
func diffRecords(want, got []dom.Record) []string {
	var out []string
	wm := map[string]dom.Record{}
	for _, r := range want {
		wm[r.Path] = r
	}
	gm := map[string]dom.Record{}
	for _, r := range got {
		gm[r.Path] = r
	}
	for _, w := range want {
		g, ok := gm[w.Path]
		if !ok {
			out = append(out, "missing "+brief(w))
			continue
		}
		if d := diffRecord(w, g); d != "" {
			out = append(out, w.Path+": "+d)
		}
	}
	for _, g := range got {
		if _, ok := wm[g.Path]; !ok {
			out = append(out, "extra "+brief(g))
		}
	}
	if len(out) == 0 {
		for i := range want {
			if want[i].Path != got[i].Path {
				out = append(out, fmt.Sprintf("order differs at %d: want %s, got %s", i, want[i].Path, got[i].Path))
				break
			}
		}
	}
	return out
}

func brief(r dom.Record) string {
	b, _ := json.Marshal(r)
	s := string(b)
	if len(s) > 240 {
		s = s[:240] + "…"
	}
	return s
}

func diffRecord(w, g dom.Record) string {
	var parts []string
	if w.Tag != g.Tag {
		parts = append(parts, fmt.Sprintf("tag %q≠%q", w.Tag, g.Tag))
	}
	if strings.Join(w.Cls, " ") != strings.Join(g.Cls, " ") {
		parts = append(parts, fmt.Sprintf("class %q≠%q", strings.Join(w.Cls, " "), strings.Join(g.Cls, " ")))
	}
	if d := diffMap(w.Attrs, g.Attrs); d != "" {
		parts = append(parts, "attrs "+d)
	}
	if d := diffMap(w.Style, g.Style); d != "" {
		parts = append(parts, "style "+d)
	}
	if w.Text != g.Text {
		parts = append(parts, fmt.Sprintf("text %q≠%q", w.Text, g.Text))
	}
	if ptr(w.Value) != ptr(g.Value) {
		parts = append(parts, fmt.Sprintf("value %s≠%s", ptr(w.Value), ptr(g.Value)))
	}
	if bptr(w.Checked) != bptr(g.Checked) {
		parts = append(parts, fmt.Sprintf("checked %s≠%s", bptr(w.Checked), bptr(g.Checked)))
	}
	if w.SVG != g.SVG {
		parts = append(parts, "svg content differs")
	}
	return strings.Join(parts, "; ")
}

func diffMap(w, g map[string]string) string {
	keys := map[string]bool{}
	for k := range w {
		keys[k] = true
	}
	for k := range g {
		keys[k] = true
	}
	var ks []string
	for k := range keys {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	var parts []string
	for _, k := range ks {
		wv, wok := w[k]
		gv, gok := g[k]
		switch {
		case wok && !gok:
			parts = append(parts, fmt.Sprintf("-%s=%q", k, wv))
		case !wok && gok:
			parts = append(parts, fmt.Sprintf("+%s=%q", k, gv))
		case wv != gv:
			parts = append(parts, fmt.Sprintf("%s %q≠%q", k, wv, gv))
		}
	}
	return strings.Join(parts, " ")
}

func ptr(s *string) string {
	if s == nil {
		return "∅"
	}
	return fmt.Sprintf("%q", *s)
}

func bptr(b *bool) string {
	if b == nil {
		return "∅"
	}
	return fmt.Sprint(*b)
}
