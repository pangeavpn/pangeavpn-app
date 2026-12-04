package ui

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/splittunnel"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// index.ts lines 258–296 (split-tunnel module state) and 2718–3377
// (SPLIT_* constants through syncSplitStatus): split tunnelling.

const (
	splitIconBatch        = 16
	splitCatalogMaxAgeMs  = 120_000
	splitReloadMs         = 5000
	splitAppGlyph         = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><rect x="3.5" y="4.5" width="17" height="15" rx="3"/><path d="M3.5 9h17"/><path d="M7 6.8h.01M9.5 6.8h.01"/></svg>`
	splitFolderGlyph      = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M3.5 7.5a2 2 0 0 1 2-2h4l2 2.5h7a2 2 0 0 1 2 2v7.5a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2Z"/></svg>`
	splitNullResultReason = "Cannot read properties of null (reading 'ok')"
)

// SplitRow is one app row of the picker.
type SplitRow struct {
	key    string
	row    *dom.Node
	toggle *dom.Node
	icon   *dom.Node
	path   *dom.Node
	note   *dom.Node
}

// splitKeySet is a Set<string>: insertion-ordered, as index.ts iterates it.
type splitKeySet struct {
	keys []string
	in   map[string]bool
}

func newSplitKeySet() *splitKeySet { return &splitKeySet{in: map[string]bool{}} }

func (s *splitKeySet) add(key string) {
	if !s.in[key] {
		s.in[key] = true
		s.keys = append(s.keys, key)
	}
}

func (s *splitKeySet) has(key string) bool { return s.in[key] }

func (s *splitKeySet) delete(key string) {
	if s.in[key] {
		delete(s.in, key)
		s.keys = slices.DeleteFunc(s.keys, func(k string) bool { return k == key })
	}
}

func (s *splitKeySet) clear() {
	s.keys = nil
	s.in = map[string]bool{}
}

func (s *splitKeySet) size() int { return len(s.keys) }

// splitRowMap is the Map<string, SplitRow>, in insertion order.
type splitRowMap struct {
	keys []string
	m    map[string]*SplitRow
}

func newSplitRowMap() *splitRowMap { return &splitRowMap{m: map[string]*SplitRow{}} }

func (r *splitRowMap) get(key string) *SplitRow { return r.m[key] }

func (r *splitRowMap) has(key string) bool {
	_, ok := r.m[key]
	return ok
}

func (r *splitRowMap) set(key string, row *SplitRow) {
	if _, ok := r.m[key]; !ok {
		r.keys = append(r.keys, key)
	}
	r.m[key] = row
}

func (r *splitRowMap) clear() {
	r.keys = nil
	r.m = map[string]*SplitRow{}
}

func (r *splitRowMap) values() []*SplitRow {
	out := make([]*SplitRow, 0, len(r.keys))
	for _, k := range r.keys {
		out = append(out, r.m[k])
	}
	return out
}

// ── IntersectionObserver ───────────────────────────────────────

// intersectionRecord is an IntersectionObserverEntry: the fields index.ts reads.
type intersectionRecord struct {
	target         *dom.Node
	isIntersecting bool
}

const (
	intersectUnknown = iota // observed, nothing delivered yet
	intersectVisible
	intersectHidden
)

type intersectionTarget struct {
	node  *dom.Node
	state int
}

// intersectionObserver stands in for IntersectionObserver. There is no layout
// engine: the shell says what it shows (ElementsVisible / ElementsHidden) and
// the observer turns changes into records. Root and rootMargin are the
// shell's business; index.ts's are noted where each observer is made.
type intersectionObserver struct {
	callback func(records []intersectionRecord)
	targets  []*intersectionTarget
	queue    []intersectionRecord
}

func (p *Presenter) newIntersectionObserver(callback func([]intersectionRecord)) *intersectionObserver {
	return &intersectionObserver{callback: callback}
}

func (p *Presenter) observeIntersection(o *intersectionObserver, n *dom.Node) {
	if o == nil || n == nil {
		return
	}
	if !slices.Contains(p.intersectionObservers, o) {
		p.intersectionObservers = append(p.intersectionObservers, o)
	}
	for _, t := range o.targets {
		if t.node == n {
			return
		}
	}
	o.targets = append(o.targets, &intersectionTarget{node: n})
}

func (o *intersectionObserver) unobserve(n *dom.Node) {
	if o == nil {
		return
	}
	o.targets = slices.DeleteFunc(o.targets, func(t *intersectionTarget) bool { return t.node == n })
}

func (p *Presenter) disconnectIntersection(o *intersectionObserver) {
	if o == nil {
		return
	}
	o.targets = nil
	o.queue = nil
	p.intersectionObservers = slices.DeleteFunc(p.intersectionObservers, func(x *intersectionObserver) bool { return x == o })
}

// ElementsVisible is the shell's IntersectionObserver: the elements with
// these nids came into view (inside their scroll container; the split-tunnel
// list's observer used a 48px vertical rootMargin). Every observer watching
// one of them gets an isIntersecting record for it, observers in the order
// they started observing, records in the order their targets were observed,
// and the callbacks run now, one after another, as Chrome's "notify
// intersection observers" task runs them. The shell reports transitions: a
// node still in view need not be sent again (a repeat delivers again, which
// both of index.ts's callbacks shrug off). An element the shell never
// reports gets no record at all, as if it never came into view (headless
// runs: no icons are fetched and no path is trimmed). Loop goroutine only.
func (p *Presenter) ElementsVisible(nids []int64) {
	p.deliverIntersections(nids, true)
}

