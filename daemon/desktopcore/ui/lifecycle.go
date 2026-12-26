package ui

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/loop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/i18n"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/geo"
)

// index.ts lines 3378–4217: daemon recovery, screen swaps, language
// selection, init(), the update modal, refreshAll/refreshStatus/refreshLogs
// and the diagnostics report. Also the i18n module's initLocale (DOM side).
// (driftMap.ts buildDriftMap lives in render.go.)

// Resolved once at startup, before the shell shows. Changing it persists the
// choice and takes effect on the next launch.
const languageSystem = "system"

const updateDismissedKey = "pangea-vpn-update-dismissed"

// A finished install quits this app, so one still open after this has stalled.
const inPlaceInstallGraceMs = 10 * 60_000

type stateE struct {
	loadingScreen                   *dom.Node
	loadingMessage                  *dom.Node
	shell                           *dom.Node
	daemonRecoveryScreen            *dom.Node
	daemonRecoveryBtn               *dom.Node
	daemonRecoveryMessage           *dom.Node
	daemonRecoveryButtonLabel       *dom.Node
	daemonRecoveryTitle             *dom.Node
	daemonRecoveryDescription       *dom.Node
	daemonHealth                    view.DaemonHealth
	daemonRecoveryRestartInProgress bool
	daemonRecoveryAccountSetup      bool
	daemonRecoveryReturnFocus       *dom.Node
	daemonRecoveryResolvers         []func()
	daemonRecoveryInerted           []*dom.Node // a Set, iterated in insertion order

	// Bumped on every shell/login-screen swap so a stale animateOut().then() from
	// a superseded call can't remove a screen that was shown again in the meantime.
	shellLoginGeneration int

	languageSelect      *dom.Node
	languageRestartHint *dom.Node

	updateOverlay          *dom.Node
	updateCloseBtn         *dom.Node
	updateCurrentVersionEl *dom.Node
	updateLatestVersionEl  *dom.Node
	updateDownloadBtn      *dom.Node
	updateMessageEl        *dom.Node
	menuBadge              *dom.Node
	menuUpdateBtn          *dom.Node

	pendingUpdate     *UpdateInfo // {version, macOnly?} | null
	currentAppVersion string
	// macOS installs updates in place through the daemon; elsewhere the button
	// opens the release page.
	installsInPlace bool

	lastCloakWasDown bool
}

// daemonRestartResult is daemonApi.restartDaemon()'s reply.
type daemonRestartResult struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
}

