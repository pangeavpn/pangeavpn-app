package ui

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/intl"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/driftmap"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// index.ts lines 4221–5462: status rendering and polling, theme/accent/
// region style, messages and toasts, the server list and region picker,
// collapsible sections, and the closing `void init()`. Also flags.ts's
// buildFlag and driftMap.ts's buildDriftMap, which index.ts imports.

// Display names for the active-transport pill: mode names that match the
// picker and read the same in every locale, so they are not translated.
var transportLabels = map[string]string{
	"tectonic":    "Tectonic",
	"cloak":       "Decoy",
	"naive":       "Browser",
	"reality":     "Stealth",
	"shadowsocks": "Scramble",
	"hysteria2":   "QUIC",
	"anytls":      "Padded",
	"tuic":        "HTTP/3",
	"wss":         "WebSocket",
	"cdn":         "CDN",
	"cdnws":       "CDN Sealed",
	"snowflake":   "Snowflake",
	"wireguard":   "WireGuard",
}

// The status block for whichever transport is currently active, so the pill
// reflects the live transport rather than always Cloak.
const emDash = "—"

const minConnectingMs = 600

// 4Hz while a transition is in flight, so a state change lands on screen
// almost immediately; 1Hz once settled, so the session clock ticks in seconds.
const (
	pollFastMs = 250
	pollIdleMs = 1000
	// Nobody is watching a hidden window, so it keeps the old lazier cadence.
	pollHiddenMs = 2000
	pollMaxMs    = 10000
)

// The daemon reports CONNECTED before the last of the teardown/route work is
// done, so the fast cadence outlives the transition that triggered it.
const pollFastTrailingMs = 3000

// How long the UI will present a disconnect the daemon has not confirmed. Past
// this the truth wins, however unwelcome — a lie that never expires is worse.
const optimisticDisconnectMs = 12000

const (
	recentRegionsKey = "pangea:recentRegions"
	slotCount        = 2
)

type stateF struct {
	lastTransitionAt float64
	// pollTimer is 0 for null (loop timer handles start at 1).
	pollTimer int
	// Fast only while something is actually moving. A settled tunnel changes state
	// when the user asks it to, so 4Hz idle polling buys nothing.
	pollBackoff float64

	// Set the instant Stop or Disconnect is pressed, so the user is out of the
	// tunnel on screen before the daemon has finished tearing it down.
	disconnectingVisual   bool
	disconnectRequestedAt float64

	// The 2s status poll samples straight past a connect/switch's transient
	// states, so while we are driving one the hero follows the operation, not the poll.
	connectingVisual bool
	// The daemon has left CONNECTED since this connect/switch began, so the next
	// CONNECTED poll is the new session, not a stale sample of the old one.
	connectOpSawTransition bool

	// Wall-clock start of the current session, derived in the renderer — the
	// daemon does not report uptime.
	connectedSince *float64

	// The offline hold resolves without a click, so the corner message must follow
	// the poll: "no internet" while it lasts, Connected/Disconnected once it lands.
	offlineResolutionPending bool

	// "" is null: syncInspectedNotice only ever compares it with a non-empty issuer.
	inspectNoticeShownFor string

	tailscaleDnsNoticeShown   bool
	dismissTailscaleDnsNotice func()

	currentAccent      string
	currentRegionStyle string

	clearActiveConnectionMessages func()
	// Identity of clearActiveConnectionMessages (Go funcs do not compare):
	// the sequence number of the cleanup it holds, 0 when nil.
	clearActiveConnectionMessagesSeq int
	connectionMessagesSeq            int

	serverRefreshGeneration float64

	visibleRegions []*view.Region
	recentRegions  []string
	// Set only when the user opened a region and chose a node by hand; otherwise
	// the lowest-load node is picked fresh on every connect.
	pinnedNodeId    string
	expandedRegions map[string]bool
}

func (p *Presenter) moduleF() {
	p.lastTransitionAt = 0
	p.pollTimer = 0
	p.pollBackoff = 0
	p.disconnectingVisual = false
	p.disconnectRequestedAt = 0
	p.connectingVisual = false
	p.connectOpSawTransition = false
	p.connectedSince = nil
	p.offlineResolutionPending = false
	p.inspectNoticeShownFor = ""
	p.tailscaleDnsNoticeShown = false
	p.dismissTailscaleDnsNotice = nil
	p.currentAccent = view.ResolveAccent(nil)
	p.currentRegionStyle = view.ResolveRegionStyle(nil)
	p.clearActiveConnectionMessages = nil
	p.serverRefreshGeneration = 0
	p.visibleRegions = []*view.Region{}
	p.recentRegions = p.readRecentRegions()
	p.pinnedNodeId = ""
	p.expandedRegions = map[string]bool{}

	p.async(p.init)
}

// setHeadline: the {x} placeholder lets each locale put the stressed word where
// its own grammar needs it, without putting markup in the catalogues.
func (p *Presenter) setHeadline(state string) {
	parts := strings.Split(p.t("hero.headline."+state), "{x}")
	before, after := parts[0], ""
	if len(parts) > 1 {
		after = parts[1]
	}
	strong := p.create("strong")
	strong.SetTextContent(p.t("hero.emphasis." + state))
	// Every render sets it, once a second while the status is polled: the
	// same words are not a change (dom.SetChildren).
	p.heroHeadline.SetChildren(p.doc.CreateTextNode(before), strong, p.doc.CreateTextNode(after))
}

// inTransition: is the connection moving, either really or as far as the user can see?
func (p *Presenter) inTransition() bool {
	return p.connectingVisual ||
		p.disconnectingVisual ||
		p.connectInFlight ||
		p.serverWorking ||
		p.currentDaemonState == "CONNECTING" ||
		p.currentDaemonState == "DISCONNECTING"
}

func (p *Presenter) nextPollDelay() float64 {
	// Hidden means the tray is the only thing on screen, and main polls that
	// itself — visibilitychange forces a fresh sample the moment we come back.
	if p.hidden {
		return pollHiddenMs
	}
	if p.inTransition() {
		p.lastTransitionAt = p.nowMs()
		return pollFastMs
	}
	if p.nowMs()-p.lastTransitionAt < pollFastTrailingMs {
		return pollFastMs
	}
	return pollIdleMs
}

func (p *Presenter) schedulePoll() {
	delay := p.pollBackoff
	if !(p.pollBackoff > 0) {
		delay = p.nextPollDelay()
	}
	p.pollTimer = p.setTimeout(func() {
		p.async(func() {
			p.pollTimer = 0
			// refreshStatus swallows its own errors and reports null; treat that as the
			// failure the backoff was always meant to respond to.
			status := p.refreshStatus()
			if status != nil {
				p.pollBackoff = 0
			} else {
				p.pollBackoff = math.Min(math.Max(p.pollBackoff*2, pollIdleMs), pollMaxMs)
			}
			p.ac.NotifyStatusTick()
			p.schedulePoll()
		})
	}, delay)
}

// pollNow collapses the wait when something has just changed, so a click is not
// left sitting behind an idle-cadence timer that was scheduled before it.
func (p *Presenter) pollNow() {
	p.lastTransitionAt = p.nowMs()
	if p.pollTimer == 0 {
		return
	}
	p.clearTimeout(p.pollTimer)
	p.pollTimer = 0
	p.async(func() {
		p.refreshStatus()
		p.ac.NotifyStatusTick()
		p.schedulePoll()
	})
}

func (p *Presenter) beginOptimisticDisconnect() {
	p.disconnectingVisual = true
	p.disconnectRequestedAt = p.nowMs()
	p.pollNow()
	p.connectingVisual = false
	p.connectedSince = nil
	p.renderDisconnectedState()
	p.updateControlStates()
}

func (p *Presenter) renderDisconnectedState() {
	p.heroCard.SetData("state", "DISCONNECTED")
	p.doc.Body().SetData("state", "DISCONNECTED")
	p.stateEl.SetTextContent(p.t("state.DISCONNECTED"))
	p.detailEl.SetTextContent("")
	p.detailEl.SetTitle("")
	p.setHeadline("DISCONNECTED")
	p.serverConnectBtn.SetHidden(false)
	p.serverDisconnectBtn.SetHidden(true)
}

