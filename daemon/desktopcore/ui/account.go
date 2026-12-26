package ui

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/intl"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// index.ts lines 1198–2143: the diagnostics modal, sign out, the expired
// screen, the login flow (account number and browser sign-in), the
// device-limit screen and devices modal, and the Connect button.

const billingUrl = "https://pangeavpn.org/app/billing"

// Long enough to read "Checking…", so a fast answer settles instead of flashing past.
const recheckHoldMs = 700

// /^[a-zA-Z0-9_-]+$/ (the login field's border hint).
var loginTokenPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// PendingLogin is what Continue on the device-limit screen retries. A
// browser sign-in keeps its credential in the main process; only a typed
// number lives here. Kind is "token" or "browser".
type PendingLogin struct {
	Kind  string
	Token string
}

// DeviceRowEls are a devices-modal row's parts that a rename swaps.
type DeviceRowEls struct {
	info     *dom.Node
	nameSpan *dom.Node
	nameText *dom.Node
	actions  *dom.Node
}

// deviceNameRef is startDeviceRename's { get, set } over the row's name.
type deviceNameRef struct {
	get func() string
	set func(n string)
}

type stateB struct {
	copyCodeResetTimer int // 0 is null

	// The wanted state: the screen stays unhidden while it animates out.
	expiredShown          bool
	expiredSwapGeneration int

	loginTokenInput    *dom.Node
	cachedTokenBtn     *dom.Node
	forgetAccountBtn   *dom.Node // made the first time a number is remembered
	loginDashboardLink *dom.Node

	deviceLimitScreen      *dom.Node
	deviceLimitTitle       *dom.Node
	deviceLimitSubtitle    *dom.Node
	deviceList             *dom.Node
	deviceLimitContinueBtn *dom.Node
	deviceLimitLogoutBtn   *dom.Node
	deviceLimitMessage     *dom.Node

	devicesModal         *dom.Node
	devicesModalList     *dom.Node
	devicesModalCloseBtn *dom.Node
	devicesModalMessage  *dom.Node
	menuDevicesBtn       *dom.Node

	pendingLogin       *PendingLogin
	deviceRemovedCount int

	loginChooser              *dom.Node
	browserSignInBtn          *dom.Node
	browserSignInPanel        *dom.Node
	browserSignInPairCode     *dom.Node
	browserSignInCodeForm     *dom.Node
	browserSignInCodeInput    *dom.Node
	browserSignInCodeBtn      *dom.Node
	browserSignInEnterCodeBtn *dom.Node
	browserSignInCancelBtn    *dom.Node
}

