import { contextBridge, ipcRenderer } from "electron";

// IPC channel strings inlined here because sandbox mode only allows
// require('electron') — no relative imports. Keep in sync with ../shared/ipc.ts.
const CH = {
  getStatus: "daemon:getStatus",
  connect: "daemon:connect",
  disconnect: "daemon:disconnect",
  getLogs: "daemon:getLogs",
  getConfig: "daemon:getConfig",
  setConfig: "daemon:setConfig",
  restartDaemon: "daemon:restart",
  needsAccountSetup: "daemon:needsAccountSetup",
  getAppVersion: "app:getAppVersion",
  authLogin: "auth:login",
  authLogout: "auth:logout",
  authGetState: "auth:getState",
  getServers: "pangea:getServers",
  provisionAndConnect: "pangea:provisionAndConnect",
  cancelConnect: "pangea:cancelConnect",
  provisionAndSwitch: "pangea:provisionAndSwitch",
  setDoh: "pangea:setDoh",
  getDoh: "pangea:getDoh",
  setHubMethod: "pangea:setHubMethod",
  getHubMethods: "pangea:getHubMethods",
  getHubStatus: "pangea:getHubStatus",
  testHubMethod: "pangea:testHubMethod",
  hubStatusChanged: "pangea:hubStatusChanged",
  setAllowLan: "pangea:setAllowLan",
  getAllowLan: "pangea:getAllowLan",
  setPostQuantum: "settings:setPostQuantum",
  getPostQuantum: "settings:getPostQuantum",
  setTransportRace: "settings:setTransportRace",
  getTransportRace: "settings:getTransportRace",
  setGamingMode: "settings:setGamingMode",
  getGamingMode: "settings:getGamingMode",
  setWireguardMtu: "settings:setWireguardMtu",
  getWireguardMtu: "settings:getWireguardMtu",
  setCustomDns: "settings:setCustomDns",
  getCustomDns: "settings:getCustomDns",
  setHubInTunnel: "settings:setHubInTunnel",
  getHubInTunnel: "settings:getHubInTunnel",
  setPreferredTransport: "settings:setPreferredTransport",
  getPreferredTransport: "settings:getPreferredTransport",
  setLaunchAtStartup: "settings:setLaunchAtStartup",
  getLaunchAtStartup: "settings:getLaunchAtStartup",
  setLockdown: "settings:setLockdown",
  getLockdown: "settings:getLockdown",
  setAutoConnect: "settings:setAutoConnect",
  setDeadDrop: "settings:setDeadDrop",
  getDeadDrop: "settings:getDeadDrop",
  getAutoConnect: "settings:getAutoConnect",
  setNotifications: "settings:setNotifications",
  getNotifications: "settings:getNotifications",
  setShowInDock: "settings:setShowInDock",
  getShowInDock: "settings:getShowInDock",
  setIconMatchesAccent: "settings:setIconMatchesAccent",
  getIconMatchesAccent: "settings:getIconMatchesAccent",
  setIconAccent: "settings:setIconAccent",
  setPanicWipe: "settings:setPanicWipe",
  getPanicWipe: "settings:getPanicWipe",
  getLastServer: "settings:getLastServer",
  clearLastServer: "settings:clearLastServer",
  setMultihop: "settings:setMultihop",
  getMultihop: "settings:getMultihop",
  getSplitTunnel: "settings:getSplitTunnel",
  setSplitTunnelEnabled: "settings:setSplitTunnelEnabled",
  setSplitTunnelApp: "settings:setSplitTunnelApp",
  setSplitTunnelCidrs: "settings:setSplitTunnelCidrs",
  splitTunnelListApps: "splitTunnel:listApps",
  splitTunnelDescribeApps: "splitTunnel:describeApps",
  splitTunnelGetIcons: "splitTunnel:getIcons",
  splitTunnelBrowseApp: "splitTunnel:browseApp",
  getLocale: "settings:getLocale",
  setLocale: "settings:setLocale",
  getIsPackaged: "app:getIsPackaged",
  getCachedServers: "pangea:getCachedServers",
  cacheServers: "pangea:cacheServers",
  listDevices: "pangea:listDevices",
  removeDevice: "pangea:removeDevice",
  renameDevice: "pangea:renameDevice",
  getSubscription: "pangea:getSubscription",
  checkForUpdates: "app:checkForUpdates",
  downloadAppUpdate: "app:downloadAppUpdate",
  installUpdate: "app:installUpdate",
  updateAvailable: "app:updateAvailable",
  updateNotAvailable: "app:updateNotAvailable",
  updateError: "app:updateError",
  updateProgress: "app:updateProgress",
  openExternal: "app:openExternal",
  openLogsFolder: "app:openLogsFolder",
  sendDiagnostics: "app:sendDiagnostics",
  authInvalidated: "auth:invalidated",
  rememberAccountNumber: "auth:rememberAccountNumber",
  getRememberedAccountNumber: "auth:getRememberedAccountNumber",
  getAccountNumber: "auth:getAccountNumber",
  clearRememberedAccountNumber: "auth:clearRememberedAccountNumber",
  authBrowserSignInStart: "auth:browserSignInStart",
  authBrowserSignInCode: "auth:browserSignInCode",
  authBrowserSignInRetry: "auth:browserSignInRetry",
  authBrowserSignInCancel: "auth:browserSignInCancel",
  authBrowserSignInResult: "auth:browserSignInResult",
} as const;