// holdingOptimisticDisconnect is true while the optimistic view still stands:
// the daemon has not yet agreed, and the grace window has not run out.
func (p *Presenter) holdingOptimisticDisconnect(state string) bool {
	if !p.disconnectingVisual {
		return false
	}
	if state == "DISCONNECTED" {
		p.disconnectingVisual = false
		return false
	}
	if p.nowMs()-p.disconnectRequestedAt > optimisticDisconnectMs {
		p.disconnectingVisual = false
		return false
	}
	return true
}

func (p *Presenter) showConnectingState() float64 {
	// A new Connect supersedes any Stop still waiting on its daemon confirmation.
	p.disconnectingVisual = false
	p.connectingVisual = true
	p.connectOpSawTransition = false
	// Switching servers starts a brand-new session — don't carry over the old
	// elapsed time while the new one connects.
	p.connectedSince = nil
	p.renderConnectingState()
	p.pollNow()
	return p.nowMs()
}

func (p *Presenter) renderConnectingState() {
	p.heroCard.SetData("state", "CONNECTING")
	p.doc.Body().SetData("state", "CONNECTING")
	p.stateEl.SetTextContent(p.t("state.CONNECTING"))
	p.detailEl.SetTextContent("")
	p.detailEl.SetTitle("")
	p.setHeadline("CONNECTING")
}

// settleConnectingState holds a fast connect/switch on CONNECTING long enough
// to read as a transition. Only ever delays the render; a slower op waits not
// at all. Task only.
func (p *Presenter) settleConnectingState(startedAt float64) {
	remaining := minConnectingMs - (p.nowMs() - startedAt)
	if remaining > 0 {
		p.sleep(remaining)
	}
	p.connectingVisual = false
}

func (p *Presenter) renderSessionClock() {
	if p.connectedSince == nil {
		p.factSessionEl.SetTextContent(emDash)
		return
	}
	total := math.Max(0, math.Floor((p.nowMs()-*p.connectedSince)/1000))
	hours := math.Floor(total / 3600)
	minutes := math.Floor(math.Mod(total, 3600) / 60)
	seconds := math.Mod(total, 60)
	pad := func(n float64) string {
		s := jsNum(n)
		for len(s) < 2 {
			s = "0" + s
		}
		return s
	}
	if hours > 0 {
		p.factSessionEl.SetTextContent(jsNum(hours) + ":" + pad(minutes) + ":" + pad(seconds))
	} else {
		p.factSessionEl.SetTextContent(pad(minutes) + ":" + pad(seconds))
	}
}

func (p *Presenter) announceOfflineTransition(showOffline bool, daemonState string) {
	opInFlight := p.connectInFlight || p.serverWorking || p.disconnectingVisual
	if showOffline {
		// Idle-disconnected with no internet promises nothing, so no held message.
		if daemonState == "DISCONNECTED" {
			p.offlineResolutionPending = false
			return
		}
		if !p.offlineResolutionPending && !opInFlight {
			p.setUiMessage(p.t("connect.offline"))
		}
		p.offlineResolutionPending = true
		return
	}
	if !p.offlineResolutionPending || opInFlight {
		return
	}
	if daemonState == "CONNECTED" {
		p.offlineResolutionPending = false
		p.setUiMessage(p.t("connect.connected"))
	} else if daemonState == "DISCONNECTED" {
		p.offlineResolutionPending = false
		p.setUiMessage(p.t("connect.disconnected"))
	}
}

func (p *Presenter) renderStatus(status *StatusResponse) {
	p.latestStatus = status
	p.currentDaemonState = status.State

	// Beats connectingVisual: Stop was pressed after Connect, so it is the newer
	// instruction, and a teardown in progress is already "off" to the user.
	optimisticallyOff := p.holdingOptimisticDisconnect(status.State)

	// Once the daemon has left CONNECTED and come back, the tunnel is up — stop
	// pinning the hero to CONNECTING while the IPC reply is still in flight.
	if p.connectingVisual && !optimisticallyOff {
		if status.State != "CONNECTED" {
			p.connectOpSawTransition = true
		} else if p.connectOpSawTransition {
			p.connectingVisual = false
		}
	}

	// The OS says there is no internet: label it plainly and let CSS tone down the
	// ERROR styling via [data-offline], rather than reading as a failing connect.
	showOffline := isTrue(status.Offline) && !optimisticallyOff && !p.connectingVisual
	p.doc.Body().SetData("offline", boolStr(showOffline))
	p.heroCard.SetData("offline", boolStr(showOffline))
	p.announceOfflineTransition(showOffline, status.State)

	// A poll landing mid-switch must not yank the hero back off CONNECTING.
	if optimisticallyOff {
		p.renderDisconnectedState()
	} else if p.connectingVisual {
		p.renderConnectingState()
	} else {
		// Also covers DISCONNECTED: after a reinstall the daemon can re-arm a
		// Lockdown lock and sit idle with the kill switch on.
		killSwitchHolding := !showOffline &&
			isTrue(status.KillSwitchActive) &&
			status.State != "CONNECTED" &&
			status.State != "CONNECTING"
		if showOffline {
			p.stateEl.SetTextContent(p.t("state.NO_INTERNET"))
		} else if killSwitchHolding {
			p.stateEl.SetTextContent(p.t("state.KILL_SWITCH"))
		} else {
			p.stateEl.SetTextContent(p.t("state." + status.State))
		}
		if killSwitchHolding {
			if p.lockdownLocal {
				p.detailEl.SetTextContent(p.t("hero.killSwitchLockdown"))
			} else {
				p.detailEl.SetTextContent(p.t("hero.killSwitchBlocking"))
			}
		} else {
			p.detailEl.SetTextContent(status.Detail)
		}
		p.detailEl.SetTitle(status.Detail)
		shown := status.State
		if killSwitchHolding {
			shown = "KILL_SWITCH"
		}
		p.heroCard.SetData("state", shown)
		p.doc.Body().SetData("state", shown)
		p.setHeadline(shown)
	}

	// Throughput stats
	connected := status.State == "CONNECTED" && !optimisticallyOff
	wg := status.Wireguard
	// While pinned to CONNECTING, a CONNECTED sample is the old session's; the
	// clock starts when the pin releases so it never counts under "Connecting".
	if connected && !p.connectingVisual {
		if p.connectedSince == nil {
			now := p.nowMs()
			p.connectedSince = &now
		}
	} else {
		p.connectedSince = nil
	}
	orZero := func(v *float64) float64 {
		if v == nil {
			return 0
		}
		return *v
	}
	if connected {
		p.rxBytesEl.SetTextContent(p.formatBytes(orZero(wg.BytesIn)))
		p.txBytesEl.SetTextContent(p.formatBytes(orZero(wg.BytesOut)))
	} else {
		p.rxBytesEl.SetTextContent(emDash)
		p.txBytesEl.SetTextContent(emDash)
	}
	// Mid-connect, name the candidate the cascade is trying; the trailing
	// ellipsis marks it as an attempt rather than an established session.
	viaLabel := emDash
	if status.ActiveTransport != "" {
		viaLabel = status.ActiveTransport
		if label, ok := transportLabels[status.ActiveTransport]; ok {
			viaLabel = label
		}
	} else if status.ConnectingTransport != "" {
		viaLabel = status.ConnectingTransport
		if label, ok := transportLabels[status.ConnectingTransport]; ok {
			viaLabel = label
		}
		viaLabel += "…"
	}
	p.factViaEl.SetTextContent(viaLabel)
	// A post-quantum keyed tunnel looks like any other; the chip is its only tell.
	p.heroPq.SetHidden(!(connected && isTrue(wg.PostQuantum)))
	p.heroSplit.SetHidden(!view.SplitChipVisible(connected, status.Raw))
	issuer := ""
	if connected {
		issuer = interceptorOf(status)
	}
	p.syncInspectedNotice(issuer, connected)
	p.syncTailscaleDnsNotice(connected && isTrue(status.TailscaleDNS), status.State == "DISCONNECTED")
	p.syncSplitStatus(status)
	p.renderSessionClock()

	// Recovery toast — cloak was down last poll, now it's back
	if p.lastCloakWasDown && status.Cloak.Running && connected {
		p.showToast(p.t("connect.recovered"), 5000, false)
	}
	p.lastCloakWasDown = !status.Cloak.Running && connected

	// An idle armed kill switch needs the escape hatch too, but only with
	// Lockdown off — with it on, Disconnect would just keep the lock.
	killSwitchIdleArmed := !optimisticallyOff &&
		isTrue(status.KillSwitchActive) &&
		status.State != "CONNECTED" &&
		status.State != "CONNECTING"
	showDisconnect := !optimisticallyOff &&
		(connected ||
			status.State == "CONNECTING" ||
			status.State == "ERROR" ||
			(killSwitchIdleArmed && !p.lockdownLocal))
	p.serverConnectBtn.SetHidden(showDisconnect)
	p.serverDisconnectBtn.SetHidden(!showDisconnect)

	if !optimisticallyOff {
		p.reconcileUiMessage(status.State)
	}

	p.refreshEntrySlot()
	p.updateControlStates()
	p.updateBusyIndicator()
}

