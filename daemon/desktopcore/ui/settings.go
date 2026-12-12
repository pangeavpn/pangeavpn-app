package ui

import (
	"math"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/intl"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// index.ts lines 329–1197: the fullscreen settings overlay, subscription and
// entitlement refresh, overlay focus management, the account number, the
// settings nav rail, the connection-method picker and the other sub-panes,
// the server picker, multihop and its entry popover, and the document-level
// Escape / pointerdown / visibilitychange handlers.

const (
	accountNumberMask = "••••-••••-••••-••••-••••-••••"
	accountNumberPage = "https://pangeavpn.org/app"
)

// Distance below the pane's top edge at which a section counts as "current".
const settingsJumpGutter = 14

// The rail spring: ω of 14 rad/s settles in about a third of a second, quick
// enough to keep up with a flick of the wheel yet visibly eased.
const (
	railOmega   = 14.0
	railFrameMs = 16
	railRest    = 0.5 // px
)

// One line of explanation per method. Anything absent here just renders its
// label, so a newly ungated option can ship before its copy does.
var transportDescriptions = map[string]string{
	"auto":        "settings.transport.auto.desc",
	"tectonic":    "settings.transport.tectonic.desc",
	"cloak":       "settings.transport.cloak.desc",
	"naive":       "settings.transport.naive.desc",
	"reality":     "settings.transport.reality.desc",
	"hysteria2":   "settings.transport.hysteria2.desc",
	"shadowsocks": "settings.transport.shadowsocks.desc",
	"anytls":      "settings.transport.anytls.desc",
	"tuic":        "settings.transport.tuic.desc",
	"wss":         "settings.transport.wss.desc",
	"cdn":         "settings.transport.cdn.desc",
	"cdnws":       "settings.transport.cdnws.desc",
	"wireguard":   "settings.transport.wireguard.desc",
}

const checkSVG = `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m5 12.5 4.5 4.5L19 7"/></svg>`

// Subpane: a section whose options are too wordy for the section list hands
// them a whole pane instead, owning the pane, its opening row, and the rail item.
type Subpane struct {
	pane         *dom.Node
	trigger      *dom.Node
	back         *dom.Node
	section      string
	render       func() // nil: nothing to render
	initialFocus func() *dom.Node
}

type stateA struct {
	// Guards against a slow earlier call overwriting a newer one's verdict.
	entitlementGeneration  int
	latestEntitlementCheck *loop.Promise

	// Overlays leave the layer below in the tab order, so it goes `inert` on
	// open; focus moves in and is restored on close.
	overlayReturnFocus []*dom.Node

	accountNumberValue         *dom.Node
	accountNumberToggleBtn     *dom.Node
	accountNumberCopyBtn       *dom.Node
	accountNumberField         *dom.Node
	accountBrowserNotice       *dom.Node
	accountBrowserGetNumberBtn *dom.Node
	revealedAccountNumber      string

	settingsNavItems []*dom.Node
	settingsSections []*dom.Node
	// Muzzles the scroll spy while a click-driven smooth scroll is in flight, so
	// the rail doesn't flicker through every section the pane passes on the way.
	settingsSpyLockUntil float64

	// The rail follows the pane like an end effector chasing a target: a
	// critically damped spring (see railStep), so it eases in, never
	// overshoots and glides to rest instead of jumping.
	railPos, railVel float64 // where the rail is drawn, and how fast it moves
	railTarget       float64 // where it is headed
	railLo, railHi   float64 // offsets that keep the current row in view
	railBounded      bool
	railTimer        int // 0 when the spring is at rest
	railLastMs       float64

	transportPane        *dom.Node
	transportOptions     *dom.Node
	transportPickerBtn   *dom.Node
	transportPickerValue *dom.Node
	transportBackBtn     *dom.Node

	provisioningPane        *dom.Node
	provisioningPickerBtn   *dom.Node
	provisioningPickerValue *dom.Node
	provisioningBackBtn     *dom.Node

	splitTunnelSection      *dom.Node
	splitTunnelState        *dom.Node
	splitTunnelStateText    *dom.Node
	splitTunnelRetryBtn     *dom.Node
	splitTunnelControls     *dom.Node
	splitTunnelToggle       *dom.Node
	splitTunnelPickerBtn    *dom.Node
	splitTunnelPickerValue  *dom.Node
	splitTunnelAppsNote     *dom.Node
	splitTunnelCidrsInput   *dom.Node
	splitTunnelCidrsError   *dom.Node
	splitTunnelCidrsDropped *dom.Node
	splitTunnelPending      *dom.Node
	splitTunnelLockdownHint *dom.Node
	splitTunnelPane         *dom.Node
	splitTunnelBackBtn      *dom.Node
	splitTunnelSearch       *dom.Node
	splitTunnelPaneNote     *dom.Node
	splitTunnelPaneNoteText *dom.Node
	splitTunnelTurnOnBtn    *dom.Node
	splitTunnelList         *dom.Node
	splitTunnelLive         *dom.Node
	splitTunnelBrowseBtn    *dom.Node

	subpanes      []*Subpane
	activeSubpane *Subpane

	multihopLocal bool
	// Entry picked by hand; "" (null) lets the lightest entry outside the exit region win.
	entryChoiceLocal string
	// Entry of the live (or last) session, so the Entry tile shows what is really in use.
	activeEntryId string
	// What the Entry tile last showed; polls arrive every second and rarely change it.
	entrySlotKey string

	// Debounced so a flurry of entry/toggle clicks becomes one switch (one
	// re-registration) instead of one re-dial per click. 0 is null.
	multihopRedialTimer int
}

func (p *Presenter) moduleA() {
	d := p.doc

	p.entitlementGeneration = 0
	p.latestEntitlementCheck = p.l.Resolved(false)

	p.overlayReturnFocus = []*dom.Node{}

	p.accountNumberValue = p.byID("accountNumberValue")
	p.accountNumberToggleBtn = p.byID("accountNumberToggleBtn")
	p.accountNumberCopyBtn = p.byID("accountNumberCopyBtn")
	p.accountNumberField = p.byID("accountNumberField")
	p.accountBrowserNotice = p.byID("accountBrowserNotice")
	p.accountBrowserGetNumberBtn = p.byID("accountBrowserGetNumberBtn")
	p.revealedAccountNumber = ""

	onClick(p.accountBrowserGetNumberBtn, func() {
		p.openExternal(accountNumberPage)
	})

	onClick(p.accountNumberToggleBtn, func() {
		if p.revealedAccountNumber != "" {
			p.hideAccountNumber()
		} else {
			p.async(p.revealAccountNumber)
		}
	})

	onClick(p.accountNumberCopyBtn, func() {
		p.async(func() {
			if p.revealedAccountNumber == "" {
				return
			}
			// The clipboard write is treated as success; the TS catch
			// (showToast(reportError("copyAccountNumber", error))) is unreachable.
			p.copyTextToClipboard(p.revealedAccountNumber)
			p.accountNumberCopyBtn.AddClass("copied")
			p.setTimeout(func() { p.accountNumberCopyBtn.RemoveClass("copied") }, 2000)
		})
	})

	onClick(p.menuSettingsBtn, func() {
		p.menuDropdown.RemoveClass("open")
		p.menuBtn.SetAttribute("aria-expanded", "false")
		p.openSettings()
	})

	onClick(p.loginSettingsBtn, p.openSettings)

	onClick(p.settingsOverlayCloseBtn, p.closeSettings)

	// ── Settings nav rail ──
	p.settingsNavItems = p.settingsNav.QuerySelectorAll(".settings-nav-item")
	p.settingsSections = nil
	for _, item := range p.settingsNavItems {
		if el := p.byID(item.DataOr("settingsTarget")); el != nil {
			p.settingsSections = append(p.settingsSections, el)
		}
	}
	p.settingsSpyLockUntil = 0

	for _, item := range p.settingsNavItems {
		onClick(item, func() {
			target := p.byID(item.DataOr("settingsTarget"))
			if target == nil {
				return
			}
			// The rail is also the way back out of a picker that took over the pane.
			p.closeSubpane(false)
			p.markSettingsNav(target.ID())
			p.settingsSpyLockUntil = p.nowMs() + 700
			// offsetTop is measured from the pane's padding edge, so subtracting the
			// gutter leaves the section sitting where the pane's own padding puts it.
			// Unknown layout reads offsetTop as 0, i.e. scroll to the top.
			g, _ := p.geom(target)
			p.setScrollTop(p.settingsPane, math.Max(0, g.OffsetTop-settingsJumpGutter), "")
		})
	}

	on(p.settingsPane, "scroll", func(*dom.Event) {
		p.syncSettingsNav()
		p.followPane()
	})

	// ── Connection method picker (full right pane) ──
	p.transportPane = p.byID("transportPane")
	p.transportOptions = p.byID("transportOptions")
	p.transportPickerBtn = p.byID("transportPickerBtn")
	p.transportPickerValue = p.byID("transportPickerValue")
	p.transportBackBtn = p.byID("transportBackBtn")

	// ── Sub-panes ──
	p.provisioningPane = p.byID("provisioningPane")
	p.provisioningPickerBtn = p.byID("provisioningPickerBtn")
	p.provisioningPickerValue = p.byID("provisioningPickerValue")
	p.provisioningBackBtn = p.byID("provisioningBackBtn")

	p.splitTunnelSection = p.byID("secSplitTunnel")
	p.splitTunnelState = p.byID("splitTunnelState")
	p.splitTunnelStateText = p.byID("splitTunnelStateText")
	p.splitTunnelRetryBtn = p.byID("splitTunnelRetryBtn")
	p.splitTunnelControls = p.byID("splitTunnelControls")
	p.splitTunnelToggle = p.byID("splitTunnelToggle")
	p.splitTunnelPickerBtn = p.byID("splitTunnelPickerBtn")
	p.splitTunnelPickerValue = p.byID("splitTunnelPickerValue")
	p.splitTunnelAppsNote = p.byID("splitTunnelAppsNote")
	p.splitTunnelCidrsInput = p.byID("splitTunnelCidrsInput")
	p.splitTunnelCidrsError = p.byID("splitTunnelCidrsError")
	p.splitTunnelCidrsDropped = p.byID("splitTunnelCidrsDropped")
	p.splitTunnelPending = p.byID("splitTunnelPending")
	p.splitTunnelLockdownHint = p.byID("splitTunnelLockdownHint")
	p.splitTunnelPane = p.byID("splitTunnelPane")
	p.splitTunnelBackBtn = p.byID("splitTunnelBackBtn")
	p.splitTunnelSearch = p.byID("splitTunnelSearch")
	p.splitTunnelPaneNote = p.byID("splitTunnelPaneNote")
	p.splitTunnelPaneNoteText = p.byID("splitTunnelPaneNoteText")
	p.splitTunnelTurnOnBtn = p.byID("splitTunnelTurnOnBtn")
	p.splitTunnelList = p.byID("splitTunnelList")
	p.splitTunnelLive = p.byID("splitTunnelLive")
	p.splitTunnelBrowseBtn = p.byID("splitTunnelBrowseBtn")

	p.subpanes = []*Subpane{
		{
			pane:    p.transportPane,
			trigger: p.transportPickerBtn,
			back:    p.transportBackBtn,
			section: "secTransport",
			render:  p.renderTransportOptions,
			initialFocus: func() *dom.Node {
				return p.transportOptions.QuerySelector(`[aria-checked="true"]`)
			},
		},
		{
			pane:    p.provisioningPane,
			trigger: p.provisioningPickerBtn,
			back:    p.provisioningBackBtn,
			section: "secProvisioning",
			initialFocus: func() *dom.Node {
				return p.provisioningPane.QuerySelector(".toggle-switch")
			},
		},
		{
			pane:         p.splitTunnelPane,
			trigger:      p.splitTunnelPickerBtn,
			back:         p.splitTunnelBackBtn,
			section:      "secSplitTunnel",
			render:       p.renderSplitPane,
			initialFocus: func() *dom.Node { return p.splitTunnelSearch },
		},
	}

	p.activeSubpane = nil

	for _, entry := range p.subpanes {
		onClick(entry.trigger, func() { p.openSubpane(entry) })
		onClick(entry.back, func() { p.closeSubpane(true) })
	}

	on(d.Root, "keydown", func(e *dom.Event) {
		// Defer to a stacked modal (Devices / Update) so Escape backs out one layer.
		if e.Key == "Escape" && p.settingsOverlay.HasClass("visible") && !p.isSubModalOpen() {
			e.PreventDefault()
			e.StopPropagation()
			// A picker filling the pane is a layer of its own: back out to the sections
			// first, and only close Settings on a second press.
			if p.isSubpaneOpen() {
				p.closeSubpane(true)
			} else {
				p.closeSettings()
			}
		}
	})

	onClick(p.serverPickerBtn, p.openServerPicker)
	onClick(p.serverPickerOverlayCloseBtn, p.closeServerPicker)

	// ── Multihop ──
	p.multihopLocal = false
	p.entryChoiceLocal = ""
	p.activeEntryId = ""
	p.entrySlotKey = ""

	p.multihopRedialTimer = 0

	onClick(p.multihopBtn, func() {
		p.multihopLocal = !p.multihopLocal
		if p.multihopLocal && p.entryFor(p.serverSelect.Value()) == nil {
			p.showToast(p.t("multihop.noEntries"), 5000, false)
		}
		if !p.multihopLocal {
			p.closeEntryPop()
		}
		p.applyMultihopChange()
	})

	on(d.Root, "pointerdown", func(e *dom.Event) {
		target := e.Target
		if p.multihopEntryPop.Hidden() || p.multihopEntryPop.Contains(target) {
			return
		}
		if target != nil && target.Closest(".region-entry-slot") != nil {
			return
		}
		p.closeEntryPop()
	})

	on(d.Root, "keydown", func(e *dom.Event) {
		if e.Key != "Escape" || p.multihopEntryPop.Hidden() {
			return
		}
		e.PreventDefault()
		p.closeEntryPop()
		p.regionSlots.QuerySelector(".region-entry-slot").Focus()
	})

	// Keep the server list current whenever the app comes back into view — shown
	// from the tray, restored from minimize, or otherwise unhidden.
	on(d.Root, "visibilitychange", func(*dom.Event) {
		if p.hidden {
			return
		}
		// Hidden drops to the idle cadence, so sample once straight away rather than
		// showing whatever was true up to two seconds before the window reappeared.
		p.pollNow()
		p.async(p.refreshServersWithRetry)
		if p.authState.Authenticated {
			p.refreshEntitlement(0)
		}
	})

	on(d.Root, "keydown", func(e *dom.Event) {
		// Defer to a stacked modal (Devices / Update) the same way Settings does —
		// stopPropagation doesn't stop a sibling listener on the same document.
		if e.Key == "Escape" && p.serverPickerOverlay.HasClass("visible") && !p.isSubModalOpen() {
			e.PreventDefault()
			e.StopPropagation()
			p.closeServerPicker()
		}
	})

	// Escape closes the stacked Devices / Update modals (checked before the
	// full-screen overlays above, which defer via isSubModalOpen()).
	on(d.Root, "keydown", func(e *dom.Event) {
		if e.Key != "Escape" {
			return
		}
		if p.devicesModal.HasClass("visible") {
			e.PreventDefault()
			e.StopPropagation()
			p.devicesModal.RemoveClass("visible")
		} else if p.diagnosticsModal.HasClass("visible") {
			e.PreventDefault()
			e.StopPropagation()
			p.closeDiagnosticsModal()
		} else if p.updateOverlay.HasClass("visible") {
			e.PreventDefault()
			e.StopPropagation()
			p.hideUpdateModal()
		}
	})

	onClick(p.copyLogsBtn, func() {
		p.async(func() {
			text := p.logsEl.TextContent()
			if clientkit.JSTrim(text) == "" {
				p.setUiMessage(p.t("logs.noneToCopy"))
				return
			}
			// The clipboard write is treated as success; the TS catch
			// (setUiMessage(reportError("copyLogs", error))) is unreachable.
			p.copyTextToClipboard(text)
			p.setUiMessage(p.t("logs.copied"))
		})
	})

	onClick(p.copyDiagnosticsBtn, func() {
		p.async(func() {
			// `if (!daemonApi)` — the bridge is always present.
			p.uiWorking = true
			p.updateBusyIndicator()
			// buildDiagnosticsReport catches every read itself and the clipboard
			// write is treated as success, so the TS catch
			// (setUiMessage(reportError("copyDiagnostics", error))) is unreachable.
			report := p.buildDiagnosticsReport()
			p.copyTextToClipboard(report)
			p.setUiMessage(p.t("logs.diagnosticsCopied"))
			p.uiWorking = false
			p.updateBusyIndicator()
		})
	})

	onClick(p.openLogsFolderBtn, func() {
		p.fire(bridge.ChOpenLogsFolder)
	})
}

// ── Fullscreen settings overlay ───────────────────────────────

// updateSettingsSummaries: collapsed rows carry their current value, so state
// is readable without opening anything. Reuses the control labels rather than
// new strings.
func (p *Presenter) updateSettingsSummaries() {
	off := p.t("settings.summary.off")

	provisioning := []string{}
	if p.hubDirectIpToggle.Checked() {
		provisioning = append(provisioning, p.t("settings.provisioning.directIp.title"))
	}
	if p.hubRealityToggle.Checked() {
		provisioning = append(provisioning, p.t("settings.provisioning.hubReality.title"))
	}
	if p.hubShadowsocksToggle.Checked() {
		provisioning = append(provisioning, p.t("settings.provisioning.hubShadowsocks.title"))
	}
	if p.hubFrontedToggle.Checked() {
		provisioning = append(provisioning, p.t("settings.provisioning.hubFronted.title"))
	}
	if p.hubNormalToggle.Checked() {
		provisioning = append(provisioning, p.t("settings.provisioning.hubNormal.title"))
	}
	provisioningSummary := off
	if len(provisioning) > 0 {
		provisioningSummary = strings.Join(provisioning, " · ")
	}
	p.setProvisioningValue.SetTextContent(provisioningSummary)
	p.provisioningPickerValue.SetTextContent(provisioningSummary)

	transport := p.preferredTransportSelect.SelectedOption()
	if transport != nil {
		p.setTransportValue.SetTextContent(transport.TextContent())
	} else {
		p.setTransportValue.SetTextContent("")
	}
	p.syncTransportChoice()

	mtu := p.wireguardMtuInput.Value()
	if mtu == "" {
		mtu = jsNum(mtuDefault)
	}
	network := []string{"MTU " + mtu}
	dnsChoice := p.dnsPresetSelect.SelectedOption()
	if p.dnsPresetSelect.Value() != "automatic" && dnsChoice != nil {
		network = append(network, dnsChoice.TextContent())
	}
	if p.allowLanToggle.Checked() {
		network = append(network, p.t("settings.network.allowLan.title"))
	}
	// The badge, not the title: the full name overflows the nav summary line.
	if p.postQuantumToggle.Checked() {
		network = append(network, p.t("hero.postQuantumBadge"))
	}
	p.setNetworkValue.SetTextContent(strings.Join(network, " · "))
	p.renderSplitSummaries()

	startup := []string{}
	if p.launchAtStartupToggle.Checked() {
		startup = append(startup, p.t("settings.startup.launch.title"))
	}
	if p.autoConnectToggle.Checked() {
		startup = append(startup, p.t("settings.startup.autoConnect.title"))
	}
	if p.lockdownToggle.Checked() {
		startup = append(startup, p.t("settings.startup.lockdown.title"))
	}
	if len(startup) > 0 {
		p.setStartupValue.SetTextContent(strings.Join(startup, " · "))
	} else {
		p.setStartupValue.SetTextContent(off)
	}

	if p.notificationsToggle.Checked() {
		p.setNotificationsValue.SetTextContent(p.t("settings.notifications.status.title"))
	} else {
		p.setNotificationsValue.SetTextContent(off)
	}
	if p.panicWipeToggle.Checked() {
		p.setPanicValue.SetTextContent(p.t("settings.panic.enable.title"))
	} else {
		p.setPanicValue.SetTextContent(off)
	}
	if p.hubInTunnelToggle.Checked() {
		p.setDeveloperValue.SetTextContent(p.t("settings.developer.hubInTunnel.title"))
	} else {
		p.setDeveloperValue.SetTextContent(off)
	}

	var language *dom.Node
	if p.languageSelect != nil {
		language = p.languageSelect.SelectedOption()
	}
	if language != nil {
		p.setLanguageValue.SetTextContent(language.TextContent())
	} else {
		p.setLanguageValue.SetTextContent("")
	}

	p.setAppearanceValue.SetTextContent(p.appearanceSummary())
}

// formatSubscriptionDate is ` ${new Date(iso).toLocaleDateString(...)}`.
func (p *Presenter) formatSubscriptionDate(iso string) string {
	if iso == "" {
		return ""
	}
	when, ok := parseJSDate(iso)
	if !ok {
		// toLocaleDateString on an invalid Date.
		return " Invalid Date"
	}
	return " " + intl.DateMedium(p.localeTag(), when.Local())
}

// parseJSDate is new Date(iso) for the ISO forms the hub sends: date-only
// forms are UTC, date-times without an offset are local time.
func parseJSDate(iso string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(layout, iso); err == nil {
			return t, true
		}
	}
	for _, layout := range []string{"2006-01-02", "2006-01", "2006"} {
		if t, err := time.Parse(layout, iso); err == nil {
			return t, true
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05.999999999", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, iso, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

type subscriptionTextResult struct {
	text string
	warn bool
}

func (p *Presenter) subscriptionText(sub *SubscriptionInfo) subscriptionTextResult {
	if sub == nil {
		return subscriptionTextResult{text: p.t("sub.none"), warn: false}
	}
	when := p.formatSubscriptionDate(strOr(sub.ExpiresAt, ""))
	dashWhen := ""
	if when != "" {
		dashWhen = " —" + when
	}
	// Before the status branch: a lapsed prepaid plan still reads "active", so
	// status-first would quote an expiry date already in the past.
	if sub.Entitled != nil && !*sub.Entitled {
		return subscriptionTextResult{text: p.t("sub.expired") + dashWhen, warn: true}
	}
	if sub.Status == "active" || sub.Status == "trialing" {
		trial := ""
		if sub.Status == "trialing" {
			trial = p.t("sub.trialPrefix")
		}
		verb := p.t("sub.expires")
		if sub.Renews {
			verb = p.t("sub.renews")
		}
		return subscriptionTextResult{text: trial + verb + when, warn: false}
	}
	if sub.Status == "past_due" {
		return subscriptionTextResult{text: p.t("sub.pastDue") + dashWhen, warn: true}
	}
	return subscriptionTextResult{text: p.t("sub.none"), warn: false}
}

// refreshEntitlement asks the hub whether this account may connect; a "no"
// raises the expired screen. The promise resolves false when the hub could
// not be asked; the verdict lands no sooner than holdMs.
func (p *Presenter) refreshEntitlement(holdMs float64) *loop.Promise {
	p.latestEntitlementCheck = p.l.Async(func() any { return p.checkEntitlement(holdMs) })
	return p.latestEntitlementCheck
}

func (p *Presenter) checkEntitlement(holdMs float64) bool {
	// `if (!pangeaApi) return false;` — the bridge is always present.
	p.entitlementGeneration++
	gen := p.entitlementGeneration
	held := p.l.Sleep(holdMs)
	sub, err := call[*SubscriptionInfo](p, bridge.ChGetSubscription)
	if err != nil {
		p.await(held)
		return false
	}
	p.await(held)
	if gen != p.entitlementGeneration {
		return true // a newer check owns the verdict
	}
	// Absent on older hubs: assume entitled rather than locking someone out.
	if sub == nil {
		p.entitled = nil
		p.expiredAt = ""
	} else {
		v := !(sub.Entitled != nil && !*sub.Entitled)
		p.entitled = &v
		p.expiredAt = strOr(sub.ExpiresAt, "")
	}
	p.updateServerControlStates()
	return true
}

// refreshSubscription is fetched fresh each time Settings opens so
// expiry/renewal is always current.
func (p *Presenter) refreshSubscription() {
	p.accountSubscription.RemoveClass("account-subscription-warn")
	// `if (!pangeaApi)` — the bridge is always present.
	p.accountSubscription.SetTextContent(p.t("common.loading"))
	sub, err := call[*SubscriptionInfo](p, bridge.ChGetSubscription)
	if err != nil {
		sub = nil
	}
	r := p.subscriptionText(sub)
	p.accountSubscription.SetTextContent(r.text)
	p.accountSubscription.ToggleClass("account-subscription-warn", r.warn)
	// Settings just told us the truth — keep the connect gate in step with it.
	if sub != nil {
		v := !(sub.Entitled != nil && !*sub.Entitled)
		p.entitled = &v
		p.expiredAt = strOr(sub.ExpiresAt, "")
		p.updateServerControlStates()
	}
}

// ── Overlay focus management ──────────────────────────────────

// overlayUnderlays is a function, not a const: `shell` is declared further
// down the module.
func (p *Presenter) overlayUnderlays() []*dom.Node {
	return []*dom.Node{p.shell, p.loginScreen}
}

func (p *Presenter) activateOverlay(overlay *dom.Node) {
	p.overlayReturnFocus = append(p.overlayReturnFocus, p.activeElement())
	for _, el := range p.overlayUnderlays() {
		el.SetAttribute("inert", "")
	}
	focusTarget := overlay.QuerySelector("button:not([hidden]), [href], input, select, textarea")
	p.setTimeout(func() {
		if focusTarget != nil {
			focusTarget.Focus()
		} else {
			overlay.Focus()
		}
	}, 0)
}

func (p *Presenter) deactivateOverlay() {
	// Only re-enable the layer below once no full-screen overlay remains open.
	if !p.settingsOverlay.HasClass("visible") && !p.serverPickerOverlay.HasClass("visible") {
		for _, el := range p.overlayUnderlays() {
			el.RemoveAttribute("inert")
		}
	}
	var prev *dom.Node
	if n := len(p.overlayReturnFocus); n > 0 {
		prev = p.overlayReturnFocus[n-1]
		p.overlayReturnFocus = p.overlayReturnFocus[:n-1]
	}
	if prev != nil {
		prev.Focus()
	}
}

// isSubModalOpen is true while a modal is stacked above the full-screen
// overlays, so their Escape handlers can defer to the top layer instead of
// closing the layer beneath it.
func (p *Presenter) isSubModalOpen() bool {
	return p.devicesModal.HasClass("visible") ||
		p.diagnosticsModal.HasClass("visible") ||
		p.updateOverlay.HasClass("visible")
}

// showAccountSignInMethod: a browser sign-in has no account number on this
// computer: the row turns into a pointer to the website, where the number can
// be seen.
func (p *Presenter) showAccountSignInMethod(browser bool) {
	p.accountBrowserNotice.SetHidden(!browser)
	p.accountNumberField.SetHidden(browser)
}

func (p *Presenter) hideAccountNumber() {
	p.revealedAccountNumber = ""
	p.accountNumberValue.SetTextContent(accountNumberMask)
	p.accountNumberValue.RemoveClass("revealed")
	p.accountNumberToggleBtn.SetTextContent(p.t("settings.account.show"))
	p.accountNumberCopyBtn.SetHidden(true)
	p.accountNumberCopyBtn.RemoveClass("copied")
}

// revealAccountNumber: fetched only on demand so the credential never sits in
// the DOM unasked.
func (p *Presenter) revealAccountNumber() {
	result, err := call[*AccountNumberResult](p, bridge.ChGetAccountNumber)
	if err != nil {
		result = nil
	}
	if result != nil && result.Kind == "browser" {
		p.showAccountSignInMethod(true)
		return
	}
	if result == nil || result.Kind != "number" {
		p.accountNumberValue.SetTextContent(p.t("common.dash"))
		return
	}
	p.revealedAccountNumber = view.FormatAccountNumberInput(result.Value)
	p.accountNumberValue.SetTextContent(p.revealedAccountNumber)
	p.accountNumberValue.AddClass("revealed")
	p.accountNumberToggleBtn.SetTextContent(p.t("settings.account.hide"))
	p.accountNumberCopyBtn.SetHidden(false)
}

func (p *Presenter) openSettings() {
	p.settingsOverlay.AddClass("visible")
	p.settingsOverlay.SetAttribute("aria-hidden", "false")
	// Always open on the section list, never on a picker left over from last time.
	p.closeSubpane(false)
	version := p.appVersionEl.TextContent()
	if version == "" {
		version = p.t("common.dash")
	}
	p.settingsVersionEl.SetTextContent(version)
	p.updateSettingsSummaries()
	p.settingsSpyLockUntil = 0
	p.setScrollTop(p.settingsPane, 0, "auto")
	p.sizeSettingsTail()
	p.syncSettingsNav()
	// Signed out, the account rows have nothing to act on — Settings is still
	// reachable from the sign-in screen for language, theme and bypass methods.
	p.settingsAccountActions.SetHidden(!p.authState.Authenticated)
	p.settingsAccountBar.SetHidden(!p.authState.Authenticated)
	p.showAccountSignInMethod(p.authState.SignInMethod == "browser")
	if p.authState.Authenticated {
		p.async(p.refreshSubscription)
	}
	p.async(p.loadSplitTunnel)
	p.activateOverlay(p.settingsOverlay)
}

func (p *Presenter) closeSettings() {
	p.settingsOverlay.RemoveClass("visible")
	p.settingsOverlay.SetAttribute("aria-hidden", "true")
	p.stopRail()
	p.hideAccountNumber()
	p.deactivateOverlay()
}

// ── Settings nav rail ─────────────────────────────────────────

func (p *Presenter) markSettingsNav(sectionId string) {
	for _, item := range p.settingsNavItems {
		target, ok := item.Data("settingsTarget")
		active := ok && target == sectionId
		wasActive := item.HasClass("is-active")
		item.ToggleClass("is-active", active)
		if active {
			item.SetAttribute("aria-current", "true")
		} else {
			item.RemoveAttribute("aria-current")
		}
		if active && !wasActive {
			p.revealNavItem(item)
		}
	}
}

// revealNavItem: the rail overflows at 640x440. Scrolled by hand:
// scrollIntoView could also move the off-screen overlay's ancestors. With no
// layout reported there is nothing to measure, so the rail stays put (as at
// rest, with every item in view).
func (p *Presenter) revealNavItem(item *dom.Node) {
	rail, okRail := p.geom(p.settingsNav)
	box, okBox := p.geom(item)
	if !okRail || !okBox {
		return
	}
	// The row's box in the rail's own scroll space. The offsets that keep it
	// fully in view are the window the spring may settle in.
	top := box.Top - rail.Top + p.scrollTopOf(p.settingsNav)
	p.railLo = top + (box.Bottom - box.Top) - rail.ClientHeight
	p.railHi = top
	p.railBounded = true
	p.followPane()
}

// followPane points the rail at where the pane's scroll puts it: the same
// fraction of its own travel the pane has covered, held to the window that
// keeps the current row visible. It starts the spring if the rail is not
// already there; with no layout reported (or a rail that fits) it does
// nothing, as at rest.
func (p *Presenter) followPane() {
	rail, okRail := p.geom(p.settingsNav)
	pane, okPane := p.geom(p.settingsPane)
	if !okRail || !okPane {
		return
	}
	railMax := rail.ScrollHeight - rail.ClientHeight
	paneMax := pane.ScrollHeight - pane.ClientHeight
	if railMax <= 0 || paneMax <= 0 {
		return
	}
	target := math.Min(math.Max(pane.ScrollTop/paneMax, 0), 1) * railMax
	if p.railBounded {
		lo, hi := math.Max(p.railLo, 0), math.Min(p.railHi, railMax)
		if lo <= hi {
			target = math.Min(math.Max(target, lo), hi)
		}
	}
	if p.railTimer == 0 {
		// At rest: start from where the rail really is (it may have been
		// scrolled by hand).
		p.railPos = rail.ScrollTop
		p.railVel = 0
		if math.Abs(target-p.railPos) < railRest {
			return
		}
		p.railLastMs = p.nowMs()
		p.railTimer = p.setTimeout(p.railTick, railFrameMs)
	}
	p.railTarget = target
}

// railStep advances a critically damped spring by dt seconds (the exact
// solution, so it is stable at any frame time).
func railStep(pos, vel, target, dt float64) (float64, float64) {
	d := pos - target
	e := math.Exp(-railOmega * dt)
	j := vel + railOmega*d
	return target + (d+j*dt)*e, (vel - railOmega*j*dt) * e
}

func (p *Presenter) railTick() {
	p.railTimer = 0
	rail, ok := p.geom(p.settingsNav)
	if !ok || !p.settingsOverlay.HasClass("visible") {
		p.railVel = 0
		return
	}
	now := p.nowMs()
	dt := math.Min(math.Max((now-p.railLastMs)/1000, 0), 0.05)
	p.railLastMs = now
	p.railPos, p.railVel = railStep(p.railPos, p.railVel, p.railTarget, dt)
	if math.Abs(p.railTarget-p.railPos) < railRest && math.Abs(p.railVel) < railRest*8 {
		p.railPos, p.railVel = p.railTarget, 0
	} else {
		p.railTimer = p.setTimeout(p.railTick, railFrameMs)
	}
	// Whole pixels, as the shells scroll: a fraction would only shimmer.
	if y := math.Round(p.railPos); y != rail.ScrollTop {
		p.setScrollTop(p.settingsNav, y, "auto")
	}
}

// stopRail parks the spring (settings closed).
func (p *Presenter) stopRail() {
	if p.railTimer != 0 {
		p.clearTimeout(p.railTimer)
		p.railTimer = 0
	}
	p.railVel = 0
}

// syncSettingsNav lights up whichever section currently sits at the top of
// the pane. With no layout reported it reads the pane as Chrome has it at
// rest, scrolled to the top: the first visible section is current.
func (p *Presenter) syncSettingsNav() {
	if p.nowMs() < p.settingsSpyLockUntil || len(p.settingsSections) == 0 {
		return
	}
	pane, known := p.geom(p.settingsPane)
	scrollTop := pane.ScrollTop
	if known && scrollTop+pane.ClientHeight >= pane.ScrollHeight-4 {
		var shown []*dom.Node
		for _, section := range p.settingsSections {
			if !section.Hidden() {
				shown = append(shown, section)
			}
		}
		if len(shown) > 0 {
			p.markSettingsNav(shown[len(shown)-1].ID())
		}
		return
	}
	var visible []*dom.Node
	for _, section := range p.settingsSections {
		if !section.Hidden() {
			visible = append(visible, section)
		}
	}
	if len(visible) == 0 {
		return
	}
	active := visible[0]
	if known {
		for _, section := range visible {
			g, ok := p.geom(section)
			if ok && g.OffsetTop-scrollTop <= settingsJumpGutter*2 {
				active = section
			}
		}
	}
	p.markSettingsNav(active.ID())
}

// sizeSettingsTail: tail room so the last (short) section can still scroll to
// the top of the pane — otherwise its rail row could only ever light up at
// full scroll. With no layout reported there is nothing to size, so the
// inline padding is left alone.
func (p *Presenter) sizeSettingsTail() {
	var visible []*dom.Node
	for _, section := range p.settingsSections {
		if !section.Hidden() {
			visible = append(visible, section)
		}
	}
	if len(visible) == 0 {
		return
	}
	last := visible[len(visible)-1]
	pane, okPane := p.geom(p.settingsPane)
	box, okLast := p.geom(last)
	if !okPane || !okLast {
		return
	}
	room := pane.ClientHeight - box.OffsetHeight - settingsJumpGutter*2
	p.settingsPane.StyleSet("padding-bottom", jsNum(math.Max(24, room))+"px")
}

// ── Connection method picker (full right pane) ────────────────

// renderTransportOptions builds one row per option in the (hidden) select
// that holds the real state.
func (p *Presenter) renderTransportOptions() {
	p.transportOptions.ReplaceChildren()
	for _, option := range p.preferredTransportSelect.Options() {
		row := p.create("button")
		row.SetType("button")
		row.SetClassName("option-row")
		row.SetAttribute("role", "radio")
		row.SetData("value", option.Value())

		copyEl := p.create("span")
		copyEl.SetClassName("option-copy")

		title := p.create("span")
		title.SetClassName("option-title")
		title.SetTextContent(option.TextContent())
		copyEl.AppendChild(title)

		if descKey, ok := transportDescriptions[option.Value()]; ok {
			desc := p.create("span")
			desc.SetClassName("option-desc")
			desc.SetTextContent(p.t(descKey))
			copyEl.AppendChild(desc)
		}

		check := p.create("span")
		check.SetClassName("option-check")
		check.SetInnerHTML(checkSVG)

		row.Append(copyEl, check)
		onClick(row, func() { p.selectTransport(option.Value()) })
		p.transportOptions.AppendChild(row)
	}
	p.syncTransportChoice()
}

// syncTransportChoice mirrors the select's current value onto the rows and
// the section button.
func (p *Presenter) syncTransportChoice() {
	current := p.preferredTransportSelect.Value()
	if sel := p.preferredTransportSelect.SelectedOption(); sel != nil {
		p.transportPickerValue.SetTextContent(sel.TextContent())
	} else {
		p.transportPickerValue.SetTextContent("")
	}
	for _, row := range p.transportOptions.Children() {
		v, ok := row.Data("value")
		row.SetAttribute("aria-checked", boolStr(ok && v == current))
	}
	// Only Automatic has a cascade to race.
	p.transportRaceToggle.SetDisabled(current != "auto")
	p.transportRaceRow.ToggleClass("is-disabled", current != "auto")
	// Gaming mode is Tectonic's, so it only applies where Tectonic can run.
	gamingApplies := current == "auto" || current == "tectonic"
	p.gamingModeToggle.SetDisabled(!gamingApplies)
	p.gamingModeRow.ToggleClass("is-disabled", !gamingApplies)
}

// selectTransport routes the choice back through the select so every
// existing handler runs.
func (p *Presenter) selectTransport(value string) {
	if p.preferredTransportSelect.Value() == value {
		return
	}
	p.preferredTransportSelect.SetValue(value)
	p.syncTransportChoice()
	p.preferredTransportSelect.DispatchEvent(&dom.Event{Type: "change", Bubbles: true, SelectionStart: -1})
}

// ── Sub-panes ─────────────────────────────────────────────────

func (p *Presenter) isSubpaneOpen() bool {
	return p.activeSubpane != nil
}

func (p *Presenter) openSubpane(entry *Subpane) {
	if entry.render != nil {
		entry.render()
	}
	p.settingsPane.SetHidden(true)
	for _, other := range p.subpanes {
		other.pane.SetHidden(other != entry)
	}
	entry.trigger.SetAttribute("aria-expanded", "true")
	p.activeSubpane = entry
	p.markSettingsNav(entry.section)
	if focus := entry.initialFocus(); focus != nil {
		focus.Focus()
	} else {
		entry.back.Focus()
	}
}

func (p *Presenter) closeSubpane(restoreFocus bool) {
	entry := p.activeSubpane
	if entry == nil {
		return
	}
	entry.pane.SetHidden(true)
	entry.trigger.SetAttribute("aria-expanded", "false")
	p.activeSubpane = nil
	p.settingsPane.SetHidden(false)
	p.syncSettingsNav()
	if restoreFocus {
		entry.trigger.Focus()
	}
}

// ── Server picker ─────────────────────────────────────────────

func (p *Presenter) openServerPicker() {
	if p.serverPickerBtn.Disabled() {
		return
	}
	p.serverPickerOverlay.AddClass("visible")
	p.serverPickerOverlay.SetAttribute("aria-hidden", "false")
	p.serverPickerBtn.SetAttribute("aria-expanded", "true")
	p.activateOverlay(p.serverPickerOverlay)
	// Refresh the list (and its load values) every time the picker opens.
	p.async(p.refreshServersWithRetry)
}

func (p *Presenter) closeServerPicker() {
	p.serverPickerOverlay.RemoveClass("visible")
	p.serverPickerOverlay.SetAttribute("aria-hidden", "true")
	p.serverPickerBtn.SetAttribute("aria-expanded", "false")
	p.deactivateOverlay()
}

// ── Multihop ───────────────────────────────────────────────

func (p *Presenter) hasEntryCapableServers() bool {
	for _, s := range p.servers {
		if isTrue(s.Multihop) {
			return true
		}
	}
	return false
}

func (p *Presenter) multihopActive() bool { return p.multihopLocal }

func (p *Presenter) entryFor(exitId string) *Server {
	entry := view.ResolveEntry(viewServers(p.getVisibleServers()), exitId, p.entryChoiceLocal)
	if entry == nil {
		return nil
	}
	return p.serverByID(entry.ID)
}

// entryRegionKeyFor is the entry's region key, "" (null) when there is none.
func (p *Presenter) entryRegionKeyFor(exitId string) string {
	entry := p.entryFor(exitId)
	if entry == nil {
		return ""
	}
	return view.RegionKeyOf(entry.view())
}

// hopFor: ("", true) is single-hop (TS null); ok false is TS undefined —
// multihop is on but nothing can serve as the entry.
func (p *Presenter) hopFor(exitId string) (entry string, ok bool) {
	if !p.multihopActive() {
		return "", true
	}
	e := p.entryFor(exitId)
	if e == nil {
		return "", false
	}
	return e.ID, true
}

// connectPlanForResult is {exits, entry}; Entry "" is null.
type connectPlanForResult struct {
	Exits []string
	Entry string
}

func (p *Presenter) connectPlanFor(serverId string) *connectPlanForResult {
	entry, ok := p.hopFor(serverId)
	if !ok {
		return nil
	}
	exits := []string{}
	for _, id := range p.serverRetryPlan(serverId) {
		// TS compares against null when single-hop, so no id is dropped then.
		if entry != "" && id == entry {
			continue
		}
		exits = append(exits, id)
	}
	return &connectPlanForResult{Exits: exits, Entry: entry}
}

func (p *Presenter) regionNameOf(server *Server) string {
	if region := view.RegionOfServer(p.visibleRegions, server.ID); region != nil {
		return region.Name
	}
	return server.Name
}

func (p *Presenter) persistMultihop() {
	// `if (!pangeaApi) return;` — the bridge is always present.
	var entryServerId any
	if p.entryChoiceLocal != "" {
		entryServerId = p.entryChoiceLocal
	}
	// A failure was only logged.
	_, _ = call[any](p, bridge.ChSetMultihop, map[string]any{"enabled": p.multihopLocal, "entryServerId": entryServerId})
}

func (p *Presenter) applyMultihopChange() {
	p.renderServers()
	p.async(p.persistMultihop)
	if p.multihopRedialTimer != 0 {
		p.clearTimeout(p.multihopRedialTimer)
	}
	p.multihopRedialTimer = p.setTimeout(func() {
		p.multihopRedialTimer = 0
		if p.currentDaemonState == "CONNECTED" && !p.serverWorking && !p.connectInFlight && !p.disconnectingVisual && p.serverSelect.Value() != "" {
			serverId := p.serverSelect.Value()
			p.async(func() { p.switchToServer(serverId, p.serverRetryPlan(serverId)) })
		}
	}, 600)
}

func (p *Presenter) chooseEntry(entryId string) {
	p.entryChoiceLocal = entryId
	p.closeEntryPop()
	p.applyMultihopChange()
}

// ── Entry popover, opened from the Entry tile ──

// openEntryPop places the popover from layout; with none reported the inline
// top / max-height are left as they were.
func (p *Presenter) openEntryPop(anchor *dom.Node) {
	p.multihopEntryPop.SetHidden(false)
	// Just under the tiles; the hero card is the positioning box.
	card, okCard := p.geom(p.heroCard)
	box, okAnchor := p.geom(anchor)
	if okCard && okAnchor {
		top := box.Bottom - card.Top + 6
		p.multihopEntryPop.StyleSet("top", jsNum(top)+"px")
		// The card clips its overflow, so a long entry list scrolls inside the popover instead.
		p.multihopEntryPop.StyleSet("max-height", jsNum(math.Max(120, (card.Bottom-card.Top)-top-12))+"px")
	}
	anchor.SetAttribute("aria-expanded", "true")
	p.multihopEntryPop.QuerySelector(`.multihop-chip[aria-checked="true"]`).Focus()
}

func (p *Presenter) closeEntryPop() {
	if p.multihopEntryPop.Hidden() {
		return
	}
	p.multihopEntryPop.SetHidden(true)
	if tile := p.regionSlots.QuerySelector(".region-entry-slot"); tile != nil {
		tile.SetAttribute("aria-expanded", "false")
	}
}

// shownEntry is the entry in use while connected, else the one the next
// connect would take.
func (p *Presenter) shownEntry(exitId string) *Server {
	connected := p.currentDaemonState == "CONNECTED" && !p.disconnectingVisual
	if connected && p.activeEntryId != "" {
		return p.serverByID(p.activeEntryId)
	}
	return p.entryFor(exitId)
}

func (p *Presenter) buildEntrySlot(exitId string) *dom.Node {
	entry := p.shownEntry(exitId)
	row := p.create("button")
	row.SetType("button")
	row.SetClassName("region-row region-entry-slot")
	row.SetAttribute("aria-haspopup", "dialog")
	row.SetAttribute("aria-expanded", boolStr(!p.multihopEntryPop.Hidden()))
	row.SetAttribute("aria-controls", "multihopEntryPop")
	row.ToggleClass("is-missing", entry == nil)

	country := ""
	if entry != nil {
		country = entry.Country
	}
	row.Append(p.buildFlag(country, "region-flag"))
	text := p.create("span")
	text.SetClassName("region-text")
	name := p.create("span")
	name.SetClassName("region-name")
	if entry != nil {
		name.SetTextContent(p.regionNameOf(entry))
	} else {
		name.SetTextContent(p.t("multihop.none"))
	}
	sub := p.create("span")
	sub.SetClassName("region-sub")
	switch {
	case entry == nil:
		sub.SetTextContent(p.t("multihop.noEntries"))
	case p.entryChoiceLocal != "":
		sub.SetTextContent(entry.ID)
	default:
		sub.SetTextContent(p.t("multihop.auto") + " · " + entry.ID)
	}
	text.Append(name, sub)
	row.Append(text, p.buildRoleTag("multihop.entry"))

	onClick(row, func() {
		if p.multihopEntryPop.Hidden() {
			p.openEntryPop(row)
		} else {
			p.closeEntryPop()
		}
	})
	return row
}

func (p *Presenter) buildRoleTag(key string) *dom.Node {
	tag := p.create("span")
	tag.SetClassName("region-role")
	tag.SetTextContent(p.t(key))
	return tag
}

// refreshEntrySlot re-renders the hero when the entry it shows changes
// (polls call this every second).
func (p *Presenter) refreshEntrySlot() {
	key := ""
	if p.multihopActive() {
		shown := ""
		if e := p.shownEntry(p.serverSelect.Value()); e != nil {
			shown = e.ID
		}
		key = shown + "|" + p.entryChoiceLocal
	}
	if key == p.entrySlotKey {
		return
	}
	p.entrySlotKey = key
	if len(p.visibleRegions) > 0 {
		p.syncServerPicker()
	}
}

// buildEntryChip: region nil is the Automatic chip.
func (p *Presenter) buildEntryChip(region *view.Region, selected bool, blocked bool) *dom.Node {
	chip := p.create("button")
	chip.SetType("button")
	chip.SetClassName("multihop-chip")
	chip.SetAttribute("role", "radio")
	chip.SetAttribute("aria-checked", boolStr(selected))
	chip.SetDisabled(blocked)
	name := p.create("span")
	name.SetClassName("multihop-chip-name")
	if region != nil {
		name.SetTextContent(region.Name)
		chip.Append(p.buildFlag(region.Country, "multihop-chip-flag"), name)
		if blocked {
			chip.SetTitle(p.t("multihop.sameAsExit"))
		}
		onClick(chip, func() { p.chooseEntry(view.PickNode(region).ID) })
	} else {
		icon := p.create("span")
		icon.SetClassName("multihop-chip-auto")
		icon.SetInnerHTML(`<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12 3l1.9 5.6 5.6 1.9-5.6 1.9L12 18l-1.9-5.6-5.6-1.9 5.6-1.9z"/></svg>`)
		name.SetTextContent(p.t("multihop.auto"))
		chip.Append(icon, name)
		onClick(chip, func() { p.chooseEntry("") })
	}
	return chip
}

func (p *Presenter) renderMultihopControls() {
	available := p.authState.Authenticated && p.hasEntryCapableServers()
	p.multihopBtn.SetHidden(!available)
	p.multihopBtn.SetAttribute("aria-pressed", boolStr(p.multihopLocal))
	if !available || !p.multihopLocal {
		p.closeEntryPop()
		return
	}

	exitId := p.serverSelect.Value()
	// "" with hasExit/hasChosen false stands for TS null.
	hasExit := exitId != ""
	exitRegion := ""
	if hasExit {
		exitRegion = view.RegionKeyOf(view.ServerInfo{ID: exitId})
	}
	var capable []*Server
	for _, s := range p.getVisibleServers() {
		if isTrue(s.Multihop) {
			capable = append(capable, s)
		}
	}
	regions := view.GroupRegions(viewServers(capable))
	hasChosen := p.entryChoiceLocal != ""
	chosenRegion := ""
	if hasChosen {
		chosenRegion = view.RegionKeyOf(view.ServerInfo{ID: p.entryChoiceLocal})
	}
	chosenUsable := false
	if hasChosen && (!hasExit || chosenRegion != exitRegion) {
		for _, r := range regions {
			if r.Key == chosenRegion {
				chosenUsable = true
				break
			}
		}
	}

	chips := []any{p.buildEntryChip(nil, !chosenUsable, false)}
	for _, region := range regions {
		chips = append(chips, p.buildEntryChip(region, chosenUsable && region.Key == chosenRegion, hasExit && region.Key == exitRegion))
	}
	p.multihopEntryChips.ReplaceChildren(chips...)

	resolved := p.entryFor(exitId)
	switch {
	case chosenUsable:
		p.multihopEntryHint.SetTextContent("")
	case resolved != nil:
		p.multihopEntryHint.SetTextContent(p.t("multihop.autoVia", "region", p.regionNameOf(resolved)))
	default:
		p.multihopEntryHint.SetTextContent(p.t("multihop.noEntries"))
	}
}

func (p *Presenter) renderHeroLabel() {
	labelKey := "hero.region"
	if p.multihopActive() {
		labelKey = "multihop.title"
	}
	p.heroServerLabel.SetData("i18n", labelKey)
	p.heroServerLabel.SetTextContent(p.t(labelKey))
}
