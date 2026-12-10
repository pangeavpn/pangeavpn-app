// The modules main.ts imported that reach outside the process, replaced
// for the recorder. Each stub-<module>.mjs re-exports its part of this
// file; register.mjs points main.ts's imports at them. The Go replay's
// fakes (../../differential_test.go) answer exactly as these do.
import { world, record, nextReply, makeError, plain, compact, normPath } from "./world.mjs";

/** An async call: recorded now, its result decided now (rules win over
 *  state), settled one macrotask later. */
export function op(fn, args, compute) {
  record({ e: "call", fn, args: plain(args) });
  const rules = world.scenario.rules ?? {};
  let r;
  if (rules[fn]) r = nextReply(fn);
  else {
    try {
      r = { value: compute ? compute() : undefined };
    } catch (err) {
      r = { thrown: err };
    }
  }
  return new Promise((resolve, reject) => {
    setImmediate(() => {
      if (r.thrown) reject(r.thrown);
      else if (r.error) reject(makeError(r.error));
      else resolve(r.value);
    });
  });
}

function sync(fn, args) {
  record({ e: "call", fn, args: plain(args) });
}

const b64 = (buf) => (buf ? Buffer.from(buf).toString("base64") : null);

// ── error classes main.ts tests with instanceof ─────────────

export class DaemonHttpError extends Error {
  constructor(status, text) {
    super(`daemon request failed (${status}): ${text}`);
    this.name = "DaemonHttpError";
    this.status = status;
  }
}
export class TransportExhaustedError extends Error {
  constructor() {
    super("All configured transports failed");
    this.name = "TransportExhaustedError";
  }
}
export class HostOfflineError extends Error {
  constructor() {
    super("No internet connection");
    this.name = "HostOfflineError";
  }
}
export class AuthError extends Error {
  constructor(message, status) {
    super(message);
    this.name = "AuthError";
    this.status = status;
  }
}
export class LoginRejectedError extends Error {
  constructor(message, status) {
    super(message);
    this.name = "LoginRejectedError";
    this.status = status;
  }
}
export class SubscriptionExpiredError extends Error {
  constructor(message) {
    super(message);
    this.name = "SubscriptionExpiredError";
  }
}
export class ConnectCancelledError extends Error {
  constructor() {
    super("Connect cancelled");
    this.name = "ConnectCancelledError";
  }
}
export class HubUnreachableError extends Error {
  constructor(message) {
    super(message);
    this.name = "HubUnreachableError";
  }
}
export class HubRequestUnansweredError extends Error {
  constructor(message) {
    super(message);
    this.name = "HubRequestUnansweredError";
  }
}
export class LoopbackClosedError extends Error {
  constructor(reason) {
    super(reason === "timeout" ? "browser sign-in timed out" : "browser sign-in was cancelled");
    this.name = "LoopbackClosedError";
    this.reason = reason;
  }
}
export class DesktopLinkSealError extends Error {
  constructor(message) {
    super(message);
    this.name = "DesktopLinkSealError";
  }
}
export class DesktopLinkCodeError extends Error {
  constructor(message = "browser sign-in code was not accepted") {
    super(message);
    this.name = "DesktopLinkCodeError";
  }
}
Object.assign(world.errorClasses, {
  DaemonHttpError, AuthError, LoginRejectedError, SubscriptionExpiredError, ConnectCancelledError,
  HubUnreachableError, HubRequestUnansweredError, DesktopLinkSealError, DesktopLinkCodeError,
  TransportExhaustedError, HostOfflineError, Error
});

// ── daemonClient ────────────────────────────────────────────