func (p *Presenter) moduleE() {
	p.loadingScreen = p.byID("loadingScreen")
	p.loadingMessage = p.byID("loadingMessage")
	p.shell = p.doc.QuerySelector(".shell")
	p.daemonRecoveryScreen = p.byID("daemonRecoveryScreen")
	p.daemonRecoveryBtn = p.byID("daemonRecoveryBtn")
	p.daemonRecoveryMessage = p.byID("daemonRecoveryMessage")
	p.daemonRecoveryButtonLabel = p.daemonRecoveryBtn.QuerySelector(".daemon-recovery-button-label")
	p.daemonRecoveryTitle = p.byID("daemonRecoveryTitle")
	p.daemonRecoveryDescription = p.byID("daemonRecoveryDescription")
	p.daemonHealth = view.InitialDaemonHealth()
	p.daemonRecoveryRestartInProgress = false
	p.daemonRecoveryAccountSetup = false
	p.daemonRecoveryReturnFocus = nil
	p.daemonRecoveryResolvers = nil
	p.daemonRecoveryInerted = nil

	p.onAsync(p.daemonRecoveryBtn, "click", func() {
		if p.daemonRecoveryBtn.Disabled() {
			return
		}

		p.daemonRecoveryBtn.SetDisabled(true)
		p.daemonRecoveryRestartInProgress = true
		p.daemonRecoveryScreen.SetData("state", "working")
		p.daemonRecoveryBtn.SetAttribute("aria-busy", "true")
		if p.daemonRecoveryAccountSetup {
			p.daemonRecoveryButtonLabel.SetTextContent(p.t("daemonRecovery.settingUp"))
		} else {
			p.daemonRecoveryButtonLabel.SetTextContent(p.t("daemonRecovery.restarting"))
		}
		p.daemonRecoveryMessage.SetTextContent(p.t("daemonRecovery.waitingForApproval"))
		err := func() error {
			result, err := call[*daemonRestartResult](p, bridge.ChRestartDaemon)
			if err != nil {
				return err
			}
			if result == nil {
				return errors.New("Cannot read properties of undefined (reading 'ok')")
			}
			if !result.OK {
				msg := result.Error
				if msg == "" {
					msg = "daemon restart failed"
				}
				return errors.New(msg)
			}
			if _, err := call[json.RawMessage](p, bridge.ChGetStatus); err != nil {
				return err
			}
			p.completeDaemonRecovery(true)
			return nil
		}()
		if err != nil {
			p.daemonRecoveryRestartInProgress = false
			p.daemonRecoveryScreen.SetData("state", "error")
			p.daemonRecoveryBtn.RemoveAttribute("aria-busy")
			failedKey := "daemonRecovery.failed"
			if p.daemonRecoveryAccountSetup {
				failedKey = "daemonRecovery.setupFailed"
			}
			if p.verboseErrors {
				p.daemonRecoveryMessage.SetTextContent(p.t(failedKey) + " " + errMessage(err))
			} else {
				p.daemonRecoveryMessage.SetTextContent(p.t(failedKey))
			}
			p.daemonRecoveryBtn.SetDisabled(false)
			p.daemonRecoveryButtonLabel.SetTextContent(p.t("daemonRecovery.tryAgain"))
			p.daemonRecoveryBtn.Focus()
		}
	})

	p.shellLoginGeneration = 0

	// ── Language selection ────────────────────────────────
	p.languageSelect = p.byID("languageSelect")
	p.languageRestartHint = p.byID("languageRestartHint")

	p.updateOverlay = p.byID("updateOverlay")
	p.updateCloseBtn = p.byID("updateCloseBtn")
	p.updateCurrentVersionEl = p.byID("updateCurrentVersion")
	p.updateLatestVersionEl = p.byID("updateLatestVersion")
	p.updateDownloadBtn = p.byID("updateDownloadBtn")
	p.updateMessageEl = p.byID("updateMessage")
	p.menuBadge = p.byID("menuBadge")
	p.menuUpdateBtn = p.byID("menuUpdateBtn")

	p.pendingUpdate = nil
	p.currentAppVersion = ""
	p.installsInPlace = p.platform == "darwin"

	// Wire up electron-updater push events (window.autoUpdater is always there).
	p.onPush(bridge.ChUpdateAvailable, func(raw json.RawMessage) {
		var info UpdateInfo
		_ = json.Unmarshal(raw, &info)
		p.pendingUpdate = &UpdateInfo{Version: info.Version, MacOnly: info.MacOnly}
		p.menuBadge.SetHidden(false)
		p.menuUpdateBtn.SetHidden(false)
		p.showUpdateModal()
	})

	p.onPush(bridge.ChUpdateError, func(raw json.RawMessage) {
		var message string
		_ = json.Unmarshal(raw, &message)
		p.updateDownloadBtn.SetDisabled(false)
		p.updateDownloadBtn.SetTextContent(p.t("update.retryDownload"))
		p.updateMessageEl.SetTextContent(message)
	})

	p.onPush(bridge.ChUpdateProgress, func(raw json.RawMessage) {
		var progress UpdateProgress
		_ = json.Unmarshal(raw, &progress)
		if progress.Phase == "installing" {
			p.updateMessageEl.SetTextContent(p.t("update.verifying"))
		} else if progress.Percent == nil {
			p.updateMessageEl.SetTextContent(p.t("update.downloading"))
		} else {
			p.updateMessageEl.SetTextContent(p.t("update.downloadingPercent", "percent", *progress.Percent))
		}
	})

	on(p.updateCloseBtn, "click", func(e *dom.Event) {
		e.StopPropagation()
		p.hideUpdateModal()
	})

	on(p.updateOverlay, "click", func(e *dom.Event) {
		if e.Target == p.updateOverlay {
			p.hideUpdateModal()
		}
	})

	onClick(p.menuUpdateBtn, func() {
		p.menuDropdown.RemoveClass("open")
		p.menuBtn.SetAttribute("aria-expanded", "false")
		if p.pendingUpdate != nil {
			p.removeItem(updateDismissedKey)
		}
		p.showUpdateModal()
	})

	// (The `if (!updater)` branch is unreachable: the preload always exposes it.)
	p.onAsync(p.checkUpdatesBtn, "click", func() {
		p.checkUpdatesBtn.SetDisabled(true)
		label := p.checkUpdatesBtn.TextContent()
		p.checkUpdatesBtn.SetTextContent(p.t("update.checking"))
		info, err := call[*UpdateInfo](p, bridge.ChCheckForUpdates)
		if err != nil {
			p.showToast(p.t("update.checkFailed"), 5000, false)
		} else if info != nil && info.Available {
			// Open the modal even if this version was dismissed earlier, and always
			// take the version just reported — a stale pending one would be wrong.
			p.pendingUpdate = &UpdateInfo{Version: info.Version}
			p.removeItem(updateDismissedKey)
			p.showUpdateModal()
		} else if info != nil {
			p.showToast(p.t("update.onLatest"), 4000, true)
		} else {
			p.showToast(p.t("update.checkFailed"), 5000, false)
		}
		p.checkUpdatesBtn.SetTextContent(label)
		p.checkUpdatesBtn.SetDisabled(false)
	})

	p.onAsync(p.updateDownloadBtn, "click", func() {
		if p.pendingUpdate == nil {
			return
		}

		p.updateDownloadBtn.SetDisabled(true)
		if p.installsInPlace {
			p.updateDownloadBtn.SetTextContent(p.t("update.installingButton"))
		} else {
			p.updateDownloadBtn.SetTextContent(p.t("update.opening"))
		}
		p.updateMessageEl.SetTextContent("")

		result, err := call[*DownloadResult](p, bridge.ChDownloadAppUpdate)
		if err != nil {
			p.updateDownloadBtn.SetDisabled(false)
			p.updateDownloadBtn.SetTextContent(p.t("update.retry"))
			p.updateMessageEl.SetTextContent(p.reportError("updateDownload", err))
			return
		}
		if result != nil && result.Mode == "installing" {
			p.updateMessageEl.SetTextContent(p.t("update.installingHint"))
			p.setTimeout(func() {
				p.updateDownloadBtn.SetDisabled(false)
				p.updateDownloadBtn.SetTextContent(p.t("update.retry"))
				p.updateMessageEl.SetTextContent(p.t("update.installStalled"))
			}, inPlaceInstallGraceMs)
			return
		}
		p.updateDownloadBtn.SetDisabled(false)
		p.updateDownloadBtn.SetTextContent(p.t("update.viewDownload"))
		if result != nil && result.InstallFailed {
			p.updateMessageEl.SetTextContent(p.t("update.installFallback"))
		}
	})

	p.applyVerboseErrorsUi()

	// Tap version label 5 times to toggle verbose error messages
	{
		versionTapCount := 0
		versionTapTimer := 0
		p.appVersionEl.StyleSet("cursor", "pointer")
		onClick(p.appVersionEl, func() {
			versionTapCount++
			p.clearTimeout(versionTapTimer)
			versionTapTimer = p.setTimeout(func() { versionTapCount = 0 }, 1500)
			if versionTapCount >= 5 {
				versionTapCount = 0
				p.verboseErrors = !p.verboseErrors
				if p.verboseErrors {
					p.setItem("pangea:verboseErrors", "1")
				} else {
					p.setItem("pangea:verboseErrors", "0")
				}
				p.applyVerboseErrorsUi()
				if p.verboseErrors {
					p.async(p.refreshLogs)
					p.showToast(p.t("verbose.on"), 5000, false)
				} else {
					p.showToast(p.t("verbose.off"), 5000, false)
				}
			}
		})
	}

	p.lastCloakWasDown = false
}

func (p *Presenter) refreshLastServer() {
	last, err := call[*LastServer](p, bridge.ChGetLastServer)
	if err != nil || last == nil {
		// best-effort
		return
	}
	p.lastServerIdLocal = strOr(last.LastServerID, "")
	p.activeEntryId = strOr(last.LastEntryServerID, "")
}