// ElementsHidden is ElementsVisible's counterpart: the elements with these
// nids left the view. Observers get an isIntersecting=false record for a
// target not already reported hidden. Neither of index.ts's callbacks acts
// on one, so a shell may skip it. Loop goroutine only.
func (p *Presenter) ElementsHidden(nids []int64) {
	p.deliverIntersections(nids, false)
}

func (p *Presenter) deliverIntersections(nids []int64, visible bool) {
	want := intersectHidden
	if visible {
		want = intersectVisible
	}
	observers := slices.Clone(p.intersectionObservers)
	for _, o := range observers {
		for _, t := range o.targets {
			if (!visible && t.state == want) || !slices.Contains(nids, t.node.NID) {
				continue
			}
			t.state = want
			o.queue = append(o.queue, intersectionRecord{target: t.node, isIntersecting: visible})
		}
	}
	for _, o := range observers {
		records := o.queue
		o.queue = nil
		if len(records) > 0 {
			o.callback(records)
		}
	}
}

// ── State ──────────────────────────────────────────────────────

type stateSplit struct {
	// The service is the only store for split tunnelling; these mirror its last reply.
	splitLoad           string
	splitConfig         *splittunnel.Config
	splitConfigKeys     *splitKeySet
	splitLive           *view.SplitStatusSummary
	splitLoadSeq        int
	splitLoadAt         float64
	splitToggleBusy     bool
	splitCidrsBusy      bool
	splitCatalog        []splittunnel.AppEntry // nil is null
	splitCatalogState   string                 // "idle" | "loading" | "failed" | "ready"
	splitCatalogPending *loop.Promise
	splitCatalogAt      float64
	splitIcons          map[string]string
	splitIconQueue      *splitKeySet
	splitIconsInFlight  bool

	// One visit to the picker: rows keep their place until it is opened again.
	splitPaneGen      float64
	splitRowSeq       int
	splitDescribed    bool
	splitPinned       []string
	splitSession      *splitKeySet
	splitEntries      map[string]splittunnel.AppEntry
	splitRows         *splitRowMap
	splitInvalid      map[string]string
	splitBusy         map[string]bool
	splitIconObserver *intersectionObserver
	splitTouched      bool
	splitPlatform     string

	// Every observer with targets, in the order it started observing.
	intersectionObservers []*intersectionObserver
}

func (p *Presenter) moduleSplit() {
	// Lines 258–296.
	p.splitLoad = "loading"
	p.splitConfig = nil
	p.splitConfigKeys = newSplitKeySet()
	p.splitCatalogState = "idle"
	p.splitIcons = map[string]string{}
	p.splitIconQueue = newSplitKeySet()
	p.splitPinned = []string{}
	p.splitSession = newSplitKeySet()
	p.splitEntries = map[string]splittunnel.AppEntry{}
	p.splitRows = newSplitRowMap()
	p.splitInvalid = map[string]string{}
	p.splitBusy = map[string]bool{}
	p.splitPlatform = p.platform

	// Lines 2718–3377.
	p.onAsync(p.splitTunnelRetryBtn, "click", func() {
		p.loadSplitTunnel()
		if p.activeElement() == p.doc.Body() {
			if p.splitLoad == "unreachable" {
				p.splitTunnelRetryBtn.Focus()
			} else {
				p.splitTunnelToggle.Focus()
			}
		}
	})

	// Disabling a switch mid-write would drop keyboard focus, so a busy one just ignores clicks.
	on(p.splitTunnelToggle, "click", func(e *dom.Event) {
		if p.splitToggleBusy {
			e.PreventDefault()
		}
	})

	on(p.splitTunnelToggle, "change", func(*dom.Event) {
		requested := p.splitTunnelToggle.Checked()
		p.async(func() { p.setSplitEnabled(requested) })
	})

	// The picker hides the section's switch, so its "off" note carries one of its own.
	p.onAsync(p.splitTunnelTurnOnBtn, "click", func() {
		hadFocus := p.activeElement() == p.splitTunnelTurnOnBtn
		p.setSplitEnabled(true)
		if hadFocus && p.splitTunnelTurnOnBtn.Hidden() {
			p.splitTunnelSearch.Focus()
		}
	})

	// Commits on blur/Enter only: a bad entry keeps the text as typed and says what is wrong with it.
	p.onAsync(p.splitTunnelCidrsInput, "change", p.saveSplitCidrs)

	on(p.splitTunnelPickerBtn, "pointerenter", func(*dom.Event) { p.prefetchSplitCatalog() })
	on(p.splitTunnelPickerBtn, "focus", func(*dom.Event) { p.prefetchSplitCatalog() })
	// new IntersectionObserver(..., { root: settingsPane }).observe(splitTunnelSection)
	p.observeIntersection(p.newIntersectionObserver(func(records []intersectionRecord) {
		if p.settingsOverlay.HasClass("visible") && slices.ContainsFunc(records, func(r intersectionRecord) bool { return r.isIntersecting }) {
			p.prefetchSplitCatalog()
		}
	}), p.splitTunnelSection)

	on(p.splitTunnelSearch, "input", func(*dom.Event) {
		p.splitTouched = true
		p.drawSplitList()
	})

	// A non-empty search swallows Escape; an empty one lets it close the pane.
	on(p.splitTunnelSearch, "keydown", func(e *dom.Event) {
		if e.Key != "Escape" || p.splitTunnelSearch.Value() == "" {
			return
		}
		e.PreventDefault()
		e.StopPropagation()
		p.splitTunnelSearch.SetValue("")
		p.drawSplitList()
	})

	p.onAsync(p.splitTunnelBrowseBtn, "click", p.browseSplitApp)
}