export class DaemonClient {
  getStatus() { return op("daemon.getStatus", []); }
  connect(profileId, opts) { return op("daemon.connect", [profileId, compact(opts)]); }
  switch(profileId, opts) { return op("daemon.switch", [profileId, compact(opts)]); }
  disconnect(opts) { return op("daemon.disconnect", [compact(opts)]); }
  getLogs(since) { return op("daemon.getLogs", [since ?? null]); }
  getFileLogs() { return op("daemon.getFileLogs", []); }
  getCrashLog() { return op("daemon.getCrashLog", []); }
  getConfig() { return op("daemon.getConfig", []); }
  survey(targets) { return op("daemon.survey", [targets], () => []); }
  setConfig(profiles) { return op("daemon.setConfig", [profiles]); }
  permitHosts(hosts) { return op("daemon.permitHosts", [hosts]); }
  engageKillSwitch(opts) { return op("daemon.engageKillSwitch", [compact(opts)]); }
  clearKillSwitch() { return op("daemon.clearKillSwitch", []); }
  clearTransportMemory() { return op("daemon.clearTransportMemory", []); }
  selfUninstall(pid) { return op("daemon.selfUninstall", [pid]); }
  installUpdate(p, sha) { return op("daemon.installUpdate", [p, sha]); }
  getSplitTunnel() { return op("daemon.getSplitTunnel", []); }
  setSplitTunnel(body, _current) { return op("daemon.setSplitTunnel", [body]); }
  startSsProxy(p) { return op("daemon.startSsProxy", [p]); }
  stopSsProxy() { return op("daemon.stopSsProxy", []); }
  startRealityProxy(p) { return op("daemon.startRealityProxy", [p]); }
  stopRealityProxy() { return op("daemon.stopRealityProxy", []); }
  pqOffer() { return op("daemon.pqOffer", []); }
  pqFinish() { return op("daemon.pqFinish", []); }
  pqEncapsulate() { return op("daemon.pqEncapsulate", []); }
}

// ── daemonProcess ───────────────────────────────────────────

export class DaemonProcessManager {
  ensureRunning(opts) { return op("daemonProcess.ensureRunning", [{ forceRestart: opts?.forceRestart === true }]); }
  restartElevated(onElevationComplete) {
    return op("daemonProcess.restartElevated", [], () => {
      onElevationComplete();
    });
  }
  stop() { sync("daemonProcess.stop", []); }
}
export function daemonTokenUnreadable() {
  return world.scenario.daemonTokenUnreadable === true;
}

// ── platformPaths, resourcePaths ────────────────────────────

const P = () => world.scenario.paths;
export function getAppSupportDir() { return P().appSupport; }
export function getUserStateDir() { return P().userState; }
export function getLegacyStateFilePath() { return null; }
export function readDaemonTokens() { return Promise.resolve([]); }
export function ensureUserStateDir() { return op("fs.ensureUserStateDir", [], () => P().userState); }

const R = () => world.scenario.resources ?? {};
export function getBundledDaemonPath() { return "/res/daemon"; }
export function getWindowsAppIconPath() { return R().windowsAppIcon; }
export function getTrayIconPath() { return R().trayIcon; }
export function getConnectedTrayIconPath() { return R().connectedTrayIcon; }
export function getMacAppIconPath() { return R().macAppIcon; }
export function getDockIconPath(_dir, accent) { return R().dockIcons ? `${R().dockIcons}/${accent}.png` : undefined; }

// ── auth, secureStore ───────────────────────────────────────

const A = () => world.auth;
export function loginWithToken(token, user) {
  return op("auth.loginWithToken", [token], () => {
    A().authenticated = true;
    A().user = user ?? null;
    return { authenticated: true, user: A().user };
  });
}
export function getAuthState() { return op("auth.getAuthState", [], () => ({ authenticated: A().authenticated, user: A().user })); }
export function logout() { return op("auth.logout", [], () => { A().authenticated = false; A().user = null; }); }
export function saveLicenseKey(key) { return op("auth.saveLicenseKey", [key], () => { A().licenseKey = key; }); }
export function loadLicenseKey() { return op("auth.loadLicenseKey", [], () => A().licenseKey); }
export function clearLicenseKey() { return op("auth.clearLicenseKey", [], () => { A().licenseKey = null; }); }
export function saveIdentityKeyPair(keys) { return op("auth.saveIdentityKeyPair", [keys], () => { A().identity = keys; }); }
export function loadIdentityKeyPair() { return op("auth.loadIdentityKeyPair", [], () => A().identity); }
export function clearIdentityKeyPair() { return op("auth.clearIdentityKeyPair", [], () => { A().identity = null; }); }
export function saveNamesWrapKey(key) { return op("auth.saveNamesWrapKey", [b64(key)], () => { A().namesWrapKey = b64(key); }); }
export function loadNamesWrapKey() {
  return op("auth.loadNamesWrapKey", [], () => (A().namesWrapKey ? Buffer.from(A().namesWrapKey, "base64") : null));
}
export function clearNamesWrapKey() { return op("auth.clearNamesWrapKey", [], () => { A().namesWrapKey = null; }); }