const daemonApi = {
  getStatus: () => ipcRenderer.invoke(CH.getStatus),
  connect: (profileId: string) => ipcRenderer.invoke(CH.connect, profileId),
  disconnect: () => ipcRenderer.invoke(CH.disconnect),
  getLogs: (since?: number) => ipcRenderer.invoke(CH.getLogs, since),
  getConfig: () => ipcRenderer.invoke(CH.getConfig),
  setConfig: (profiles: unknown[]) => ipcRenderer.invoke(CH.setConfig, profiles),
  restartDaemon: () => ipcRenderer.invoke(CH.restartDaemon),
  needsAccountSetup: () => ipcRenderer.invoke(CH.needsAccountSetup),
  getAppVersion: () => ipcRenderer.invoke(CH.getAppVersion),
};

const pangeaApi = {
  login: (vpnToken: string) => ipcRenderer.invoke(CH.authLogin, vpnToken),
  logout: () => ipcRenderer.invoke(CH.authLogout),
  getAuthState: () => ipcRenderer.invoke(CH.authGetState),
  getServers: () => ipcRenderer.invoke(CH.getServers),
  provisionAndConnect: (serverIds: string[], entryServerId?: string | null) =>
    ipcRenderer.invoke(CH.provisionAndConnect, serverIds, entryServerId ?? null),
  cancelConnect: () => ipcRenderer.invoke(CH.cancelConnect),
  provisionAndSwitch: (serverIds: string[], entryServerId?: string | null) =>
    ipcRenderer.invoke(CH.provisionAndSwitch, serverIds, entryServerId ?? null),
  setDoh: (enabled: boolean) => ipcRenderer.invoke(CH.setDoh, enabled),
  getDoh: () => ipcRenderer.invoke(CH.getDoh),
  setHubMethod: (method: string, enabled: boolean) =>
    ipcRenderer.invoke(CH.setHubMethod, method, enabled),
  getHubMethods: () => ipcRenderer.invoke(CH.getHubMethods),
  getHubStatus: () => ipcRenderer.invoke(CH.getHubStatus),
  testHubMethod: (method: string) => ipcRenderer.invoke(CH.testHubMethod, method),
  onHubStatusChanged: (callback: (status: unknown) => void) => {
    const listener = (_event: Electron.IpcRendererEvent, status: unknown) => callback(status);
    ipcRenderer.on(CH.hubStatusChanged, listener);
    return () => ipcRenderer.removeListener(CH.hubStatusChanged, listener);
  },
  setAllowLan: (enabled: boolean) => ipcRenderer.invoke(CH.setAllowLan, enabled),
  getAllowLan: () => ipcRenderer.invoke(CH.getAllowLan),
  setPostQuantum: (enabled: boolean) => ipcRenderer.invoke(CH.setPostQuantum, enabled),
  getPostQuantum: () => ipcRenderer.invoke(CH.getPostQuantum),
  setTransportRace: (enabled: boolean) => ipcRenderer.invoke(CH.setTransportRace, enabled),
  getTransportRace: () => ipcRenderer.invoke(CH.getTransportRace),
  setGamingMode: (enabled: boolean) => ipcRenderer.invoke(CH.setGamingMode, enabled),
  getGamingMode: () => ipcRenderer.invoke(CH.getGamingMode),
  setWireguardMtu: (mtu: number) => ipcRenderer.invoke(CH.setWireguardMtu, mtu),
  getWireguardMtu: () => ipcRenderer.invoke(CH.getWireguardMtu),
  setCustomDns: (value: string) => ipcRenderer.invoke(CH.setCustomDns, value),
  getCustomDns: () => ipcRenderer.invoke(CH.getCustomDns),
  setHubInTunnel: (enabled: boolean) => ipcRenderer.invoke(CH.setHubInTunnel, enabled),
  getHubInTunnel: () => ipcRenderer.invoke(CH.getHubInTunnel),
  setPreferredTransport: (value: "auto" | "tectonic" | "cloak" | "naive" | "reality" | "hysteria2" | "shadowsocks" | "anytls" | "tuic" | "wss" | "cdn" | "cdnws" | "snowflake" | "wireguard") =>
    ipcRenderer.invoke(CH.setPreferredTransport, value),
  getPreferredTransport: () => ipcRenderer.invoke(CH.getPreferredTransport),
  setLaunchAtStartup: (enabled: boolean) => ipcRenderer.invoke(CH.setLaunchAtStartup, enabled),
  getLaunchAtStartup: () => ipcRenderer.invoke(CH.getLaunchAtStartup),
  setLockdown: (enabled: boolean) => ipcRenderer.invoke(CH.setLockdown, enabled),
  getLockdown: () => ipcRenderer.invoke(CH.getLockdown),
  setAutoConnect: (enabled: boolean) => ipcRenderer.invoke(CH.setAutoConnect, enabled),
  setDeadDrop: (enabled: boolean) => ipcRenderer.invoke(CH.setDeadDrop, enabled),
  getDeadDrop: () => ipcRenderer.invoke(CH.getDeadDrop),
  getAutoConnect: () => ipcRenderer.invoke(CH.getAutoConnect),
  setNotifications: (enabled: boolean) => ipcRenderer.invoke(CH.setNotifications, enabled),
  getNotifications: () => ipcRenderer.invoke(CH.getNotifications),
  setShowInDock: (enabled: boolean) => ipcRenderer.invoke(CH.setShowInDock, enabled),
  getShowInDock: () => ipcRenderer.invoke(CH.getShowInDock),
  setIconMatchesAccent: (enabled: boolean) => ipcRenderer.invoke(CH.setIconMatchesAccent, enabled),
  getIconMatchesAccent: () => ipcRenderer.invoke(CH.getIconMatchesAccent),
  setIconAccent: (accent: string) => ipcRenderer.invoke(CH.setIconAccent, accent),
  setPanicWipe: (enabled: boolean) => ipcRenderer.invoke(CH.setPanicWipe, enabled),
  getPanicWipe: () => ipcRenderer.invoke(CH.getPanicWipe),
  getLastServer: () => ipcRenderer.invoke(CH.getLastServer),
  clearLastServer: () => ipcRenderer.invoke(CH.clearLastServer),
  setMultihop: (prefs: unknown) => ipcRenderer.invoke(CH.setMultihop, prefs),
  getMultihop: () => ipcRenderer.invoke(CH.getMultihop),
  getSplitTunnel: () => ipcRenderer.invoke(CH.getSplitTunnel),
  setSplitTunnelEnabled: (enabled: boolean) => ipcRenderer.invoke(CH.setSplitTunnelEnabled, enabled),
  setSplitTunnelApp: (rule: string, excluded: boolean) =>
    ipcRenderer.invoke(CH.setSplitTunnelApp, rule, excluded),
  setSplitTunnelCidrs: (text: string) => ipcRenderer.invoke(CH.setSplitTunnelCidrs, text),
  listSplitTunnelApps: (options?: { refresh?: boolean }) =>
    ipcRenderer.invoke(CH.splitTunnelListApps, { refresh: options?.refresh === true }),
  describeSplitTunnelApps: (rules: string[]) => ipcRenderer.invoke(CH.splitTunnelDescribeApps, rules),
  getSplitTunnelIcons: (keys: string[]) => ipcRenderer.invoke(CH.splitTunnelGetIcons, keys),
  browseSplitTunnelApp: () => ipcRenderer.invoke(CH.splitTunnelBrowseApp),
  getLocale: () => ipcRenderer.invoke(CH.getLocale),
  setLocale: (locale: string) => ipcRenderer.invoke(CH.setLocale, locale),
  getIsPackaged: () => ipcRenderer.invoke(CH.getIsPackaged),
  getCachedServers: () => ipcRenderer.invoke(CH.getCachedServers),
  cacheServers: (servers: unknown[]) => ipcRenderer.invoke(CH.cacheServers, servers),
  listDevices: () => ipcRenderer.invoke(CH.listDevices),
  removeDevice: (deviceId: string) => ipcRenderer.invoke(CH.removeDevice, deviceId),
  renameDevice: (deviceId: string, friendlyName: string) =>
    ipcRenderer.invoke(CH.renameDevice, deviceId, friendlyName),
  getSubscription: () => ipcRenderer.invoke(CH.getSubscription),
  rememberAccountNumber: (accountNumber: string) =>
    ipcRenderer.invoke(CH.rememberAccountNumber, accountNumber),
  getRememberedAccountNumber: () => ipcRenderer.invoke(CH.getRememberedAccountNumber),
  getAccountNumber: () => ipcRenderer.invoke(CH.getAccountNumber),
  clearRememberedAccountNumber: () => ipcRenderer.invoke(CH.clearRememberedAccountNumber),
  startBrowserSignIn: (text?: { done: string; invalid: string }) =>
    ipcRenderer.invoke(CH.authBrowserSignInStart, text),
  submitBrowserSignInCode: (code: string) => ipcRenderer.invoke(CH.authBrowserSignInCode, code),
  retryBrowserSignIn: () => ipcRenderer.invoke(CH.authBrowserSignInRetry),
  cancelBrowserSignIn: () => ipcRenderer.invoke(CH.authBrowserSignInCancel),
  onBrowserSignInResult: (callback: (state: unknown) => void) => {
    const listener = (_event: Electron.IpcRendererEvent, state: unknown) => callback(state);
    ipcRenderer.on(CH.authBrowserSignInResult, listener);
    return () => ipcRenderer.removeListener(CH.authBrowserSignInResult, listener);
  },
};