func (p *Presenter) showDaemonRecovery(reason string) {
	if !p.daemonRecoveryScreen.Hidden() {
		return
	}

	p.daemonRecoveryReturnFocus = p.activeElement()
	for _, child := range p.doc.Body().Children() {
		if child.NS != "" || child == p.daemonRecoveryScreen || child.Tag == "script" {
			continue
		}
		if !child.HasAttribute("inert") {
			child.SetAttribute("inert", "")
			p.daemonRecoveryInerted = append(p.daemonRecoveryInerted, child)
		}
	}
	p.daemonRecoveryScreen.SetHidden(false)
	p.daemonRecoveryScreen.SetData("state", "error")
	p.daemonRecoveryMessage.SetTextContent(reason)
	p.daemonRecoveryBtn.SetDisabled(false)
	p.daemonRecoveryBtn.RemoveAttribute("aria-busy")
	p.setDaemonRecoveryAccountSetup(false)
	p.setTimeout(func() { p.daemonRecoveryBtn.Focus() }, 0)
	p.invoke(bridge.ChNeedsAccountSetup).Then(func(v any, err error) {
		if err != nil {
			return
		}
		raw, _ := v.(json.RawMessage)
		var needed bool
		_ = json.Unmarshal(raw, &needed)
		if needed && !p.daemonRecoveryScreen.Hidden() && !p.daemonRecoveryRestartInProgress {
			p.setDaemonRecoveryAccountSetup(true)
		}
	})
}

// Retags rather than sets text, so a language switch keeps the right variant.
func (p *Presenter) setDaemonRecoveryAccountSetup(accountSetup bool) {
	p.daemonRecoveryAccountSetup = accountSetup
	pick := func(setup, normal string) string {
		if accountSetup {
			return setup
		}
		return normal
	}
	keys := []struct {
		element *dom.Node
		key     string
	}{
		{p.daemonRecoveryTitle, pick("daemonRecovery.setupTitle", "daemonRecovery.title")},
		{p.daemonRecoveryDescription, pick("daemonRecovery.setupDescription", "daemonRecovery.description")},
		{p.daemonRecoveryButtonLabel, pick("daemonRecovery.setupButton", "daemonRecovery.restart")},
	}
	for _, k := range keys {
		k.element.SetData("i18n", k.key)
		k.element.SetTextContent(p.t(k.key))
	}
}

func (p *Presenter) completeDaemonRecovery(force bool) {
	p.daemonHealth = view.DaemonHealthAfterSuccess(p.daemonHealth)
	if p.daemonRecoveryRestartInProgress && !force {
		return
	}

	p.daemonRecoveryRestartInProgress = false
	if !p.daemonRecoveryScreen.Hidden() {
		p.daemonRecoveryScreen.SetHidden(true)
		p.daemonRecoveryScreen.DeleteData("state")
		p.daemonRecoveryBtn.RemoveAttribute("aria-busy")
		for _, element := range p.daemonRecoveryInerted {
			element.RemoveAttribute("inert")
		}
		p.daemonRecoveryInerted = nil
		if p.daemonRecoveryReturnFocus != nil {
			p.daemonRecoveryReturnFocus.Focus()
		}
		p.daemonRecoveryReturnFocus = nil
	}
	resolvers := p.daemonRecoveryResolvers
	p.daemonRecoveryResolvers = nil
	for _, resolve := range resolvers {
		resolve()
	}
}

func (p *Presenter) waitForDaemonRecovery(reason string) *loop.Promise {
	p.showDaemonRecovery(reason)
	pr := p.l.NewPromise()
	p.daemonRecoveryResolvers = append(p.daemonRecoveryResolvers, func() { pr.Resolve(nil) })
	return pr
}

var daemonErrorUnwrap = regexp.MustCompile(`Error invoking remote method '[^']*':\s*(?:[A-Za-z]*Error:\s*)?([\s\S]*)$`)

// Electron reports an IPC rejection as "Error invoking remote method 'x':
// Error: <original>". Only the original half means anything to the user.
func (p *Presenter) daemonErrorText(err error) string {
	raw := errMessage(err)
	text := raw
	if m := daemonErrorUnwrap.FindStringSubmatch(raw); m != nil {
		text = m[1]
	}
	return jsTrim(text)
}

// jsTrim is String.prototype.trim.
func jsTrim(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == 0xFEFF })
}

// transitionEndAfter stands in for the browser's transitionend: there is no
// CSS engine, so it is dispatched once the inline transition's duration has
// passed, if the element is rendered (a display:none or [hidden] element runs
// no transition, and Chrome never fires the event).
func (p *Presenter) transitionEndAfter(el *dom.Node, ms float64) {
	rendered := func() bool {
		for x := el; x != nil && x.Kind == dom.ElementNode; x = x.Parent() {
			if x.Hidden() || x.StyleGet("display") == "none" {
				return false
			}
		}
		return el.IsConnected()
	}
	if !rendered() {
		return
	}
	p.setTimeout(func() {
		if rendered() {
			el.DispatchEvent(dom.NewEvent("transitionend", true))
		}
	}, cssEnd(ms))
}

func (p *Presenter) animateOut(el *dom.Node) *loop.Promise {
	pr := p.l.NewPromise()
	el.StyleSet("transition", "opacity 250ms ease, transform 250ms ease")
	el.StyleSet("opacity", "1")
	el.StyleSet("transform", "translateX(0)")
	// void el.offsetHeight: a forced reflow; nothing to flush without layout.
	el.StyleSet("opacity", "0")
	el.StyleSet("transform", "translateX(-30px)")
	var removeListener func()
	done := func() {
		removeListener()
		el.StyleSet("transition", "")
		el.StyleSet("opacity", "")
		el.StyleSet("transform", "")
		pr.Resolve(nil)
	}
	// { once: true }
	removeListener = el.Listen("transitionend", func(*dom.Event) {
		removeListener()
		done()
	})
	p.setTimeout(done, 300)
	// The transition set above runs 250ms.
	p.transitionEndAfter(el, 250)
	return pr
}

// animateOut in reverse: fades in while sliding from the right.
func (p *Presenter) animateIn(el *dom.Node) *loop.Promise {
	pr := p.l.NewPromise()
	el.StyleSet("transition", "none")
	el.StyleSet("opacity", "0")
	el.StyleSet("transform", "translateX(30px)")
	// void el.offsetHeight: a forced reflow; nothing to flush without layout.
	el.StyleSet("transition", "opacity 250ms ease, transform 250ms ease")
	el.StyleSet("opacity", "1")
	el.StyleSet("transform", "translateX(0)")
	var removeListener func()
	done := func() {
		removeListener()
		el.StyleSet("transition", "")
		el.StyleSet("opacity", "")
		el.StyleSet("transform", "")
		pr.Resolve(nil)
	}
	// { once: true }
	removeListener = el.Listen("transitionend", func(*dom.Event) {
		removeListener()
		done()
	})
	p.setTimeout(done, 300)
	// The transition set above runs 250ms.
	p.transitionEndAfter(el, 250)
	return pr
}