// interceptorOf: the issuer a TLS-inspecting filter signed the active route's
// certificate with, if any: only wss and the CDN routes accept one.
func interceptorOf(status *StatusResponse) string {
	switch status.ActiveTransport {
	case "wss":
		return status.WSS.Interceptor
	case "cdn":
		return status.CDN.Interceptor
	case "cdnws":
		return status.CDNWS.Interceptor
	default:
		return ""
	}
}

// syncInspectedNotice: a filter the user trusts may carry the tunnel, but never
// silently: a chip while it does, and a toast the first time each session.
func (p *Presenter) syncInspectedNotice(issuer string, connected bool) {
	p.heroInspect.SetHidden(issuer == "")
	if issuer != "" {
		note := p.t("hero.inspected", "issuer", issuer)
		p.heroInspect.SetTitle(note)
		p.heroInspect.SetAttribute("aria-label", note)
		if p.inspectNoticeShownFor != issuer {
			p.inspectNoticeShownFor = issuer
			p.showToast(p.t("connect.inspected", "issuer", issuer), 12000, "notice")
		}
	} else if !connected {
		p.inspectNoticeShownFor = ""
	}
}

// syncTailscaleDnsNotice: the user's own Tailscale may answer DNS in place of
// the VPN, but never silently: a chip while it does, and a toast the first
// time each session, which goes early when it stops.
func (p *Presenter) syncTailscaleDnsNotice(active, sessionOver bool) {
	p.heroTailscaleDns.SetHidden(!active)
	if active && !p.tailscaleDnsNoticeShown {
		p.tailscaleDnsNoticeShown = true
		p.dismissTailscaleDnsNotice = p.showToast(p.t("hero.tailscaleDns"), 12000, "info")
	} else if !active {
		if p.dismissTailscaleDnsNotice != nil {
			p.dismissTailscaleDnsNotice()
		}
		p.dismissTailscaleDnsNotice = nil
		if sessionOver {
			p.tailscaleDnsNoticeShown = false
		}
	}
}

func (p *Presenter) renderLogs(entries []LogEntry) {
	// Only follow the tail if the user was already reading it — otherwise a
	// 2s poll yanks them away from whatever they scrolled back to see.
	// Without reported layout: a short log at rest is at its bottom.
	g, known := p.geom(p.logsEl)
	wasNearBottom := !known || g.ScrollHeight-g.ScrollTop-g.ClientHeight < 40
	if len(entries) > 300 {
		entries = entries[len(entries)-300:]
	}
	lines := make([]string, len(entries))
	for i, entry := range entries {
		date := "Invalid Date"
		if !math.IsNaN(entry.Ts) && !math.IsInf(entry.Ts, 0) {
			date = intl.TimeMedium(p.localeTag(), time.UnixMilli(int64(entry.Ts)))
		}
		lines[i] = "[" + date + "] " + clientkit.JSToUpper(entry.Level) + " " + entry.Source + ": " + entry.Msg
	}

	p.logsEl.SetTextContent(strings.Join(lines, "\n"))
	if wasNearBottom {
		// scrollHeight as last reported (0 when unknown).
		p.glideTo(p.logsEl, g.ScrollHeight)
	}
}

func (p *Presenter) initTheme() {
	stored, ok := p.getItem(themeStorageKey)
	theme := "light"
	if !ok || stored == "dark" {
		theme = "dark"
	}
	p.applyTheme(theme)
}

func (p *Presenter) applyTheme(theme string) {
	p.doc.DocumentElement().SetData("theme", theme)
	p.doc.Body().SetData("theme", theme)
	for _, btn := range p.themeToggleBtns {
		if theme == "dark" {
			btn.SetTextContent("☀")
		} else {
			btn.SetTextContent("☽")
		}
		btn.SetAttribute("aria-pressed", boolStr(theme == "dark"))
	}

	p.setItem(themeStorageKey, theme)
}

func (p *Presenter) accentLabel(name string) string {
	return p.t("settings.appearance.color." + name)
}

func (p *Presenter) initAccent() {
	var stored any
	if v, ok := p.getItem(accentStorageKey); ok {
		stored = v
	}

	p.applyAccent(view.ResolveAccent(stored))
}

// applyAccent overrides the :root defaults in styles.css; the per-theme alphas
// there are derived from --accent-rgb, so they follow along.
func (p *Presenter) applyAccent(accent string) {
	p.currentAccent = accent
	var theme view.AccentTheme
	for _, a := range view.AccentThemes {
		if a.Name == accent {
			theme = a
			break
		}
	}
	root := p.doc.DocumentElement()
	root.StyleSet("--accent-rgb", theme.RGB)
	root.StyleSet("--accent-hover", theme.Hover)

	if p.accentSwatches != nil {
		for _, btn := range p.accentSwatches.QuerySelectorAll(".accent-swatch") {
			btn.SetAttribute("aria-pressed", boolStr(btn.DataOr("accent") == accent))
		}
	}
	p.setAppearanceValue.SetTextContent(p.appearanceSummary())
	p.syncDockIconAccent(accent)

	p.setItem(accentStorageKey, accent)
}

// syncDockIconAccent: the Dock icon follows the accent (macOS only); main
// ignores a repeat.
func (p *Presenter) syncDockIconAccent(accent string) {
	if p.platform != "darwin" {
		return
	}
	p.fire(bridge.ChSetIconAccent, accent)
}

func (p *Presenter) initAccentPicker() {
	if p.accentSwatches == nil {
		return
	}
	p.accentSwatches.ReplaceChildren()

	for _, name := range view.AccentNames() {
		btn := p.create("button")
		btn.SetType("button")
		btn.SetClassName("accent-swatch")
		btn.SetData("accent", name)
		btn.StyleSet("--swatch", view.SwatchColor(name))
		btn.SetAttribute("aria-pressed", boolStr(name == p.currentAccent))
		btn.SetAttribute("aria-label", p.accentLabel(name))
		btn.SetTitle(p.accentLabel(name))
		onClick(btn, func() { p.applyAccent(name) })
		p.accentSwatches.Append(btn)
	}

	p.setAppearanceValue.SetTextContent(p.appearanceSummary())
}

// ── Region list style ──────────────────────────────────────

func (p *Presenter) regionStyleLabel(style string) string {
	return p.t("settings.appearance.regionStyle." + style)
}

func (p *Presenter) appearanceSummary() string {
	return p.accentLabel(p.currentAccent) + " · " + p.regionStyleLabel(p.currentRegionStyle)
}

func (p *Presenter) initRegionStyle() {
	var stored any
	if v, ok := p.getItem(regionStyleStorageKey); ok {
		stored = v
	}
	p.applyRegionStyle(view.ResolveRegionStyle(stored))
}