// splitListsOf is the part of a config the view summaries read (nil stays nil).
func splitListsOf(config *splittunnel.Config) *view.SplitLists {
	if config == nil {
		return nil
	}
	return &view.SplitLists{Enabled: config.Enabled, Apps: config.Apps, Cidrs: config.Cidrs}
}

// splitLen16 is a string's JavaScript length (UTF-16 code units).
func splitLen16(s string) int { return len(utf16.Encode([]rune(s))) }

func (p *Presenter) setSplitNote(el *dom.Node, text string, tone string) {
	el.SetTextContent(text)
	el.SetHidden(text == "")
	if tone != "" && text != "" {
		el.SetData("tone", tone)
	} else {
		el.DeleteData("tone")
	}
}

func (p *Presenter) loadedSplitConfig() *splittunnel.Config {
	if p.splitLoad == "loaded" {
		return p.splitConfig
	}
	return nil
}

func (p *Presenter) splitAppsInfo() *view.SplitAppsNote {
	config := p.loadedSplitConfig()
	if config == nil {
		return nil
	}
	reason := config.UnavailableReason
	if p.splitLive != nil {
		reason = p.splitLive.UnavailableReason
	}
	return view.SplitAppsUnavailable(config.AppsSupported, reason, p.vt)
}

func (p *Presenter) renderSplitSummaries() {
	p.setSplitTunnelValue.SetTextContent(view.SplitRailSummary(p.splitLoad, splitListsOf(p.splitConfig), p.vt))
	switch p.splitLoad {
	case "loaded":
		p.splitTunnelPickerValue.SetTextContent(view.SplitPickerSummary(splitListsOf(p.splitConfig), p.vt))
	case "loading":
		p.splitTunnelPickerValue.SetTextContent(p.t("common.loading"))
	default:
		p.splitTunnelPickerValue.SetTextContent(p.t("common.dash"))
	}
	p.splitTunnelLockdownHint.SetHidden(!p.lockdownToggle.Checked())
}

func (p *Presenter) renderSplitSection() {
	config := p.loadedSplitConfig()
	p.splitTunnelState.SetHidden(config != nil)
	p.splitTunnelState.SetData("state", p.splitLoad)
	switch {
	case p.splitLoad == "unreachable":
		p.splitTunnelStateText.SetTextContent(p.t("settings.splitTunnel.unreachable"))
	case p.splitLoad == "unsupported":
		p.splitTunnelStateText.SetTextContent(p.t("settings.splitTunnel.unsupported"))
	case config != nil:
		p.splitTunnelStateText.SetTextContent("")
	default:
		p.splitTunnelStateText.SetTextContent(p.t("common.loading"))
	}
	p.splitTunnelRetryBtn.SetHidden(p.splitLoad != "unreachable")
	p.splitTunnelControls.SetHidden(p.splitLoad == "unsupported")
	if p.splitLoad == "loading" {
		p.splitTunnelControls.SetAttribute("aria-busy", "true")
	} else {
		p.splitTunnelControls.RemoveAttribute("aria-busy")
	}
	p.splitTunnelToggle.SetDisabled(config == nil)
	p.splitTunnelPickerBtn.SetDisabled(config == nil)
	p.splitTunnelCidrsInput.SetDisabled(config == nil)
	if config != nil {
		if !p.splitToggleBusy {
			p.splitTunnelToggle.SetChecked(config.Enabled)
		}
		keepTyped := p.splitCidrsBusy ||
			p.activeElement() == p.splitTunnelCidrsInput ||
			p.splitTunnelCidrsInput.Attr("aria-invalid") == "true"
		if !keepTyped {
			p.splitTunnelCidrsInput.SetValue(strings.Join(config.Cidrs, ", "))
		}
	}
	apps := p.splitAppsInfo()
	appsText, appsTone := "", "warn"
	if apps != nil {
		appsText = apps.Text
		if apps.Blocking {
			appsTone = "error"
		}
	}
	p.setSplitNote(p.splitTunnelAppsNote, appsText, appsTone)
	dropped := false
	if config != nil {
		dropped = config.CidrsDropped
		if p.splitLive != nil {
			dropped = p.splitLive.CidrsDropped
		}
	}
	droppedText := ""
	if dropped {
		droppedText = p.t("settings.splitTunnel.ranges.dropped")
	}
	p.setSplitNote(p.splitTunnelCidrsDropped, droppedText, "warn")
	pending := false
	if config != nil {
		pending = config.Pending
		if p.splitLive != nil {
			pending = p.splitLive.Pending
		}
	}
	p.splitTunnelPending.SetHidden(!pending)
	p.renderSplitSummaries()
	p.renderSplitPaneState()
}

func (p *Presenter) setSplitConfig(load string, config *splittunnel.Config) {
	p.splitLoad = load
	p.splitConfig = config
	p.splitConfigKeys = newSplitKeySet()
	if config != nil {
		for _, rule := range config.Apps {
			p.splitConfigKeys.add("rule:" + view.SplitRuleKey(rule, p.splitPlatform))
		}
	}
	p.renderSplitSection()
	p.syncSplitRows()
	if load != "loaded" && p.activeSubpane != nil && p.activeSubpane.pane == p.splitTunnelPane {
		p.closeSubpane(true)
	}
}

// A write's reply is newer than any read still in flight, and than the last /status sample.
func (p *Presenter) applySplitConfig(config *splittunnel.Config) {
	p.splitLoadSeq++
	p.splitLive = nil
	p.setSplitConfig("loaded", config)
}