func (p *Presenter) hideLoadingScreen() {
	_ = p.await(p.animateOut(p.loadingScreen))
	p.loadingScreen.StyleSet("display", "none")
}

func (p *Presenter) showAppShell() {
	p.shellLoginGeneration++
	gen := p.shellLoginGeneration
	if p.loginScreen.Parent() != nil {
		loginEl := p.loginScreen
		p.animateOut(loginEl).Then(func(any, error) {
			if gen == p.shellLoginGeneration && loginEl.Parent() != nil {
				loginEl.Remove()
			}
		})
	}
	p.shell.RemoveAttribute("hidden")
	p.shell.StyleSet("display", "")
	// The shell is becoming the primary screen — never leave it stuck from a
	// stale overlay close (see deactivateOverlay's guard on other overlays).
	p.shell.RemoveAttribute("inert")
}

func (p *Presenter) showLoginScreen() {
	p.shellLoginGeneration++
	p.shell.SetAttribute("hidden", "")
	// Hide device limit screen if it was showing
	if dlScreen := p.byID("deviceLimitScreen"); dlScreen != nil {
		dlScreen.SetHidden(true)
	}
	if p.loginScreen.Parent() == nil {
		p.doc.Body().InsertBefore(p.loginScreen, p.shell)
	}
	p.loginScreen.SetHidden(false)
	// Same reasoning as shell above: this screen must always be interactive
	// when shown, regardless of any overlay's inert bookkeeping.
	p.loginScreen.RemoveAttribute("inert")
	p.loginScreen.StyleSet("opacity", "")
	p.loginScreen.StyleSet("transform", "")
	p.async(p.refreshCachedTokenBtn)
	p.setBrowserSignInMode(false)
	p.loginTokenInput.Focus()
}

// ── Language selection ────────────────────────────────

func (p *Presenter) readStoredLocale() string {
	v, err := call[*string](p, bridge.ChGetLocale)
	if err != nil {
		return ""
	}
	return strOr(v, "")
}

func (p *Presenter) applyStoredLocale() {
	p.initLocale(string(i18n.ResolveLocale(p.readStoredLocale(), p.opts.OSLocale)))
}

func (p *Presenter) initLanguagePicker() {
	if p.languageSelect == nil {
		return
	}
	languageSelect := p.languageSelect
	languageSelect.ReplaceChildren()
	systemOption := p.create("option")
	systemOption.SetValue(languageSystem)
	systemOption.SetTextContent(p.t("settings.language.system"))
	languageSelect.Append(systemOption)
	for _, meta := range i18n.Locales {
		option := p.create("option")
		option.SetValue(string(meta.Code))
		option.SetTextContent(meta.NativeName)
		languageSelect.Append(option)
	}

	// Reflect the stored preference (System default vs. a pinned language),
	// unless the user already picked one while this round-trip was in flight.
	userChangedLanguage := false
	p.l.Async(func() any { return p.readStoredLocale() }).Then(func(v any, _ error) {
		if userChangedLanguage {
			return
		}
		stored, _ := v.(string)
		if len(stored) > 0 {
			languageSelect.SetValue(stored)
		} else {
			languageSelect.SetValue(languageSystem)
		}
	})

	on(languageSelect, "change", func(*dom.Event) {
		userChangedLanguage = true
		choice := languageSelect.Value()
		p.fire(bridge.ChSetLocale, choice)
		if p.languageRestartHint != nil {
			p.languageRestartHint.SetHidden(false)
		}
		p.showToast(p.t("settings.language.restartHint"), 5000, true)
	})
}

// ── i18n/index.ts, the DOM half ───────────────────────

// initLocale activates a locale: sets the catalogue, reflects language and
// direction on <html>, and hydrates all static markup. Called once at
// startup; the language only changes on next launch.
func (p *Presenter) initLocale(code string) {
	locale := i18n.Locale(code)
	p.locale = locale
	meta := i18n.Meta(locale)
	html := p.doc.DocumentElement()
	html.SetAttribute("lang", code)
	html.SetAttribute("dir", string(meta.Dir))
	p.applyStaticText(p.doc.Root)
	p.forceLtr("logs")
	p.forceLtr("loginTokenInput")
}

// applyStaticText applies data-i18n* annotations under root.
func (p *Presenter) applyStaticText(root *dom.Node) {
	for _, el := range root.QuerySelectorAll("[data-i18n]") {
		key := el.DataOr("i18n")
		if key == "" {
			continue
		}
		el.SetTextContent(p.t(key))
	}
	p.applyAttr(root, "data-i18n-placeholder", "placeholder")
	p.applyAttr(root, "data-i18n-aria-label", "aria-label")
	p.applyAttr(root, "data-i18n-title", "title")
}

func (p *Presenter) applyAttr(root *dom.Node, dataAttr, target string) {
	for _, el := range root.QuerySelectorAll("[" + dataAttr + "]") {
		if key := el.Attr(dataAttr); key != "" {
			el.SetAttribute(target, p.t(key))
		}
	}
}

// Diagnostic/input text is always LTR content, even under an RTL page direction.
func (p *Presenter) forceLtr(id string) {
	if el := p.byID(id); el != nil {
		el.SetAttribute("dir", "ltr")
	}
}

// ── init ──────────────────────────────────────────────