func (p *Presenter) moduleB() {
	onClick(p.sendDiagnosticsBtn, func() {
		p.openDiagnosticsModal()
	})

	onClick(p.settingsSendDiagnosticsBtn, func() {
		p.openDiagnosticsModal()
	})

	onClick(p.diagnosticsCancelBtn, p.closeDiagnosticsModal)
	onClick(p.diagnosticsCloseBtn, p.closeDiagnosticsModal)
	onClick(p.diagnosticsDoneBtn, p.closeDiagnosticsModal)
	on(p.diagnosticsModal, "click", func(e *dom.Event) {
		if e.Target == p.diagnosticsModal {
			p.closeDiagnosticsModal()
		}
	})

	p.copyCodeResetTimer = 0

	onClick(p.diagnosticsCopyCodeBtn, func() {
		p.async(func() {
			// navigator.clipboard.writeText cannot fail here (the shell writes it),
			// so the copyReportCode catch is unreachable.
			p.copyTextToClipboard(p.diagnosticsCode.TextContent())
			// The toast sits behind the modal, so the confirmation has to be on the button.
			if p.copyCodeResetTimer != 0 {
				p.clearTimeout(p.copyCodeResetTimer)
			}
			p.diagnosticsCopyCodeBtn.SetTextContent(p.t("diagnostics.codeCopied"))
			p.diagnosticsCopyCodeBtn.SetDisabled(true)
			p.copyCodeResetTimer = p.setTimeout(func() {
				p.diagnosticsCopyCodeBtn.SetTextContent(p.t("diagnostics.copyCode"))
				p.diagnosticsCopyCodeBtn.SetDisabled(false)
				p.copyCodeResetTimer = 0
			}, 1600)
		})
	})

	onClick(p.diagnosticsSendBtn, func() {
		p.async(func() {
			// window.sendDiagnostics is always exposed by the preload.
			p.diagnosticsSendBtn.SetDisabled(true)
			p.diagnosticsSendBtn.SetTextContent(p.t("diagnostics.sending"))
			result, err := call[DiagnosticsSendResult](p, bridge.ChSendDiagnostics, p.diagnosticsNote.Value())
			if err != nil {
				p.showDiagnosticsResult(DiagnosticsSendResult{OK: false, Reason: "unreachable"})
				return
			}
			p.showDiagnosticsResult(result)
		})
	})

	onClick(p.clearLogsBtn, func() {
		lastSeenTs := p.logsCursor
		if len(p.logEntries) > 0 {
			lastSeenTs = p.logEntries[len(p.logEntries)-1].Ts
		}
		p.logsCursor = math.Max(p.logsCursor, lastSeenTs)
		p.logEntries = []LogEntry{}
		p.renderLogs(p.logEntries)
		p.setUiMessage(p.t("logs.cleared"))
	})

	onClick(p.loginBtn, func() {
		// Show the login screen so the user can enter their VPN token
		p.authState = AuthState{Authenticated: false, User: nil}
		p.updateAuthUI()
	})

	onClick(p.logoutBtn, func() { p.async(func() { p.signOut(p.logoutBtn) }) })

	p.expiredShown = false
	p.expiredSwapGeneration = 0

	onClick(p.expiredBillingBtn, func() { p.openExternal(billingUrl) })
	onClick(p.expiredRecheckBtn, func() { p.async(p.recheckEntitlement) })
	// A tunnel can outlive the subscription with no peer behind it, and then billing won't load.
	onClick(p.expiredDisconnectBtn, func() { p.serverDisconnectBtn.Click() })
	onClick(p.expiredSignOutBtn, func() { p.async(func() { p.signOut(p.expiredSignOutBtn) }) })
	p.onWindowFocus(func() {
		if p.expiredShown {
			p.refreshEntitlement(0)
		}
	})

	p.loginTokenInput = p.byID("loginTokenInput")
	p.cachedTokenBtn = p.byID("cachedTokenBtn")

	// void migrateLegacyLastToken().then(refreshCachedTokenBtn)
	p.l.Async(func() any {
		p.migrateLegacyLastToken()
		return nil
	}).Then(func(_ any, err error) {
		if err == nil {
			p.async(p.refreshCachedTokenBtn)
		}
	})

	onClick(p.cachedTokenBtn, func() {
		p.async(func() {
			cached, err := call[string](p, bridge.ChGetRememberedAccountNumber)
			if err != nil {
				cached = ""
			}
			if cached != "" {
				p.loginTokenInput.SetValue(cached)
				p.loginTokenInput.DispatchEvent(dom.NewEvent("input", false))
				p.loginScreenBtn.Click()
			}
		})
	})

	on(p.loginTokenInput, "keydown", func(e *dom.Event) {
		if e.Key == "Enter" {
			p.loginScreenBtn.Click()
		}
	})

	on(p.loginTokenInput, "input", func(e *dom.Event) {
		value := p.loginTokenInput.Value()
		formatted := view.FormatAccountNumberInput(value)
		if formatted != value {
			// selectionStart: the shell reports the caret with a typed input event;
			// after a programmatic value write (paste trim, cached button) the
			// browser's caret sits at the end.
			selectionStart := e.SelectionStart
			if selectionStart < 0 {
				selectionStart = clientkit.JSLength(value)
			}
			caretAtEnd := selectionStart == clientkit.JSLength(value)
			caret := selectionStart + (clientkit.JSLength(formatted) - clientkit.JSLength(value))
			p.loginTokenInput.SetValue(formatted)
			position := max(0, caret)
			if caretAtEnd {
				position = clientkit.JSLength(formatted)
			}
			p.loginTokenInput.SetSelectionRange(position, position)
		}

		val := clientkit.JSTrim(p.loginTokenInput.Value())
		if len(val) == 0 {
			p.loginTokenInput.StyleSet("border-color", "")
		} else if clientkit.JSLength(val) >= 8 && loginTokenPattern.MatchString(val) {
			p.loginTokenInput.StyleSet("border-color", "var(--success)")
		} else {
			p.loginTokenInput.StyleSet("border-color", "var(--danger)")
		}
	})

	on(p.loginTokenInput, "paste", func(*dom.Event) {
		p.setTimeout(func() {
			p.loginTokenInput.SetValue(clientkit.JSTrim(p.loginTokenInput.Value()))
			p.loginTokenInput.DispatchEvent(dom.NewEvent("input", false))
		}, 0)
	})

	p.loginDashboardLink = p.byID("loginDashboardLink")
	on(p.loginDashboardLink, "click", func(e *dom.Event) {
		e.PreventDefault()
		p.openExternal("https://pangeavpn.org/app")
	})

	// ── Device management screen (login-flow: device limit reached) ──

	p.deviceLimitScreen = p.byID("deviceLimitScreen")
	p.deviceLimitTitle = p.byID("deviceLimitTitle")
	p.deviceLimitSubtitle = p.byID("deviceLimitSubtitle")
	p.deviceList = p.byID("deviceList")
	p.deviceLimitContinueBtn = p.byID("deviceLimitContinueBtn")
	p.deviceLimitLogoutBtn = p.byID("deviceLimitLogoutBtn")
	p.deviceLimitMessage = p.byID("deviceLimitMessage")

	// ── Devices modal (menu, logged-in) ──

	p.devicesModal = p.byID("devicesModal")
	p.devicesModalList = p.byID("devicesModalList")
	p.devicesModalCloseBtn = p.byID("devicesModalCloseBtn")
	p.devicesModalMessage = p.byID("devicesModalMessage")
	p.menuDevicesBtn = p.byID("menuDevicesBtn")

	p.pendingLogin = nil
	p.deviceRemovedCount = 0

	onClick(p.deviceLimitContinueBtn, func() {
		p.async(func() {
			if p.pendingLogin == nil {
				return
			}
			pending := p.pendingLogin
			p.deviceLimitContinueBtn.SetDisabled(true)
			p.deviceLimitMessage.SetTextContent(p.t("login.signingIn"))
			var (
				state AuthState
				err   error
			)
			if pending.Kind == "token" {
				state, err = call[AuthState](p, bridge.ChAuthLogin, pending.Token)
			} else {
				state, err = call[AuthState](p, bridge.ChAuthBrowserSignInRetry)
			}
			if err != nil {
				p.deviceLimitMessage.SetTextContent(p.reportError("deviceLimitSignIn", err))
			} else {
				p.authState = state
				if p.authState.Authenticated {
					// The main process remembers a browser sign-in's number itself.
					if pending.Kind == "token" {
						p.fire(bridge.ChRememberAccountNumber, pending.Token)
					}
					p.pendingLogin = nil
					p.deviceLimitScreen.SetHidden(true)
					p.loginScreenMessage.SetTextContent("")
					p.loginTokenInput.SetValue("")
					p.updateAuthUI()
					if name := p.authState.friendlyName(); name != "" {
						p.setItem(myDeviceNameKey, name)
						p.showToast(p.t("auth.deviceNamed", "name", name), 6000, true)
					}
					p.refreshServers()
				} else if p.authState.Error == "DEVICE_LIMIT_REACHED" {
					p.deviceLimitMessage.SetTextContent(p.t("deviceLimit.stillAtLimit"))
					// Reload the updated device list
					if devices, err := call[[]DeviceInfo](p, bridge.ChListDevices); err == nil {
						p.renderDeviceList(devices)
					}
				} else {
					p.deviceLimitMessage.SetTextContent(view.LoginErrorText(p.authState.Error, p.vt))
				}
			}
			p.deviceLimitContinueBtn.SetDisabled(false)
		})
	})

	onClick(p.deviceLimitLogoutBtn, func() {
		p.async(func() {
			p.deviceLimitLogoutBtn.SetDisabled(true)
			_ = p.await(p.invoke(bridge.ChAuthLogout)) // best-effort
			p.pendingLogin = nil
			p.deviceLimitScreen.SetHidden(true)
			p.loginScreen.SetHidden(false)
			p.loginScreenMessage.SetTextContent("")
			p.deviceLimitLogoutBtn.SetDisabled(false)
		})
	})

	onClick(p.devicesModalCloseBtn, func() {
		p.devicesModal.RemoveClass("visible")
	})

	on(p.devicesModal, "click", func(e *dom.Event) {
		if e.Target == p.devicesModal {
			p.devicesModal.RemoveClass("visible")
		}
	})

	onClick(p.menuDevicesBtn, func() {
		p.menuDropdown.RemoveClass("open")
		p.menuBtn.SetAttribute("aria-expanded", "false")
		p.async(p.showDevicesModal)
	})

	onClick(p.loginScreenBtn, func() {
		p.async(func() {
			token := view.NormalizeAccountNumber(p.loginTokenInput.Value())
			if token == "" {
				p.loginScreenMessage.SetTextContent(p.t("login.enterToken"))
				return
			}
			p.loginScreenBtn.SetDisabled(true)
			p.loginTokenInput.SetDisabled(true)
			p.loginScreenMessage.SetTextContent(p.t("login.signingIn"))
			state, err := call[AuthState](p, bridge.ChAuthLogin, token)
			if err != nil {
				p.loginScreenMessage.SetTextContent(p.reportError("signIn", err))
			} else {
				p.authState = state
				if p.authState.Authenticated {
					p.fire(bridge.ChRememberAccountNumber, token)
					p.loginScreenMessage.SetTextContent("")
					p.loginTokenInput.SetValue("")
					p.updateAuthUI()
					if name := p.authState.friendlyName(); name != "" {
						p.setItem(myDeviceNameKey, name)
						p.showToast(p.t("auth.deviceNamed", "name", name), 6000, true)
					}
					p.refreshServers()
				} else if p.authState.Error == "DEVICE_LIMIT_REACHED" {
					p.loginScreenBtn.SetDisabled(false)
					p.loginTokenInput.SetDisabled(false)
					p.loginScreenMessage.SetTextContent("")
					p.showDeviceLimitScreen(&PendingLogin{Kind: "token", Token: token})
				} else {
					p.loginScreenMessage.SetTextContent(view.LoginErrorText(p.authState.Error, p.vt))
				}
			}
			if p.deviceLimitScreen.Hidden() {
				p.loginScreenBtn.SetDisabled(false)
				p.loginTokenInput.SetDisabled(false)
			}
		})
	})

	// ── Browser sign-in ──
	// The main process opens pangeavpn.org and waits on 127.0.0.1 for the redirect;
	// the code the website shows is the fallback when that redirect can't land.

	p.loginChooser = p.byID("loginChooser")
	p.browserSignInBtn = p.byID("browserSignInBtn")
	p.browserSignInPanel = p.byID("browserSignInPanel")
	p.browserSignInPairCode = p.byID("browserSignInPairCode")
	p.browserSignInCodeForm = p.byID("browserSignInCodeForm")
	p.browserSignInCodeInput = p.byID("browserSignInCodeInput")
	p.browserSignInCodeBtn = p.byID("browserSignInCodeBtn")
	p.browserSignInEnterCodeBtn = p.byID("browserSignInEnterCodeBtn")
	p.browserSignInCancelBtn = p.byID("browserSignInCancelBtn")

	onClick(p.browserSignInBtn, func() {
		p.async(func() {
			p.browserSignInBtn.SetDisabled(true)
			p.loginScreenMessage.SetTextContent(p.t("login.browser.opening"))
			text := struct {
				Done    string `json:"done"`
				Invalid string `json:"invalid"`
			}{p.t("login.browser.pageDone"), p.t("login.browser.pageInvalid")}
			result, err := call[BrowserSignInStartResult](p, bridge.ChAuthBrowserSignInStart, text)
			switch {
			case err != nil:
				p.loginScreenMessage.SetTextContent(p.reportError("browserSignIn", err, p.t("login.browser.startFailed")))
			case !result.OK:
				p.loginScreenMessage.SetTextContent(p.t("login.browser.startFailed"))
			default:
				p.browserSignInPairCode.SetTextContent(result.PairingCode)
				p.loginScreenMessage.SetTextContent("")
				p.setBrowserSignInMode(true)
				p.browserSignInCancelBtn.Focus()
			}
			p.browserSignInBtn.SetDisabled(false)
		})
	})

	onClick(p.browserSignInEnterCodeBtn, func() {
		p.browserSignInCodeForm.SetHidden(false)
		p.browserSignInEnterCodeBtn.SetHidden(true)
		p.browserSignInCodeInput.Focus()
	})

	on(p.browserSignInCodeInput, "input", func(*dom.Event) {
		formatted := view.FormatSignInCodeInput(p.browserSignInCodeInput.Value())
		if formatted != p.browserSignInCodeInput.Value() {
			p.browserSignInCodeInput.SetValue(formatted)
		}
	})

	on(p.browserSignInCodeInput, "keydown", func(e *dom.Event) {
		if e.Key == "Enter" {
			p.browserSignInCodeBtn.Click()
		}
	})

	onClick(p.browserSignInCodeBtn, func() {
		p.async(func() {
			code := view.FormatSignInCodeInput(p.browserSignInCodeInput.Value())
			if clientkit.JSLength(code) != 11 {
				p.loginScreenMessage.SetTextContent(p.t("login.browser.enterCodePrompt"))
				return
			}
			p.browserSignInCodeBtn.SetDisabled(true)
			p.browserSignInCodeInput.SetDisabled(true)
			p.loginScreenMessage.SetTextContent(p.t("login.signingIn"))
			state, err := call[AuthState](p, bridge.ChAuthBrowserSignInCode, code)
			if err != nil {
				p.loginScreenMessage.SetTextContent(p.reportError("browserSignInCode", err))
			} else {
				p.handleBrowserSignInState(state)
			}
			p.browserSignInCodeBtn.SetDisabled(false)
			p.browserSignInCodeInput.SetDisabled(false)
		})
	})

	onClick(p.browserSignInCancelBtn, func() {
		p.async(func() {
			_ = p.await(p.invoke(bridge.ChAuthBrowserSignInCancel))
			p.setBrowserSignInMode(false)
			p.loginScreenMessage.SetTextContent("")
		})
	})

	p.onPush(bridge.ChAuthBrowserSignInResult, func(raw json.RawMessage) {
		var state AuthState
		_ = json.Unmarshal(raw, &state)
		// A late failure after Cancel is dropped, but a sign-in that landed must still show.
		if p.browserSignInPanel.Hidden() && !state.Authenticated {
			return
		}
		p.async(func() { p.handleBrowserSignInState(state) })
	})

	onClick(p.serverConnectBtn, func() { p.async(p.serverConnectClick) })
}

