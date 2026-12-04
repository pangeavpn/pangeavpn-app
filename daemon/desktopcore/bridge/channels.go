// Code generated from apps/desktop/src/shared/ipc.ts (IPC_CHANNELS); DO NOT EDIT.
// channels_test.go fails when the two drift apart.

package bridge

// Channel names, as the Electron main process and renderer spoke them.
const (
	ChGetStatus                    = "daemon:getStatus"
	ChConnect                      = "daemon:connect"
	ChDisconnect                   = "daemon:disconnect"
	ChGetLogs                      = "daemon:getLogs"
	ChGetConfig                    = "daemon:getConfig"
	ChSetConfig                    = "daemon:setConfig"
	ChRestartDaemon                = "daemon:restart"
	ChNeedsAccountSetup            = "daemon:needsAccountSetup"
	ChGetAppVersion                = "app:getAppVersion"
	ChAuthLogin                    = "auth:login"
	ChAuthLogout                   = "auth:logout"
	ChAuthGetState                 = "auth:getState"
	ChGetServers                   = "pangea:getServers"
	ChProvisionAndConnect          = "pangea:provisionAndConnect"
	ChCancelConnect                = "pangea:cancelConnect"
	ChProvisionAndSwitch           = "pangea:provisionAndSwitch"
	ChSetDoh                       = "pangea:setDoh"
	ChGetDoh                       = "pangea:getDoh"
	ChSetHubMethod                 = "pangea:setHubMethod"
	ChGetHubMethods                = "pangea:getHubMethods"
	ChGetHubStatus                 = "pangea:getHubStatus"
	ChTestHubMethod                = "pangea:testHubMethod"
	ChHubStatusChanged             = "pangea:hubStatusChanged"
	ChSetAllowLan                  = "pangea:setAllowLan"
	ChGetAllowLan                  = "pangea:getAllowLan"
	ChSetPostQuantum               = "settings:setPostQuantum"
	ChGetPostQuantum               = "settings:getPostQuantum"
	ChSetTransportRace             = "settings:setTransportRace"
	ChGetTransportRace             = "settings:getTransportRace"
	ChSetGamingMode                = "settings:setGamingMode"
	ChGetGamingMode                = "settings:getGamingMode"
	ChSetWireguardMtu              = "settings:setWireguardMtu"
	ChGetWireguardMtu              = "settings:getWireguardMtu"
	ChSetCustomDns                 = "settings:setCustomDns"
	ChGetCustomDns                 = "settings:getCustomDns"
	ChSetHubInTunnel               = "settings:setHubInTunnel"
	ChGetHubInTunnel               = "settings:getHubInTunnel"
	ChSetPreferredTransport        = "settings:setPreferredTransport"
	ChGetPreferredTransport        = "settings:getPreferredTransport"
	ChSetLaunchAtStartup           = "settings:setLaunchAtStartup"
	ChGetLaunchAtStartup           = "settings:getLaunchAtStartup"
	ChSetLockdown                  = "settings:setLockdown"
	ChGetLockdown                  = "settings:getLockdown"
	ChSetAutoConnect               = "settings:setAutoConnect"
	ChSetDeadDrop                  = "settings:setDeadDrop"
	ChGetDeadDrop                  = "settings:getDeadDrop"
	ChGetAutoConnect               = "settings:getAutoConnect"
	ChSetNotifications             = "settings:setNotifications"
	ChGetNotifications             = "settings:getNotifications"
	ChSetShowInDock                = "settings:setShowInDock"
	ChGetShowInDock                = "settings:getShowInDock"
	ChSetIconMatchesAccent         = "settings:setIconMatchesAccent"
	ChGetIconMatchesAccent         = "settings:getIconMatchesAccent"
	ChSetIconAccent                = "settings:setIconAccent"
	ChSetPanicWipe                 = "settings:setPanicWipe"
	ChGetPanicWipe                 = "settings:getPanicWipe"
	ChGetLastServer                = "settings:getLastServer"
	ChClearLastServer              = "settings:clearLastServer"
	ChSetMultihop                  = "settings:setMultihop"
	ChGetMultihop                  = "settings:getMultihop"
	ChGetSplitTunnel               = "settings:getSplitTunnel"
	ChSetSplitTunnelEnabled        = "settings:setSplitTunnelEnabled"
	ChSetSplitTunnelApp            = "settings:setSplitTunnelApp"
	ChSetSplitTunnelCidrs          = "settings:setSplitTunnelCidrs"
	ChSplitTunnelListApps          = "splitTunnel:listApps"
	ChSplitTunnelDescribeApps      = "splitTunnel:describeApps"
	ChSplitTunnelGetIcons          = "splitTunnel:getIcons"
	ChSplitTunnelBrowseApp         = "splitTunnel:browseApp"
	ChGetLocale                    = "settings:getLocale"
	ChSetLocale                    = "settings:setLocale"
	ChGetIsPackaged                = "app:getIsPackaged"
	ChGetCachedServers             = "pangea:getCachedServers"
	ChCacheServers                 = "pangea:cacheServers"
	ChListDevices                  = "pangea:listDevices"
	ChRemoveDevice                 = "pangea:removeDevice"
	ChRenameDevice                 = "pangea:renameDevice"
	ChGetSubscription              = "pangea:getSubscription"
	ChCheckForUpdates              = "app:checkForUpdates"
	ChDownloadAppUpdate            = "app:downloadAppUpdate"
	ChInstallUpdate                = "app:installUpdate"
	ChUpdateAvailable              = "app:updateAvailable"
	ChUpdateNotAvailable           = "app:updateNotAvailable"
	ChUpdateError                  = "app:updateError"
	ChUpdateProgress               = "app:updateProgress"
	ChOpenExternal                 = "app:openExternal"
	ChOpenLogsFolder               = "app:openLogsFolder"
	ChSendDiagnostics              = "app:sendDiagnostics"
	ChAuthInvalidated              = "auth:invalidated"
	ChRememberAccountNumber        = "auth:rememberAccountNumber"
	ChGetRememberedAccountNumber   = "auth:getRememberedAccountNumber"
	ChGetAccountNumber             = "auth:getAccountNumber"
	ChClearRememberedAccountNumber = "auth:clearRememberedAccountNumber"
	ChAuthBrowserSignInStart       = "auth:browserSignInStart"
	ChAuthBrowserSignInCode        = "auth:browserSignInCode"
	ChAuthBrowserSignInRetry       = "auth:browserSignInRetry"
	ChAuthBrowserSignInCancel      = "auth:browserSignInCancel"
	ChAuthBrowserSignInResult      = "auth:browserSignInResult"
)