func (p *Presenter) init() {
	p.initTheme()
	p.initAccent()
	p.mapHost.ReplaceChildren(p.buildDriftMap())
	if loginMapHost := p.byID("loginMapHost"); loginMapHost != nil {
		loginMapHost.ReplaceChildren(p.buildDriftMap())
	}
	p.l.SetInterval(func() {
		// Nobody reads it in a hidden window; coming back into view renders it.
		if !p.hidden {
			p.renderSessionClock()
		}
	}, 1000)
	p.applyStoredLocale()
	p.initLanguagePicker()
	p.initAccentPicker()
	p.initRegionStyle()
	p.initRegionStylePicker()

	// (window.daemonApi is always present: the app.loading.cantStart branch is unreachable.)

	// Poll until daemon responds (max 30s), then offer an explicit elevated
	// recovery instead of leaving the user stranded on the loading screen.
	const maxAttempts = 60
	// Show the daemon's own refusal reason as soon as there is one, rather than
	// counting silently down to a generic failure.
	lastDaemonError := ""
	for i := 0; i < maxAttempts; i++ {
		remaining := math.Ceil(float64(maxAttempts-i) * 0.5)
		if lastDaemonError != "" {
			p.loadingMessage.SetTextContent(lastDaemonError)
		} else {
			p.loadingMessage.SetTextContent(p.t("app.loading.progress", "remaining", remaining))
		}
		status, err := call[*StatusResponse](p, bridge.ChGetStatus)
		if err == nil {
			if status != nil {
				break
			}
		} else {
			lastDaemonError = p.daemonErrorText(err)
			// Waiting can't let a new Mac account in; only the admin-approved setup can.
			needed, nerr := call[bool](p, bridge.ChNeedsAccountSetup)
			if nerr == nil && needed {
				_ = p.await(p.waitForDaemonRecovery(""))
				continue
			}
		}
		if i == maxAttempts-1 {
			if lastDaemonError != "" {
				p.loadingMessage.SetTextContent(lastDaemonError)
			} else {
				p.loadingMessage.SetTextContent(p.t("app.loading.didntStart"))
			}
			_ = p.await(p.waitForDaemonRecovery(lastDaemonError))
		}
		p.sleep(500)
	}

	p.async(p.hideLoadingScreen)

	// Check auth state before showing any UI
	if auth, err := call[AuthState](p, bridge.ChAuthGetState); err == nil {
		p.authState = auth
	}
	p.updateAuthUI()

	// Listen for forced sign-out (e.g. device removed via website)
	p.onPush(bridge.ChAuthInvalidated, func(json.RawMessage) {
		p.authState = AuthState{Authenticated: false, User: nil}
		p.servers = []*Server{}
		p.updateAuthUI()
		p.renderServers()
		p.showToast(p.t("auth.signedOutRetry"), 5000, false)
	})

	p.initCollapsibleSections()
	p.renderAppVersion()
	p.updateBusyIndicator()
	p.refreshAll(true)

	// try { ... } catch { default off } — any rejection skips the rest.
	func() {
		hubStatus, err := call[*view.HubStatus](p, bridge.ChGetHubStatus)
		if err != nil || hubStatus == nil {
			return
		}
		p.renderHubMethods(HubMethodFlags(hubStatus.Methods))
		p.renderHubStatus(*hubStatus)
		p.onPush(bridge.ChHubStatusChanged, func(raw json.RawMessage) {
			var status view.HubStatus
			_ = json.Unmarshal(raw, &status)
			p.renderHubStatus(status)
		})
		allowLan, err := call[bool](p, bridge.ChGetAllowLan)
		if err != nil {
			return
		}
		p.allowLanToggle.SetChecked(allowLan)
		postQuantum, err := call[bool](p, bridge.ChGetPostQuantum)
		if err != nil {
			return
		}
		p.postQuantumToggle.SetChecked(postQuantum)
		customDns, err := call[[]string](p, bridge.ChGetCustomDns)
		if err != nil {
			return
		}
		p.syncDnsControls(customDns)
		mtu, err := call[float64](p, bridge.ChGetWireguardMtu)
		if err != nil {
			return
		}
		p.wireguardMtuInput.SetValue(jsNum(mtu))
		hubInTunnel, err := call[bool](p, bridge.ChGetHubInTunnel)
		if err != nil {
			return
		}
		p.hubInTunnelToggle.SetChecked(hubInTunnel)
		preferredTransport, err := call[string](p, bridge.ChGetPreferredTransport)
		if err != nil {
			return
		}
		p.preferredTransportSelect.SetValue(preferredTransport)
		p.preferredTransportSelect.SetData("previousValue", preferredTransport)
		transportRace, err := call[bool](p, bridge.ChGetTransportRace)
		if err != nil {
			return
		}
		p.transportRaceToggle.SetChecked(transportRace)
		gamingMode, err := call[bool](p, bridge.ChGetGamingMode)
		if err != nil {
			return
		}
		p.gamingModeToggle.SetChecked(gamingMode)
		p.syncTransportChoice()
	}()

	p.applyPanicHint()
	// try { ... } catch { defaults already in place }
	func() {
		isPackaged, err := call[bool](p, bridge.ChGetIsPackaged)
		if err != nil {
			return
		}
		if !isPackaged {
			p.launchAtStartupToggle.SetDisabled(true)
			p.launchAtStartupToggle.SetTitle(p.t("toggle.launch.packagedOnly"))
		} else {
			launch, err := call[bool](p, bridge.ChGetLaunchAtStartup)
			if err != nil {
				return
			}
			p.launchAtStartupToggle.SetChecked(launch)
		}
		autoConnect, err := call[bool](p, bridge.ChGetAutoConnect)
		if err != nil {
			return
		}
		p.autoConnectLocal = autoConnect
		p.autoConnectToggle.SetChecked(p.autoConnectLocal)
		lockdown, err := call[bool](p, bridge.ChGetLockdown)
		if err != nil {
			return
		}
		p.lockdownLocal = lockdown
		p.lockdownToggle.SetChecked(p.lockdownLocal)
		deadDrop, err := call[bool](p, bridge.ChGetDeadDrop)
		if err != nil {
			return
		}
		p.deadDropToggle.SetChecked(deadDrop)
		notifications, err := call[bool](p, bridge.ChGetNotifications)
		if err != nil {
			return
		}
		p.notificationsToggle.SetChecked(notifications)
		if p.platform == "darwin" {
			showInDock, err := call[bool](p, bridge.ChGetShowInDock)
			if err != nil {
				return
			}
			p.showInDockToggle.SetChecked(showInDock)
			iconMatches, err := call[bool](p, bridge.ChGetIconMatchesAccent)
			if err != nil {
				return
			}
			p.iconMatchesAccentToggle.SetChecked(iconMatches)
		}
		panicWipe, err := call[bool](p, bridge.ChGetPanicWipe)
		if err != nil {
			return
		}
		p.panicWipeToggle.SetChecked(panicWipe)
		last, err := call[*LastServer](p, bridge.ChGetLastServer)
		if err != nil || last == nil {
			return
		}
		p.lastServerIdLocal = strOr(last.LastServerID, "")
		p.activeEntryId = strOr(last.LastEntryServerID, "")
		hop, err := call[*MultihopPrefs](p, bridge.ChGetMultihop)
		if err != nil || hop == nil {
			return
		}
		p.multihopLocal = hop.Enabled
		p.entryChoiceLocal = strOr(hop.EntryServerID, "")
	}()

	// Its own load: a service without the route, or one still starting, must not cost the settings above.
	p.async(p.loadSplitTunnel)

	visibleServerInfos := func() []view.ServerInfo {
		list := p.getVisibleServers()
		out := make([]view.ServerInfo, len(list))
		for i, s := range list {
			out[i] = s.view()
		}
		return out
	}
	p.ac.Init(&view.AutoConnectDeps{
		GetEnabled:       func() bool { return p.autoConnectLocal },
		GetAuthenticated: func() bool { return p.authState.Authenticated },
		GetDaemonState:   func() string { return p.currentDaemonState },
		GetDaemonReconnecting: func() bool {
			return p.latestStatus != nil && isTrue(p.latestStatus.Reconnecting)
		},
		GetConnectionInFlight: func() bool { return p.connectInFlight },
		SetConnectionInFlight: func(inFlight bool) {
			p.connectInFlight = inFlight
			p.updateServerControlStates()
		},
		GetLastServerID: func() string { return p.lastServerIdLocal },
		GetFallbackServerID: func() string {
			// Few servers may be near, and all of them blocked: a retry draws from everywhere.
			zone := p.deviceZone()
			if p.ac.State().ConsecutiveFailures > 0 {
				zone = geo.Zone{}
			}
			if s := view.PickRandomServer(visibleServerInfos(), zone, p.opts.Random); s != nil {
				return s.ID
			}
			return ""
		},
		GetVisibleServers: func() ([]view.ServerInfo, bool) { return visibleServerInfos(), true },
		// Marks the attempt in-flight so Stop can find and cancel it — otherwise
		// an auto-connect is invisible to the button and cannot be interrupted.
		ProvisionAndSwitch: func(serverID string, done func(*view.ConnectResult, error)) {
			plan := p.connectPlanFor(serverID)
			if plan == nil {
				// Promise.resolve({ ok: false, error: "no-entry" }): settles as a microtask.
				p.l.Microtask(func() { done(&view.ConnectResult{OK: false, Error: "no-entry"}, nil) })
				return
			}
			p.connectInFlight = true
			p.updateServerControlStates()
			var entry any
			if plan.Entry != "" {
				entry = plan.Entry
			}
			p.invoke(bridge.ChProvisionAndConnect, plan.Exits, entry).Then(func(v any, err error) {
				// .finally
				p.connectInFlight = false
				p.updateServerControlStates()
				if err != nil {
					done(nil, err)
					return
				}
				raw, _ := v.(json.RawMessage)
				var res *ConnectResult
				if len(raw) > 0 {
					_ = json.Unmarshal(raw, &res)
				}
				if res == nil {
					done(nil, nil)
					return
				}
				done(&view.ConnectResult{OK: res.OK, Error: res.Error, ServerID: res.ServerID}, nil)
			})
		},
		// Pull the server auto-connect settled on into the picker, so it can't sit
		// on "Select server" while we're actually connected.
		OnConnected: func(string) {
			p.l.Async(func() any { p.refreshLastServer(); return nil }).Then(func(any, error) {
				if p.pinnedNodeId != "" && p.pinnedNodeId != p.lastServerIdLocal {
					p.pinnedNodeId = ""
				}
				p.renderServers()
			})
		},
		Now: p.nowMs,
	})

	p.loadCachedServers()
	if p.authState.Authenticated {
		p.refreshServers()
	}

	if p.autoConnectLocal && p.authState.Authenticated {
		p.ac.AttemptInitialAutoConnect(nil)
	}

	// Check for updates regardless of auth state.
	p.async(p.checkForUpdate)

	p.schedulePoll()

	// Logs stay slow deliberately: each pass re-renders the whole pane, and no
	// one reads a log tail four times a second.
	logsInterval := 2000.0
	const logsMax = 15000.0
	// logsMax caps a backoff that only runs if refreshLogs throws; it never does.

	var scheduleLogsPoll func()
	scheduleLogsPoll = func() {
		p.setTimeout(func() {
			p.async(func() {
				p.refreshLogs()
				logsInterval = 2000
				scheduleLogsPoll()
			})
		}, logsInterval)
	}
	scheduleLogsPoll()
}