func (p *Presenter) applyRegionStyle(style string) {
	p.currentRegionStyle = style
	root := p.doc.DocumentElement()
	root.SetData("regionStyle", style)
	// Labels some layouts draw from CSS (content: var(--…)), so they stay translated.
	root.StyleSet("--region-current-label", clientkit.JSONQuote(p.t("hero.yourLocation")))
	root.StyleSet("--region-column-location", clientkit.JSONQuote(p.t("serverPicker.columnLocation")))
	root.StyleSet("--region-column-load", clientkit.JSONQuote(p.t("serverPicker.columnLoad")))
	if style == "drawer" {
		p.serverPickerLabel.SetTextContent(p.t("hero.changeLocation"))
	} else {
		p.serverPickerLabel.SetTextContent(p.t("hero.allRegions"))
	}

	if p.regionStyleOptions != nil {
		for _, btn := range p.regionStyleOptions.QuerySelectorAll(".region-style-option") {
			btn.SetAttribute("aria-checked", boolStr(btn.DataOr("style") == style))
		}
	}
	p.setAppearanceValue.SetTextContent(p.appearanceSummary())
	// The drawer changes whether the full-list button can hide, so re-sync once regions exist.
	if len(p.visibleRegions) > 0 {
		p.syncServerPicker()
	}

	p.setItem(regionStyleStorageKey, style)
}

// Thumbnail of each layout, drawn on a 40×28 grid in currentColor.
var regionStyleGlyphs = map[string]string{
	"tiles":   `<rect x="2" y="4" width="17" height="20" rx="3"/><rect x="21" y="4" width="17" height="20" rx="3"/><rect x="5" y="7" width="6" height="4" rx="1" fill="currentColor"/><rect x="24" y="7" width="6" height="4" rx="1" fill="currentColor"/><path d="M5 19h9M24 19h9"/>`,
	"classic": `<rect x="2" y="3" width="36" height="9" rx="3"/><rect x="2" y="16" width="36" height="9" rx="3"/><rect x="5" y="6" width="5" height="3" rx="0.8" fill="currentColor"/><rect x="5" y="19" width="5" height="3" rx="0.8" fill="currentColor"/><path d="M13 7.5h12M13 20.5h12"/>`,
	"ledger":  `<path d="M2 5h36M2 12h36M2 19h36M2 26h36"/><rect x="3" y="7.5" width="3" height="2" fill="currentColor"/><path d="M9 8.5h12M9 15.5h12M9 22.5h12M29 8.5h7M29 15.5h7M29 22.5h7"/>`,
	"chips":   `<rect x="2" y="4" width="20" height="9" rx="4.5" fill="currentColor" fill-opacity="0.35"/><rect x="24" y="4" width="14" height="9" rx="4.5"/><rect x="6" y="16" width="16" height="9" rx="4.5"/><rect x="24" y="16" width="11" height="9" rx="4.5"/>`,
	"sheet":   `<path d="M2 26V10a4 4 0 0 1 4-4h28a4 4 0 0 1 4 4v16"/><path d="M17 3h6"/><circle cx="8" cy="13" r="2" fill="currentColor"/><circle cx="8" cy="21" r="2" fill="currentColor"/><path d="M12 13h14M12 21h14M12 17h24"/>`,
	"poster":  `<rect x="2" y="3" width="36" height="10" rx="3" fill="currentColor" fill-opacity="0.3"/><rect x="2" y="15" width="36" height="10" rx="3" fill="currentColor" fill-opacity="0.15"/><path d="M6 8h12M6 20h10M31 7v2M33 7v2M31 19v2M33 19v2"/>`,
	"drawer":  `<rect x="2" y="3" width="36" height="22" rx="3"/><path d="M22 3v22"/><circle cx="9" cy="12" r="3.5"/><path d="M26 8h9M26 13h9M26 18h9"/>`,
}

func (p *Presenter) initRegionStylePicker() {
	if p.regionStyleOptions == nil {
		return
	}
	p.regionStyleOptions.ReplaceChildren()
	for _, style := range view.RegionStyles {
		btn := p.create("button")
		btn.SetType("button")
		btn.SetClassName("region-style-option")
		btn.SetData("style", style)
		btn.SetAttribute("role", "radio")
		btn.SetAttribute("aria-checked", boolStr(style == p.currentRegionStyle))
		glyph := p.createSVG("svg")
		glyph.SetAttribute("viewBox", "0 0 40 28")
		glyph.SetAttribute("fill", "none")
		glyph.SetAttribute("stroke", "currentColor")
		glyph.SetAttribute("stroke-width", "1.4")
		glyph.SetAttribute("stroke-linecap", "round")
		glyph.SetAttribute("aria-hidden", "true")
		glyph.SetInnerHTML(regionStyleGlyphs[style])
		name := p.create("span")
		name.SetClassName("region-style-name")
		name.SetTextContent(p.regionStyleLabel(style))
		btn.Append(glyph, name)
		onClick(btn, func() { p.applyRegionStyle(style) })
		p.regionStyleOptions.Append(btn)
	}
}

func (p *Presenter) setUiMessage(message string) {
	p.uiMessageEl.SetTextContent(message)
}

// flowMessages describe an operation that has ended; anything else (a real
// error string) is sticky until the user acts, so reconciliation skips it.
func (p *Presenter) flowMessages() map[string]bool {
	set := map[string]bool{}
	for _, m := range []string{
		"",
		p.t("connect.cancelled"),
		p.t("connect.disconnecting"),
		p.t("connect.provisioning"),
		p.t("connect.switching"),
		p.t("connect.connected"),
		p.t("connect.failed"),
		p.t("connect.switchFailed"),
		p.t("connect.offline"),
		p.t("connect.stillConnecting"),
		p.t("connect.takingLonger"),
		p.t("connect.stillWorking"),
		p.t("common.retrying"),
	} {
		set[m] = true
	}
	return set
}

// reconcileUiMessage: a flow writes #uiMessage once and finishes; nothing
// re-checked it, so a "cancelled" could sit under a tunnel the daemon later
// brought up on its own.
func (p *Presenter) reconcileUiMessage(state string) {
	if p.connectInFlight || p.serverWorking || p.connectingVisual {
		return
	}
	current := p.uiMessageEl.TextContent()
	if !p.flowMessages()[current] {
		return
	}

	if state == "CONNECTED" && p.ac.UserIntent() != "disconnected" {
		if current != p.t("connect.connected") {
			p.setUiMessage(p.t("connect.connected"))
		}
		return
	}
	// "cancelled" stays while disconnected: it truthfully names how it ended.
	var lies []string
	if state == "DISCONNECTED" {
		lies = []string{p.t("connect.connected"), p.t("connect.disconnecting"), p.t("connect.provisioning"), p.t("connect.switching")}
	} else if state == "ERROR" {
		lies = []string{p.t("connect.connected")}
	}
	if slices.Contains(lies, current) {
		p.setUiMessage("")
	}
}

func (p *Presenter) startConnectionProgressMessages() func() {
	if p.clearActiveConnectionMessages != nil {
		p.clearActiveConnectionMessages()
	}
	clearScheduled := view.ScheduleConnectionMessages(
		[3]string{p.t("connect.stillConnecting"), p.t("connect.takingLonger"), p.t("connect.stillWorking")},
		p.setUiMessage,
		func(callback func(), delayMs int) int { return p.setTimeout(callback, float64(delayMs)) },
		func(timer int) { p.clearTimeout(timer) },
	)
	p.connectionMessagesSeq++
	seq := p.connectionMessagesSeq
	cleanup := func() {
		clearScheduled()
		// clearActiveConnectionMessages === cleanup
		if p.clearActiveConnectionMessages != nil && p.clearActiveConnectionMessagesSeq == seq {
			p.clearActiveConnectionMessages = nil
			p.clearActiveConnectionMessagesSeq = 0
		}
	}
	p.clearActiveConnectionMessages = cleanup
	p.clearActiveConnectionMessagesSeq = seq
	return cleanup
}