const autoUpdaterApi = {
  checkForUpdates: () => ipcRenderer.invoke(CH.checkForUpdates),
  downloadUpdate: () => ipcRenderer.invoke(CH.downloadAppUpdate),
  installUpdate: () => ipcRenderer.invoke(CH.installUpdate),
  onUpdateAvailable: (callback: (info: { version: string; releaseNotes?: string; macOnly?: boolean }) => void) => {
    const listener = (_event: Electron.IpcRendererEvent, info: { version: string; releaseNotes?: string; macOnly?: boolean }) =>
      callback(info);
    ipcRenderer.on(CH.updateAvailable, listener);
    return () => ipcRenderer.removeListener(CH.updateAvailable, listener);
  },
  onUpdateNotAvailable: (callback: () => void) => {
    const listener = () => callback();
    ipcRenderer.on(CH.updateNotAvailable, listener);
    return () => ipcRenderer.removeListener(CH.updateNotAvailable, listener);
  },
  onUpdateError: (callback: (message: string) => void) => {
    const listener = (_event: Electron.IpcRendererEvent, message: string) => callback(message);
    ipcRenderer.on(CH.updateError, listener);
    return () => ipcRenderer.removeListener(CH.updateError, listener);
  },
  onUpdateProgress: (callback: (progress: { phase: "downloading"; percent: number | null } | { phase: "installing" }) => void) => {
    const listener = (
      _event: Electron.IpcRendererEvent,
      progress: { phase: "downloading"; percent: number | null } | { phase: "installing" }
    ) => callback(progress);
    ipcRenderer.on(CH.updateProgress, listener);
    return () => ipcRenderer.removeListener(CH.updateProgress, listener);
  },
};

contextBridge.exposeInMainWorld("daemonApi", daemonApi);
contextBridge.exposeInMainWorld("pangeaApi", pangeaApi);
contextBridge.exposeInMainWorld("autoUpdater", autoUpdaterApi);
contextBridge.exposeInMainWorld("appPlatform", process.platform);
contextBridge.exposeInMainWorld("openExternal", (url: string) => ipcRenderer.invoke(CH.openExternal, url));
contextBridge.exposeInMainWorld("openLogsFolder", () => ipcRenderer.invoke(CH.openLogsFolder));
contextBridge.exposeInMainWorld("sendDiagnostics", (note?: string) =>
  ipcRenderer.invoke(CH.sendDiagnostics, note)
);
contextBridge.exposeInMainWorld("onAuthInvalidated", (callback: () => void) => {
  const listener = () => callback();
  ipcRenderer.on(CH.authInvalidated, listener);
  return () => ipcRenderer.removeListener(CH.authInvalidated, listener);
});