// Secrets live in the same fake file system, sealed as "secret:<value>".
export function readSecret(p) {
  return op("secret.read", [normPath(p)], () => {
    const raw = world.vfs.get(normPath(p));
    return typeof raw === "string" && raw.startsWith("secret:") ? raw.slice(7) : null;
  });
}
export function writeSecret(p, value) { return op("secret.write", [normPath(p), value], () => { world.vfs.set(normPath(p), `secret:${value}`); }); }

// ── settingsFile, node:fs/promises ──────────────────────────

export function isMissingFile(error) {
  return error?.code === "ENOENT";
}
function enoent(p) {
  const err = new Error(`ENOENT: no such file or directory, open '${p}'`);
  err.code = "ENOENT";
  return err;
}
export function readSettings(paths) {
  return op("fs.readSettings", [normPath(paths.primary)], () => {
    const raw = world.vfs.get(normPath(paths.primary));
    if (raw === undefined) return {};
    try {
      return JSON.parse(raw);
    } catch {
      return {};
    }
  });
}
export function writeSettings(primary, settings) {
  return op("fs.writeSettings", [normPath(primary), settings], () => {
    world.vfs.set(normPath(primary), JSON.stringify(settings, null, 2));
  });
}
export const fsPromises = {
  readFile(p) {
    return op("fs.readFile", [normPath(p)], () => {
      const raw = world.vfs.get(normPath(p));
      if (raw === undefined) throw enoent(p);
      return raw;
    });
  },
  writeFile(p, data) {
    return op("fs.writeFile", [normPath(p)], () => { world.vfs.set(normPath(p), String(data)); });
  },
  rename(from, to) {
    return op("fs.rename", [normPath(from), normPath(to)], () => {
      const raw = world.vfs.get(normPath(from));
      if (raw === undefined) throw enoent(from);
      world.vfs.delete(normPath(from));
      world.vfs.set(normPath(to), raw);
    });
  },
  rm(p) {
    return op("fs.rm", [normPath(p)], () => { world.vfs.delete(normPath(p)); });
  },
  mkdir(p) {
    return op("fs.mkdir", [normPath(p)]);
  }
};

// ── loginItem, networkWatcher, logFileSink ──────────────────

export function setLoginItemEnabled(enabled) {
  return op("loginItem.setEnabled", [enabled], () => { world.loginItem = enabled; });
}
export function isLoginItemEnabled() { return op("loginItem.isEnabled", [], () => world.loginItem); }
export function isHiddenLaunchArg(arg) { return arg === "--hidden" || arg === "--start-minimized"; }

export function startNetworkWatcher() { sync("network.start", []); }
export function onNetworkChange(fn) { world.networkListeners.push(fn); return () => {}; }

export const LOG_FILE_NAME = "pangeavpn.log";
export function installConsoleFileSink(dir) { sync("log.installSink", [normPath(dir)]); return () => {}; }

// ── appCatalog, autoUpdater ─────────────────────────────────

const GAME = { id: "game", name: "Game", rule: "C:\\Apps\\game.exe", exe: "C:\\Apps\\game.exe", kind: "exe" };
export function createAppCatalog() {
  return {
    list: (refresh) => op("catalog.list", [refresh], () => [GAME]),
    describe: (rules) => op("catalog.describe", [rules], () => rules.map((rule) => ({ ...GAME, id: rule, rule }))),
    icons: (keys) => op("catalog.icons", [keys], () => keys.map((key) => ({ key, icon: "data:image/png;base64,AA==" }))),
    dialogOptions: () => ({ title: "Choose an app", buttonLabel: "Add", properties: ["openFile"] }),
    describePick: (picked) => op("catalog.describePick", [normPath(picked)], () => ({ ok: true, entry: { ...GAME, exe: picked } }))
  };
}

export const LATEST_ROUTE = "/api/desktop/latest";
export function setupAutoUpdater() { sync("updater.setup", []); }

// ── diagnostics ─────────────────────────────────────────────

