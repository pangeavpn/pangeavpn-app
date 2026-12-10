// The scenarios record.mjs plays against main.ts and the Go replay plays
// against mainproc. A scenario is the world (platform, paths, files, auth,
// and rules: each fake call's replies in order, the last repeating) and the
// steps a user or the OS takes. Every step runs to quiescence before the
// next; a {parallel: [...]} step sends its invokes back to back first.
const SPLIT = { enabled: false, apps: [], cidrs: [], appsSupported: true, unavailableReason: "", active: false, pending: false, cidrsDropped: false };
const defaults = {
  platform: "win32",
  argv: ["/app/PangeaVPN.exe"],
  env: {},
  isPackaged: true,
  osLocale: "en-US",
  random: [0.1, 0.7, 0.3, 0.9, 0.5],
  paths: {
    userState: "/state",
    appSupport: "/support",
    appData: "/appData",
    userData: "/appData/PangeaVPN",
    logs: "/appData/PangeaVPN/logs",
    crashDumps: "/appData/PangeaVPN/Crashpad",
    home: "/home"
  },
  resources: {
    windowsAppIcon: "/res/icon.ico",
    trayIcon: "/res/tray.png",
    connectedTrayIcon: "/res/tray-connected.png",
    macAppIcon: "/res/icon.icns",
    dockIcons: "/res/dock"
  },
  auth: { authenticated: false, user: null, licenseKey: null, identity: null, namesWrapKey: null },
  rules: {
    "daemon.getStatus": [{ value: { state: "DISCONNECTED", detail: "idle" } }],
    "daemon.connect": [{ value: { ok: true } }],
    "daemon.switch": [{ value: { ok: true } }],
    "daemon.disconnect": [{ value: { ok: true } }],
    "daemon.getConfig": [{ value: { profiles: [] } }],
    "daemon.setConfig": [{ value: { ok: true } }],
    "daemon.permitHosts": [{ value: { ok: true } }],
    "daemon.engageKillSwitch": [{ value: { ok: true } }],
    "daemon.clearKillSwitch": [{ value: { ok: true } }],
    "daemon.clearTransportMemory": [{ value: { ok: true } }],
    "daemon.getLogs": [{ value: [] }],
    "daemon.getSplitTunnel": [{ value: SPLIT }],
    "daemon.setSplitTunnel": [{ value: { ok: true, config: { ...SPLIT, enabled: true, pending: true } } }]
  }
};

export function withDefaults(scenario) {
  return {
    ...defaults,
    ...scenario,
    paths: { ...defaults.paths, ...scenario.paths },
    resources: { ...defaults.resources, ...scenario.resources },
    auth: { ...defaults.auth, ...scenario.auth },
    rules: { ...defaults.rules, ...scenario.rules },
    steps: scenario.steps ?? []
  };
}

const ACCOUNT = "1234567890123456";
const SIGNED_IN = { authenticated: true, user: { id: "u1" }, licenseKey: ACCOUNT, identity: { privateKey: "priv", publicKey: "pub" } };
const SERVERS = [
  { id: "s1", name: "One", region: "nz", country: "NZ", load: 12, reality: true, multihop: true, host: "s1.example" },
  { id: "s2", name: "Two", region: "au", country: "AU", load: 40, naive: true, multihop: true, host: "s2.example" }
];
// A server whose routes a filter could single out by name: a direct WebSocket and the CDN pair.
const SURVEYED = [
  {
    ...SERVERS[0],
    wss: {
      remoteHost: "198.51.100.20",
      remotePort: 8443,
      serverName: "s1.node.example",
      path: "/secret",
      uuid: "v",
      altServerNames: ["host-1.provider.example", "S1.node.example", "not a name"]
    },
    cdn: {
      remoteHost: "edge.cdn.example",
      remoteIp: "203.0.113.5",
      uuid: "vless",
      path: "/vl",
      serverName: "sync.cdn.example",
      vmess: { uuid: "vmess", path: "/vm" }
    }
  },
  SERVERS[1]
];
const CONNECTED = { state: "CONNECTED", detail: "up", profileId: "auto-s1" };
const DISCONNECTED = { state: "DISCONNECTED", detail: "idle" };
const settingsFile = (settings) => ({ "/state/settings.json": JSON.stringify(settings, null, 2) });
const invoke = (channel, ...args) => ({ invoke: channel, args });
const PANIC = "CommandOrControl+Alt+Shift+F12";

