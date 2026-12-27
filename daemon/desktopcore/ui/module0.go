package ui

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

// index.ts lines 84–328: module state, element lookups and the first
// listeners. The split-tunnel state declared at lines 258–296 lives with
// the split-tunnel port (split.go).

const myDeviceNameKey = "pangea:myDeviceName"

const (
	themeStorageKey       = "pangea-vpn-theme"
	accentStorageKey      = "pangea-vpn-accent"
	regionStyleStorageKey = "pangea-vpn-region-style"
	toastHoverDismissMs   = 200
	collapseStateKey      = "pangea-vpn-collapse-state"
)

// MTU display bounds (shared/mtu.ts).
const (
	mtuMin     = 1280
	mtuMax     = 1420
	mtuDefault = 1380
)

type state0 struct {
	verboseErrors bool

	stateEl                     *dom.Node
	detailEl                    *dom.Node
	txBytesEl                   *dom.Node
	rxBytesEl                   *dom.Node
	mapHost                     *dom.Node
	heroHeadline                *dom.Node
	factSessionEl               *dom.Node
	factViaEl                   *dom.Node
	regionSlots                 *dom.Node
	regionMoreCount             *dom.Node
	serverPickerLabel           *dom.Node
	themeToggleBtns             []*dom.Node
	uiMessageEl                 *dom.Node
	appVersionEl                *dom.Node
	copyDiagnosticsBtn          *dom.Node
	openLogsFolderBtn           *dom.Node
	sendDiagnosticsBtn          *dom.Node
	settingsSendDiagnosticsBtn  *dom.Node
	diagnosticsModal            *dom.Node
	diagnosticsConfirm          *dom.Node
	diagnosticsResult           *dom.Node
	diagnosticsResultTitle      *dom.Node
	diagnosticsResultBody       *dom.Node
	diagnosticsCode             *dom.Node
	diagnosticsNote             *dom.Node
	diagnosticsSendBtn          *dom.Node
	diagnosticsCancelBtn        *dom.Node
	diagnosticsCloseBtn         *dom.Node
	diagnosticsDoneBtn          *dom.Node
	diagnosticsCopyCodeBtn      *dom.Node
	copyLogsBtn                 *dom.Node
	clearLogsBtn                *dom.Node
	logsEl                      *dom.Node
	collapsibleSections         []*dom.Node
	logsSection                 *dom.Node
	loginBtn                    *dom.Node
	logoutBtn                   *dom.Node
	serverPanel                 *dom.Node
	serverSelect                *dom.Node
	serverConnectBtn            *dom.Node
	serverDisconnectBtn         *dom.Node
	stage                       *dom.Node
	expiredScreen               *dom.Node
	expiredDate                 *dom.Node
	expiredBillingBtn           *dom.Node
	expiredRecheckBtn           *dom.Node
	expiredMessage              *dom.Node
	expiredContent              *dom.Node
	expiredDisconnectBtn        *dom.Node
	expiredSignOutBtn           *dom.Node
	serverRotateBtn             *dom.Node
	heroPq                      *dom.Node
	heroSplit                   *dom.Node
	heroInspect                 *dom.Node
	heroTailscaleDns            *dom.Node
	heroServerLabel             *dom.Node
	multihopBtn                 *dom.Node
	multihopEntryPop            *dom.Node
	multihopEntryChips          *dom.Node
	multihopEntryHint           *dom.Node
	hubActiveDot                *dom.Node
	hubActiveTextEl             *dom.Node
	hubDirectIpToggle           *dom.Node
	hubRealityToggle            *dom.Node
	hubShadowsocksToggle        *dom.Node
	hubFrontedToggle            *dom.Node
	hubNormalToggle             *dom.Node
	allowLanToggle              *dom.Node
	transportRaceToggle         *dom.Node
	transportRaceRow            *dom.Node
	gamingModeToggle            *dom.Node
	gamingModeRow               *dom.Node
	postQuantumToggle           *dom.Node
	dnsPresetSelect             *dom.Node
	customDnsField              *dom.Node
	customDnsInput              *dom.Node
	wireguardMtuInput           *dom.Node
	hubInTunnelToggle           *dom.Node
	developerSection            *dom.Node
	developerNavItem            *dom.Node
	preferredTransportSelect    *dom.Node
	launchAtStartupToggle       *dom.Node
	autoConnectToggle           *dom.Node
	deadDropToggle              *dom.Node
	lockdownToggle              *dom.Node
	notificationsToggle         *dom.Node
	showInDockRow               *dom.Node
	showInDockToggle            *dom.Node
	iconMatchesAccentToggle     *dom.Node
	panicWipeToggle             *dom.Node
	panicWipeHint               *dom.Node
	loginScreen                 *dom.Node
	loginSettingsBtn            *dom.Node
	loginScreenBtn              *dom.Node
	loginScreenMessage          *dom.Node
	heroCard                    *dom.Node
	menuBtn                     *dom.Node
	menuDropdown                *dom.Node
	manageSubLink               *dom.Node
	menuSettingsBtn             *dom.Node
	settingsOverlay             *dom.Node
	settingsOverlayCloseBtn     *dom.Node
	settingsPane                *dom.Node
	settingsNav                 *dom.Node
	settingsAccountActions      *dom.Node
	settingsAccountBar          *dom.Node
	accountSubscription         *dom.Node
	setProvisioningValue        *dom.Node
	setTransportValue           *dom.Node
	setNetworkValue             *dom.Node
	setSplitTunnelValue         *dom.Node
	setStartupValue             *dom.Node
	setNotificationsValue       *dom.Node
	setPanicValue               *dom.Node
	setDeveloperValue           *dom.Node
	setLanguageValue            *dom.Node
	checkUpdatesBtn             *dom.Node
	setAppearanceValue          *dom.Node
	accentSwatches              *dom.Node
	regionStyleOptions          *dom.Node
	settingsVersionEl           *dom.Node
	serverPickerBtn             *dom.Node
	serverPickerOverlay         *dom.Node
	serverPickerOverlayList     *dom.Node
	serverPickerOverlayCloseBtn *dom.Node

	currentDaemonState string
	latestStatus       *StatusResponse
	uiRefreshing       bool
	uiWorking          bool
	lastServerIdLocal  string
	autoConnectLocal   bool
	lockdownLocal      bool
	logsCursor         float64
	logsRefreshing     bool
	logEntries         []LogEntry
	authState          AuthState
	servers            []*Server
	serverWorking      bool
	connectInFlight    bool
	entitled           *bool
	expiredAt          string
}