// ── Update modal ──────────────────────────────────────

func (p *Presenter) isUpdateDismissed(version string) bool {
	v, ok := p.getItem(updateDismissedKey)
	return ok && v == version
}

func (p *Presenter) dismissUpdate(version string) {
	p.setItem(updateDismissedKey, version)
}

func (p *Presenter) showUpdateModal() {
	if p.pendingUpdate == nil || p.isUpdateDismissed(p.pendingUpdate.Version) {
		return
	}
	if p.currentAppVersion != "" {
		p.updateCurrentVersionEl.SetTextContent(p.currentAppVersion)
	} else {
		p.updateCurrentVersionEl.SetTextContent("-")
	}
	p.updateLatestVersionEl.SetTextContent(p.pendingUpdate.Version)
	p.updateDownloadBtn.SetDisabled(false)
	if p.installsInPlace {
		p.updateDownloadBtn.SetTextContent(p.t("update.install"))
	} else {
		p.updateDownloadBtn.SetTextContent(p.t("update.download"))
	}
	p.updateMessageEl.SetTextContent("")
	p.updateOverlay.AddClass("visible")
}

func (p *Presenter) hideUpdateModal() {
	if p.pendingUpdate != nil {
		p.dismissUpdate(p.pendingUpdate.Version)
	}
	p.updateOverlay.RemoveClass("visible")
}

func (p *Presenter) checkForUpdate() {
	// non-critical: errors are ignored
	_ = p.await(p.invoke(bridge.ChCheckForUpdates))
}

func (p *Presenter) renderAppVersion() {
	version, err := call[string](p, bridge.ChGetAppVersion)
	if err != nil {
		p.appVersionEl.SetTextContent("v-")
		return
	}
	p.currentAppVersion = version
	p.appVersionEl.SetTextContent("v" + version)
}

// Logs and developer options are debug areas; reveal them only when verbose
// errors are on.
func (p *Presenter) applyVerboseErrorsUi() {
	p.logsSection.SetHidden(!p.verboseErrors)
	p.developerSection.SetHidden(!p.verboseErrors)
	p.developerNavItem.SetHidden(!p.verboseErrors)
	p.sizeSettingsTail()
}