func (p *Presenter) loadSplitTunnel() {
	p.splitLoadSeq++
	seq := p.splitLoadSeq
	p.splitLoadAt = p.nowMs()
	if p.splitLoad != "loaded" {
		p.splitLoad = "loading"
		p.renderSplitSection()
	}
	config, err := call[*splittunnel.Config](p, bridge.ChGetSplitTunnel)
	if err != nil {
		if seq != p.splitLoadSeq {
			return
		}
		p.setSplitConfig("unreachable", nil)
		return
	}
	if seq != p.splitLoadSeq {
		return
	}
	if config != nil {
		p.setSplitConfig("loaded", config)
	} else {
		p.setSplitConfig("unsupported", nil)
	}
}

// runSplitWrite: any failure but a validation one means the UI may be out of
// step, so it re-reads the service. nil is the TypeScript's null.
func (p *Presenter) runSplitWrite(context string, write func() (*splittunnel.Result, error)) *splittunnel.Result {
	result, err := write()
	if err == nil && result == nil {
		// `result.ok` on a null reply throws a TypeError into the catch.
		err = errors.New(splitNullResultReason)
	}
	if err != nil {
		p.showToast(p.reportError(context, err, p.t("toggle.updateFailed")), 5000, false)
		p.loadSplitTunnel()
		return nil
	}
	if result.OK {
		config := result.Config
		p.applySplitConfig(&config)
	}
	return result
}

func (p *Presenter) setSplitCidrError(text string) {
	p.setSplitNote(p.splitTunnelCidrsError, text, "error")
	if text != "" {
		p.splitTunnelCidrsInput.SetAttribute("aria-invalid", "true")
	} else {
		p.splitTunnelCidrsInput.RemoveAttribute("aria-invalid")
	}
}

func (p *Presenter) showSplitInvalid(invalid []splittunnel.Invalid, fromRanges bool) {
	for _, item := range view.SplitInvalidByRule(invalid, p.splitPlatform) {
		p.splitInvalid[item.Key] = item.Code
	}
	var ranges string
	if fromRanges {
		ranges = view.SplitRangesSaveError(invalid, p.splitPlatform, p.vt)
	} else {
		ranges = view.SplitCidrErrorText(invalid, p.vt)
	}
	if ranges != "" {
		p.setSplitCidrError(ranges)
	}
	messages := []string{} // [...new Set(...)]
	for _, item := range invalid {
		if item.Field != "apps" {
			continue
		}
		text := view.SplitAppErrorText(item.Code, p.vt)
		if !slices.Contains(messages, text) {
			messages = append(messages, text)
		}
	}
	if ranges != "" && !fromRanges {
		messages = append(messages, ranges)
	}
	if len(messages) > 0 {
		p.showToast(strings.Join(messages, " "), 5000, false)
	}
	p.syncSplitRows()
}

func (p *Presenter) setSplitEnabled(requested bool) {
	if p.splitLoad != "loaded" || p.splitToggleBusy {
		return
	}
	p.splitToggleBusy = true
	p.splitTunnelToggle.SetChecked(requested)
	p.splitTunnelToggle.SetAttribute("aria-busy", "true")
	result := p.runSplitWrite("splitTunnelEnabled", func() (*splittunnel.Result, error) {
		return call[*splittunnel.Result](p, bridge.ChSetSplitTunnelEnabled, requested)
	})
	p.splitToggleBusy = false
	p.splitTunnelToggle.RemoveAttribute("aria-busy")
	if result != nil && result.OK {
		key := "toggle.splitTunnel.off"
		if requested {
			key = "toggle.splitTunnel.on"
		}
		p.showToast(p.t(key), 4000, true)
	} else if result != nil {
		p.showSplitInvalid(result.Invalid, false)
	}
	p.renderSplitSection()
}

func (p *Presenter) saveSplitCidrs() {
	if p.splitLoad != "loaded" {
		return
	}
	typed := p.splitTunnelCidrsInput.Value()
	p.splitCidrsBusy = true
	p.splitTunnelCidrsInput.SetReadOnly(true)
	p.splitTunnelCidrsInput.SetAttribute("aria-busy", "true")
	result := p.runSplitWrite("splitTunnelCidrs", func() (*splittunnel.Result, error) {
		return call[*splittunnel.Result](p, bridge.ChSetSplitTunnelCidrs, typed)
	})
	p.splitCidrsBusy = false
	p.splitTunnelCidrsInput.SetReadOnly(false)
	p.splitTunnelCidrsInput.RemoveAttribute("aria-busy")
	if result == nil {
		return
	}
	if !result.OK {
		p.showSplitInvalid(result.Invalid, true)
		return
	}
	p.setSplitCidrError("")
	stored := result.Config.Cidrs
	p.splitTunnelCidrsInput.SetValue(strings.Join(stored, ", "))
	isolated := make([]string, len(stored))
	for i, cidr := range stored {
		isolated[i] = view.IsolateLtr(cidr)
	}
	cidrs := strings.Join(isolated, ", ")
	var key string
	switch {
	case len(stored) == 0:
		key = "settings.splitTunnel.ranges.cleared"
	case view.SplitCidrsAdjusted(typed, stored):
		key = "settings.splitTunnel.ranges.adjusted"
	default:
		key = "settings.splitTunnel.ranges.saved"
	}
	p.showToast(p.t(key, "cidrs", cidrs), 5000, true)
}