// showToast. tone: false for an error, true for a success, "notice" for
// something the user should know, "info" for something that is as they set it
// up. Returns what takes the toast away early.
func (p *Presenter) showToast(message string, durationMs float64, tone any) func() {
	container := p.byID("toastContainer")
	if container == nil {
		return func() {}
	}

	toast := p.create("div")
	switch tone {
	case "notice":
		toast.SetClassName("toast toast-notice")
	case "info":
		toast.SetClassName("toast toast-info")
	case true:
		toast.SetClassName("toast toast-success")
	default:
		toast.SetClassName("toast")
	}
	toast.SetTextContent(message)
	container.AppendChild(toast)

	hoverTimer := 0
	dismissed := false
	var autoTimer int
	var removeTrackPointer func()

	var dismiss func()
	dismiss = func() {
		if dismissed {
			return
		}
		dismissed = true
		p.clearTimeout(autoTimer)
		p.clearTimeout(hoverTimer)
		removeTrackPointer()
		toast.AddClass("toast-out")
		remove := func() { toast.Remove() }
		toast.AddEventListenerOnce("animationend", func(*dom.Event) { remove() })
		// No CSS engine: animationend lands when .toast-out's 0.3s toast-out
		// animation (styles.css) would end.
		p.setTimeout(func() { toast.DispatchEvent(dom.NewEvent("animationend", true)) }, cssEnd(300))
		// Fallback: a backgrounded/throttled renderer may never fire animationend.
		p.setTimeout(remove, 500)
	}

	// The toast ignores the pointer so the UI underneath stays clickable, which
	// rules out pointerenter — hit-test the pointer against its box instead.
	// Without reported layout the box is unknown: never hovering.
	trackPointer := func(event *dom.Event) {
		box, known := p.geom(toast)
		over := known &&
			event.ClientX >= box.Left &&
			event.ClientX <= box.Right &&
			event.ClientY >= box.Top &&
			event.ClientY <= box.Bottom

		if over {
			if hoverTimer == 0 {
				hoverTimer = p.setTimeout(dismiss, toastHoverDismissMs)
			}
			return
		}

		p.clearTimeout(hoverTimer)
		hoverTimer = 0
	}

	autoTimer = p.setTimeout(dismiss, durationMs)
	removeTrackPointer = p.doc.Root.Listen("pointermove", trackPointer)
	return dismiss
}

func (p *Presenter) updateBusyIndicator() {
	p.updateControlStates()
}

func (p *Presenter) updateAuthUI() {
	if p.authState.Authenticated {
		p.showAppShell()
		p.loginBtn.SetHidden(true)
		p.menuDevicesBtn.SetHidden(false)
		p.serverPanel.SetHidden(false)
	} else {
		// Close any overlay left open over the sign-in screen — otherwise it stays
		// visible on top, and deactivateOverlay never gets to clear inert either.
		if p.settingsOverlay.HasClass("visible") {
			p.closeSettings()
		}
		if p.serverPickerOverlay.HasClass("visible") {
			p.closeServerPicker()
		}
		p.showLoginScreen()
		p.loginBtn.SetHidden(false) // !pangeaApi: always present
		p.menuDevicesBtn.SetHidden(true)
		p.serverPanel.SetHidden(true)
		// A lapsed account must not keep looking entitled through the next sign-in, and a
		// check still in flight for it must not land on whoever signs in next.
		p.entitled = nil
		p.entitlementGeneration++
	}
	p.updateServerControlStates()
}

// loadCachedServers: a cache miss is fine. Task only.
func (p *Presenter) loadCachedServers() {
	cached, err := call[[]*Server](p, bridge.ChGetCachedServers)
	if err != nil {
		return
	}
	if len(cached) > 0 && len(p.servers) == 0 {
		p.servers = cached
		p.renderServers()
	}
}

// fetchServers fetches the latest server list and re-renders. Returns true on
// success; never throws. Task only.
func (p *Presenter) fetchServers() bool {
	list, err := call[[]*Server](p, bridge.ChGetServers)
	if err != nil {
		return false
	}
	p.servers = list
	p.renderServers()
	p.fire(bridge.ChCacheServers, p.servers)
	return true
}

// refreshServers: task only.
func (p *Presenter) refreshServers() {
	if !p.fetchServers() {
		p.setUiMessage(p.t("connect.refreshServersFailed"))
	}
	// Piggyback on every server refresh (login, picker open, app shown) so the
	// expired state is discovered without its own polling loop.
	p.refreshEntitlement(0)
}

// refreshServersWithRetry backs off until it succeeds so load values stay
// current. A newer call supersedes the loop; it stops on sign-out or while the
// window is hidden. Task only.
func (p *Presenter) refreshServersWithRetry() {
	if !p.authState.Authenticated {
		return
	}
	p.serverRefreshGeneration++
	gen := p.serverRefreshGeneration
	backoffMs := []float64{0, 1000, 2000, 4000, 8000, 15000}
	for attempt := 0; ; attempt++ {
		if gen != p.serverRefreshGeneration || !p.authState.Authenticated || p.hidden {
			return
		}
		if p.fetchServers() {
			return
		}
		p.sleep(backoffMs[min(attempt, len(backoffMs)-1)])
	}
}

// buildLoadIndicator is a small load indicator (bar + %) for a server row.
// Returns nil when load is unknown (older hub / node offline) so we never
// imply a state we don't have.
func (p *Presenter) buildLoadIndicator(load *float64) *dom.Node {
	if load == nil || math.IsNaN(*load) || math.IsInf(*load, 0) {
		return nil
	}
	pct := math.Max(0, math.Min(100, clientkit.JSRound(*load)))
	level := "low"
	if pct > 90 {
		level = "high"
	} else if pct > 75 {
		level = "mid"
	}
	el := p.create("div")
	el.SetClassName("server-picker-overlay-item-load load-" + level)
	el.SetTitle(p.t("serverPicker.load", "pct", pct))
	bar := p.create("span")
	bar.SetClassName("load-bar")
	fill := p.create("span")
	fill.SetClassName("load-fill")
	fill.StyleSet("width", jsNum(pct)+"%")
	bar.Append(fill)
	label := p.create("span")
	label.SetClassName("load-pct")
	label.SetTextContent(p.t("serverPicker.loadPct", "pct", pct))
	el.Append(bar, label)
	return el
}

// serverSupportsTransport: supported means the hub advertised that transport's
// block — except "wireguard", which every node listens for regardless.
func serverSupportsTransport(server *Server, transport string) bool {
	switch transport {
	case "naive":
		return server.Naive
	case "reality":
		return server.Reality
	case "hysteria2":
		return server.Hysteria2
	case "shadowsocks":
		return server.Shadowsocks
	case "anytls":
		return server.AnyTLS
	case "tuic":
		return server.TUIC
	case "wss":
		return server.WSS
	case "cdn":
		return server.CDN
	case "cdnws":
		return server.CDNWS
	case "snowflake":
		return server.Snowflake
	// Per-device credential from /api/register, not the server list: any node may have it.
	default:
		return true // auto + cloak + tectonic: every server qualifies
	}
}

// getVisibleServers is the servers to show for the currently selected
// transport — hide any that can't carry the chosen transport so the user can't
// pick an unsupported combination.
func (p *Presenter) getVisibleServers() []*Server {
	choice := p.preferredTransportSelect.Value()
	if choice == "" {
		choice = "auto"
	}
	out := []*Server{}
	for _, s := range p.servers {
		if serverSupportsTransport(s, choice) {
			out = append(out, s)
		}
	}
	return out
}

func (p *Presenter) serverRetryPlan(initialServerId string) []string {
	choice := p.preferredTransportSelect.Value()
	if choice == "" {
		choice = "auto"
	}
	if choice == "auto" {
		return view.BuildServerRetryOrder(viewServers(p.getVisibleServers()), initialServerId)
	}
	return []string{initialServerId}
}