// closeDiagnosticsModal hides the send-diagnostics modal.
func (p *Presenter) closeDiagnosticsModal() {
	p.diagnosticsModal.RemoveClass("visible")
}

func (p *Presenter) openDiagnosticsModal() {
	p.diagnosticsNote.SetValue("")
	p.diagnosticsConfirm.SetHidden(false)
	p.diagnosticsResult.SetHidden(true)
	p.diagnosticsCode.SetHidden(true)
	p.diagnosticsCopyCodeBtn.SetHidden(true)
	p.diagnosticsCopyCodeBtn.SetTextContent(p.t("diagnostics.copyCode"))
	p.diagnosticsCopyCodeBtn.SetDisabled(false)
	p.diagnosticsSendBtn.SetDisabled(false)
	p.diagnosticsSendBtn.SetTextContent(p.t("diagnostics.send"))
	p.diagnosticsModal.AddClass("visible")
	p.diagnosticsNote.Focus()
}

func (p *Presenter) showDiagnosticsResult(result DiagnosticsSendResult) {
	p.diagnosticsConfirm.SetHidden(true)
	p.diagnosticsResult.SetHidden(false)
	if result.OK {
		p.diagnosticsResultTitle.SetTextContent(p.t("diagnostics.sentTitle"))
		p.diagnosticsCode.SetTextContent(result.ReportCode)
		p.diagnosticsCode.SetHidden(false)
		p.diagnosticsCopyCodeBtn.SetHidden(false)
		p.diagnosticsResultBody.SetTextContent(p.t("diagnostics.sentBody"))
		return
	}
	p.diagnosticsResultTitle.SetTextContent(p.t("diagnostics.failedTitle"))
	p.diagnosticsCode.SetHidden(true)
	p.diagnosticsCopyCodeBtn.SetHidden(true)
	if result.Reason == "rejected" {
		p.diagnosticsResultBody.SetTextContent(p.t("diagnostics.rejectedBody"))
	} else {
		p.diagnosticsResultBody.SetTextContent(p.t("diagnostics.failedBody"))
	}
}