export const scenarios = [
  {
    name: "startup signed out",
    steps: [{ advance: 5000 }]
  },
  {
    name: "startup signed in",
    auth: SIGNED_IN,
    files: settingsFile({ lockdown: true, notifications: false, lastServerId: "s1", lastProfileId: "auto-s1", wireguardMtu: 1400, locale: "de" }),
    steps: [{ advance: 5000 }, invoke("auth:getState"), invoke("settings:getLockdown"), invoke("settings:getLastServer")]
  },
  {
    name: "startup hidden auto-connect",
    argv: ["/app/PangeaVPN.exe", "--hidden"],
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    files: settingsFile({ autoConnect: true, lastServerId: "s1" }),
    steps: [{ advance: 20000 }]
  },
  {
    name: "startup daemon unavailable",
    rules: {
      "daemon.getStatus": [{ error: { name: "TypeError", message: "fetch failed" } }],
      "daemonProcess.ensureRunning": [{ error: { name: "Error", message: "service not installed" } }]
    },
    steps: [{ advance: 30000 }, invoke("daemon:getStatus")]
  },
  {
    name: "login success then logout",
    cachedServers: SERVERS,
    steps: [{ advance: 1000 }, invoke("auth:login", "1234 5678 9012 3456"), invoke("auth:getState"), { advance: 2000 }, invoke("auth:logout"), invoke("auth:getState")]
  },
  {
    name: "login rejected",
    rules: { "api.tokenLogin": [{ error: { name: "LoginRejectedError", message: "INVALID_ACCOUNT_NUMBER", status: 401 } }] },
    steps: [invoke("auth:login", ACCOUNT), invoke("auth:login", "   ")]
  },
  {
    name: "login device limit",
    rules: { "api.registerDevice": [{ error: { name: "AuthError", message: "DEVICE_LIMIT_REACHED", status: 403 } }] },
    steps: [invoke("auth:login", ACCOUNT), invoke("pangea:listDevices")]
  },
  {
    name: "remembered account number",
    steps: [
      invoke("auth:rememberAccountNumber", ` ${ACCOUNT} `),
      invoke("auth:getRememberedAccountNumber"),
      invoke("auth:clearRememberedAccountNumber"),
      invoke("auth:getRememberedAccountNumber")
    ]
  },
  {
    name: "connect and disconnect",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    rules: { "daemon.getStatus": [{ value: DISCONNECTED }, { value: DISCONNECTED }, { value: CONNECTED }] },
    steps: [
      { advance: 1000 },
      invoke("pangea:provisionAndConnect", ["s1"]),
      { advance: 6000 },
      invoke("daemon:getStatus"),
      invoke("settings:getLastServer"),
      invoke("daemon:disconnect"),
      { advance: 3000 }
    ]
  },
  {
    name: "connect falls back to the next server",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    rules: { "daemon.connect": [{ error: { name: "TransportExhaustedError" } }, { value: { ok: true } }] },
    steps: [{ advance: 1000 }, invoke("pangea:provisionAndConnect", ["s1", "s2"]), { advance: 3000 }]
  },
  {
    name: "connect every server exhausted",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    rules: { "daemon.connect": [{ error: { name: "TransportExhaustedError" } }] },
    steps: [invoke("pangea:provisionAndConnect", ["s1", "s2"]), invoke("pangea:provisionAndConnect", "bad")]
  },
  {
    // Every name the dialled server's routes use is asked about, once: the second
    // exhaustion falls inside the half hour, the third after it.
    name: "every transport exhausted surveys the network",
    auth: SIGNED_IN,
    cachedServers: SURVEYED,
    rules: {
      "daemon.connect": [{ error: { name: "TransportExhaustedError" } }],
      "daemon.survey": [
        { value: ["wss s1.node.example at 198.51.100.20:8443: refused", "alt: ok", "cdn: ok", "cdnws: ok"] },
        { error: { name: "DaemonHttpError", status: 404, body: "not found" } }
      ]
    },
    steps: [
      invoke("pangea:provisionAndConnect", ["s1"]),
      { advance: 1000 },
      invoke("pangea:provisionAndConnect", ["s1"]),
      { advance: 31 * 60 * 1000 },
      invoke("pangea:provisionAndConnect", ["s2"]),
      { advance: 1000 },
      invoke("pangea:getCachedServers")
    ]
  },
  {
    name: "connect hub unreachable reuses the last profile",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    files: settingsFile({ lastServerId: "s1", lastProfileId: "auto-s1" }),
    rules: {
      "api.provision": [{ error: { name: "HubUnreachableError", message: "Hub unreachable; retrying in 30s" } }],
      "daemon.getConfig": [{ value: { profiles: [{ id: "auto-s1", name: "s1" }] } }]
    },
    steps: [invoke("pangea:provisionAndConnect", ["s1"])]
  },
  {
    name: "cancel connect",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    steps: [{ parallel: [invoke("pangea:provisionAndConnect", ["s1"]), invoke("pangea:cancelConnect")] }, invoke("pangea:cancelConnect")]
  },
  {
    name: "switch server",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    rules: { "daemon.getStatus": [{ value: CONNECTED }] },
    steps: [invoke("pangea:provisionAndSwitch", ["s2"]), invoke("pangea:provisionAndSwitch", ["s2"], "s1"), { advance: 3000 }]
  },
  {
    name: "tray",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    files: settingsFile({ lastServerId: "s1" }),
    steps: [
      { advance: 1000 },
      { event: "tray.click" },
      { advance: 1000 },
      { event: "tray.click" },
      { advance: 1000 },
      { event: "tray.menu", id: "window" },
      { advance: 1000 },
      { event: "tray.menu", id: "connect" },
      { advance: 3000 },
      { event: "tray.menu", id: "disconnect" },
      { advance: 3000 },
      { event: "tray.menu", id: "quit" },
      { event: "app.beforeQuit" },
      { advance: 1000 }
    ]
  },
  {
    name: "window blur hides it",
    steps: [
      { advance: 1000 },
      { event: "window.blur" },
      { advance: 1000 },
      { event: "window.show" },
      { event: "window.move" },
      { advance: 1000 },
      { event: "window.close" },
      { advance: 1000 }
    ]
  },
  {
    name: "blur during the show animation",
    steps: [{ advance: 50 }, { event: "window.blur" }, { advance: 2000 }]
  },
  {
    name: "settings",
    steps: [
      invoke("pangea:setDoh", false),
      invoke("pangea:getDoh"),
      invoke("pangea:setHubMethod", "normal", false),
      invoke("pangea:setHubMethod", "bogus", true),
      invoke("pangea:getHubMethods"),
      invoke("pangea:getHubStatus"),
      invoke("pangea:testHubMethod", "fronted"),
      invoke("pangea:setAllowLan", false),
      invoke("pangea:getAllowLan"),
      invoke("settings:setPostQuantum", true),
      invoke("settings:getPostQuantum"),
      invoke("settings:setTransportRace", false),
      invoke("settings:getTransportRace"),
      invoke("settings:setGamingMode", true),
      invoke("settings:getGamingMode"),
      invoke("settings:setWireguardMtu", 1420),
      invoke("settings:setWireguardMtu", 9000),
      invoke("settings:getWireguardMtu"),
      invoke("settings:setCustomDns", ["1.1.1.1", "9.9.9.9"]),
      invoke("settings:setCustomDns", "nope"),
      invoke("settings:getCustomDns"),
      invoke("settings:setHubInTunnel", true),
      invoke("settings:getHubInTunnel"),
      invoke("settings:setPreferredTransport", "reality"),
      invoke("settings:setPreferredTransport", "carrier-pigeon"),
      invoke("settings:getPreferredTransport"),
      invoke("settings:setDeadDrop", false),
      invoke("settings:getDeadDrop"),
      invoke("settings:setNotifications", false),
      invoke("settings:getNotifications"),
      invoke("settings:setShowInDock", false),
      invoke("settings:getShowInDock"),
      invoke("settings:setIconMatchesAccent", false),
      invoke("settings:getIconMatchesAccent"),
      invoke("settings:setIconAccent", "purple"),
      invoke("settings:setIconAccent", "neon"),
      invoke("settings:getLastServer"),
      invoke("settings:clearLastServer"),
      invoke("settings:setLocale", "fr"),
      invoke("settings:getLocale"),
      invoke("settings:setLocale", ""),
      invoke("settings:getLocale"),
      invoke("app:getIsPackaged"),
      invoke("app:getAppVersion"),
      invoke("daemon:needsAccountSetup"),
      invoke("no:such:channel")
    ]
  },
  {
    name: "lockdown and auto-connect",
    auth: SIGNED_IN,
    rules: { "daemon.getStatus": [{ value: CONNECTED }] },
    steps: [
      invoke("settings:setLockdown", true),
      invoke("settings:getLockdown"),
      invoke("settings:setAutoConnect", true),
      invoke("settings:getAutoConnect"),
      invoke("settings:setLockdown", false),
      invoke("settings:getLockdown"),
      invoke("settings:setAutoConnect", false)
    ]
  },
  {
    name: "launch at startup",
    steps: [
      invoke("settings:setLaunchAtStartup", true),
      invoke("settings:getLaunchAtStartup"),
      invoke("settings:setLaunchAtStartup", false),
      invoke("settings:getLaunchAtStartup")
    ]
  },
  {
    name: "launch at startup fails",
    rules: { "loginItem.setEnabled": [{ value: null }, { error: { name: "Error", message: "access denied" } }] },
    steps: [invoke("settings:setLaunchAtStartup", true), invoke("settings:getLaunchAtStartup")]
  },
  {
    name: "multihop",
    cachedServers: SERVERS,
    steps: [
      invoke("settings:getMultihop"),
      invoke("settings:setMultihop", { enabled: true, entryServerId: "s2" }),
      invoke("settings:getMultihop"),
      invoke("settings:setMultihop", "garbage"),
      invoke("settings:getMultihop")
    ]
  },
  {
    name: "multihop connect",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    steps: [
      invoke("pangea:provisionAndConnect", ["s1"], "s2"),
      invoke("pangea:provisionAndConnect", ["s1"], "s1"),
      invoke("pangea:provisionAndConnect", ["s1"], "s9")
    ]
  },
  {
    name: "darwin",
    platform: "darwin",
    files: settingsFile({ iconAccent: "rose", showInDock: true }),
    steps: [
      { advance: 1000 },
      invoke("settings:setIconAccent", "ocean"),
      invoke("settings:setIconMatchesAccent", false),
      invoke("settings:setShowInDock", false),
      { advance: 1000 },
      invoke("settings:setShowInDock", true),
      { advance: 1000 },
      { event: "app.menu", id: "hideWindow" },
      { advance: 1000 },
      { event: "app.activate" },
      { advance: 1000 },
      { event: "window.close" },
      { event: "app.menu", id: "quit" },
      { event: "app.beforeQuit" }
    ]
  },
  {
    name: "linux wayland",
    platform: "linux",
    env: { WAYLAND_DISPLAY: "wayland-0", XDG_SESSION_TYPE: "wayland" },
    steps: [{ advance: 1000 }, { event: "window.blur" }, { advance: 1000 }, { event: "window.close" }, { event: "tray.click" }, { advance: 1000 }]
  },
  {
    name: "network change recovers the tunnel",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    files: settingsFile({ lastServerId: "s1", lastProfileId: "auto-s1" }),
    rules: {
      "daemon.getStatus": [
        { value: CONNECTED },
        { value: CONNECTED },
        { value: { state: "ERROR", detail: "handshake timeout", profileId: "auto-s1" } },
        { value: CONNECTED }
      ],
      "daemon.getConfig": [{ value: { profiles: [{ id: "auto-s1", name: "s1" }] } }]
    },
    steps: [{ advance: 1000 }, { network: true }, { advance: 10000 }, { network: true }, { advance: 10000 }]
  },
  {
    name: "notifications on status change",
    auth: SIGNED_IN,
    rules: {
      "daemon.getStatus": [{ value: DISCONNECTED }, { value: DISCONNECTED }, { value: CONNECTED }, { value: CONNECTED }, { value: DISCONNECTED }]
    },
    steps: [{ advance: 12000 }, { event: "notification.click", id: "1" }, { advance: 1000 }]
  },
  {
    name: "panic shortcut",
    auth: SIGNED_IN,
    files: settingsFile({ panicWipe: true }),
    steps: [
      { advance: 1000 },
      invoke("settings:getPanicWipe"),
      { event: "shortcut", accelerator: PANIC },
      { advance: 3000 },
      { event: "shortcut", accelerator: PANIC },
      { advance: 500 },
      { event: "shortcut", accelerator: PANIC },
      { advance: 5000 }
    ]
  },
  {
    name: "panic shortcut taken",
    shortcutTaken: true,
    steps: [invoke("settings:setPanicWipe", true), invoke("settings:getPanicWipe"), invoke("settings:setPanicWipe", false)]
  },
  {
    name: "diagnostics",
    steps: [
      invoke("app:sendDiagnostics", "it broke"),
      invoke("app:sendDiagnostics", 7),
      invoke("app:openLogsFolder"),
      invoke("app:openExternal", "https://pangeavpn.org/help"),
      invoke("app:openExternal", "javascript:alert(1)")
    ]
  },
  {
    name: "diagnostics fail",
    rules: { "diag.collect": [{ error: { name: "Error", message: "disk full" } }], "host.openPath": [{ value: "no such folder" }] },
    steps: [invoke("app:sendDiagnostics"), invoke("app:openLogsFolder")]
  },
  {
    name: "browser sign-in",
    steps: [invoke("auth:browserSignInStart", { done: "Done", invalid: "Invalid" }), { loopback: "ABCD-EFGH" }, { advance: 1000 }, invoke("auth:getState")]
  },
  {
    name: "browser sign-in code and cancel",
    steps: [
      invoke("auth:browserSignInCode", "ABCD-EFGH"),
      invoke("auth:browserSignInStart"),
      invoke("auth:browserSignInCode", "!!"),
      invoke("auth:browserSignInCancel"),
      invoke("auth:browserSignInRetry"),
      invoke("auth:browserSignInStart"),
      { advance: 600000 }
    ]
  },
  {
    name: "split tunnel",
    steps: [
      invoke("settings:getSplitTunnel"),
      invoke("settings:setSplitTunnelEnabled", true),
      invoke("settings:setSplitTunnelApp", "C:\\Apps\\game.exe", true),
      invoke("settings:setSplitTunnelCidrs", "10.0.0.0/8\n192.168.1.0/24"),
      invoke("settings:setSplitTunnelEnabled", "yes"),
      invoke("splitTunnel:listApps", { refresh: true }),
      invoke("splitTunnel:describeApps", ["a", "b"]),
      invoke("splitTunnel:getIcons", ["k1"]),
      invoke("splitTunnel:browseApp")
    ]
  },
  {
    name: "split tunnel browse picks a file",
    rules: { "host.showOpenDialog": [{ value: { canceled: false, filePaths: ["C:\\Apps\\tool.exe"] } }] },
    steps: [invoke("splitTunnel:browseApp")]
  },
  {
    name: "split tunnel writes queue",
    rules: {
      "daemon.setSplitTunnel": [
        { value: { ok: true, config: { ...SPLIT, enabled: true, apps: ["C:\\Apps\\a.exe"] } } },
        { error: { name: "DaemonHttpError", status: 400, body: '{"error":"invalid","invalid":[{"field":"apps","index":0,"code":"notFound"}]}' } },
        { value: null }
      ]
    },
    steps: [
      {
        parallel: [
          invoke("settings:setSplitTunnelApp", "C:\\Apps\\a.exe", true),
          invoke("settings:setSplitTunnelApp", "C:\\Apps\\b.exe", true),
          invoke("settings:setSplitTunnelEnabled", true)
        ]
      },
      invoke("settings:setSplitTunnelCidrs", "10.0.0.0/8")
    ]
  },
  {
    name: "settings writes queue",
    steps: [
      {
        parallel: [
          invoke("settings:setNotifications", false),
          invoke("settings:setLocale", "ja"),
          invoke("pangea:setAllowLan", false),
          invoke("settings:setMultihop", { enabled: true, entryServerId: "s1" })
        ]
      },
      { advance: 100 }
    ]
  },
  {
    name: "servers and devices",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    steps: [
      invoke("pangea:getServers"),
      invoke("pangea:getCachedServers"),
      invoke("pangea:cacheServers", [{ id: "s1", name: "One", region: "nz", country: "NZ", load: 10, secret: "x" }, { id: "s1", name: "Dup", region: "nz", country: "NZ" }, { id: "", name: "x" }]),
      invoke("pangea:getCachedServers"),
      invoke("pangea:listDevices"),
      invoke("pangea:removeDevice", "d1"),
      invoke("pangea:renameDevice", "d1", "Laptop"),
      invoke("pangea:getSubscription"),
      invoke("daemon:getConfig"),
      invoke("daemon:setConfig", [{ id: "p1", name: "mine" }]),
      invoke("daemon:setConfig", "bad"),
      invoke("daemon:getLogs", 5)
    ]
  },
  {
    name: "restart daemon",
    steps: [invoke("daemon:restart"), { advance: 3000 }]
  },
  {
    name: "second instance and before quit",
    steps: [
      { advance: 1000 },
      { event: "window.close" },
      { advance: 1000 },
      { event: "app.secondInstance" },
      { advance: 1000 },
      { event: "screen.changed" },
      { event: "app.beforeQuit" },
      { event: "window.close" }
    ]
  },
  {
    name: "hub hooks persist",
    auth: SIGNED_IN,
    steps: [
      { hook: "onHubIp", value: "203.0.113.5" },
      { hook: "onHubRoutesChanged", value: { "net-1": { method: "directIp", at: 1700000000000 } } },
      { hook: "onFrontedEndpointsResolved", value: ["edge.example"] },
      { hook: "onDeadDropStateChanged", value: { seq: 3, lastAttemptMs: 1700000000500 } },
      {
        hook: "onHubStatusChanged",
        value: { methods: { directIp: true, reality: true, shadowsocks: true, fronted: true, normal: true }, active: "directIp", detail: null }
      },
      { advance: 1000 }
    ]
  },
  {
    name: "hub hooks resolve servers and subscription",
    auth: SIGNED_IN,
    rules: { "api.getSubscription": [{ value: { status: "active", renews: true, expiresAt: "2027-01-01T00:00:00Z" } }] },
    steps: [
      { advance: 1000 },
      { hook: "onServersResolved", value: [{ id: "s3", name: "Three", region: "jp", country: "JP" }] },
      { hook: "onSubscriptionResolved", value: { subscription: { expiresAt: "2027-01-01T00:00:00Z", renews: true, status: "active" }, cachedAt: 1700000000000 } },
      { advance: 1000 }
    ]
  },
  {
    name: "server list rejects a revoked account",
    auth: SIGNED_IN,
    rules: { "api.getServers": [{ error: { name: "AuthError", message: "unauthorized", status: 401 } }] },
    steps: [invoke("pangea:getServers"), invoke("auth:getState"), invoke("auth:getAccountNumber")]
  },
  {
    name: "connect with a revoked account",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    rules: { "api.provision": [{ error: { name: "AuthError", message: "unauthorized", status: 401 } }] },
    steps: [invoke("pangea:provisionAndConnect", ["s1"])]
  },
  {
    name: "connect while offline",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    rules: { "daemon.connect": [{ error: { name: "HostOfflineError" } }] },
    steps: [invoke("pangea:provisionAndConnect", ["s1"]), { advance: 3000 }]
  },
  {
    name: "tray connect with the hub unreachable",
    auth: SIGNED_IN,
    cachedServers: SERVERS,
    files: settingsFile({ lastServerId: "s1", lastProfileId: "auto-s1" }),
    rules: {
      "api.provision": [{ error: { name: "HubUnreachableError", message: "Hub unreachable; retrying in 30s" } }],
      "daemon.getConfig": [{ value: { profiles: [{ id: "auto-s1", name: "s1" }] } }]
    },
    steps: [{ advance: 1000 }, { event: "tray.menu", id: "connect" }, { advance: 5000 }]
  },
  {
    name: "account number kinds",
    auth: { ...SIGNED_IN, licenseKey: `pgt1_${"A".repeat(43)}` },
    steps: [invoke("auth:getAccountNumber"), invoke("auth:getState"), invoke("auth:logout"), invoke("auth:getAccountNumber")]
  },
  {
    name: "browser sign-in at the device limit",
    rules: { "api.registerDevice": [{ error: { name: "AuthError", message: "DEVICE_LIMIT_REACHED", status: 403 } }, { value: { friendlyName: "Old Name" } }] },
    steps: [
      invoke("auth:browserSignInStart"),
      invoke("auth:browserSignInCode", "abcde-fghjo"),
      invoke("pangea:listDevices"),
      invoke("auth:browserSignInRetry"),
      invoke("auth:getState")
    ]
  },
  {
    name: "restart daemon fails",
    rules: { "daemonProcess.restartElevated": [{ error: { name: "Error", message: "the user declined elevation" } }] },
    steps: [invoke("daemon:restart")]
  },
  {
    name: "daemon http errors",
    rules: {
      "daemon.getStatus": [{ error: { name: "DaemonHttpError", status: 503, body: "starting" } }, { value: DISCONNECTED }],
      "daemon.disconnect": [{ error: { name: "DaemonHttpError", status: 500, body: "boom" } }]
    },
    steps: [{ advance: 5000 }, invoke("daemon:getStatus"), invoke("daemon:disconnect"), { advance: 5000 }]
  },
  {
    name: "linux x11",
    platform: "linux",
    env: { DISPLAY: ":0" },
    isPackaged: false,
    steps: [{ advance: 1000 }, { event: "tray.click" }, { advance: 1000 }, { event: "window.close" }, { event: "tray.click" }, { advance: 1000 }]
  }
];