func (p *Presenter) ensureSplitCatalog(refresh bool) *loop.Promise {
	if p.splitCatalogPending != nil {
		return p.splitCatalogPending
	}
	if p.splitCatalog != nil && !refresh {
		return p.l.Resolved(nil)
	}
	if p.splitCatalog == nil {
		p.splitCatalogState = "loading"
	}
	p.splitCatalogPending = p.l.Async(func() any {
		// The preload always sends {refresh: options?.refresh === true}.
		entries, err := call[[]splittunnel.AppEntry](p, bridge.ChSplitTunnelListApps, map[string]any{"refresh": refresh})
		if err != nil {
			if p.splitCatalog == nil {
				p.splitCatalogState = "failed"
			}
		} else {
			if entries == nil {
				entries = []splittunnel.AppEntry{}
			}
			p.splitCatalog = entries
			p.splitCatalogState = "ready"
			p.splitCatalogAt = p.nowMs()
		}
		p.splitCatalogPending = nil
		return nil
	})
	return p.splitCatalogPending
}

// The scan walks the disk, so it starts once the section is in view rather than at launch.
func (p *Presenter) prefetchSplitCatalog() {
	if p.splitLoad == "loaded" && p.splitCatalog == nil && p.splitCatalogState != "failed" {
		p.ensureSplitCatalog(false)
	}
}

func (p *Presenter) renderSplitPaneState() {
	apps := p.splitAppsInfo()
	var enabled *bool
	if config := p.loadedSplitConfig(); config != nil {
		on := config.Enabled
		enabled = &on
	}
	note := view.SplitPaneNoteFor(apps, enabled, p.vt)
	text, tone := "", ""
	if note != nil {
		text, tone = note.Text, note.Tone
	}
	p.setSplitNote(p.splitTunnelPaneNoteText, text, tone)
	p.splitTunnelPaneNote.SetHidden(note == nil)
	p.splitTunnelTurnOnBtn.SetHidden(note == nil || !note.TurnOn)
	p.splitTunnelBrowseBtn.SetDisabled(p.splitLoad != "loaded" || (apps != nil && apps.Blocking))
}

func (p *Presenter) renderSplitPane() {
	p.splitPaneGen++
	gen := p.splitPaneGen
	p.splitTunnelSearch.SetValue("")
	p.splitTouched = false
	p.splitDescribed = false
	p.splitPinned = []string{}
	p.splitSession.clear()
	p.splitEntries = map[string]splittunnel.AppEntry{}
	p.splitRows.clear()
	p.splitInvalid = map[string]string{}
	p.splitIconQueue.clear()
	p.disconnectIntersection(p.splitIconObserver)
	// { root: splitTunnelPane, rootMargin: "48px 0px" }
	p.splitIconObserver = p.newIntersectionObserver(p.onSplitRowsVisible)
	p.setScrollTop(p.splitTunnelPane, 0, "")
	p.renderSplitPaneState()
	p.drawSplitList()
	hadCatalog := p.splitCatalog != nil
	stale := hadCatalog && p.nowMs()-p.splitCatalogAt > splitCatalogMaxAgeMs
	// The scan's request goes first, so the main process describes the stored rules against its result.
	catalogLoad := p.ensureSplitCatalog(stale)
	var rules []string
	if p.splitConfig != nil {
		rules = p.splitConfig.Apps
	}
	p.async(func() { p.describeSplitRules(rules, gen) })
	catalogLoad.Then(func(_ any, err error) {
		if err != nil {
			return
		}
		if gen == p.splitPaneGen && !(hadCatalog && p.splitTouched) {
			p.drawSplitList()
		}
	})
}

func (p *Presenter) describeSplitRules(rules []string, gen float64) {
	described := []splittunnel.AppEntry{}
	if len(rules) > 0 {
		reply, err := call[[]splittunnel.AppEntry](p, bridge.ChSplitTunnelDescribeApps, slices.Clone(rules))
		if err != nil {
			described = make([]splittunnel.AppEntry, len(rules))
			for i, rule := range rules {
				described[i] = view.FallbackSplitEntry(rule, p.splitPlatform)
			}
		} else if reply != nil {
			described = reply
		}
	}
	if gen != p.splitPaneGen {
		return
	}
	for _, entry := range described {
		key := view.SplitEntryKey(entry.ID, entry.Rule, p.splitPlatform)
		p.splitEntries[key] = entry
		p.splitSession.add(key)
	}
	p.splitDescribed = true
	p.drawSplitList()
}

func (p *Presenter) splitGroupTitle(text string) *dom.Node {
	title := p.create("h4")
	title.SetClassName("split-group-title")
	title.SetTextContent(text)
	return title
}

func (p *Presenter) splitEmptyLine(text string, working bool) *dom.Node {
	line := p.create("p")
	line.SetClassName("split-empty")
	if working {
		spinner := p.create("span")
		spinner.SetClassName("spinner")
		spinner.SetAttribute("aria-hidden", "true")
		line.Append(spinner)
	}
	line.Append(text)
	return line
}

func (p *Presenter) announceSplit(text string) {
	if p.splitTunnelLive.TextContent() != text {
		p.splitTunnelLive.SetTextContent(text)
	}
}

// placeChildren is splitTunnelView.ts's placeChildren, applying the DOM
// calls view.PlaceChildren plans (moveBefore is insertBefore here).
func placeChildren(parent *dom.Node, nodes []*dom.Node) {
	for _, op := range view.PlaceChildren(parent.ChildNodes(), nodes) {
		switch op.Kind {
		case view.ChildRemove:
			op.Node.Remove()
		case view.ChildMove, view.ChildInsert:
			var before *dom.Node
			if !op.AtEnd {
				before = op.Before
			}
			parent.InsertBefore(op.Node, before)
		}
	}
}