// signOut runs in a task.
func (p *Presenter) signOut(trigger *dom.Node) {
	trigger.SetDisabled(true)
	p.setUiMessage(p.t("auth.signingOut"))
	if err := p.await(p.invoke(bridge.ChAuthLogout)); err != nil {
		p.setUiMessage(p.reportError("signOut", err))
	} else {
		p.removeItem(myDeviceNameKey)
		p.authState = AuthState{Authenticated: false, User: nil}
		p.servers = []*Server{}
		p.updateAuthUI()
		p.renderServers()
		p.refreshStatus()
		p.setUiMessage(p.t("auth.signedOut"))
	}
	trigger.SetDisabled(false)
}

// recheckEntitlement runs in a task.
func (p *Presenter) recheckEntitlement() {
	spinner := p.create("span")
	spinner.SetClassName("spinner")
	spinner.SetAttribute("aria-hidden", "true")
	p.expiredRecheckBtn.SetDisabled(true)
	p.expiredRecheckBtn.SetAttribute("aria-busy", "true")
	p.expiredRecheckBtn.ReplaceChildren(spinner, p.t("expired.checking"))
	p.expiredMessage.AddClass("is-refreshing")
	check := p.refreshEntitlement(recheckHoldMs)
	v, _ := p.l.Await(check)
	answered, _ := v.(bool)
	// A check started meanwhile (window focus) owns the verdict, so report the one that landed last.
	for check != p.latestEntitlementCheck {
		check = p.latestEntitlementCheck
		v, _ = p.l.Await(check)
		answered, _ = v.(bool)
	}
	p.expiredRecheckBtn.SetDisabled(false)
	p.expiredRecheckBtn.RemoveAttribute("aria-busy")
	p.expiredRecheckBtn.SetTextContent(p.t("expired.recheck"))
	if !answered {
		p.setExpiredMessage(p.t("expired.checkFailed"))
	} else if p.entitled != nil && !*p.entitled {
		p.setExpiredMessage(p.t("expired.stillExpired"))
	} else if p.entitled != nil && *p.entitled {
		p.showToast(p.t("expired.restored"), 5000, true)
	}
	p.expiredMessage.RemoveClass("is-refreshing")
}