export function collectDiagnostics(sources) {
  return op("diag.collect", [{
    appVersion: sources.appVersion, platform: sources.platform, arch: sources.arch, osRelease: sources.osRelease,
    logDir: normPath(sources.logDir), appSupportDir: normPath(sources.appSupportDir), crashDumpsDir: normPath(sources.crashDumpsDir),
    logFileName: sources.logFileName, hostSnapshot: typeof sources.hostSnapshot === "function", note: sources.note ?? null
  }], () => ({ generatedAt: 1, sections: [] }));
}
export function spoolDiagnostics(_payload, dir) { return op("diag.spool", [normPath(dir)], () => "/logs/report.json"); }
export function uploadDiagnostics() { return op("diag.upload", [], () => ({ ok: true, reportCode: "R-1" })); }
export function collectWindowsHostSnapshot() { return Promise.resolve(""); }
export function collectDarwinHostSnapshot() { return Promise.resolve(""); }

// ── desktopLink, loopbackCallback ───────────────────────────

export {
  buildDesktopLinkUrl,
  desktopLinkPairingCode,
  normalizeDesktopLinkCode,
  formatDesktopLinkCodeInput
} from "../../../../../apps/desktop/src/main/desktopLink.ts?real";

export const APP_TOKEN = `pgt1_${"A".repeat(43)}`;
export const LINK_PUBLIC = Buffer.alloc(32, 0x22);
export function generateDesktopLinkKeys() {
  sync("link.generateKeys", []);
  return { privateKey: null, publicKey: LINK_PUBLIC, k: LINK_PUBLIC.toString("base64url") };
}
export function newDesktopLinkState() { return "state-1"; }
export function openDesktopLinkSeal(sealed) {
  if (typeof sealed === "string" && sealed.startsWith("seal:")) return sealed.slice(5);
  throw new DesktopLinkSealError("the sign-in could not be opened");
}
export function openDesktopLinkNamesWrap(sealed) {
  if (typeof sealed === "string" && sealed.startsWith("wrap:")) return Buffer.from(sealed.slice(5));
  throw new DesktopLinkSealError("the names wrap key could not be opened");
}

export function startLoopbackCallback(options) {
  return op("loopback.start", [{ state: options.state, timeoutMs: options.timeoutMs, text: options.text ?? null }], () => {
    let settle;
    const code = new Promise((resolve, reject) => {
      settle = { resolve, reject };
    });
    code.catch(() => {});
    const cb = {
      port: 41234,
      code,
      close() {
        record({ e: "call", fn: "loopback.close", args: [] });
        settle.reject(new LoopbackClosedError("closed"));
      }
    };
    world.loopback = { settle };
    return cb;
  });
}

// ── panicWipe ───────────────────────────────────────────────

export const PANIC_WIPE_ACCELERATOR = "CommandOrControl+Alt+Shift+F12";
export const PANIC_DOUBLE_PRESS_WINDOW_MS = 2000;
export function performPanicWipe(ctx, actions) {
  return op("panic.wipe", [{ ...ctx, homeDir: normPath(ctx.homeDir), appDataDir: normPath(ctx.appDataDir),
    userDataDir: normPath(ctx.userDataDir), logsDir: normPath(ctx.logsDir), userStateDir: normPath(ctx.userStateDir) }]);
}

// ── pangeaApiClient ─────────────────────────────────────────

const HOOKS = ["onHubIp", "onHubStatusChanged", "onHubShadowsocksResolved", "onHubRealityResolved", "onHubRoutesChanged",
  "onFrontedEndpointsResolved", "onDeadDropStateChanged", "onServersResolved", "onSubscriptionResolved"];

export class PangeaApiClient {
  constructor() {
    this.state = {
      licenseKey: null, identityPubkey: null, doh: true, deadDrop: true, pq: false, mtu: 1280, customDns: [], hubInTunnel: false,
      hubMethods: { directIp: true, reality: true, shadowsocks: true, fronted: true, normal: true }
    };
    for (const hook of HOOKS) {
      this[hook] = (fn) => {
        world.apiHooks[hook] = fn;
      };
    }
  }
  get identityPubkey() { return this.state.identityPubkey; }
  set identityPubkey(v) { sync("api.setIdentityPubkey", [v]); this.state.identityPubkey = v; }

  getLicenseKey() { return this.state.licenseKey; }
  setLicenseKey(k) { sync("api.setLicenseKey", [k]); this.state.licenseKey = k; }
  setNamesWrapKey(k) { sync("api.setNamesWrapKey", [b64(k)]); }
  clearCache() { sync("api.clearCache", []); }
  retryHubNow() { sync("api.retryHubNow", []); }
  getHubIp() { return world.scenario.hubIp ?? null; }
  getCachedServers() { return world.scenario.cachedServers ?? []; }
  hubPathReady() { return false; }