// drawSplitList groups and orders the rows. Runs on open, on search and as
// data arrives, never on a toggle.
func (p *Presenter) drawSplitList() {
	searching := clientkit.JSTrim(p.splitTunnelSearch.Value()) != ""
	catalogWorking := p.splitCatalogState == "loading" || p.splitCatalogState == "idle"
	p.splitTunnelList.SetAttribute("aria-busy", boolStr(!p.splitDescribed || catalogWorking))
	if !p.splitDescribed {
		p.splitTunnelList.ReplaceChildren(p.splitEmptyLine(p.t("common.loading"), true))
		p.announceSplit(p.t("settings.splitTunnel.apps.finding"))
		return
	}

	catalogKeys := []string{}
	for _, entry := range p.splitCatalog {
		key := view.SplitEntryKey(entry.ID, entry.Rule, p.splitPlatform)
		if _, ok := p.splitEntries[key]; !ok {
			p.splitEntries[key] = entry
		}
		catalogKeys = append(catalogKeys, key)
	}
	if p.splitConfig != nil {
		for _, rule := range p.splitConfig.Apps {
			key := "rule:" + view.SplitRuleKey(rule, p.splitPlatform)
			if _, ok := p.splitEntries[key]; !ok {
				p.splitEntries[key] = view.FallbackSplitEntry(rule, p.splitPlatform)
			}
		}
	}
	excludedSet := newSplitKeySet() // new Set([...splitConfigKeys, ...splitSession])
	for _, key := range p.splitConfigKeys.keys {
		excludedSet.add(key)
	}
	for _, key := range p.splitSession.keys {
		excludedSet.add(key)
	}
	groupsExcluded, groupsCatalog := view.GroupSplitRows(view.SplitGroupInput{
		Entries:  p.splitEntries,
		Pinned:   p.splitPinned,
		Excluded: excludedSet.keys,
		Catalog:  catalogKeys,
		Query:    p.splitTunnelSearch.Value(),
		Locale:   p.localeTag(),
	})

	nodes := []*dom.Node{}
	shown := []*SplitRow{}
	total := len(groupsExcluded) + len(groupsCatalog)
	addRows := func(keys []string) {
		for _, key := range keys {
			row := p.splitRowFor(key)
			shown = append(shown, row)
			nodes = append(nodes, row.row)
		}
	}
	if searching && total == 0 && !catalogWorking {
		nodes = append(nodes, p.splitEmptyLine(p.t("settings.splitTunnel.apps.noMatch", "query", view.IsolateAuto(clientkit.JSTrim(p.splitTunnelSearch.Value()))), false))
	} else {
		if len(groupsExcluded) > 0 || !searching {
			nodes = append(nodes, p.splitGroupTitle(p.t("settings.splitTunnel.apps.groupExcluded")))
			if len(groupsExcluded) == 0 {
				nodes = append(nodes, p.splitEmptyLine(p.t("settings.splitTunnel.apps.noneExcluded"), false))
			}
			addRows(groupsExcluded)
		}
		installed := p.t("settings.splitTunnel.apps.groupInstalled")
		if catalogWorking {
			nodes = append(nodes, p.splitGroupTitle(installed), p.splitEmptyLine(p.t("settings.splitTunnel.apps.finding"), true))
		} else if p.splitCatalogState == "failed" {
			nodes = append(nodes, p.splitGroupTitle(installed), p.splitEmptyLine(p.t("settings.splitTunnel.apps.listFailed"), false))
		} else if len(groupsCatalog) > 0 {
			nodes = append(nodes, p.splitGroupTitle(installed))
			addRows(groupsCatalog)
		} else if !searching && len(p.splitCatalog) == 0 {
			nodes = append(nodes, p.splitGroupTitle(installed), p.splitEmptyLine(p.t("settings.splitTunnel.apps.noneInstalled"), false))
		}
	}
	placeChildren(p.splitTunnelList, nodes)
	for _, row := range shown {
		p.syncSplitRow(row)
		p.observeIntersection(p.splitIconObserver, row.row)
	}
	switch {
	case catalogWorking:
		p.announceSplit(p.t("settings.splitTunnel.apps.finding"))
	case searching && total == 0:
		p.announceSplit(p.t("settings.splitTunnel.apps.noMatch", "query", clientkit.JSTrim(p.splitTunnelSearch.Value())))
	default:
		p.announceSplit(p.t("settings.splitTunnel.apps.found", "count", total))
	}
}

func (p *Presenter) splitRowFor(key string) *SplitRow {
	if existing := p.splitRows.get(key); existing != nil {
		return existing
	}
	entry := p.splitEntries[key]
	p.splitRowSeq++
	id := "splitApp" + strconv.Itoa(p.splitRowSeq)

	row := p.create("div")
	row.SetClassName("option-row option-row-toggle split-app-row")
	row.SetID(id)
	row.SetData("key", key)

	icon := p.create("span")
	icon.SetClassName("split-app-icon")
	icon.SetData("iconId", entry.ID)
	if entry.Kind == "dir" {
		icon.SetInnerHTML(splitFolderGlyph)
	} else {
		icon.SetInnerHTML(splitAppGlyph)
	}

	copyEl := p.create("span")
	copyEl.SetClassName("option-copy")
	titleLine := p.create("span")
	titleLine.SetClassName("option-title-line")
	name := p.create("label")
	name.SetClassName("option-title split-app-name")
	name.SetAttribute("for", id+"-switch")
	name.SetAttribute("dir", "auto")
	name.SetTextContent(entry.Name)
	titleLine.Append(name)
	if entry.Kind == "dir" {
		badge := p.create("span")
		badge.SetClassName("split-badge")
		badge.SetTextContent(p.t("settings.splitTunnel.apps.folder"))
		badge.SetTitle(p.t("settings.splitTunnel.apps.folderHint"))
		titleLine.Append(badge)
	}
	full := view.SplitEntryPath(entry)
	path := p.create("span")
	path.SetClassName("option-desc split-app-path")
	path.SetID(id + "-path")
	path.SetAttribute("dir", "ltr")
	path.SetTitle(full)
	path.SetData("full", full)
	path.SetTextContent(full)
	note := p.create("span")
	note.SetClassName("split-app-note")
	note.SetID(id + "-note")
	note.SetHidden(true)
	copyEl.Append(titleLine, path, note)

	toggle := p.create("input")
	toggle.SetType("checkbox")
	toggle.SetClassName("toggle-switch")
	toggle.SetID(id + "-switch")
	toggle.SetAttribute("aria-describedby", id+"-path "+id+"-note")
	row.Append(icon, copyEl, toggle)

	splitRow := &SplitRow{key: key, row: row, toggle: toggle, icon: icon, path: path, note: note}
	on(toggle, "click", func(e *dom.Event) {
		if p.splitBusy[key] {
			e.PreventDefault()
		}
	})
	on(toggle, "change", func(*dom.Event) {
		excluded := toggle.Checked()
		p.async(func() { p.toggleSplitApp(splitRow, excluded) })
	})
	p.splitRows.set(key, splitRow)
	return splitRow
}