// setExpiredMessage: clearing keeps the old text so the fold closes over it
// rather than over nothing.
func (p *Presenter) setExpiredMessage(text string) {
	if text != "" {
		p.expiredMessage.SetTextContent(text)
	}
	p.expiredMessage.ToggleClass("is-shown", text != "")
	p.expiredMessage.SetAttribute("aria-hidden", boolStr(text == ""))
	p.syncExpiredLayout()
}

func (p *Presenter) syncExpiredLayout() {
	hasMessage := p.expiredMessage.HasClass("is-shown")
	p.expiredContent.ToggleClass("has-message", hasMessage)
	p.expiredContent.ToggleClass("is-compact", hasMessage || !p.expiredDisconnectBtn.Hidden())
}

func (p *Presenter) syncExpiredScreen() {
	show := p.authState.Authenticated && p.entitled != nil && !*p.entitled
	date := clientkit.JSTrim(p.formatSubscriptionDate(p.expiredAt))
	if date != "" {
		p.expiredDate.SetTextContent(p.t("expired.date", "date", date))
	} else {
		p.expiredDate.SetTextContent("")
	}
	p.expiredDate.SetHidden(date == "")
	p.expiredDisconnectBtn.SetHidden(p.serverDisconnectBtn.Disabled())
	p.syncExpiredLayout()
	if show == p.expiredShown {
		return
	}

	p.expiredShown = show
	p.expiredSwapGeneration++
	gen := p.expiredSwapGeneration
	host := p.expiredScreen.ParentElement()
	focusWasBehind := p.stage.Contains(p.activeElement())
	p.stage.SetInert(show)
	host.ToggleClass("is-expired", show)
	if show {
		p.setExpiredMessage("")
		p.setScrollTop(host, 0, "")
		p.expiredScreen.SetHidden(false)
		p.animateIn(p.expiredScreen)
		if focusWasBehind {
			p.expiredBillingBtn.Focus()
		}
	} else {
		p.animateOut(p.expiredScreen).Then(func(_ any, err error) {
			if err == nil && gen == p.expiredSwapGeneration {
				p.expiredScreen.SetHidden(true)
			}
		})
	}
}

// migrateLegacyLastToken is the one-time migration off the old cleartext
// localStorage account number, now that it's kept in the main-process
// secure store instead. Runs in a task.
func (p *Presenter) migrateLegacyLastToken() {
	legacy, _ := p.getItem("pangea:lastToken")
	if legacy == "" {
		return
	}
	p.removeItem("pangea:lastToken")
	// best-effort — worst case the user re-enters it once
	_ = p.await(p.invoke(bridge.ChRememberAccountNumber, legacy))
}

// refreshCachedTokenBtn shows the remembered number masked (the click
// handler reads the real value from storage) to match Settings. Runs in a task.
func (p *Presenter) refreshCachedTokenBtn() {
	cached, err := call[string](p, bridge.ChGetRememberedAccountNumber)
	if err != nil {
		cached = ""
	}
	if cached != "" {
		var masked string
		if n := clientkit.JSLength(cached); n > 4 {
			masked = clientkit.JSSliceUTF16(cached, 4) + strings.Repeat("•", min(n-4, 12))
		} else {
			masked = strings.Repeat("•", n)
		}
		p.cachedTokenBtn.SetTextContent(masked)
		p.cachedTokenBtn.SetAttribute("aria-label", p.t("login.cachedTokenAriaLabel"))
		p.cachedTokenBtn.SetHidden(false)
		p.showForgetAccountBtn()
	} else {
		p.cachedTokenBtn.SetHidden(true)
		if p.forgetAccountBtn != nil {
			p.forgetAccountBtn.SetHidden(true)
		}
	}
}

// showForgetAccountBtn offers to erase the remembered number, which signing
// out keeps. Runs in a task.
func (p *Presenter) showForgetAccountBtn() {
	if p.forgetAccountBtn == nil {
		p.forgetAccountBtn = p.create("button")
		p.forgetAccountBtn.SetAttribute("type", "button")
		p.forgetAccountBtn.SetAttribute("class", "login-link forget-account-btn")
		p.forgetAccountBtn.SetAttribute("data-i18n", "login.forgetAccount")
		p.cachedTokenBtn.Parent().InsertBefore(p.forgetAccountBtn, p.byID("loginScreenBtn"))
		onClick(p.forgetAccountBtn, func() {
			p.async(func() {
				if err := p.await(p.invoke(bridge.ChClearRememberedAccountNumber)); err != nil {
					p.loginScreenMessage.SetTextContent(p.reportError("forgetAccount", err))
				}
				p.refreshCachedTokenBtn()
			})
		})
	}
	p.forgetAccountBtn.SetTextContent(p.t("login.forgetAccount"))
	p.forgetAccountBtn.SetHidden(false)
}

// formatDeviceDate is new Date(iso).toLocaleDateString(localeTag(),
// {year: "numeric", month: "short", day: "numeric"}); an unparsable date
// prints "Invalid Date" as toLocaleDateString does (it does not throw).
func (p *Presenter) formatDeviceDate(iso string) string {
	ms := clientkit.JSDateParse(iso)
	if math.IsNaN(ms) {
		return "Invalid Date"
	}
	return intl.DateMedium(p.localeTag(), time.UnixMilli(int64(ms)))
}

func (p *Presenter) generateFallbackName() string {
	adj := []string{"Swift", "Bold", "Bright", "Calm", "Cool", "Fast", "Iron", "Kind", "Pale", "True", "Wild"}[int(math.Floor(p.opts.Random()*11))]
	noun := []string{"Bear", "Eagle", "Fox", "Hawk", "Lion", "Owl", "Stag", "Tiger", "Wolf", "Wren"}[int(math.Floor(p.opts.Random()*10))]
	return adj + " " + noun
}