func (p *Presenter) applyConnectedServer(serverId string, entryServerId string) {
	if serverId == "" {
		return
	}
	p.lastServerIdLocal = serverId
	p.activeEntryId = entryServerId
	// A pin that no longer names the active node is stale — don't let it label
	// a region the user never pinned.
	if p.pinnedNodeId != "" && p.pinnedNodeId != serverId {
		p.pinnedNodeId = ""
	}
	p.serverSelect.SetValue(serverId)
	p.syncServerPicker()
}

func (p *Presenter) readRecentRegions() []string {
	raw, _ := p.getItem(recentRegionsKey)
	if raw == "" {
		return []string{}
	}
	parsed, err := clientkit.DecodeOrderedJSON([]byte(raw))
	if err != nil {
		return []string{}
	}
	arr, ok := parsed.([]any)
	if !ok {
		return []string{}
	}
	out := []string{}
	for _, k := range arr {
		if s, ok := k.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func (p *Presenter) rememberRegion(key string) {
	p.recentRegions = view.PromoteRecent(p.recentRegions, key, view.DefaultRecentLimit)
	list := make([]any, len(p.recentRegions))
	for i, k := range p.recentRegions {
		list[i] = k
	}
	if s, ok := clientkit.StringifyJSON(list); ok {
		p.setItem(recentRegionsKey, s)
	}
}

// nodeForRegion is the node a region's row stands for: the user's pin, else
// the node already selected there, else the lightest. Loads move, so the
// lightest alone would name a node the tunnel is not on.
func (p *Presenter) nodeForRegion(region *view.Region) *view.ServerInfo {
	for _, id := range []string{p.pinnedNodeId, p.serverSelect.Value()} {
		if id == "" {
			continue
		}
		for _, n := range region.Nodes {
			if n.ID == id {
				return n
			}
		}
	}
	return view.PickNode(region)
}

func (p *Presenter) selectedRegion() *view.Region {
	return view.RegionOfServer(p.visibleRegions, p.serverSelect.Value())
}

// activateRegion connects to (or switches to) a region, optionally pinned to
// one node ("" for none).
func (p *Presenter) activateRegion(region *view.Region, nodeId string) {
	p.closeServerPicker()
	if p.serverWorking {
		return
	}

	p.pinnedNodeId = nodeId
	var target *view.ServerInfo
	if nodeId != "" {
		for _, n := range region.Nodes {
			if n.ID == nodeId {
				target = n
				break
			}
		}
		if target == nil {
			target = view.PickNode(region)
		}
	} else {
		target = view.PickNode(region)
	}
	p.rememberRegion(region.Key)

	// Only commit the selection when an action will actually run, so the slots
	// can't drift out of sync with the connected node.
	if p.disconnectingVisual {
		// A disconnect is still pending confirmation — CONNECTED here just means
		// no poll has caught up yet, so switching would resurrect the tunnel.
		p.serverSelect.SetValue(target.ID)
		p.syncServerPicker()
	} else if p.currentDaemonState == "CONNECTED" {
		p.serverSelect.SetValue(target.ID)
		p.syncServerPicker()
		id := target.ID
		p.async(func() { p.switchToServer(id, p.serverRetryPlan(id)) })
	} else if !p.serverConnectBtn.Disabled() {
		p.serverSelect.SetValue(target.ID)
		p.syncServerPicker()
		p.serverConnectBtn.Click()
	} else {
		p.serverSelect.SetValue(target.ID)
		p.syncServerPicker()
		if p.entitled != nil && !*p.entitled {
			p.showToast(p.t("connect.expired"), 5000, false)
			p.setUiMessage(p.t("sub.expired"))
		}
	}
}

func regionHasNode(region *view.Region, id string) bool {
	for _, n := range region.Nodes {
		if n.ID == id {
			return true
		}
	}
	return false
}

func (p *Presenter) buildRegionRow(region *view.Region, forPicker bool) *dom.Node {
	node := p.nodeForRegion(region)
	isCurrent := regionHasNode(region, p.serverSelect.Value())
	count := len(region.Nodes)

	row := p.create("button")
	row.SetType("button")
	row.SetClassName("region-row")
	row.SetData("key", region.Key)
	row.SetAttribute("aria-current", boolStr(isCurrent))
	// A hand-picked entry locks its region out of the exits (the hub refuses the pair); an auto entry just moves.
	isEntry := !isCurrent && p.multihopActive() && p.entryRegionKeyFor(p.serverSelect.Value()) == region.Key
	entryPinned := isEntry && p.entryChoiceLocal != "" && view.RegionKeyOf(view.ServerInfo{ID: p.entryChoiceLocal}) == region.Key
	if entryPinned {
		row.SetDisabled(true)
		row.AddClass("is-entry")
	}

	row.Append(p.buildFlag(region.Country, "region-flag"))

	text := p.create("span")
	text.SetClassName("region-text")
	name := p.create("span")
	name.SetClassName("region-name")
	name.SetTextContent(region.Name)
	sub := p.create("span")
	sub.SetClassName("region-sub")
	if isCurrent {
		if p.pinnedNodeId != "" {
			sub.SetTextContent(p.t("region.pinned", "node", node.ID))
		} else if count > 1 && node.ID == view.PickNode(region).ID {
			sub.SetTextContent(p.t("region.bestOf", "node", node.ID, "count", strconv.Itoa(count)))
		} else {
			// No longer the lightest: only the node it is on, without the claim.
			sub.SetTextContent(node.ID)
		}
	} else {
		if count > 1 {
			sub.SetTextContent(p.t("region.autoOf", "count", strconv.Itoa(count)))
		} else {
			sub.SetTextContent(node.ID)
		}
	}
	text.Append(name, sub)
	row.Append(text)

	if load := p.buildLoadIndicator(node.Load); load != nil {
		row.Append(load)
	}

	// The current region is marked by its accent outline alone; no tick.
	if isEntry {
		badge := p.create("span")
		badge.SetClassName("region-entry-badge")
		badge.SetTextContent(p.t("multihop.entryBadge"))
		row.Append(badge)
	}

	onClick(row, func() { p.activateRegion(region, "") })

	if !forPicker || count < 2 {
		return row
	}
	return p.buildExpandableRegion(region, row)
}

// buildExpandableRegion wraps a picker row so its sibling chevron can disclose
// the region's nodes.
func (p *Presenter) buildExpandableRegion(region *view.Region, row *dom.Node) *dom.Node {
	wrap := p.create("div")
	wrap.SetClassName("region-wrap")
	wrap.SetData("key", region.Key)
	wrap.SetData("current", boolStr(regionHasNode(region, p.serverSelect.Value())))

	head := p.create("div")
	head.SetClassName("region-head")

	expanded := p.expandedRegions[region.Key]
	toggle := p.create("button")
	toggle.SetType("button")
	toggle.SetClassName("region-expand")
	toggle.SetAttribute("aria-expanded", boolStr(expanded))
	toggle.SetAttribute("aria-label", p.t("region.showServers", "region", region.Name))
	toggle.SetInnerHTML(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>`)

	head.Append(row, toggle)
	wrap.Append(head)

	list := p.create("div")
	list.SetClassName("region-nodes")
	list.SetHidden(!expanded)

	best := view.PickNode(region)
	for _, node := range region.Nodes {
		item := p.create("button")
		item.SetType("button")
		item.SetClassName("region-node")

		id := p.create("span")
		id.SetClassName("region-node-id")
		id.SetTextContent(node.ID)
		item.Append(id)

		if node.ID == p.pinnedNodeId || node.ID == best.ID {
			badge := p.create("span")
			badge.SetClassName("region-node-badge")
			if node.ID == p.pinnedNodeId {
				badge.SetTextContent(p.t("region.badgePinned"))
			} else {
				badge.SetTextContent(p.t("region.badgeBest"))
			}
			item.Append(badge)
		}

		if load := p.buildLoadIndicator(node.Load); load != nil {
			item.Append(load)
		}

		nodeID := node.ID
		onClick(item, func() { p.activateRegion(region, nodeID) })
		list.Append(item)
	}

	onClick(toggle, func() {
		open := p.expandedRegions[region.Key]
		if open {
			delete(p.expandedRegions, region.Key)
		} else {
			p.expandedRegions[region.Key] = true
		}
		toggle.SetAttribute("aria-expanded", boolStr(!open))
		list.SetHidden(open)
	})

	wrap.Append(list)
	return wrap
}

func (p *Presenter) renderServers() {
	previousValue := p.serverSelect.Value()
	visible := p.getVisibleServers()
	visibleView := viewServers(visible)
	p.visibleRegions = view.GroupRegions(visibleView)
	if p.visibleRegions == nil {
		p.visibleRegions = []*view.Region{}
	}
	p.serverSelect.ReplaceChildren()

	if len(visible) == 0 {
		noneForTransport := len(p.servers) > 0
		emptyText := p.t("hero.noServers")
		if noneForTransport {
			emptyText = p.t("hero.noServersForTransport")
		}
		option := p.create("option")
		option.SetAttribute("value", "")
		option.SetTextContent(emptyText)
		p.serverSelect.Append(option)
		p.serverSelect.SetDisabled(true)
		p.serverPickerBtn.SetDisabled(true)
		p.serverConnectBtn.SetDisabled(true)
		p.regionSlots.ReplaceChildren(p.emptyNotice(noneForTransport))
		p.serverPickerOverlayList.ReplaceChildren(p.emptyNotice(noneForTransport))
		p.regionMoreCount.SetTextContent("")
		p.multihopBtn.SetHidden(true)
		p.closeEntryPop()
		return
	}

	for _, server := range visible {
		option := p.create("option")
		option.SetAttribute("value", server.ID)
		option.SetTextContent(server.Name + " (" + server.ID + ")")
		p.serverSelect.Append(option)
	}

	p.serverSelect.SetDisabled(false)
	p.serverPickerBtn.SetDisabled(false)
	resolved := view.ResolveSelection(visibleView, previousValue, p.lastServerIdLocal)
	if resolved == "" {
		// A <select> snaps to index 0 for an unmatched value, so an empty selection
		// needs a real placeholder to sit on. Hidden — the region list is the UI.
		placeholder := p.create("option")
		placeholder.SetAttribute("value", "")
		placeholder.SetTextContent(p.t("hero.selectServer"))
		p.serverSelect.Prepend(placeholder)
	}
	p.serverSelect.SetValue(resolved)
	p.syncServerPicker()

	p.updateServerControlStates()
}

func (p *Presenter) emptyNotice(noneForTransport bool) *dom.Node {
	empty := p.create("div")
	empty.SetClassName("server-picker-overlay-empty")
	if noneForTransport {
		empty.SetTextContent(p.t("serverPicker.noServersForTransport"))
	} else {
		empty.SetTextContent(p.t("serverPicker.noServers"))
	}
	return empty
}

func (p *Presenter) syncServerPicker() {
	ordered := view.OrderByRecent(p.visibleRegions, p.recentRegions)
	current := p.selectedRegion()

	multihop := p.multihopActive()
	// The connected region always holds a slot, so it can never scroll away.
	// Multihop gives the first slot to the entry, leaving one for the exit.
	exitSlots := slotCount
	if multihop {
		exitSlots = 1
	}
	head := ordered[:min(exitSlots, len(ordered))]
	var slots []*view.Region
	if current != nil && !slices.Contains(head, current) {
		withCurrent := []*view.Region{current}
		for _, r := range ordered {
			if r != current {
				withCurrent = append(withCurrent, r)
			}
		}
		slots = withCurrent[:min(exitSlots, len(withCurrent))]
	} else {
		slots = head
	}

	rows := make([]*dom.Node, 0, len(slots)+1)
	for _, region := range slots {
		rows = append(rows, p.buildRegionRow(region, false))
	}
	p.regionSlots.ToggleClass("is-multihop", multihop)
	if multihop {
		if len(rows) > 0 {
			rows[0].Append(p.buildRoleTag("multihop.exit"))
		}
		rows = append([]*dom.Node{p.buildEntrySlot(p.serverSelect.Value())}, rows...)
		shownID := ""
		if entry := p.shownEntry(p.serverSelect.Value()); entry != nil {
			shownID = entry.ID
		}
		p.entrySlotKey = shownID + "|" + p.entryChoiceLocal
	} else {
		p.entrySlotKey = ""
	}
	items := make([]any, len(rows))
	for i, r := range rows {
		items[i] = r
	}
	p.regionSlots.ReplaceChildren(items...)

	remaining := len(p.visibleRegions) - len(slots)
	if remaining > 0 {
		p.regionMoreCount.SetTextContent(p.t("region.more", "count", strconv.Itoa(remaining)))
	} else {
		p.regionMoreCount.SetTextContent("")
	}
	p.serverPickerBtn.SetHidden(remaining <= 0 && !view.PickerAlwaysReachable(p.currentRegionStyle))

	p.renderRegionPicker(ordered)
	p.renderMultihopControls()
	p.renderHeroLabel()
}

func (p *Presenter) renderRegionPicker(ordered []*view.Region) {
	var recent, rest []*view.Region
	for _, region := range ordered {
		if slices.Contains(p.recentRegions, region.Key) {
			recent = append(recent, region)
		}
	}
	for _, region := range ordered {
		if !slices.Contains(p.recentRegions, region.Key) {
			rest = append(rest, region)
		}
	}

	var groups []any
	addGroup := func(labelKey string, list []*view.Region) {
		if len(list) == 0 {
			return
		}
		heading := p.create("p")
		heading.SetClassName("region-group-heading")
		heading.SetTextContent(p.t(labelKey))
		box := p.create("div")
		box.SetClassName("region-group")
		rows := make([]any, len(list))
		for i, region := range list {
			rows[i] = p.buildRegionRow(region, true)
		}
		box.Append(rows...)
		groups = append(groups, heading, box)
	}

	allKey := "serverPicker.all"
	if p.multihopActive() {
		allKey = "multihop.exitRegions"
	}
	if len(recent) > 0 {
		addGroup("serverPicker.recent", recent)
		addGroup(allKey, rest)
	} else {
		addGroup(allKey, ordered)
	}

	p.serverPickerOverlayList.ReplaceChildren(groups...)
}

func (p *Presenter) updateServerControlStates() {
	daemonBusy := p.currentDaemonState == "CONNECTING" || p.currentDaemonState == "DISCONNECTING"
	busy := p.uiRefreshing || p.uiWorking || p.serverWorking || daemonBusy

	fullyDisconnected := true
	if p.latestStatus != nil {
		fullyDisconnected = p.latestStatus.State == "DISCONNECTED" && !p.latestStatus.Cloak.Running && !p.latestStatus.Wireguard.Running
	}

	p.serverConnectBtn.SetDisabled(!p.authState.Authenticated ||
		len(p.servers) == 0 ||
		busy ||
		!fullyDisconnected ||
		len(p.getVisibleServers()) == 0 ||
		(p.entitled != nil && !*p.entitled))

	// An armed kill switch is exactly when the escape hatch matters most: no
	// tunnel, no internet, and this button is what clears the block.
	killSwitchArmed := p.latestStatus != nil && isTrue(p.latestStatus.KillSwitchActive)

	// Disconnect is the escape hatch, so it is gated on one thing only: there is
	// nothing left to tear down. Busy, signed-out and error states all keep it live.
	p.serverDisconnectBtn.SetDisabled(!p.connectInFlight && !p.disconnectingVisual && fullyDisconnected && !killSwitchArmed)
	if p.connectInFlight {
		p.serverDisconnectBtn.SetTextContent(p.t("hero.stop"))
	} else {
		p.serverDisconnectBtn.SetTextContent(p.t("hero.disconnect"))
	}
	p.serverRotateBtn.SetDisabled(busy || !p.canRotate())
	p.syncExpiredScreen()
}

func (p *Presenter) updateControlStates() {
	p.updateServerControlStates()
}

// loadCollapseStates is the saved Record<string, boolean>, in JS key order.
func (p *Presenter) loadCollapseStates() *clientkit.OrderedJSObject {
	raw, _ := p.getItem(collapseStateKey)
	if raw == "" {
		return clientkit.NewOrderedJSObject()
	}
	parsed, err := clientkit.DecodeOrderedJSON([]byte(raw))
	if err != nil {
		return clientkit.NewOrderedJSObject()
	}
	if obj, ok := parsed.(*clientkit.OrderedJSObject); ok {
		return obj
	}
	return clientkit.NewOrderedJSObject()
}

func (p *Presenter) saveCollapseState(key string, open bool) {
	states := p.loadCollapseStates()
	states.Set(key, open)
	if s, ok := clientkit.StringifyJSON(states); ok {
		p.setItem(collapseStateKey, s)
	}
}

func (p *Presenter) initCollapsibleSections() {
	saved := p.loadCollapseStates()
	for _, section := range p.collapsibleSections {
		toggle := section.QuerySelector(".collapse-toggle")
		content := section.QuerySelector(".collapse-content")
		if toggle == nil || content == nil {
			continue
		}

		key := section.DataOr("collapsible")
		initialOpen := false
		if key != "" {
			// saved[key] ?? false
			if v, ok := saved.Get(key); ok && v != nil {
				if b, isBool := v.(bool); isBool {
					initialOpen = b
				} else {
					initialOpen = clientkit.JSTruthy(v)
				}
			}
		}
		p.setCollapseState(section, content, toggle, initialOpen, false)
		onClick(toggle, func() {
			nextOpen := !section.HasClass("is-open")
			p.setCollapseState(section, content, toggle, nextOpen, true)
			if key != "" {
				p.saveCollapseState(key, nextOpen)
			}
			// A collapsing row hands its state back to the summary; recompute so a
			// reverted toggle can't leave a stale value on the header.
			p.updateSettingsSummaries()
		})
	}
}

// collapseDurationMs is styles.css's --collapse-duration, the max-height /
// opacity / padding-top transition of .collapse-content.
const collapseDurationMs = 250

func (p *Presenter) setCollapseState(section, content, toggle *dom.Node, open bool, animate bool) {
	toggle.SetAttribute("aria-expanded", boolStr(open))
	content.SetAttribute("aria-hidden", boolStr(!open))
	content.SetInert(!open)

	// content.scrollHeight as last reported; 0 when the shell never reported
	// layout (the value is transient: it ends as "none" or "0px" either way).
	scrollHeight := func() string {
		g, _ := p.geom(content)
		return jsNum(g.ScrollHeight) + "px"
	}

	if open {
		section.AddClass("is-open")
		if !animate {
			content.StyleSet("transition", "none")
		}

		content.StyleSet("max-height", scrollHeight())

		if animate {
			var removeFinalize func()
			finalizeOpen := func(*dom.Event) {
				if section.HasClass("is-open") {
					content.StyleSet("max-height", "none")
				}
				removeFinalize()
			}
			removeFinalize = content.Listen("transitionend", finalizeOpen)
			// No CSS engine: transitionend lands when the transition would end.
			p.setTimeout(func() { content.DispatchEvent(dom.NewEvent("transitionend", false)) }, cssEnd(collapseDurationMs))
		} else {
			content.StyleSet("max-height", "none")
			// void content.offsetHeight (forced reflow) dropped.
			content.StyleSet("transition", "")
		}
		return
	}

	if mh := content.StyleGet("max-height"); mh == "none" || mh == "" {
		content.StyleSet("max-height", scrollHeight())
		// void content.offsetHeight (forced reflow) dropped.
	}

	if !animate {
		content.StyleSet("transition", "none")
	}

	section.RemoveClass("is-open")
	content.StyleSet("max-height", "0px")

	if !animate {
		// void content.offsetHeight (forced reflow) dropped.
		content.StyleSet("transition", "")
	}
}

// ── flags.ts ───────────────────────────────────────────────────

// buildFlag is flags.ts's buildFlag: a 30x21 flag for an ISO-3166 alpha-2
// code; a globe when unknown or absent. className defaults to "region-flag".
func (p *Presenter) buildFlag(country string, className string) *dom.Node {
	svg := p.createSVG("svg")
	svg.SetAttribute("viewBox", "0 0 30 21")
	svg.SetAttribute("class", className)
	svg.SetAttribute("aria-hidden", "true")
	svg.SetInnerHTML(view.FlagMarkup(country))
	return svg
}

// ── driftMap.ts ────────────────────────────────────────────────

// svgEl is driftMap.ts's el(tag, attrs): attributes in the order given.
func (p *Presenter) svgEl(tag string, attrs ...string) *dom.Node {
	n := p.createSVG(tag)
	for i := 0; i+1 < len(attrs); i += 2 {
		n.SetAttribute(attrs[i], attrs[i+1])
	}
	return n
}

// buildDriftMap is driftMap.ts's buildDriftMap, drawn from driftmap.Build().
func (p *Presenter) buildDriftMap() *dom.Node {
	m := driftmap.Build()
	svg := p.svgEl("svg",
		"viewBox", "0 0 800 800",
		"fill", "none",
		"aria-hidden", "true",
		"class", "drift-map")

	graticule := p.svgEl("g", "stroke", "currentColor", "stroke-width", "0.75", "opacity", "0.16")
	for _, c := range m.GraticuleCircles {
		graticule.Append(p.svgEl("circle", "cx", jsNum(c.CX), "cy", jsNum(c.CY), "r", jsNum(c.R)))
	}
	for _, e := range m.GraticuleEllipses {
		graticule.Append(p.svgEl("ellipse", "cx", jsNum(e.CX), "cy", jsNum(e.CY), "rx", jsNum(e.RX), "ry", jsNum(e.RY)))
	}
	for _, l := range m.GraticuleLines {
		graticule.Append(p.svgEl("line", "x1", jsNum(l.X1), "y1", jsNum(l.Y1), "x2", jsNum(l.X2), "y2", jsNum(l.Y2)))
	}
	svg.Append(graticule)

	svg.Append(p.svgEl("circle",
		"class", "drift-orbit",
		"cx", jsNum(m.Orbit.CX), "cy", jsNum(m.Orbit.CY), "r", jsNum(m.Orbit.R),
		"stroke", "currentColor", "stroke-width", "0.75", "stroke-dasharray", "2 10", "opacity", "0.14"))

	for _, frag := range m.Fragments {
		group := p.svgEl("g", "class", "drift-frag", "data-frag", frag.ID)

		group.Append(p.svgEl("path",
			"d", frag.D,
			"stroke", "currentColor",
			"stroke-width", "2",
			"stroke-linejoin", "round",
			"stroke-linecap", "round",
			"fill", "currentColor",
			"fill-opacity", "0.05"))

		if frag.Ridge != "" {
			group.Append(p.svgEl("path",
				"d", frag.Ridge, "stroke", "currentColor", "stroke-width", "1", "opacity", "0.4", "stroke-linecap", "round"))
		}

		dots := p.svgEl("g", "fill", "currentColor", "opacity", "0.3")
		for _, pt := range frag.Stipple {
			dots.Append(p.svgEl("circle", "cx", jsNum(pt[0]), "cy", jsNum(pt[1]), "r", "1.6"))
		}
		group.Append(dots)

		svg.Append(group)
	}

	rose := p.svgEl("g", "stroke", "currentColor", "stroke-width", "0.9", "opacity", "0.5", "stroke-linecap", "round")
	for _, l := range m.RoseLines {
		rose.Append(p.svgEl("line", "x1", jsNum(l.X1), "y1", jsNum(l.Y1), "x2", jsNum(l.X2), "y2", jsNum(l.Y2)))
	}
	rose.Append(
		p.svgEl("circle", "cx", jsNum(m.RoseCircle.CX), "cy", jsNum(m.RoseCircle.CY), "r", jsNum(m.RoseCircle.R)),
		p.svgEl("circle", "cx", jsNum(m.RoseDot.CX), "cy", jsNum(m.RoseDot.CY), "r", jsNum(m.RoseDot.R), "fill", "currentColor", "stroke", "none"),
	)
	svg.Append(rose)

	return svg
}