func (p *Presenter) syncSplitRow(splitRow *SplitRow) {
	entry, ok := p.splitEntries[splitRow.key]
	if !ok {
		return
	}
	busy := p.splitBusy[splitRow.key]
	configured := p.splitConfigKeys.has(splitRow.key)
	if !busy {
		splitRow.toggle.SetChecked(configured)
	}
	// Where the service can't exclude apps, a row can still be switched off, just not on.
	apps := p.splitAppsInfo()
	blocked := apps != nil && apps.Blocking && !configured && !busy
	splitRow.toggle.SetDisabled(p.splitLoad != "loaded" || entry.Rule == "" || blocked)
	if busy {
		splitRow.row.SetAttribute("aria-busy", "true")
	} else {
		splitRow.row.RemoveAttribute("aria-busy")
	}
	invalid := p.splitInvalid[splitRow.key]
	if invalid != "" {
		splitRow.toggle.SetAttribute("aria-invalid", "true")
	} else {
		splitRow.toggle.RemoveAttribute("aria-invalid")
	}
	note := view.SplitRowNoteFor(entry, invalid, p.vt)
	text, tone := "", ""
	if note != nil {
		text, tone = note.Text, note.Tone
	}
	p.setSplitNote(splitRow.note, text, tone)
}

func (p *Presenter) syncSplitRows() {
	for _, splitRow := range p.splitRows.values() {
		p.syncSplitRow(splitRow)
	}
	p.renderSplitPaneState()
}

func (p *Presenter) toggleSplitApp(splitRow *SplitRow, excluded bool) {
	rule := p.splitEntries[splitRow.key].Rule
	if rule == "" || p.splitLoad != "loaded" {
		return
	}
	p.splitTouched = true
	p.splitBusy[splitRow.key] = true
	delete(p.splitInvalid, splitRow.key)
	p.syncSplitRow(splitRow)
	result := p.runSplitWrite("splitTunnelApp", func() (*splittunnel.Result, error) {
		return call[*splittunnel.Result](p, bridge.ChSetSplitTunnelApp, rule, excluded)
	})
	delete(p.splitBusy, splitRow.key)
	if result != nil && !result.OK {
		p.showSplitInvalid(result.Invalid, false)
	}
	p.syncSplitRows()
}

func (p *Presenter) onSplitRowsVisible(records []intersectionRecord) {
	for _, record := range records {
		if !record.isIntersecting {
			continue
		}
		splitRow := p.splitRows.get(record.target.DataOr("key"))
		if splitRow == nil || splitRow.row != record.target {
			continue
		}
		p.splitIconObserver.unobserve(record.target)
		p.fitSplitPath(splitRow.path)
		iconID := splitRow.icon.DataOr("iconId")
		if icon, ok := p.splitIcons[iconID]; ok {
			p.showSplitIcon(splitRow, icon)
		} else if iconID != "" {
			p.splitIconQueue.add(iconID)
		}
	}
	p.async(p.pumpSplitIcons)
}

// fitSplitPath trims the path from the middle until it fits, so the app's
// own folder and file stay readable.
//
// Without a layout engine the candidates can't be measured: clientWidth and
// the full path's scrollWidth come from the shell's last report for el, and
// each candidate's width is estimated in proportion to its length. When the
// shell never reported el, the path reads as fitting (Chrome's reading for a
// path that doesn't overflow) and stays whole.
func (p *Presenter) fitSplitPath(el *dom.Node) {
	full := el.DataOr("full")
	el.SetTextContent(full)
	g, ok := p.geom(el)
	if !ok || g.ClientWidth == 0 || g.ScrollWidth <= g.ClientWidth {
		return
	}
	fullLen := splitLen16(full)
	charWidth := g.ScrollWidth / float64(fullLen)
	fits := func(text string) bool { return float64(splitLen16(text))*charWidth <= g.ClientWidth }
	low := 8
	high := fullLen - 1
	best := view.MiddleEllipsis(full, float64(low))
	for low <= high {
		mid := (low + high) >> 1
		candidate := view.MiddleEllipsis(full, float64(mid))
		el.SetTextContent(candidate)
		if fits(candidate) {
			best = candidate
			low = mid + 1
		} else {
			high = mid - 1
		}
	}
	el.SetTextContent(best)
}