// showDeviceLimitScreen runs in a task.
func (p *Presenter) showDeviceLimitScreen(pending *PendingLogin) {
	p.pendingLogin = pending
	p.deviceRemovedCount = 0
	p.deviceLimitTitle.SetTextContent(p.t("deviceLimit.title"))
	p.deviceLimitSubtitle.SetTextContent(p.t("deviceLimit.subtitle"))
	p.deviceLimitContinueBtn.SetHidden(true)
	p.deviceLimitLogoutBtn.SetTextContent(p.t("deviceLimit.cancel"))
	p.deviceLimitMessage.SetTextContent("")
	p.loginScreen.SetHidden(true)
	p.deviceLimitScreen.SetHidden(false)

	p.deviceList.SetInnerHTML(`<div class="device-list-loading"><span class="spinner"></span></div>`)
	devices, err := call[[]DeviceInfo](p, bridge.ChListDevices)
	if err != nil {
		p.deviceList.ReplaceChildren()
		p.deviceLimitMessage.SetTextContent(p.reportError("listDevices", err, p.t("deviceLimit.loadFailed")))
		return
	}
	p.renderDeviceList(devices)
}

// showDevicesModal runs in a task.
func (p *Presenter) showDevicesModal() {
	p.devicesModalMessage.SetTextContent("")
	p.devicesModalList.SetInnerHTML(`<div class="device-list-loading"><span class="spinner"></span></div>`)
	p.devicesModal.AddClass("visible")

	devices, err := call[[]DeviceInfo](p, bridge.ChListDevices)
	if err != nil {
		p.devicesModalList.ReplaceChildren()
		p.devicesModalMessage.SetTextContent(p.reportError("listDevices", err, p.t("deviceLimit.loadFailed")))
		return
	}
	p.renderDevicesModalList(devices)
}

// findMyDeviceId returns "" for null.
func (p *Presenter) findMyDeviceId(devices []DeviceInfo) string {
	// Preferred: the main process flags our row by identity pubkey, so a rename
	// from the website can't break the match. Sync the local name while here.
	for _, d := range devices {
		if d.IsCurrentDevice {
			if d.name() != "" {
				p.setItem(myDeviceNameKey, d.name())
			}
			return d.ID
		}
	}
	// Old-hub fallback: names come from a small pool, so two devices can collide
	// on the same name — pick only the most recently added match.
	myName, ok := p.getItem(myDeviceNameKey)
	var myMatches []DeviceInfo
	if ok {
		for _, d := range devices {
			if d.FriendlyName != nil && *d.FriendlyName == myName {
				myMatches = append(myMatches, d)
			}
		}
	}
	if len(myMatches) == 0 {
		return ""
	}
	latest := myMatches[0]
	for _, d := range myMatches[1:] {
		if clientkit.JSCompareStrings(d.CreatedAt, latest.CreatedAt) > 0 {
			latest = d
		}
	}
	return latest.ID
}

func (p *Presenter) renderDevicesModalList(devices []DeviceInfo) {
	p.devicesModalList.ReplaceChildren()
	if len(devices) == 0 {
		p.devicesModalMessage.SetTextContent(p.t("devices.none"))
		return
	}
	p.devicesModalMessage.SetTextContent("")

	myDeviceId := p.findMyDeviceId(devices)
	// Put "this device" at the top so the user sees it first.
	sorted := slices.Clone(devices)
	slices.SortStableFunc(sorted, func(a, b DeviceInfo) int {
		aMine := a.ID == myDeviceId
		bMine := b.ID == myDeviceId
		if aMine == bMine {
			return 0
		}
		if aMine {
			return -1
		}
		return 1
	})

	for _, device := range sorted {
		p.devicesModalList.AppendChild(p.buildDevicesModalItem(device, device.ID == myDeviceId))
	}
}

func (p *Presenter) buildDevicesModalItem(device DeviceInfo, isMine bool) *dom.Node {
	name := device.name()
	if name == "" {
		name = p.generateFallbackName()
	}
	item := p.create("div")
	item.SetClassName("device-item")
	item.SetData("deviceId", device.ID)
	info := p.create("div")
	info.SetClassName("device-info")
	nameSpan := p.create("span")
	nameSpan.SetClassName("device-name")
	nameText := p.create("span")
	nameText.SetTextContent(name)
	nameSpan.AppendChild(nameText)
	if isMine {
		nameSpan.AppendChild(p.doc.CreateTextNode(" "))
		badge := p.create("span")
		badge.SetClassName("device-current-badge")
		badge.SetTextContent(p.t("devices.thisDevice"))
		nameSpan.AppendChild(badge)
	}
	dateSpan := p.create("span")
	dateSpan.SetClassName("device-date")
	dateSpan.SetTextContent(p.t("devices.added", "date", p.formatDeviceDate(device.CreatedAt)))
	info.AppendChild(nameSpan)
	info.AppendChild(dateSpan)

	actions := p.create("div")
	actions.SetClassName("device-actions")
	renameBtn := p.create("button")
	renameBtn.SetClassName("device-rename-btn")
	renameBtn.SetTextContent(p.t("devices.rename"))
	currentName := device.name() // "" stands for null
	onClick(renameBtn, func() {
		p.startDeviceRename(device.ID, isMine, DeviceRowEls{info: info, nameSpan: nameSpan, nameText: nameText, actions: actions}, deviceNameRef{
			get: func() string { return currentName },
			set: func(n string) { currentName = n },
		})
	})
	actions.AppendChild(renameBtn)
	removeBtn := p.create("button")
	removeBtn.SetClassName("device-remove-btn")
	if isMine {
		removeBtn.SetTextContent(p.t("devices.current"))
		removeBtn.SetDisabled(true)
		removeBtn.SetTitle(p.t("devices.currentTitle"))
	} else {
		removeBtn.SetTextContent(p.t("devices.remove"))
		onClick(removeBtn, func() { p.async(func() { p.handleDevicesModalRemove(device.ID, item, removeBtn) }) })
	}
	actions.AppendChild(removeBtn)

	item.AppendChild(info)
	item.AppendChild(actions)
	return item
}

