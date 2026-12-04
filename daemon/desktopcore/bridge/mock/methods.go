package mock

import "github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/bridge"

const (
	apiDaemon      = "daemonApi"
	apiPangea      = "pangeaApi"
	apiAutoUpdater = "autoUpdater"
	apiWindow      = "window"
)

// method is one invoking bridge method: the window global it hangs off, its
// name there and the channel it invokes.
type method struct {
	API, Method, Channel string
}

// methods mirrors apps/desktop/src/main/preload.ts: every method that calls
// ipcRenderer.invoke, in preload order. The mock's answers, its get-prefix
// fallback and its call log go by Method, never by channel. Keep in sync
// with preload.ts; mock_test.go checks this table against it.
var methods = []method{
	{apiDaemon, "getStatus", bridge.ChGetStatus},
	{apiDaemon, "connect", bridge.ChConnect},
	{apiDaemon, "disconnect", bridge.ChDisconnect},
	{apiDaemon, "getLogs", bridge.ChGetLogs},
	{apiDaemon, "getConfig", bridge.ChGetConfig},
	{apiDaemon, "setConfig", bridge.ChSetConfig},
	{apiDaemon, "restartDaemon", bridge.ChRestartDaemon},
	{apiDaemon, "needsAccountSetup", bridge.ChNeedsAccountSetup},
	{apiDaemon, "getAppVersion", bridge.ChGetAppVersion},

	{apiPangea, "login", bridge.ChAuthLogin},
	{apiPangea, "logout", bridge.ChAuthLogout},
	{apiPangea, "getAuthState", bridge.ChAuthGetState},
	{apiPangea, "getServers", bridge.ChGetServers},
	{apiPangea, "provisionAndConnect", bridge.ChProvisionAndConnect},
	{apiPangea, "cancelConnect", bridge.ChCancelConnect},
	{apiPangea, "provisionAndSwitch", bridge.ChProvisionAndSwitch},
	{apiPangea, "setDoh", bridge.ChSetDoh},
	{apiPangea, "getDoh", bridge.ChGetDoh},
	{apiPangea, "setHubMethod", bridge.ChSetHubMethod},
	{apiPangea, "getHubMethods", bridge.ChGetHubMethods},
	{apiPangea, "getHubStatus", bridge.ChGetHubStatus},
	{apiPangea, "testHubMethod", bridge.ChTestHubMethod},
	{apiPangea, "setAllowLan", bridge.ChSetAllowLan},
	{apiPangea, "getAllowLan", bridge.ChGetAllowLan},
	{apiPangea, "setPostQuantum", bridge.ChSetPostQuantum},
	{apiPangea, "getPostQuantum", bridge.ChGetPostQuantum},
	{apiPangea, "setTransportRace", bridge.ChSetTransportRace},
	{apiPangea, "getTransportRace", bridge.ChGetTransportRace},
	{apiPangea, "setGamingMode", bridge.ChSetGamingMode},
	{apiPangea, "getGamingMode", bridge.ChGetGamingMode},
	{apiPangea, "setWireguardMtu", bridge.ChSetWireguardMtu},
	{apiPangea, "getWireguardMtu", bridge.ChGetWireguardMtu},
	{apiPangea, "setCustomDns", bridge.ChSetCustomDns},
	{apiPangea, "getCustomDns", bridge.ChGetCustomDns},
	{apiPangea, "setHubInTunnel", bridge.ChSetHubInTunnel},
	{apiPangea, "getHubInTunnel", bridge.ChGetHubInTunnel},
	{apiPangea, "setPreferredTransport", bridge.ChSetPreferredTransport},
	{apiPangea, "getPreferredTransport", bridge.ChGetPreferredTransport},
	{apiPangea, "setLaunchAtStartup", bridge.ChSetLaunchAtStartup},
	{apiPangea, "getLaunchAtStartup", bridge.ChGetLaunchAtStartup},
	{apiPangea, "setLockdown", bridge.ChSetLockdown},
	{apiPangea, "getLockdown", bridge.ChGetLockdown},
	{apiPangea, "setAutoConnect", bridge.ChSetAutoConnect},
	{apiPangea, "setDeadDrop", bridge.ChSetDeadDrop},
	{apiPangea, "getDeadDrop", bridge.ChGetDeadDrop},
	{apiPangea, "getAutoConnect", bridge.ChGetAutoConnect},
	{apiPangea, "setNotifications", bridge.ChSetNotifications},
	{apiPangea, "getNotifications", bridge.ChGetNotifications},
	{apiPangea, "setShowInDock", bridge.ChSetShowInDock},
	{apiPangea, "getShowInDock", bridge.ChGetShowInDock},
	{apiPangea, "setIconMatchesAccent", bridge.ChSetIconMatchesAccent},
	{apiPangea, "getIconMatchesAccent", bridge.ChGetIconMatchesAccent},
	{apiPangea, "setIconAccent", bridge.ChSetIconAccent},
	{apiPangea, "setPanicWipe", bridge.ChSetPanicWipe},
	{apiPangea, "getPanicWipe", bridge.ChGetPanicWipe},
	{apiPangea, "getLastServer", bridge.ChGetLastServer},
	{apiPangea, "clearLastServer", bridge.ChClearLastServer},
	{apiPangea, "setMultihop", bridge.ChSetMultihop},
	{apiPangea, "getMultihop", bridge.ChGetMultihop},
	{apiPangea, "getSplitTunnel", bridge.ChGetSplitTunnel},
	{apiPangea, "setSplitTunnelEnabled", bridge.ChSetSplitTunnelEnabled},
	{apiPangea, "setSplitTunnelApp", bridge.ChSetSplitTunnelApp},
	{apiPangea, "setSplitTunnelCidrs", bridge.ChSetSplitTunnelCidrs},
	{apiPangea, "listSplitTunnelApps", bridge.ChSplitTunnelListApps},
	{apiPangea, "describeSplitTunnelApps", bridge.ChSplitTunnelDescribeApps},
	{apiPangea, "getSplitTunnelIcons", bridge.ChSplitTunnelGetIcons},
	{apiPangea, "browseSplitTunnelApp", bridge.ChSplitTunnelBrowseApp},
	{apiPangea, "getLocale", bridge.ChGetLocale},
	{apiPangea, "setLocale", bridge.ChSetLocale},
	{apiPangea, "getIsPackaged", bridge.ChGetIsPackaged},
	{apiPangea, "getCachedServers", bridge.ChGetCachedServers},
	{apiPangea, "cacheServers", bridge.ChCacheServers},
	{apiPangea, "listDevices", bridge.ChListDevices},
	{apiPangea, "removeDevice", bridge.ChRemoveDevice},
	{apiPangea, "renameDevice", bridge.ChRenameDevice},
	{apiPangea, "getSubscription", bridge.ChGetSubscription},
	{apiPangea, "rememberAccountNumber", bridge.ChRememberAccountNumber},
	{apiPangea, "getRememberedAccountNumber", bridge.ChGetRememberedAccountNumber},
	{apiPangea, "getAccountNumber", bridge.ChGetAccountNumber},
	{apiPangea, "clearRememberedAccountNumber", bridge.ChClearRememberedAccountNumber},
	{apiPangea, "startBrowserSignIn", bridge.ChAuthBrowserSignInStart},
	{apiPangea, "submitBrowserSignInCode", bridge.ChAuthBrowserSignInCode},
	{apiPangea, "retryBrowserSignIn", bridge.ChAuthBrowserSignInRetry},
	{apiPangea, "cancelBrowserSignIn", bridge.ChAuthBrowserSignInCancel},

	{apiAutoUpdater, "checkForUpdates", bridge.ChCheckForUpdates},
	{apiAutoUpdater, "downloadUpdate", bridge.ChDownloadAppUpdate},
	{apiAutoUpdater, "installUpdate", bridge.ChInstallUpdate},

	{apiWindow, "openExternal", bridge.ChOpenExternal},
	{apiWindow, "openLogsFolder", bridge.ChOpenLogsFolder},
	{apiWindow, "sendDiagnostics", bridge.ChSendDiagnostics},
}