// Channels lists every channel in IPC_CHANNELS order.
var Channels = []string{
	ChGetStatus,
	ChConnect,
	ChDisconnect,
	ChGetLogs,
	ChGetConfig,
	ChSetConfig,
	ChRestartDaemon,
	ChNeedsAccountSetup,
	ChGetAppVersion,
	ChAuthLogin,
	ChAuthLogout,
	ChAuthGetState,
	ChGetServers,
	ChProvisionAndConnect,
	ChCancelConnect,
	ChProvisionAndSwitch,
	ChSetDoh,
	ChGetDoh,
	ChSetHubMethod,
	ChGetHubMethods,
	ChGetHubStatus,
	ChTestHubMethod,
	ChHubStatusChanged,
	ChSetAllowLan,
	ChGetAllowLan,
	ChSetPostQuantum,
	ChGetPostQuantum,
	ChSetTransportRace,
	ChGetTransportRace,
	ChSetGamingMode,
	ChGetGamingMode,
	ChSetWireguardMtu,
	ChGetWireguardMtu,
	ChSetCustomDns,
	ChGetCustomDns,
	ChSetHubInTunnel,
	ChGetHubInTunnel,
	ChSetPreferredTransport,
	ChGetPreferredTransport,
	ChSetLaunchAtStartup,
	ChGetLaunchAtStartup,
	ChSetLockdown,
	ChGetLockdown,
	ChSetAutoConnect,
	ChSetDeadDrop,
	ChGetDeadDrop,
	ChGetAutoConnect,
	ChSetNotifications,
	ChGetNotifications,
	ChSetShowInDock,
	ChGetShowInDock,
	ChSetIconMatchesAccent,
	ChGetIconMatchesAccent,
	ChSetIconAccent,
	ChSetPanicWipe,
	ChGetPanicWipe,
	ChGetLastServer,
	ChClearLastServer,
	ChSetMultihop,
	ChGetMultihop,
	ChGetSplitTunnel,
	ChSetSplitTunnelEnabled,
	ChSetSplitTunnelApp,
	ChSetSplitTunnelCidrs,
	ChSplitTunnelListApps,
	ChSplitTunnelDescribeApps,
	ChSplitTunnelGetIcons,
	ChSplitTunnelBrowseApp,
	ChGetLocale,
	ChSetLocale,
	ChGetIsPackaged,
	ChGetCachedServers,
	ChCacheServers,
	ChListDevices,
	ChRemoveDevice,
	ChRenameDevice,
	ChGetSubscription,
	ChCheckForUpdates,
	ChDownloadAppUpdate,
	ChInstallUpdate,
	ChUpdateAvailable,
	ChUpdateNotAvailable,
	ChUpdateError,
	ChUpdateProgress,
	ChOpenExternal,
	ChOpenLogsFolder,
	ChSendDiagnostics,
	ChAuthInvalidated,
	ChRememberAccountNumber,
	ChGetRememberedAccountNumber,
	ChGetAccountNumber,
	ChClearRememberedAccountNumber,
	ChAuthBrowserSignInStart,
	ChAuthBrowserSignInCode,
	ChAuthBrowserSignInRetry,
	ChAuthBrowserSignInCancel,
	ChAuthBrowserSignInResult,
}