// renameFailureText: the main process's rejection reaches us inside
// Electron's "Error invoking remote method" text.
func (p *Presenter) renameFailureText(err error) string {
	text := errString(err)
	if strings.Contains(text, "1-40 characters") {
		return p.t("devices.renameLength")
	}
	if strings.Contains(text, "Signed in with the browser") {
		return p.t("devices.renameNeedsNamesKey")
	}
	if strings.Contains(text, "Sign in with your account number") {
		return p.t("devices.renameNeedsAccountNumber")
	}
	return p.t("devices.renameFailed")
}

func (p *Presenter) startDeviceRename(deviceId string, isMine bool, els DeviceRowEls, name deviceNameRef) {
	if els.info.QuerySelector(".device-rename-input") != nil {
		return
	}
	input := p.create("input")
	input.SetType("text")
	input.SetAttribute("maxlength", "40")
	input.SetClassName("device-rename-input")
	input.SetValue(name.get())
	input.SetAttribute("aria-label", p.t("devices.renameLabel"))
	els.nameSpan.SetHidden(true)
	els.info.InsertBefore(input, els.nameSpan)

	rowButtons := els.actions.Children()
	for _, b := range rowButtons {
		b.SetHidden(true)
	}

	saveBtn := p.create("button")
	saveBtn.SetClassName("device-rename-save-btn")
	saveBtn.SetTextContent(p.t("devices.renameSave"))
	cancelBtn := p.create("button")
	cancelBtn.SetClassName("device-rename-btn")
	cancelBtn.SetTextContent(p.t("devices.renameCancel"))
	els.actions.AppendChild(saveBtn)
	els.actions.AppendChild(cancelBtn)

	finish := func() {
		input.Remove()
		saveBtn.Remove()
		cancelBtn.Remove()
		els.nameSpan.SetHidden(false)
		for _, b := range rowButtons {
			b.SetHidden(false)
		}
	}

	save := func() {
		newName := clientkit.JSTrim(input.Value())
		if newName == "" {
			input.Focus()
			return
		}
		saveBtn.SetDisabled(true)
		cancelBtn.SetDisabled(true)
		p.devicesModalMessage.SetTextContent("")
		if err := p.await(p.invoke(bridge.ChRenameDevice, deviceId, newName)); err != nil {
			saveBtn.SetDisabled(false)
			cancelBtn.SetDisabled(false)
			p.devicesModalMessage.SetTextContent(p.reportError("renameDevice", err, p.renameFailureText(err)))
			return
		}
		name.set(newName)
		els.nameText.SetTextContent(newName)
		if isMine {
			p.setItem(myDeviceNameKey, newName)
		}
		p.showToast(p.t("devices.renamed"), 4000, true)
		finish()
	}

	onClick(saveBtn, func() { p.async(save) })
	onClick(cancelBtn, finish)
	on(input, "keydown", func(e *dom.Event) {
		if e.Key == "Enter" {
			e.PreventDefault()
			p.async(save)
		} else if e.Key == "Escape" {
			// Keep the modal open — back out of the edit only.
			e.PreventDefault()
			e.StopPropagation()
			finish()
		}
	})
	input.Focus()
	input.Select()
}

// handleDevicesModalRemove runs in a task.
func (p *Presenter) handleDevicesModalRemove(deviceId string, itemEl *dom.Node, btn *dom.Node) {
	btn.SetDisabled(true)
	btn.SetTextContent(p.t("devices.removing"))
	p.devicesModalMessage.SetTextContent("")
	if err := p.await(p.invoke(bridge.ChRemoveDevice, deviceId)); err != nil {
		btn.SetDisabled(false)
		btn.SetTextContent(p.t("devices.remove"))
		p.devicesModalMessage.SetTextContent(p.reportError("removeDevice", err, p.t("devices.removeFailed")))
		return
	}
	itemEl.Remove()
	p.showToast(p.t("devices.removed"), 4000, true)
	if len(p.devicesModalList.Children()) == 0 {
		p.devicesModalMessage.SetTextContent(p.t("devices.noneRemaining"))
	}
}

func (p *Presenter) renderDeviceList(devices []DeviceInfo) {
	p.deviceList.ReplaceChildren()
	if len(devices) == 0 {
		p.deviceLimitMessage.SetTextContent(p.t("deviceLimit.noneCanContinue"))
		p.deviceLimitContinueBtn.SetHidden(false)
		return
	}

	for _, device := range devices {
		name := device.name()
		if name == "" {
			name = p.generateFallbackName()
		}
		dateStr := p.formatDeviceDate(device.CreatedAt)

		item := p.create("div")
		item.SetClassName("device-item")
		item.SetData("deviceId", device.ID)

		info := p.create("div")
		info.SetClassName("device-info")
		nameSpan := p.create("span")
		nameSpan.SetClassName("device-name")
		nameSpan.SetTextContent(name)
		dateSpan := p.create("span")
		dateSpan.SetClassName("device-date")
		dateSpan.SetTextContent(p.t("devices.added", "date", dateStr))
		info.AppendChild(nameSpan)
		info.AppendChild(dateSpan)

		removeBtn := p.create("button")
		removeBtn.SetClassName("device-remove-btn")
		removeBtn.SetTextContent(p.t("devices.remove"))
		id := device.ID
		onClick(removeBtn, func() { p.async(func() { p.handleDeviceRemove(id, item, removeBtn) }) })

		item.AppendChild(info)
		item.AppendChild(removeBtn)
		p.deviceList.AppendChild(item)
	}
}

// handleDeviceRemove runs in a task.
func (p *Presenter) handleDeviceRemove(deviceId string, itemEl *dom.Node, btn *dom.Node) {
	btn.SetDisabled(true)
	btn.SetTextContent(p.t("devices.removing"))
	p.deviceLimitMessage.SetTextContent("")
	if err := p.await(p.invoke(bridge.ChRemoveDevice, deviceId)); err != nil {
		btn.SetDisabled(false)
		btn.SetTextContent(p.t("devices.remove"))
		p.deviceLimitMessage.SetTextContent(p.reportError("removeDevice", err, p.t("devices.removeFailed")))
		return
	}
	itemEl.Remove()
	p.deviceRemovedCount++
	p.deviceLimitContinueBtn.SetHidden(false)
	p.showToast(p.t("devices.removed"), 4000, true)
}