func (p *Presenter) module0() {
	v, _ := p.getItem("pangea:verboseErrors")
	p.verboseErrors = v == "1"

	d := p.doc
	p.stateEl = p.byID("state")
	p.detailEl = p.byID("detail")
	p.txBytesEl = p.byID("txBytes")
	p.rxBytesEl = p.byID("rxBytes")
	p.mapHost = p.byID("mapHost")
	p.heroHeadline = p.byID("heroHeadline")
	p.factSessionEl = p.byID("factSession")
	p.factViaEl = p.byID("factVia")
	p.regionSlots = p.byID("regionSlots")
	p.regionMoreCount = p.byID("regionMoreCount")
	p.serverPickerLabel = p.byID("serverPickerLabel")
	p.themeToggleBtns = d.QuerySelectorAll(".theme-toggle")
	p.uiMessageEl = p.byID("uiMessage")
	p.appVersionEl = p.byID("appVersion")
	p.copyDiagnosticsBtn = p.byID("copyDiagnosticsBtn")
	p.openLogsFolderBtn = p.byID("openLogsFolderBtn")
	p.sendDiagnosticsBtn = p.byID("sendDiagnosticsBtn")
	p.settingsSendDiagnosticsBtn = p.byID("settingsSendDiagnosticsBtn")
	p.diagnosticsModal = p.byID("diagnosticsModal")
	p.diagnosticsConfirm = p.byID("diagnosticsConfirm")
	p.diagnosticsResult = p.byID("diagnosticsResult")
	p.diagnosticsResultTitle = p.byID("diagnosticsResultTitle")
	p.diagnosticsResultBody = p.byID("diagnosticsResultBody")
	p.diagnosticsCode = p.byID("diagnosticsCode")
	p.diagnosticsNote = p.byID("diagnosticsNote")
	p.diagnosticsSendBtn = p.byID("diagnosticsSendBtn")
	p.diagnosticsCancelBtn = p.byID("diagnosticsCancelBtn")
	p.diagnosticsCloseBtn = p.byID("diagnosticsCloseBtn")
	p.diagnosticsDoneBtn = p.byID("diagnosticsDoneBtn")
	p.diagnosticsCopyCodeBtn = p.byID("diagnosticsCopyCodeBtn")
	p.copyLogsBtn = p.byID("copyLogsBtn")
	p.clearLogsBtn = p.byID("clearLogsBtn")
	p.logsEl = p.byID("logs")
	p.collapsibleSections = d.QuerySelectorAll("[data-collapsible]")
	p.logsSection = p.byID("logsSection")

	p.loginBtn = p.byID("loginBtn")
	p.logoutBtn = p.byID("logoutBtn")
	p.serverPanel = p.byID("serverPanel")
	p.serverSelect = p.byID("serverSelect")
	p.serverConnectBtn = p.byID("serverConnectBtn")
	p.serverDisconnectBtn = p.byID("serverDisconnectBtn")
	p.stage = d.QuerySelector(".stage")
	p.expiredScreen = p.byID("expiredScreen")
	p.expiredDate = p.byID("expiredDate")
	p.expiredBillingBtn = p.byID("expiredBillingBtn")
	p.expiredRecheckBtn = p.byID("expiredRecheckBtn")
	p.expiredMessage = p.byID("expiredMessage")
	p.expiredContent = p.expiredScreen.QuerySelector(".expired-content")
	p.expiredDisconnectBtn = p.byID("expiredDisconnectBtn")
	p.expiredSignOutBtn = p.byID("expiredSignOutBtn")
	p.serverRotateBtn = p.byID("serverRotateBtn")
	p.heroPq = p.byID("heroPq")
	p.heroSplit = p.byID("heroSplit")
	p.heroInspect = p.byID("heroInspect")
	p.heroTailscaleDns = p.byID("heroTailscaleDns")
	p.heroServerLabel = p.byID("heroServerLabel")
	p.multihopBtn = p.byID("multihopBtn")
	p.multihopEntryPop = p.byID("multihopEntryPop")
	p.multihopEntryChips = p.byID("multihopEntryChips")
	p.multihopEntryHint = p.byID("multihopEntryHint")
	p.hubActiveDot = p.byID("hubActiveDot")
	p.hubActiveTextEl = p.byID("hubActiveText")
	p.hubDirectIpToggle = p.byID("hubDirectIpToggle")
	p.hubRealityToggle = p.byID("hubRealityToggle")
	p.hubShadowsocksToggle = p.byID("hubShadowsocksToggle")
	p.hubFrontedToggle = p.byID("hubFrontedToggle")
	p.hubNormalToggle = p.byID("hubNormalToggle")
	p.allowLanToggle = p.byID("allowLanToggle")
	p.transportRaceToggle = p.byID("transportRaceToggle")
	p.transportRaceRow = p.byID("transportRaceRow")
	p.gamingModeToggle = p.byID("gamingModeToggle")
	p.gamingModeRow = p.byID("gamingModeRow")
	p.postQuantumToggle = p.byID("postQuantumToggle")
	p.dnsPresetSelect = p.byID("dnsPresetSelect")
	p.customDnsField = p.byID("customDnsField")
	p.customDnsInput = p.byID("customDnsInput")
	p.wireguardMtuInput = p.byID("wireguardMtuInput")
	p.hubInTunnelToggle = p.byID("hubInTunnelToggle")
	p.developerSection = p.byID("secDeveloper")
	p.developerNavItem = p.byID("settingsNavDeveloper")
	p.preferredTransportSelect = p.byID("preferredTransportSelect")
	p.launchAtStartupToggle = p.byID("launchAtStartupToggle")
	p.autoConnectToggle = p.byID("autoConnectToggle")
	p.deadDropToggle = p.byID("deadDropToggle")
	p.lockdownToggle = p.byID("lockdownToggle")
	p.notificationsToggle = p.byID("notificationsToggle")
	p.showInDockRow = p.byID("showInDockRow")
	p.showInDockToggle = p.byID("showInDockToggle")
	p.iconMatchesAccentToggle = p.byID("iconMatchesAccentToggle")
	p.panicWipeToggle = p.byID("panicWipeToggle")
	p.panicWipeHint = p.byID("panicWipeHint")
	p.loginScreen = p.byID("loginScreen")
	p.loginSettingsBtn = p.byID("loginSettingsBtn")
	p.loginScreenBtn = p.byID("loginScreenBtn")
	p.loginScreenMessage = p.byID("loginScreenMessage")
	p.heroCard = p.byID("heroCard")
	p.menuBtn = p.byID("menuBtn")
	p.menuDropdown = p.byID("menuDropdown")
	p.manageSubLink = p.byID("manageSubLink")
	p.menuSettingsBtn = p.byID("menuSettingsBtn")
	p.settingsOverlay = p.byID("settingsOverlay")
	p.settingsOverlayCloseBtn = p.byID("settingsOverlayCloseBtn")
	p.settingsPane = p.byID("settingsPane")
	p.settingsNav = p.byID("settingsNav")
	p.settingsAccountActions = p.byID("settingsAccountActions")
	p.settingsAccountBar = p.byID("settingsAccountBar")
	p.accountSubscription = p.byID("accountSubscription")
	p.setProvisioningValue = p.byID("setProvisioningValue")
	p.setTransportValue = p.byID("setTransportValue")
	p.setNetworkValue = p.byID("setNetworkValue")
	p.setSplitTunnelValue = p.byID("setSplitTunnelValue")
	p.setStartupValue = p.byID("setStartupValue")
	p.setNotificationsValue = p.byID("setNotificationsValue")
	p.setPanicValue = p.byID("setPanicValue")
	p.setDeveloperValue = p.byID("setDeveloperValue")
	p.setLanguageValue = p.byID("setLanguageValue")
	p.checkUpdatesBtn = p.byID("checkUpdatesBtn")
	p.setAppearanceValue = p.byID("setAppearanceValue")
	p.accentSwatches = p.byID("accentSwatches")
	p.regionStyleOptions = p.byID("regionStyleOptions")
	p.settingsVersionEl = p.byID("settingsVersion")
	p.serverPickerBtn = p.byID("serverPickerBtn")
	p.serverPickerOverlay = p.byID("serverPickerOverlay")
	p.serverPickerOverlayList = p.byID("serverPickerOverlayList")
	p.serverPickerOverlayCloseBtn = p.byID("serverPickerOverlayCloseBtn")

	p.currentDaemonState = "DISCONNECTED"
	p.authState = AuthState{}

	for _, btn := range p.themeToggleBtns {
		onClick(btn, func() {
			nextTheme := "dark"
			if v, _ := d.Body().Data("theme"); v == "dark" {
				nextTheme = "light"
			}
			p.applyTheme(nextTheme)
		})
	}

	onClick(p.menuBtn, func() {
		isOpen := p.menuDropdown.HasClass("open")
		p.menuDropdown.ToggleClass("open", !isOpen)
		p.menuBtn.SetAttribute("aria-expanded", boolStr(!isOpen))
	})

	on(d.Root, "click", func(e *dom.Event) {
		if p.menuDropdown.HasClass("open") && !p.menuBtn.Contains(e.Target) && !p.menuDropdown.Contains(e.Target) {
			p.menuDropdown.RemoveClass("open")
			p.menuBtn.SetAttribute("aria-expanded", "false")
		}
	})

	on(p.manageSubLink, "click", func(e *dom.Event) {
		e.PreventDefault()
		p.openExternal("https://pangeavpn.org")
	})
}

// openExternal is window.openExternal?.(url).
func (p *Presenter) openExternal(url string) { p.fire(bridge.ChOpenExternal, url) }