func (p *Presenter) showSplitIcon(splitRow *SplitRow, icon string) {
	if icon == "" || splitRow.icon.DataOr("loaded") == "true" {
		return
	}
	img := p.create("img")
	img.SetAttribute("alt", "")
	img.SetAttribute("width", "24")
	img.SetAttribute("height", "24")
	img.SetAttribute("decoding", "async")
	// The shell dispatches "error" on the img when it can't decode the icon.
	on(img, "error", func(*dom.Event) {
		splitRow.icon.SetData("loaded", "false")
		splitRow.icon.SetInnerHTML(splitAppGlyph)
	})
	img.SetAttribute("src", icon)
	splitRow.icon.ReplaceChildren(img)
	splitRow.icon.SetData("loaded", "true")
}

// splitTunnelIcon is a SplitTunnelIcon as getSplitTunnelIcons replies;
// Icon is read loosely (typeof item.icon === "string").
type splitTunnelIcon struct {
	Key  string `json:"key"`
	Icon any    `json:"icon"`
}

// pumpSplitIcons: one request at a time; the main process resolves icons
// serially anyway, so more would only queue there.
func (p *Presenter) pumpSplitIcons() {
	if p.splitIconsInFlight || p.splitIconQueue.size() == 0 {
		return
	}
	keys := p.splitIconQueue.keys
	batch := slices.Clone(keys[:min(len(keys), splitIconBatch)])
	for _, id := range batch {
		p.splitIconQueue.delete(id)
	}
	p.splitIconsInFlight = true
	icons, err := call[[]splitTunnelIcon](p, bridge.ChSplitTunnelGetIcons, batch)
	if err == nil {
		for _, item := range icons {
			if !slices.Contains(batch, item.Key) {
				continue
			}
			icon, _ := item.Icon.(string)
			if !strings.HasPrefix(icon, "data:image/") {
				icon = ""
			}
			p.splitIcons[item.Key] = icon
		}
	}
	p.splitIconsInFlight = false
	for _, id := range batch {
		if _, ok := p.splitIcons[id]; !ok {
			p.splitIcons[id] = ""
		}
	}
	for _, splitRow := range p.splitRows.values() {
		id := splitRow.icon.DataOr("iconId")
		if slices.Contains(batch, id) {
			p.showSplitIcon(splitRow, p.splitIcons[id])
		}
	}
	p.async(p.pumpSplitIcons)
}

// splitTunnelBrowseResult is SplitTunnelBrowseResult:
// {ok: true, entry} or {ok: false, reason: "ownImage" | "notAnApp"}.
type splitTunnelBrowseResult struct {
	OK     bool                 `json:"ok"`
	Entry  splittunnel.AppEntry `json:"entry"`
	Reason string               `json:"reason"`
}

func (p *Presenter) browseSplitApp() {
	if p.splitLoad != "loaded" {
		return
	}
	// The native file dialog runs in the main process behind splitTunnel:browseApp.
	picked, err := call[*splitTunnelBrowseResult](p, bridge.ChSplitTunnelBrowseApp)
	if err != nil {
		picked = nil
		p.showToast(p.reportError("splitTunnelBrowse", err, p.t("toggle.updateFailed")), 5000, false)
	}
	if picked == nil || !picked.OK || picked.Entry.Rule == "" {
		if picked != nil && !picked.OK {
			key := "settings.splitTunnel.browse.notAnApp"
			if picked.Reason == "ownImage" {
				key = "settings.splitTunnel.browse.ownImage"
			}
			p.showToast(p.t(key), 5000, false)
		} else if picked != nil {
			text := p.t("settings.splitTunnel.browse.notAnApp")
			if note := view.SplitRowNoteFor(picked.Entry, "", p.vt); note != nil {
				text = note.Text
			}
			p.showToast(text, 5000, false)
		}
		p.splitTunnelBrowseBtn.Focus()
		return
	}
	entry := picked.Entry
	key := view.SplitEntryKey(entry.ID, entry.Rule, p.splitPlatform)
	name := view.IsolateAuto(entry.Name)
	p.splitTouched = true
	if !p.splitRows.has(key) {
		p.splitEntries[key] = entry
	}
	pinned := []string{key}
	for _, k := range p.splitPinned {
		if k != key {
			pinned = append(pinned, k)
		}
	}
	p.splitPinned = pinned
	p.splitSession.add(key)
	p.splitTunnelSearch.SetValue("")
	p.drawSplitList()
	splitRow := p.splitRowFor(key)
	p.setScrollTop(p.splitTunnelPane, 0, "")
	splitRow.toggle.Focus()
	if p.splitConfigKeys.has(key) {
		p.showToast(p.t("settings.splitTunnel.apps.already", "name", name), 4000, true)
		return
	}
	splitRow.toggle.SetChecked(true)
	p.toggleSplitApp(splitRow, true)
	if !p.splitConfigKeys.has(key) {
		return
	}
	added := "settings.splitTunnel.apps.addedOff"
	if p.splitConfig != nil && p.splitConfig.Enabled {
		added = "settings.splitTunnel.apps.added"
	}
	p.showToast(p.t(added, "name", name), 4000, true)
}

func (p *Presenter) syncSplitStatus(status *StatusResponse) {
	var live *view.SplitStatusSummary
	if status != nil {
		live = view.SplitStatusOf(status.Raw)
	}
	if live != nil &&
		(p.splitLive == nil ||
			live.Pending != p.splitLive.Pending ||
			live.UnavailableReason != p.splitLive.UnavailableReason ||
			live.CidrsDropped != p.splitLive.CidrsDropped) {
		p.splitLive = live
		if p.splitLoad == "loaded" {
			p.renderSplitSection()
		}
	}
	if p.splitLoad == "unreachable" && p.nowMs()-p.splitLoadAt > splitReloadMs {
		p.async(p.loadSplitTunnel)
	}
}