func (p *Presenter) refreshAll(showIndicator bool) {
	if showIndicator {
		p.uiRefreshing = true
		p.updateBusyIndicator()
	}

	// await Promise.all([refreshStatus(), refreshLogs()])
	both := func() error {
		return p.await(p.l.All(
			p.l.Async(func() any { return p.refreshStatus() }),
			p.l.Async(func() any { p.refreshLogs(); return nil }),
		))
	}
	if err := both(); err == nil {
		p.setUiMessage("")
	} else {
		p.setUiMessage(p.t("common.retrying"))
		// Retry once after a short delay
		p.sleep(2000)
		if retryError := both(); retryError == nil {
			p.setUiMessage("")
		} else {
			p.setUiMessage(p.reportError("daemonSyncRetry", retryError))
		}
	}
	if showIndicator {
		p.uiRefreshing = false
		p.updateBusyIndicator()
	}
}

// ── Diagnostics report ────────────────────────────────

func (p *Presenter) buildDiagnosticsReport() string {
	now := p.l.Now()
	reader := func(channel string, args ...any) *loop.Promise {
		return p.l.Async(func() any {
			return p.readDiagnosticValue(func() *loop.Promise { return p.invoke(channel, args...) })
		})
	}
	v, err := p.l.Await(p.l.All(
		reader(bridge.ChGetStatus),
		reader(bridge.ChGetConfig),
		reader(bridge.ChGetLogs, nil), // getLogs(since?) passes since: undefined
		reader(bridge.ChGetAppVersion),
	))
	if err != nil {
		loop.Throw(err)
	}
	results := v.([]any)
	statusResult, configResult, logsResult, appVersionResult := results[0], results[1], results[2], results[3]

	payload := jsonObj{
		{"generatedAtUtc", now.UTC().Format("2006-01-02T15:04:05.000Z")},
		{"generatedAtLocal", jsDateString(now)},
		{"timezone", ianaTimeZone(now)},
		{"appVersion", appVersionResult},
		{"platform", p.opts.NavigatorPlatform},
		{"userAgent", p.opts.UserAgent},
		{"daemonStatus", statusResult},
		{"daemonConfig", p.redactSensitiveConfig(configResult)},
		{"daemonLogs", logsResult},
	}

	return "PangeaVPN Diagnostics\n\n" + jsonStringify2(payload) + "\n"
}

// readDiagnosticValue awaits reader's reply and returns it as a JSON value
// (key order kept), or {error} when it fails.
func (p *Presenter) readDiagnosticValue(reader func() *loop.Promise) any {
	value := reader()
	if value == nil {
		return jsonObj{{"error", "daemonApi unavailable"}}
	}
	v, err := p.l.Await(value)
	if err != nil {
		return jsonObj{{"error", errString(err)}}
	}
	raw, _ := v.(json.RawMessage)
	return decodeOrderedJSON(raw)
}

func (p *Presenter) redactSensitiveConfig(value any) any {
	switch value.(type) {
	case jsonObj, []any:
	default:
		// !value || typeof value !== "object"
		return value
	}

	cloned := cloneOrderedJSON(value)
	obj, ok := cloned.(jsonObj)
	if !ok {
		return cloned
	}
	profilesValue, _ := obj.get("profiles")
	profiles, ok := profilesValue.([]any)
	if !ok {
		return cloned
	}

	for _, profile := range profiles {
		if profile == nil {
			loop.Throw(errors.New("Cannot read properties of null (reading 'cloak')"))
		}
		prof, ok := profile.(jsonObj)
		if !ok {
			continue
		}
		if cloakValue, _ := prof.get("cloak"); cloakValue != nil {
			if cloak, ok := cloakValue.(jsonObj); ok {
				if pw, _ := cloak.get("password"); pw != nil {
					if s, ok := pw.(string); ok && len(s) > 0 {
						cloak.set("password", "<redacted>")
					}
				}
			}
		}

		if wgValue, _ := prof.get("wireguard"); wgValue != nil {
			if wireguard, ok := wgValue.(jsonObj); ok {
				if ct, _ := wireguard.get("configText"); ct != nil {
					if s, ok := ct.(string); ok {
						wireguard.set("configText", p.redactWireGuardConfigText(s))
					}
				}
			}
		}
	}

	return cloned
}

var (
	wgLineSplit     = regexp.MustCompile(`\r?\n`)
	wgPrivateKey    = regexp.MustCompile(`^\s*PrivateKey\s*=`)
	wgPresharedKey  = regexp.MustCompile(`^\s*PresharedKey\s*=`)
	jsonIndexKeyMax = uint64(math.MaxUint32 - 1)
)

func (p *Presenter) redactWireGuardConfigText(configText string) string {
	lines := wgLineSplit.Split(configText, -1)
	for i, line := range lines {
		if wgPrivateKey.MatchString(line) || wgPresharedKey.MatchString(line) {
			separator := " ="
			if strings.Contains(line, "=") {
				separator = "="
			}
			lines[i] = jsTrim(strings.Split(line, "=")[0]) + " " + separator + " <redacted>"
		}
	}
	return strings.Join(lines, "\n")
}

// copyTextToClipboard is navigator.clipboard.writeText; the shell writes it,
// so it always succeeds (the execCommand fallback is unreachable).
func (p *Presenter) copyTextToClipboard(text string) error {
	p.writeClipboard(text)
	return nil
}

func (p *Presenter) refreshStatus() *StatusResponse {
	fail := func(err error) *StatusResponse {
		p.daemonHealth = view.DaemonHealthAfterFailure(p.daemonHealth)
		if p.daemonHealth.RecoveryRequired {
			p.showDaemonRecovery("")
		}
		// A missed local poll is a daemon hiccup, not the user's internet; the
		// recovery screen covers persistent failure.
		message := p.reportError("status", err)
		if p.verboseErrors {
			p.setUiMessage(message)
		}
		return nil
	}
	status, err := call[*StatusResponse](p, bridge.ChGetStatus)
	if err != nil {
		return fail(err)
	}
	p.completeDaemonRecovery(false)
	if status == nil {
		// renderStatus(null) throws inside the try.
		return fail(errors.New("Cannot read properties of null (reading 'state')"))
	}
	p.renderStatus(status)
	return status
}