func (p *Presenter) setBrowserSignInMode(active bool) {
	p.loginChooser.SetHidden(active)
	p.browserSignInPanel.SetHidden(!active)
	if !active {
		p.browserSignInPairCode.SetTextContent("")
		p.browserSignInCodeForm.SetHidden(true)
		p.browserSignInEnterCodeBtn.SetHidden(false)
		p.browserSignInCodeInput.SetValue("")
		p.browserSignInCodeInput.SetDisabled(false)
		p.browserSignInCodeBtn.SetDisabled(false)
	}
}

// handleBrowserSignInState runs in a task.
func (p *Presenter) handleBrowserSignInState(state AuthState) {
	p.authState = state
	if state.Authenticated {
		p.setBrowserSignInMode(false)
		p.loginScreenMessage.SetTextContent("")
		p.updateAuthUI()
		if name := state.friendlyName(); name != "" {
			p.setItem(myDeviceNameKey, name)
			p.showToast(p.t("auth.deviceNamed", "name", name), 6000, true)
		}
		p.refreshServers()
	} else if state.Error == "DEVICE_LIMIT_REACHED" {
		p.setBrowserSignInMode(false)
		p.loginScreenMessage.SetTextContent("")
		p.showDeviceLimitScreen(&PendingLogin{Kind: "browser"})
	} else if state.SessionEnded {
		p.setBrowserSignInMode(false)
		if state.Error != "" {
			p.loginScreenMessage.SetTextContent(view.LoginErrorText(state.Error, p.vt))
		} else {
			p.loginScreenMessage.SetTextContent("")
		}
	} else {
		// Stay on the waiting panel: a mistyped code can be corrected, and Cancel starts over.
		p.loginScreenMessage.SetTextContent(view.LoginErrorText(state.Error, p.vt))
	}
}

// serverConnectClick is serverConnectBtn's async click listener. Runs in a task.
func (p *Presenter) serverConnectClick() {
	serverId := p.serverSelect.Value()
	if serverId == "" {
		// Nothing picked — choose for them, and show which one before connecting.
		visible := p.getVisibleServers()
		infos := make([]view.ServerInfo, len(visible))
		for i, s := range visible {
			infos[i] = s.view()
		}
		picked := view.PickRandomServer(infos, p.deviceZone(), p.opts.Random)
		if picked == nil {
			p.setUiMessage(p.t("connect.noServer"))
			return
		}
		serverId = picked.ID
		p.serverSelect.SetValue(serverId)
		p.syncServerPicker()
	}

	// Refuse locally when the hub says this account is out of time — register
	// would 403 anyway, and this gives a clear message, not a failed connect.
	if p.entitled != nil && !*p.entitled {
		p.showToast(p.t("connect.expired"), 5000, false)
		p.setUiMessage(p.t("sub.expired"))
		return
	}

	plan := p.connectPlanFor(serverId)
	if plan == nil {
		p.setUiMessage(p.t("connect.noEntry"))
		return
	}

	p.ac.NotifyConnectRequested()
	p.serverWorking = true
	p.connectInFlight = true
	connectingSince := p.showConnectingState()
	p.updateServerControlStates()
	p.setUiMessage(p.t("connect.provisioning"))
	clearProgressMessages := p.startConnectionProgressMessages()

	// finally
	defer func() {
		clearProgressMessages()
		p.connectingVisual = false
		p.serverWorking = false
		p.connectInFlight = false
		p.updateServerControlStates()
	}()

	// preload: provisionAndConnect(serverIds, entryServerId ?? null)
	var entry any
	if plan.Entry != "" {
		entry = plan.Entry
	}
	result, err := call[ConnectResult](p, bridge.ChProvisionAndConnect, plan.Exits, entry)
	if err == nil {
		clearProgressMessages()
		if result.OK && p.ac.UserIntent() == "disconnected" {
			// Stop landed after the tunnel came up and main couldn't cancel it — the
			// disconnect handler is tearing it down; don't resurrect "connected".
			p.setUiMessage(p.t("connect.cancelled"))
		} else if result.OK {
			p.applyConnectedServer(result.ServerID, result.EntryServerID)
			p.setUiMessage(p.t("connect.connected"))
			p.ac.NotifyUserConnected()
			p.async(p.refreshLastServer)
		} else if result.Error == "cancelled" {
			// The user stopped it — not a failure, so no error styling.
			p.setUiMessage(p.t("connect.cancelled"))
		} else if result.Error == "offline" {
			// The daemon is holding the session and connects once the network is back.
			p.setUiMessage(p.t("connect.offline"))
		} else {
			p.setUiMessage(p.t("connect.failed"))
			// The most likely reason a connect is refused outright: re-check so the
			// UI settles into the expired state rather than inviting another try.
			p.refreshEntitlement(0)
		}
		p.settleConnectingState(connectingSince)
		p.refreshStatus()
		return
	}

	clearProgressMessages()
	// If auth was invalidated, the onAuthInvalidated listener handles the UI
	// (a null reply throws reading .authenticated, which the inner catch ignores).
	if state, err := call[*AuthState](p, bridge.ChAuthGetState); err == nil && state != nil {
		if !state.Authenticated {
			p.authState = AuthState{Authenticated: false, User: nil}
			p.servers = []*Server{}
			p.updateAuthUI()
			p.renderServers()
			p.showToast(p.t("auth.signedOutRetry"), 5000, false)
			return
		}
	}
	message := p.reportError("serverConnect", err)
	p.settleConnectingState(connectingSince)
	p.showErrorUnlessConnected(message)
}