  isDohEnabled() { return this.state.doh; }
  setDohEnabled(v) { sync("api.setDohEnabled", [v]); this.state.doh = v; }
  getHubMethods() { return this.state.hubMethods; }
  setHubMethods(m) { sync("api.setHubMethods", [m]); this.state.hubMethods = m; }
  getHubStatus() { return { methods: this.state.hubMethods, active: null, detail: null }; }
  getDeadDropEnabled() { return this.state.deadDrop; }
  setDeadDropEnabled(v) { sync("api.setDeadDropEnabled", [v]); this.state.deadDrop = v; }
  isPostQuantumEnabled() { return this.state.pq; }
  setPostQuantumEnabled(v) { sync("api.setPostQuantumEnabled", [v]); this.state.pq = v; }
  getWireguardMtu() { return this.state.mtu; }
  setWireguardMtu(v) {
    sync("api.setWireguardMtu", [v]);
    this.state.mtu = Number.isInteger(v) && v >= 1280 && v <= 1500 ? v : 1280;
    return this.state.mtu;
  }
  getCustomDns() { return this.state.customDns; }
  setCustomDns(v) {
    sync("api.setCustomDns", [v]);
    if (!Array.isArray(v) || !v.every((x) => typeof x === "string")) throw new TypeError("customDns must be a list of addresses");
    this.state.customDns = [...v];
    return this.state.customDns;
  }
  getHubInTunnel() { return this.state.hubInTunnel; }
  setHubInTunnel(v) { sync("api.setHubInTunnel", [v]); this.state.hubInTunnel = v === true; }

  setCachedHubIp(v) { sync("api.setCachedHubIp", [v]); }
  setCachedHubShadowsocks(v) { sync("api.setCachedHubShadowsocks", [v]); }
  setCachedHubReality(v) { sync("api.setCachedHubReality", [v]); }
  setCachedHubRoutes(v) { sync("api.setCachedHubRoutes", [v]); }
  setCachedFrontedEndpoints(v) { sync("api.setCachedFrontedEndpoints", [v]); }
  setDeadDropState(seq, last) { sync("api.setDeadDropState", [seq, last]); }
  setCachedServers(v) { sync("api.setCachedServers", [v]); }
  setCachedSubscription(v) { sync("api.setCachedSubscription", [v]); }

  setPostQuantum() { sync("api.setPostQuantum", []); }
  setDaemonStarted() { sync("api.setDaemonStarted", []); }
  setShadowsocksHubProxy() { sync("api.setShadowsocksHubProxy", []); }
  setRealityHubProxy() { sync("api.setRealityHubProxy", []); }

  getServers() { return op("api.getServers", [], () => world.scenario.cachedServers ?? []); }
  provision(serverId, _signal, entryServerId) {
    const id = entryServerId ? `auto-${serverId}-via-${entryServerId}` : `auto-${serverId}`;
    return op("api.provision", [serverId, entryServerId ?? ""], () => ({ id, name: serverId, server: `${serverId}.example` }));
  }
  tokenLogin(token) { return op("api.tokenLogin", [token], () => ({ vpnAccessToken: token, user: { id: "u1" } })); }
  registerDevice(pub, name) { return op("api.registerDevice", [pub, name ?? null], () => ({ friendlyName: name })); }
  deregisterDevice(pub) { return op("api.deregisterDevice", [pub]); }
  revokeAppToken() { return op("api.revokeAppToken", []); }
  revokeUnusedAppToken(token) { return op("api.revokeUnusedAppToken", [token]); }
  redeemDesktopLink(code) { return op("api.redeemDesktopLink", [code], () => ({ sealed: `seal:${APP_TOKEN}`, namesWrapSealed: "wrap:names" })); }
  getSubscription() { return op("api.getSubscription", [], () => null); }
  anonymousRequest(method, route) { return op("api.anonymousRequest", [method, route], () => ({ status: 200, body: {} })); }
  listDevices() { return op("api.listDevices", [], () => []); }
  removeDevice(id) { return op("api.removeDevice", [id]); }
  renameDevice(id, name) { return op("api.renameDevice", [id, name ?? null]); }
  testHubMethod(method) { return op("api.testHubMethod", [method], () => ({ method, ok: true, ms: 0 })); }
}