// refreshLogs brings the log pane up to date while it is on screen. The cursor
// keeps its place meanwhile, so what was missed comes when the pane is back.
func (p *Presenter) refreshLogs() {
	// Two at once would read from the same cursor and append the same lines twice.
	if !p.verboseErrors || p.hidden || p.logsRefreshing {
		return
	}
	p.logsRefreshing = true
	defer func() { p.logsRefreshing = false }()

	since := 0.0
	if p.logsCursor > 0 {
		since = p.logsCursor + 1
	}
	entries, err := call[*[]LogEntry](p, bridge.ChGetLogs, since)
	if err == nil && entries == nil {
		err = errors.New("Cannot read properties of null (reading 'length')")
	}
	if err != nil {
		message := p.reportError("logFetch", err)
		if p.verboseErrors {
			p.setUiMessage(message)
		}
		return
	}
	if len(*entries) == 0 {
		return
	}
	// A batch is not guaranteed ascending; trust the max, not the last entry.
	for _, e := range *entries {
		p.logsCursor = math.Max(p.logsCursor, e.Ts)
	}
	p.logEntries = slices.Concat(p.logEntries, *entries)
	if len(p.logEntries) > 4000 {
		p.logEntries = append([]LogEntry(nil), p.logEntries[len(p.logEntries)-4000:]...)
	}
	p.renderLogs(p.logEntries)
}

// Steps up a unit before the mantissa reaches four digits: "1023.4 KB" is
// both odd and too wide for the fact strip.
func (p *Presenter) formatBytes(bytes float64) string {
	if bytes < 1024 {
		return jsNum(bytes) + " B"
	}
	units := []string{"KB", "MB", "GB", "TB"}
	value := bytes / 1024
	unit := 0
	for value >= 999.95 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	digits := 1
	if unit >= 2 {
		digits = 2
	}
	return toFixed(value, digits) + " " + units[unit]
}

// ── JSON as JavaScript sees it (for the diagnostics report) ───

// jsonObj is a JSON object with its keys in insertion order, as JSON.parse
// builds it. Values are nil, bool, float64, string, []any or jsonObj.
type jsonObj []jsonMember

type jsonMember struct {
	key   string
	value any
}

func (o jsonObj) get(key string) (any, bool) {
	for _, m := range o {
		if m.key == key {
			return m.value, true
		}
	}
	return nil, false
}

// set replaces key's value in place (keeping its position) or appends it.
func (o *jsonObj) set(key string, value any) {
	for i := range *o {
		if (*o)[i].key == key {
			(*o)[i].value = value
			return
		}
	}
	*o = append(*o, jsonMember{key, value})
}

// decodeOrderedJSON parses raw keeping object key order; empty or invalid
// input is null.
func decodeOrderedJSON(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	v, err := decodeOrderedValue(dec)
	if err != nil {
		return nil
	}
	return v
}

func decodeOrderedValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := jsonObj{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				val, err := decodeOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				obj.set(key, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return obj, nil
		case '[':
			arr := []any{}
			for dec.More() {
				val, err := decodeOrderedValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, err
			}
			return arr, nil
		}
		return nil, fmt.Errorf("unexpected %v", t)
	default:
		return t, nil
	}
}

// cloneOrderedJSON is JSON.parse(JSON.stringify(value)).
func cloneOrderedJSON(value any) any {
	switch v := value.(type) {
	case jsonObj:
		out := make(jsonObj, len(v))
		for i, m := range v {
			out[i] = jsonMember{m.key, cloneOrderedJSON(m.value)}
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = cloneOrderedJSON(x)
		}
		return out
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
	}
	return value
}

// jsonStringify2 is JSON.stringify(value, null, 2).
func jsonStringify2(value any) string {
	var b strings.Builder
	writeJSONValue(&b, value, "")
	return b.String()
}

func writeJSONValue(b *strings.Builder, value any, indent string) {
	inner := indent + "  "
	switch v := value.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(boolStr(v))
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			b.WriteString("null")
		} else {
			b.WriteString(clientkit.JSNumberToString(v))
		}
	case string:
		b.WriteString(clientkit.JSONQuote(v))
	case []any:
		if len(v) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, x := range v {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(inner)
			writeJSONValue(b, x, inner)
		}
		b.WriteString("\n" + indent + "]")
	case jsonObj:
		if len(v) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, m := range jsPropertyOrder(v) {
			if i > 0 {
				b.WriteString(",\n")
			}
			b.WriteString(inner)
			b.WriteString(clientkit.JSONQuote(m.key))
			b.WriteString(": ")
			writeJSONValue(b, m.value, inner)
		}
		b.WriteString("\n" + indent + "}")
	default:
		b.WriteString("null")
	}
}

// jsPropertyOrder is a JS object's own-key order: array-index keys first,
// ascending, then the rest in insertion order.
func jsPropertyOrder(o jsonObj) jsonObj {
	var index, rest jsonObj
	for _, m := range o {
		if n, err := strconv.ParseUint(m.key, 10, 32); err == nil && n <= jsonIndexKeyMax && strconv.FormatUint(n, 10) == m.key {
			index = append(index, m)
		} else {
			rest = append(rest, m)
		}
	}
	if len(index) == 0 {
		return o
	}
	sort.SliceStable(index, func(i, j int) bool {
		a, _ := strconv.ParseUint(index[i].key, 10, 32)
		c, _ := strconv.ParseUint(index[j].key, 10, 32)
		return a < c
	})
	return append(index, rest...)
}

// jsDateString is Date.prototype.toString(). Chrome names the zone in long
// form; Go knows only the abbreviation, so only UTC is spelled out.
func jsDateString(t time.Time) string {
	name, _ := t.Zone()
	long := name
	if name == "UTC" {
		long = "Coordinated Universal Time"
	}
	return t.Format("Mon Jan 02 2006 15:04:05") + " GMT" + t.Format("-0700") + " (" + long + ")"
}

// ianaTimeZone is Intl.DateTimeFormat().resolvedOptions().timeZone, as far
// as Go can tell it.
func ianaTimeZone(t time.Time) string {
	if name := t.Location().String(); name != "Local" {
		return name
	}
	if tz := os.Getenv("TZ"); tz != "" {
		return strings.TrimPrefix(tz, ":")
	}
	if target, err := os.Readlink("/etc/localtime"); err == nil {
		if i := strings.Index(target, "zoneinfo/"); i >= 0 {
			return target[i+len("zoneinfo/"):]
		}
	}
	name, _ := t.Zone()
	return name
}
