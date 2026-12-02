import {
  Menu,
  Notification,
  Tray,
  app,
  BrowserWindow,
  dialog,
  globalShortcut,
  ipcMain,
  nativeImage,
  session,
  shell,
  type IpcMainInvokeEvent,
  type NativeImage
} from "electron";
import { spawn } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import type { ConfigResponse, OkResponse, Profile, StatusResponse } from "@pangeavpn/shared-types";
import { DaemonClient, DaemonHttpError, HostOfflineError, TransportExhaustedError } from "./daemonClient";
import { createAppCatalog } from "./appCatalog";
import { createSplitTunnelWriter, protectRulesFor } from "../shared/splitTunnel";
import { DaemonProcessManager, daemonTokenUnreadable } from "./daemonProcess";
import { getAppSupportDir, getLegacyStateFilePath, getUserStateDir, readDaemonTokens } from "./platformPaths";
import {
  getConnectedTrayIconPath,
  getDockIconPath,
  getMacAppIconPath,
  getTrayIconPath,
  getWindowsAppIconPath
} from "./resourcePaths";
import {
  IPC_CHANNELS,
  type AccountNumberResult,
  type AuthState,
  type BrowserSignInStartResult,
  type SignInMethod,
  type ConnectResult,
  type DiagnosticsSendResult,
  type PublicServerInfo,
  type ServerInfo
} from "../shared/ipc";
import { toPublicServerInfo } from "../shared/publicServerInfo";
import * as auth from "./auth";
import { readSecret, writeSecret } from "./secureStore";
import {
  PangeaApiClient,
  AuthError,
  ConnectCancelledError,
  HubRequestUnansweredError,
  SubscriptionExpiredError
} from "./pangeaApiClient";
import type { HubRealityCreds } from "../shared/hubRealityCreds";
import type { HubRoutes } from "./hubRouteMemory";
import type { HubShadowsocksCreds } from "../shared/hubShadowsocksCreds";
import type { CachedSubscription } from "../shared/cachedSubscription";
import { beginAttempt, cancelAttempt, commitAttempt, endAttempt, isCancelled } from "./connectAttempt";
import { LATEST_ROUTE, setupAutoUpdater } from "./autoUpdater";
import { latestReleaseRoute } from "./updatePolicy";
import { isSafeExternalUrl } from "./externalUrl";
import { setLoginItemEnabled, isLoginItemEnabled, isHiddenLaunchArg } from "./loginItem";
import { startNetworkWatcher, onNetworkChange } from "./networkWatcher";
import { statusNotificationKind, type StatusSnapshot } from "./statusNotifications";
import { mt, mtState, setMainLocale, resolveMainLocale } from "./i18n";
import { sanitizeLog } from "./logSanitize";
import { isMissingFile, readSettings, writeSettings } from "./settingsFile";
import { LOG_FILE_NAME, installConsoleFileSink } from "./logFileSink";
import { collectDiagnostics } from "./diagnosticsReport";
import { collectWindowsHostSnapshot, collectDarwinHostSnapshot } from "./hostSnapshot";
import { SNI_PROBE_CANDIDATES } from "../shared/sniCandidates";
import { formatSurvey, planSurvey } from "../shared/surveyTargets";
import { splitNode } from "../shared/tectonicProfile";
import type { SniProbeTarget } from "./sniProbe";
import { uploadDiagnostics } from "./diagnosticsUpload";
import { spoolDiagnostics } from "./diagnosticsSpool.ts";
import { classifyLoginError } from "./loginError";
import {
  buildDesktopLinkUrl,
  desktopLinkPairingCode,
  generateDesktopLinkKeys,
  newDesktopLinkState,
  normalizeDesktopLinkCode,
  openDesktopLinkNamesWrap,
  openDesktopLinkSeal,
  DesktopLinkSealError,
  type DesktopLinkKeys
} from "./desktopLink";
import { isAppToken } from "./deviceName";
import { startLoopbackCallback, type LoopbackCallback, type LoopbackPageText } from "./loopbackCallback";
import { shouldShowTrayHint, trayHintBodyKey } from "./trayHint";
import { anchorPosition, canAnchorWindow, samePoint, type AnchorRect } from "./windowAnchor";
import {
  applyHubMethod,
  isHubMethod,
  normalizeHubMethods,
  persistableHubMethods
} from "../shared/hubMethods";
import {
  normalizeEntryServer,
  normalizeMultihopPrefs,
  resolveEntry,
  type MultihopPrefs
} from "../shared/multihop";
import {
  buildServerRetryOrder as buildMainServerRetryOrder,
  runServerFallback
} from "./serverFallback";
import { planAfterServerExhausted, shouldRotateServers } from "./serverRotation";
import { shouldRecoverFromNetworkChange } from "./networkRecovery";
import {
  commitProfileSet,
  dropExpired,
  fingerprintedServer,
  forgetProfile,
  isLatestProvision,
  isReusable,
  parseProfileRecords,
  profileFingerprint,
  recordProvision,
  retainOnly,
  profileIdFor,
  serverIdForProfile,
  type ProfileRecords
} from "./profileCache";
import {
  PANIC_DOUBLE_PRESS_WINDOW_MS,
  PANIC_WIPE_ACCELERATOR,
  performPanicWipe,
  type PanicPhase,
  type PanicWipeContext
} from "./panicWipe";

let mainWindow: BrowserWindow | null = null;
let tray: Tray | null = null;
let isQuitting = false;
let trayStatusState: StatusResponse["state"] = "DISCONNECTED";
let trayStatusDetail = "idle";
let trayStatusReconnecting = false;
let trayStatusOffline = false;
let trayStatusKillSwitch = false;
let trayActionInProgress = false;
let trayStatusRefreshPromise: Promise<void> | null = null;
let trayStatusTimer: NodeJS.Timeout | null = null;
let lastConnectedProfileId: string | null = null;
let trayDefaultImage: NativeImage | null = null;
let trayConnectedImage: NativeImage | null = null;
let lastDaemonRestartAttemptAtMs = 0;
let daemonRecoveryInProgress = false;
// A native dialog takes focus from the popover; hiding it then would strand the dialog.
let nativeDialogOpen = false;
let trayHintShown = false;
const setWidth = 640;
const setHeight = 440;
const daemonRestartBackoffMs = 5000;

const daemonClient = new DaemonClient("http://127.0.0.1:8787", readDaemonTokens);
const daemonProcess = new DaemonProcessManager(daemonClient);
const pangeaApiClient = new PangeaApiClient();

let managedProfileId: string | null = null;
let lastServerId: string | null = null;
let lastEntryServerId: string | null = null;
let multihopPrefs: MultihopPrefs = { enabled: false, entryServerId: null };
// Hub-registered WireGuard peers still worth reusing, keyed by profile id.
let provisionedProfiles: ProfileRecords = {};
let connectionAttemptRunning = false;
let allowLanEnabled = true;
// Auto mode dials transports in parallel unless this is switched off.
let transportRaceEnabled = true;
// Tectonic copies light traffic onto a second lane each way; off by default for cover.
let gamingModeEnabled = false;
let launchAtStartupEnabled = false;
// Lockdown (kill switch while disconnected) and auto-connect (reconnect on
// launch/drop) shipped as one "alwaysConnected" toggle, migrated on load below.
let lockdownEnabled = false;
let autoConnectEnabled = false;
// OS notifications on connection status changes; on by default, off in Settings.
let notificationsEnabled = true;
// macOS only: off hides the Dock icon, leaving PangeaVPN in the menu bar alone.
let showInDockEnabled = true;
// macOS only: the Dock icon takes the accent colour, as the iOS Home Screen
// icon does. The accent itself lives in the renderer, which reports it here so
// the right icon is up before the window loads on the next launch.
let iconMatchesAccentEnabled = true;
// Mirrors ACCENT_NAMES in renderer/accentThemes.ts; each has a build/dock icon.
const DOCK_ICON_ACCENTS = ["terra", "purple", "ocean", "emerald", "rose"] as const;
type DockIconAccent = (typeof DOCK_ICON_ACCENTS)[number];
let iconAccent: DockIconAccent = "terra";
function isDockIconAccent(value: unknown): value is DockIconAccent {
  return typeof value === "string" && (DOCK_ICON_ACCENTS as readonly string[]).includes(value);
}
// Switching the Dock icon deactivates the app for a moment, which the popover
// would otherwise take for the user clicking away.
let dockSwitching = false;
// Panic wipe: the global removal shortcut is inert until the user opts in. Off by default.
let panicWipeEnabled = false;
// "auto" (reality, then cloak, shadowsocks, hysteria2, tuic, naive, anytls, wss, cdnws, cdn, snowflake, tectonic),
// or one of those transports only, or "wireguard".
let preferredTransport: "auto" | "tectonic" | "cloak" | "naive" | "reality" | "hysteria2" | "shadowsocks" | "anytls" | "tuic" | "wss" | "cdn" | "cdnws" | "snowflake" | "wireguard" = "auto";
// Stored language preference: a locale code, or "system" to follow the OS.
let localePref = "system";
const hiddenLaunch = process.argv.some(isHiddenLaunchArg);

// Auto-connect needs the tray app on boot to reconnect; Lockdown needs it so the
// user has a way to connect (or lift the lock) on a machine that boots blocked.
async function applyLoginItem(): Promise<void> {
  await setLoginItemEnabled(launchAtStartupEnabled || lockdownEnabled || autoConnectEnabled);
}

function getTrayBounds(): AnchorRect | null {
  if (!tray) {
    return null;
  }
  try {
    return tray.getBounds();
  } catch {
    return null;
  }
}

function getTaskbarPosition(): { x: number; y: number } {
  const { screen } = require("electron") as typeof import("electron");
  let cursor: { x: number; y: number } | null = null;
  try {
    cursor = screen.getCursorScreenPoint();
  } catch {
    cursor = null;
  }
  return anchorPosition({
    displays: screen.getAllDisplays(),
    primary: screen.getPrimaryDisplay(),
    cursor,
    trayBounds: getTrayBounds(),
    size: { width: setWidth, height: setHeight },
    platform: process.platform
  });
}

// Wayland refuses to let a client place its own window, so there the popover
// becomes an ordinary window that closes to the tray instead of a tray anchor.
const anchoredWindow = canAnchorWindow(process.env, process.platform, process.argv);

// Linux WMs place a frameless window where they like as they map it, and some
// keep nudging it after, so the anchor has to be re-asserted rather than set once.
const anchorReassertDelaysMs = [0, 60, 180, 400];
const anchorFixupBudget = 8;
let anchorTimers: NodeJS.Timeout[] = [];
let anchorFixupsLeft = 0;

function clearAnchorTimers(): void {
  for (const timer of anchorTimers) {
    clearTimeout(timer);
  }
  anchorTimers = [];
}

function applyAnchor(): void {
  if (!mainWindow || mainWindow.isDestroyed()) {
    return;
  }
  const pos = getTaskbarPosition();
  mainWindow.setPosition(pos.x, pos.y);
}

function keepAnchored(): void {
  if (process.platform !== "linux" || !anchoredWindow) {
    return;
  }
  clearAnchorTimers();
  anchorFixupsLeft = anchorFixupBudget;
  for (const delay of anchorReassertDelaysMs) {
    anchorTimers.push(
      setTimeout(() => {
        if (mainWindow?.isVisible() && !hiding) {
          applyAnchor();
        }
      }, delay)
    );
  }
}

function watchDisplayChanges(): void {
  if (!anchoredWindow) {
    return;
  }
  const { screen } = require("electron") as typeof import("electron");
  const reanchor = (): void => {
    if (mainWindow?.isVisible() && !hiding) {
      applyAnchor();
      keepAnchored();
    }
  };
  screen.on("display-added", reanchor);
  screen.on("display-removed", reanchor);
  screen.on("display-metrics-changed", reanchor);
}

const macPopover = anchoredWindow && process.platform === "darwin";

function createWindow(): void {
  // Without an anchor the window is on its own in the window list, so it needs a
  // frame to move and close by, a taskbar entry, and an icon to be known by.
  const windowIconPath = anchoredWindow ? getWindowsAppIconPath(__dirname) : getTrayIconPath(__dirname);
  const pos = anchoredWindow ? getTaskbarPosition() : null;
  mainWindow = new BrowserWindow({
    width: setWidth,
    height: setHeight,
    ...(pos ? { x: pos.x, y: pos.y } : { center: true }),
    frame: !anchoredWindow,
    // Without this the titlebar eats into the 640x440 the layout is built for.
    useContentSize: !anchoredWindow,
    resizable: false,
    skipTaskbar: anchoredWindow,
    alwaysOnTop: anchoredWindow,
    // An NSPanel can join another app's fullscreen Space; a plain window can't,
    // so opening the popover from there used to throw the user back to the desktop.
    ...(macPopover ? { type: "panel" } : {}),
    show: false,
    ...(windowIconPath ? { icon: windowIconPath } : {}),
    webPreferences: {
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
      devTools: !app.isPackaged,
      preload: path.join(__dirname, "preload.js")
    }
  });

  if (macPopover) {
    // Show on whichever Space is current, fullscreen ones included. Skipping the
    // process-type transform keeps the Dock icon from blinking out.
    mainWindow.setVisibleOnAllWorkspaces(true, { visibleOnFullScreen: true, skipTransformProcessType: true });
  }

  mainWindow.loadFile(path.join(__dirname, "../renderer/index.html")).catch((err) => {
    console.error("failed to load renderer:", err);
  });

  mainWindow.webContents.on("render-process-gone", (_event, details) => {
    console.error("renderer process gone:", details.reason);
  });

  // The renderer has its own console; without this it never reaches the log
  // file, so a diagnostic report would carry no UI-side history at all.
  mainWindow.webContents.on("console-message", (details) => {
    const line = `[renderer] ${details.message}`;
    if (details.level === "error") console.error(line);
    else if (details.level === "warning") console.warn(line);
    else console.log(line);
  });

  mainWindow.on("close", (event) => {
    if (isQuitting || !tray) {
      return;
    }
    event.preventDefault();
    hideMainWindow();
  });

  mainWindow.on("blur", () => {
    if (isQuitting || daemonRecoveryInProgress || nativeDialogOpen || dockSwitching || !anchoredWindow) return;
    // Wait for any show animation to finish, then hide.
    const checkAndHide = () => {
      if (!isQuitting && !nativeDialogOpen && !dockSwitching && mainWindow?.isVisible() && !hiding) {
        hideMainWindow();
      }
    };
    if (showing) {
      // Poll until show animation is done.
      const poll = setInterval(() => {
        if (!showing) {
          clearInterval(poll);
          checkAndHide();
        }
      }, 30);
      // Safety: if the show animation never finishes, hide anyway.
      setTimeout(() => {
        clearInterval(poll);
        checkAndHide();
      }, 500);
    } else {
      setTimeout(checkAndHide, 30);
    }
  });

  mainWindow.webContents.on("before-input-event", (_event, input) => {
    if (process.platform === "darwin" || input.type !== "keyDown") return;
    if (!input.control || input.shift || input.alt || input.meta) return;
    const key = input.key.toLowerCase();
    if (key === "q") {
      isQuitting = true;
      app.quit();
    } else if (key === "h") {
      hideMainWindow();
    }
  });

  mainWindow.webContents.on("preload-error", (_event, preloadPath, error) => {
    console.error(`preload failed (${preloadPath}):`, error);
  });

  // A WM that drops the window elsewhere gets one correction per move, capped so
  // a tiling WM can't turn this into a fight.
  mainWindow.on("move", () => {
    if (process.platform !== "linux" || !anchoredWindow || hiding || anchorFixupsLeft <= 0) {
      return;
    }
    if (!mainWindow?.isVisible()) {
      return;
    }
    const [x, y] = mainWindow.getPosition();
    if (samePoint({ x, y }, getTaskbarPosition())) {
      return;
    }
    anchorFixupsLeft--;
    applyAnchor();
  });

  mainWindow.on("show", () => {
    updateTrayMenu();
  });

  mainWindow.on("hide", () => {
    updateTrayMenu();
  });

  mainWindow.on("closed", () => {
    mainWindow = null;
    updateTrayMenu();
  });
}

let showing = false;
let hiding = false;

function showMainWindow(): void {
  if (!mainWindow) {
    createWindow();
    // createWindow leaves the window hidden (show:false); finish the job.
    showMainWindow();
    return;
  }
  if (showing) return;
  hiding = false;
  showing = true;

  const pos = anchoredWindow ? getTaskbarPosition() : null;
  const useSlide = anchoredWindow && process.platform !== "linux";
  const slideOffset = process.platform === "darwin" ? -20 : 20;
  const startY = pos && useSlide ? pos.y + slideOffset : pos?.y ?? 0;

  mainWindow.setOpacity(0);
  if (pos) {
    mainWindow.setBounds({ x: pos.x, y: startY, width: setWidth, height: setHeight });
  }

  if (mainWindow.isMinimized()) {
    mainWindow.restore();
  }
  if (!mainWindow.isVisible()) {
    mainWindow.show();
  }
  mainWindow.focus();
  keepAnchored();

  const duration = 180;
  const steps = 12;
  const interval = duration / steps;
  let step = 0;

  const timer = setInterval(() => {
    step++;
    const t = step / steps;
    const ease = 1 - Math.pow(1 - t, 3);
    mainWindow?.setOpacity(ease);
    if (useSlide && pos) {
      mainWindow?.setBounds({ x: pos.x, y: Math.round(startY + (pos.y - startY) * ease), width: setWidth, height: setHeight });
    }

    if (step >= steps) {
      clearInterval(timer);
      mainWindow?.setOpacity(1);
      if (pos) {
        mainWindow?.setBounds({ x: pos.x, y: pos.y, width: setWidth, height: setHeight });
      }
      showing = false;
    }
  }, interval);

  updateTrayMenu();
}

function hideMainWindow(fromTrayClick = false): void {
  if (!mainWindow || !mainWindow.isVisible() || hiding) {
    return;
  }
  hiding = true;
  showing = false;

  const [startX, startY] = mainWindow.getPosition();
  const useSlide = anchoredWindow && process.platform !== "linux";
  const slideOffset = process.platform === "darwin" ? -20 : 20;
  const endY = startY + slideOffset;
  const duration = 150;
  const steps = 10;
  const interval = duration / steps;
  let step = 0;

  const timer = setInterval(() => {
    step++;
    const t = step / steps;
    const ease = t * t;
    mainWindow?.setOpacity(1 - ease);
    if (useSlide) {
      mainWindow?.setBounds({ x: startX, y: Math.round(startY + (endY - startY) * ease), width: setWidth, height: setHeight });
    }

    if (step >= steps) {
      clearInterval(timer);
      mainWindow?.hide();
      mainWindow?.setOpacity(1);
      clearAnchorTimers();
      hiding = false;
      updateTrayMenu();
      void maybeShowTrayHint(fromTrayClick);
    }
  }, interval);
}

// The window has no taskbar entry, so a first-time user reads this first
// vanish as a quit. Tell them where it went, once per install.
async function maybeShowTrayHint(fromTrayClick: boolean): Promise<void> {
  const conditions = {
    alreadyShown: trayHintShown,
    fromTrayClick,
    supported: Notification.isSupported()
  };
  if (!shouldShowTrayHint(conditions)) {
    return;
  }
  // Set before the async write so a second hide mid-write can't double-fire.
  trayHintShown = true;

  const iconPath = process.platform === "darwin" ? undefined : getTrayIconPath(__dirname);
  const notification = new Notification({
    title: mt("notify.trayTitle"),
    body: mt(trayHintBodyKey(process.platform)),
    ...(iconPath ? { icon: iconPath } : {})
  });
  notification.on("click", () => showMainWindow());
  notification.show();

  await updateSettings((settings) => {
    settings.trayHintShown = true;
  }, "tray hint flag");
}

function toggleMainWindowVisibility(): void {
  if (nativeDialogOpen) {
    mainWindow?.focus();
    return;
  }
  if (!mainWindow || !mainWindow.isVisible()) {
    showMainWindow();
    return;
  }
  if (!anchoredWindow && !mainWindow.isFocused()) {
    mainWindow.show();
    mainWindow.focus();
    return;
  }
  hideMainWindow(true);
}

function createTray(): void {
  if (tray || (process.platform !== "win32" && process.platform !== "darwin" && process.platform !== "linux")) {
    return;
  }

  const trayIconPath = getTrayIconPath(__dirname);
  if (!trayIconPath) {
    console.warn("tray icon not found; skipping tray setup");
    return;
  }

  trayDefaultImage = loadTrayImage(trayIconPath);
  if (!trayDefaultImage) {
    console.warn(`failed loading tray icon: ${trayIconPath}`);
    return;
  }
  const connectedIconPath = getConnectedTrayIconPath(__dirname);
  trayConnectedImage = connectedIconPath ? loadTrayImage(connectedIconPath) : null;
  if (connectedIconPath && !trayConnectedImage) {
    console.warn(`failed loading connected tray icon: ${connectedIconPath}`);
  }

  tray = new Tray(trayDefaultImage);
  tray.setToolTip("PangeaVPN");

  // On macOS: left-click opens the window directly (no context menu).
  // On Windows/Linux: left-click also toggles the window.
  tray.on("click", () => {
    toggleMainWindowVisibility();
  });

  startTrayStatusPolling();
  updateTrayMenu();
}

function loadTrayImage(iconPath: string): NativeImage | null {
  let icon = nativeImage.createFromPath(iconPath);
  if (icon.isEmpty()) {
    return null;
  }
  if (process.platform === "darwin") {
    const looksLikeTemplate = iconPath.toLowerCase().includes("template");
    // Templates are drawn at 18pt with an @2x sibling; resizing would drop the
    // Retina representation and blur the logo.
    if (!looksLikeTemplate) icon = icon.resize({ height: 18 });
    icon.setTemplateImage(looksLikeTemplate);
  } else if (process.platform === "linux") {
    icon = icon.resize({ height: 22 });
  }
  return icon;
}

function updateTrayImage(): void {
  if (!tray || !trayDefaultImage) {
    return;
  }

  if (trayStatusState === "CONNECTED" && trayConnectedImage) {
    tray.setImage(trayConnectedImage);
    return;
  }
  tray.setImage(trayDefaultImage);
}

function updateTrayMenu(): void {
  if (!tray) {
    return;
  }

  updateTrayImage();

  const stateLabel = mtState(trayStatusState);
  tray.setToolTip(`PangeaVPN (${stateLabel})`);

  // On macOS, don't set a context menu — clicking the icon opens the window directly.
  // Setting a context menu on macOS would intercept left-clicks and show the menu instead.
  if (process.platform === "darwin") {
    return;
  }

  // While the kill switch holds traffic, the raw daemon detail can't tell the
  // user why their internet is down or that Disconnect is the way out.
  const killSwitchHolding = trayStatusState === "ERROR" && trayStatusKillSwitch;
  const detailLabel = killSwitchHolding ? mt("tray.blocked") : trayStatusDetail.trim() || "-";
  const canConnect = !trayActionInProgress && (trayStatusState === "DISCONNECTED" || trayStatusState === "ERROR");
  const canDisconnect =
    !trayActionInProgress && (trayStatusState === "CONNECTED" || trayStatusState === "CONNECTING" || killSwitchHolding);
  const windowVisible = Boolean(mainWindow && mainWindow.isVisible());
  tray.setContextMenu(
    Menu.buildFromTemplate([
      {
        label: mt("tray.status", { state: stateLabel }),
        enabled: false
      },
      {
        label: mt("tray.detail", { detail: detailLabel }),
        enabled: false
      },
      { type: "separator" },
      {
        label: mt("tray.connect"),
        enabled: canConnect,
        click: () => {
          void connectFromTray();
        }
      },
      {
        label: mt("tray.disconnect"),
        enabled: canDisconnect,
        click: () => {
          void disconnectFromTray();
        }
      },
      {
        type: "separator"
      },
      {
        label: windowVisible ? mt("tray.hide") : mt("tray.show"),
        click: () => {
          if (windowVisible) {
            if (nativeDialogOpen) {
              mainWindow?.focus();
              return;
            }
            hideMainWindow();
            return;
          }
          showMainWindow();
        }
      },
      { type: "separator" },
      {
        label: mt("tray.quit"),
        click: () => {
          isQuitting = true;
          app.quit();
        }
      }
    ])
  );
}

function startTrayStatusPolling(): void {
  if (trayStatusTimer) {
    return;
  }
  void refreshTrayStatus();
  trayStatusTimer = setInterval(() => {
    void refreshTrayStatus();
  }, 4000);
}

function stopTrayStatusPolling(): void {
  if (!trayStatusTimer) {
    return;
  }
  clearInterval(trayStatusTimer);
  trayStatusTimer = null;
}

let lastNotifiedStatus: StatusSnapshot | null = null;

// One notification per transition, decided by the pure table in
// statusNotifications.ts; silent so a status flap never dings the user.
function maybeNotifyStatusChange(): void {
  const next: StatusSnapshot = {
    state: trayStatusState,
    reconnecting: trayStatusReconnecting,
    killSwitchActive: trayStatusKillSwitch
  };
  const prev = lastNotifiedStatus;
  lastNotifiedStatus = next;
  if (!notificationsEnabled || !Notification.isSupported()) return;
  // The status is already on screen when the window is open, so don't also toast
  // it. lastNotifiedStatus is updated above, so nothing fires late on re-hide.
  if (mainWindow && mainWindow.isVisible() && !mainWindow.isMinimized()) return;
  const kind = statusNotificationKind(prev, next);
  if (!kind) return;
  const iconPath = process.platform === "darwin" ? undefined : getTrayIconPath(__dirname);
  const notification = new Notification({
    title: mt(`notify.${kind}Title`),
    body: mt(`notify.${kind}Body`),
    // Blocked internet is the one status worth a ding: silence here is how a
    // user ends up debugging their router instead of pressing Disconnect.
    silent: kind !== "blocking",
    ...(iconPath ? { icon: iconPath } : {})
  });
  notification.on("click", () => showMainWindow());
  notification.show();
}

async function refreshTrayStatus(): Promise<void> {
  // Dedupe concurrent callers onto the same in-flight refresh instead of one
  // returning immediately with a stale value while another is still fetching.
  if (trayStatusRefreshPromise) {
    return trayStatusRefreshPromise;
  }

  const run = (async () => {
    try {
      const status = await withDaemonRestartOnUnavailable(() => daemonClient.getStatus(), "tray status", { allowRestart: false });
      trayStatusState = status.state;
      trayStatusDetail = status.detail;
      trayStatusReconnecting = status.reconnecting;
      trayStatusOffline = status.offline;
      trayStatusKillSwitch = status.killSwitchActive;
      if (status.transportsExhausted) {
        void rotateAwayFromBlockedServer();
      }
    } catch {
      trayStatusState = "ERROR";
      trayStatusDetail = "daemon unavailable";
      trayStatusReconnecting = false;
    } finally {
      maybeNotifyStatusChange();
      updateTrayMenu();
    }
  })();
  trayStatusRefreshPromise = run.finally(() => {
    trayStatusRefreshPromise = null;
  });
  return trayStatusRefreshPromise;
}

let serverRotationInFlight = false;
let lastServerRotationAtMs = 0;

/** Reconnects elsewhere once no transport gets through this server: the daemon
 *  walks transports, only the app can walk servers. */
async function rotateAwayFromBlockedServer(): Promise<void> {
  const blockedServerId = lastServerId;
  if (
    !shouldRotateServers({
      transportsExhausted: true,
      connectionAttemptRunning,
      rotationInFlight: serverRotationInFlight,
      lastRotationAtMs: lastServerRotationAtMs,
      nowMs: Date.now()
    })
  ) {
    return;
  }

  serverRotationInFlight = true;
  lastServerRotationAtMs = Date.now();
  try {
    // The peer this server exhausted on may be one the hub dropped; forget it
    // so the plan re-provisions a fresh peer here before rotating away.
    if (blockedServerId) forgetProvisionedProfile(profileIdFor(blockedServerId, lastEntryServerId));
    const plan = await resolveTrayServerPlan(blockedServerId);
    if (!plan) {
      console.warn("rotation: no server to try");
      return;
    }
    console.warn(`rotation: ${blockedServerId ?? "current server"} carries no transport; re-provisioning it, then other servers`);
    const hop = entryForMain(plan[0]);
    if (!hop.ok) {
      console.warn("rotation: multihop is on but no entry server is available");
      return;
    }
    const result = await provisionAndConnect(plan, hop.entry);
    if (!result.ok) {
      console.warn("rotation: reconnecting on another server failed", result.error);
    }
  } catch (error) {
    console.warn("rotation: reconnecting on another server failed", sanitizeLog(error));
  } finally {
    serverRotationInFlight = false;
  }
}

let networkRecoverInProgress = false;
let lastNetworkRecoverAtMs = 0;
// Set by an explicit Disconnect, cleared by any deliberate connect: the
// renderer honors this intent, so main's own recovery must too.
let userDisconnected = false;

async function recoverFromNetworkChange(): Promise<void> {
  const profileId = lastConnectedProfileId;
  if (
    profileId === null ||
    !shouldRecoverFromNetworkChange({
      autoConnectEnabled,
      userDisconnected,
      lastConnectedProfileId: profileId,
      connectionAttemptRunning,
      recoverInProgress: networkRecoverInProgress,
      lastRecoverAtMs: lastNetworkRecoverAtMs,
      nowMs: Date.now()
    })
  ) {
    return;
  }

  networkRecoverInProgress = true;
  connectionAttemptRunning = true;
  // Tracked as a cancellable attempt so a user Disconnect (which calls
  // cancelAttempt) can interrupt this cascade instead of racing past it.
  const attempt = beginAttempt();
  try {
    // Refresh status first so we don't fire over an already-healthy tunnel.
    await refreshTrayStatus();
    if (trayStatusState === "CONNECTED" || trayStatusState === "CONNECTING" || trayStatusState === "DISCONNECTING") {
      return;
    }
    // The daemon is still rebuilding a session it owns; a connect on top of it
    // would only cancel that cascade mid-transport.
    if (trayStatusReconnecting) return;
    // No physical link: the daemon is holding, so don't churn connect attempts
    // into a dead network — the daemon resumes on its own when a link returns.
    if (trayStatusOffline) return;
    if (isCancelled(attempt)) return;
    // Stamped only when a reconnect actually runs, so burning the cooldown on
    // a no-op (daemon still CONNECTED) can't skip the AP-up event that follows.
    lastNetworkRecoverAtMs = Date.now();
    console.log("network change detected — attempting reconnect");
    // No disconnect first: that would lower the kill switch for the whole
    // reconnect. The daemon's connect re-arms over whatever it left behind.
    const result = await connectWithRecovery(profileId);
    if (!result.ok) {
      console.warn("network recover: reconnect failed", sanitizeLog((result as { error?: string }).error));
    }
  } catch (err) {
    console.warn("network recover: unexpected error", sanitizeLog(err));
  } finally {
    endAttempt(attempt);
    networkRecoverInProgress = false;
    connectionAttemptRunning = false;
    await refreshTrayStatus();
  }
}

// Connects the profile the daemon already holds, with no hub contact — the way
// to reach a node while the hub (and its /api/register) is unreachable.
async function connectExistingProfile(attempt: ReturnType<typeof beginAttempt>): Promise<boolean> {
  const profileId = lastConnectedProfileId ?? managedProfileId;
  if (!profileId) return false;

  const config = await withDaemonRestartOnUnavailable(
    () => daemonClient.getConfig(),
    "tray config",
    { allowRestart: false }
  );
  if (!config.profiles.some((profile) => profile.id === profileId)) return false;

  if (isCancelled(attempt)) return false;
  const result = await connectWithRecovery(profileId);
  // Stop can land while the daemon is mid-connect, and this path has no hub
  // call left to abort — so the tunnel has to be taken back down here.
  if (isCancelled(attempt)) {
    if (result.ok) {
      await daemonClient
        .disconnect({ keepKillSwitch: lockdownEnabled, reason: "cancel-reuse" })
        .catch((err) => console.warn("cancel: fallback teardown failed", sanitizeLog(err)));
    }
    return false;
  }
  if (!result.ok) return false;
  lastConnectedProfileId = profileId;
  void persistLastConnection();
  return true;
}

async function reconnectExistingProfile(): Promise<boolean> {
  if (connectionAttemptRunning) return false;

  connectionAttemptRunning = true;
  // Tracked as a cancellable attempt, or Stop has nothing to interrupt here.
  const attempt = beginAttempt();
  try {
    const reconnected = await connectExistingProfile(attempt);
    if (!reconnected && isCancelled(attempt)) throw new ConnectCancelledError();
    return reconnected;
  } catch (err) {
    // Stop interrupts the daemon mid-connect, which answers 500 "context canceled".
    throw isCancelled(attempt) ? new ConnectCancelledError() : err;
  } finally {
    endAttempt(attempt);
    connectionAttemptRunning = false;
  }
}

// Only a hub that was never reached is worth retrying on the existing profile: one that
// answered, or may have got the register, has replaced that peer; a daemon error is not the hub's.
function isHubReachabilityFailure(err: unknown): boolean {
  return !(
    err instanceof AuthError ||
    err instanceof SubscriptionExpiredError ||
    err instanceof ConnectCancelledError ||
    err instanceof HubRequestUnansweredError ||
    err instanceof DaemonHttpError
  );
}

async function connectFromTray(): Promise<void> {
  if (trayActionInProgress) {
    return;
  }

  userDisconnected = false;
  trayActionInProgress = true;
  updateTrayMenu();
  // Tracks whether we set ERROR ourselves, so the finally below doesn't let
  // a daemon refresh silently overwrite it with a normal idle state.
  let explicitFailure = false;
  try {
    if (connectionAttemptRunning) {
      // A cascade already owns the connect; don't fall through into a
      // doomed provision attempt and report a failure that never happened.
      return;
    }
    let exhaustedServerId: string | null = null;
    try {
      if (await reconnectExistingProfile()) return;
    } catch (error) {
      // Parked until the network returns, or stopped by the user; the status refresh shows either.
      if (error instanceof HostOfflineError || error instanceof ConnectCancelledError) return;
      if (!(error instanceof TransportExhaustedError)) throw error;
      exhaustedServerId = lastServerId;
    }

    // Force a fresh peer on the server that exhausted, in case the hub dropped
    // the cached one; the plan retries it first before other servers.
    if (exhaustedServerId) forgetProvisionedProfile(profileIdFor(exhaustedServerId, lastEntryServerId));
    const serverPlan = await resolveTrayServerPlan(exhaustedServerId);
    if (!serverPlan) {
      trayStatusState = "ERROR";
      trayStatusDetail = "no server available";
      explicitFailure = true;
      return;
    }

    const hop = entryForMain(serverPlan[0]);
    if (!hop.ok) {
      trayStatusState = "ERROR";
      trayStatusDetail = "multihop: no entry server available";
      explicitFailure = true;
      return;
    }
    const result = await provisionAndConnect(serverPlan, hop.entry);
    if (!result.ok) {
      trayStatusState = "ERROR";
      trayStatusDetail = "connect request failed";
      explicitFailure = true;
    }
  } catch (error) {
    console.warn("tray connect failed", sanitizeLog(error));
    trayStatusState = "ERROR";
    trayStatusDetail = "connect failed";
    explicitFailure = true;
  } finally {
    trayActionInProgress = false;
    if (explicitFailure) {
      updateTrayMenu();
    } else {
      await refreshTrayStatus();
    }
  }
}

async function disconnectFromTray(): Promise<void> {
  if (trayActionInProgress) {
    return;
  }

  userDisconnected = true;
  // Same as the renderer's Disconnect: an in-flight cascade would otherwise
  // bring the tunnel straight back up after the daemon disconnect.
  cancelAttempt();
  trayActionInProgress = true;
  updateTrayMenu();
  let explicitFailure = false;
  try {
    const result = await withDaemonRestartOnUnavailable(
      () => daemonClient.disconnect({ keepKillSwitch: lockdownEnabled, reason: "tray" }),
      "tray disconnect"
    );
    if (!result.ok) {
      trayStatusState = "ERROR";
      trayStatusDetail = "disconnect request failed";
      explicitFailure = true;
    }
  } catch (error) {
    console.warn("tray disconnect failed", sanitizeLog(error));
    trayStatusState = "ERROR";
    trayStatusDetail = "disconnect failed";
    explicitFailure = true;
  } finally {
    trayActionInProgress = false;
    if (explicitFailure) {
      updateTrayMenu();
    } else {
      await refreshTrayStatus();
    }
  }
}

async function resolveTrayServerPlan(failedServerId: string | null = null): Promise<string[] | null> {
  try {
    const servers = await pangeaApiClient.getServers();
    if (servers.length > 0) {
      const initialServerId = lastServerId && servers.some((server) => server.id === lastServerId)
        ? lastServerId
        : servers[0].id;
      const plan = planAfterServerExhausted(
        buildMainServerRetryOrder(servers, initialServerId),
        failedServerId
      );
      return plan.length > 0 ? plan : null;
    }
  } catch {
    // no servers available
  }

  return null;
}

/** Opens the hub through a Lockdown lock and, mid-session, routes it around the
 *  tunnel: a switch must not depend on the tunnel it is leaving. Best-effort. */
async function permitHubBeforeProvisioning(): Promise<void> {
  const hubIp = pangeaApiClient.getHubIp();
  try {
    await daemonClient.permitHosts(hubIp ? [hubIp] : []);
  } catch (err) {
    console.warn("hub permit failed", sanitizeLog(err));
  }
}

/** The entry a main-driven connect must use. Not ok: multihop is on and nothing qualifies. */
function entryForMain(exitServerId: string): { ok: true; entry: string | null } | { ok: false } {
  if (!multihopPrefs.enabled) return { ok: true, entry: null };
  const chosen = multihopPrefs.entryServerId ?? lastEntryServerId;
  const entry = resolveEntry(pangeaApiClient.getCachedServers(), exitServerId, chosen);
  return entry ? { ok: true, entry: entry.id } : { ok: false };
}

function fingerprintForServer(serverId: string, entryServerId: string | null): string {
  const servers = pangeaApiClient.getCachedServers();
  const exit = servers.find((server) => server.id === serverId) ?? null;
  return profileFingerprint({
    wireguardMtu: pangeaApiClient.getWireguardMtu(),
    customDns: pangeaApiClient.getCustomDns(),
    hubInTunnel: pangeaApiClient.getHubInTunnel(),
    server: entryServerId
      ? {
          exit: fingerprintedServer(exit),
          entry: fingerprintedServer(servers.find((server) => server.id === entryServerId) ?? null)
        }
      : fingerprintedServer(exit)
  });
}

// The still-fresh peer the hub registered on an earlier run, if any — reusing
// it turns a reconnect into zero hub round trips; the caller re-provisions on failure.
async function reusableProfileForServer(serverId: string, entryServerId: string | null): Promise<Profile | null> {
  const profileId = profileIdFor(serverId, entryServerId);
  if (!isReusable(provisionedProfiles[profileId], fingerprintForServer(serverId, entryServerId), Date.now())) {
    return null;
  }
  // Registering any other server evicted this peer hub-side; dialling it would
  // burn the daemon's whole transport cascade on handshakes no node answers.
  if (!isLatestProvision(provisionedProfiles, profileId)) {
    return null;
  }
  try {
    const config = await withDaemonRestartOnUnavailable(
      () => daemonClient.getConfig(),
      "reuse-config",
      { allowRestart: false }
    );
    return config.profiles.find((profile) => profile.id === profileId) ?? null;
  } catch (err) {
    console.warn("reuse: could not read daemon config", sanitizeLog(err));
    return null;
  }
}

async function provisionProfileForServer(
  serverId: string,
  signal: AbortSignal | undefined,
  entryServerId: string | null
): Promise<Profile> {
  await permitHubBeforeProvisioning();
  const profile = await pangeaApiClient.provision(serverId, signal, entryServerId ?? undefined);

  const config = await withDaemonRestartOnUnavailable(
    () => daemonClient.getConfig(),
    "provision-config",
    { allowRestart: false }
  );

  let profiles = config.profiles;
  profiles = profiles.filter((p) => p.id !== profile.id);
  profiles.push(profile);

  await withDaemonRestartOnUnavailable(() => daemonClient.setConfig(profiles), "provision-setConfig");
  rememberProvisionedProfile(profile.id, serverId, entryServerId);
  return profile;
}

function rememberProvisionedProfile(profileId: string, serverId: string, entryServerId: string | null): void {
  provisionedProfiles = recordProvision(provisionedProfiles, profileId, {
    serverId,
    provisionedAt: Date.now(),
    fingerprint: fingerprintForServer(serverId, entryServerId)
  });
  void persistProvisionedProfiles();
}

function forgetProvisionedProfile(profileId: string): void {
  provisionedProfiles = forgetProfile(provisionedProfiles, profileId);
  void persistProvisionedProfiles();
}

/** Forgets every cached peer and strips them from the daemon's config. */
async function discardProvisionedProfiles(): Promise<void> {
  const cachedIds = Object.keys(provisionedProfiles);
  provisionedProfiles = {};
  await persistProvisionedProfiles();
  if (cachedIds.length === 0) return;
  try {
    const config = await daemonClient.getConfig();
    await daemonClient.setConfig(config.profiles.filter((p) => !cachedIds.includes(p.id)));
  } catch (err) {
    console.warn("could not drop cached peers from the daemon config", sanitizeLog(err));
  }
}

function normalizeServerPlan(value: unknown): string[] {
  if (!Array.isArray(value) || value.length === 0 || value.length > 128) {
    throw new Error("Invalid server retry plan");
  }
  const serverIds: string[] = [];
  for (const candidate of value) {
    if (typeof candidate !== "string" || candidate.trim() === "") {
      throw new Error("Invalid server retry plan");
    }
    const serverId = candidate.trim();
    if (!serverIds.includes(serverId)) serverIds.push(serverId);
  }
  return serverIds;
}

interface DialOutcome {
  profile: Profile;
  result: OkResponse;
}

async function dialServer(
  profile: Profile,
  index: number,
  mode: "connect" | "switch",
  attempt: ReturnType<typeof beginAttempt>
): Promise<DialOutcome> {
  // Provisioning is several round trips; Stop must win before the daemon
  // receives a connect or switch request.
  if (isCancelled(attempt)) throw new ConnectCancelledError();

  const result = mode === "switch" && index === 0
    ? await withDaemonRestartOnUnavailable(
        () => daemonClient.switch(profile.id, connectionOptions()),
        "switch"
      )
    : await connectWithRecovery(profile.id);

  // Daemon connect can't be un-sent. If Stop landed mid-flight, tear it
  // back down while preserving Lockdown's kill switch.
  if (isCancelled(attempt)) {
    if (result.ok) {
      await daemonClient
        .disconnect({ keepKillSwitch: lockdownEnabled, reason: "cancel-dial" })
        .catch((err) => console.warn("cancel: disconnect failed", sanitizeLog(err)));
    }
    throw new ConnectCancelledError();
  }
  return { profile, result };
}

/** Null when the cached peer did not get us connected, having forgotten it. */
async function dialReusedProfile(
  profile: Profile,
  index: number,
  mode: "connect" | "switch",
  attempt: ReturnType<typeof beginAttempt>
): Promise<DialOutcome | null> {
  let outcome: DialOutcome;
  try {
    outcome = await dialServer(profile, index, mode, attempt);
  } catch (err) {
    if (err instanceof ConnectCancelledError || err instanceof HostOfflineError || isCancelled(attempt)) throw err;
    console.warn(`reuse: ${profile.id} failed, re-provisioning`, sanitizeLog(err));
    forgetProvisionedProfile(profile.id);
    return null;
  }
  if (outcome.result.ok) return outcome;
  forgetProvisionedProfile(profile.id);
  return null;
}

async function provisionAcrossServers(
  serverIds: readonly string[],
  mode: "connect" | "switch",
  entryServerId: string | null
): Promise<ConnectResult> {
  if (connectionAttemptRunning) {
    return { ok: false, error: "connect-in-progress" };
  }
  connectionAttemptRunning = true;
  // A user-driven attempt outranks the cooldown from the last failed cascade.
  pangeaApiClient.retryHubNow();
  const attempt = beginAttempt();
  let initialProfiles: Profile[] | null = null;
  let configChanged = false;
  let committed = false;
  const provisioned = new Map<string, Profile>();
  try {
    const initialConfig = await withDaemonRestartOnUnavailable(
      () => daemonClient.getConfig(),
      "connect-config-snapshot",
      { allowRestart: false }
    );
    initialProfiles = initialConfig.profiles;
    if (entryServerId) {
      const entry = pangeaApiClient.getCachedServers().find((server) => server.id === entryServerId);
      if (!entry?.multihop) return { ok: false, error: "entry-unavailable" };
    }
    // The hub refuses a hop whose two ends are the same node.
    const exits = serverIds.filter((serverId) => serverId !== entryServerId);
    if (exits.length === 0) return { ok: false, error: "no-exit" };
    const candidates = preferredTransport === "auto" ? exits : exits.slice(0, 1);
    const outcome = await runServerFallback(
      candidates,
      async (serverId, index) => {
        const reused = await reusableProfileForServer(serverId, entryServerId);
        if (reused) {
          // The hub may have dropped the peer behind our back, so a failure
          // here re-provisions the same server rather than cascading away.
          const outcome = await dialReusedProfile(reused, index, mode, attempt);
          if (outcome) return outcome;
        }

        if (isCancelled(attempt)) throw new ConnectCancelledError();
        const profile = await provisionProfileForServer(serverId, attempt.controller.signal, entryServerId);
        provisioned.set(profile.id, profile);
        configChanged = true;
        return await dialServer(profile, index, mode, attempt);
      },
      (error) => preferredTransport === "auto" && error instanceof TransportExhaustedError
    );

    if (outcome.value.result.ok) {
      provisionedProfiles = dropExpired(provisionedProfiles, Date.now());
      const committedProfiles = commitProfileSet(
        initialProfiles,
        outcome.value.profile,
        Object.keys(provisionedProfiles)
      );
      await daemonClient.setConfig(committedProfiles).catch((error) => {
        console.warn("connect: profile cleanup failed", sanitizeLog(error));
      });
      provisionedProfiles = retainOnly(provisionedProfiles, committedProfiles.map((p) => p.id));
      void persistProvisionedProfiles();
      if (isCancelled(attempt)) {
        await daemonClient
          .disconnect({ keepKillSwitch: lockdownEnabled, reason: "cancel-cleanup" })
          .catch((error) => console.warn("cancel: disconnect after cleanup failed", sanitizeLog(error)));
        throw new ConnectCancelledError();
      }
      committed = true;
      commitAttempt(attempt);
      managedProfileId = outcome.value.profile.id;
      lastServerId = outcome.serverId;
      lastEntryServerId = entryServerId;
      lastConnectedProfileId = outcome.value.profile.id;
      void persistLastConnection();
    }
    return {
      ...outcome.value.result,
      serverId: outcome.serverId,
      ...(entryServerId ? { entryServerId } : {})
    };
  } catch (err) {
    // A cancelled attempt aborts its in-flight request, which surfaces here.
    // Report it as a non-error so the UI goes idle instead of showing a toast.
    if (err instanceof ConnectCancelledError || isCancelled(attempt)) {
      return { ok: false, error: "cancelled" };
    }
    if (err instanceof TransportExhaustedError) {
      surveyAfterExhaustion(serverIds[0] ? profileIdFor(serverIds[0], entryServerId) : null);
      return { ok: false, error: "all-servers-exhausted" };
    }
    // The daemon is holding the session (kill switch armed) and connects
    // itself once the host has a network; nothing here to unwind or retry.
    if (err instanceof HostOfflineError) {
      return { ok: false, error: "offline" };
    }
    throw err;
  } finally {
    if (configChanged && !committed && initialProfiles) {
      // Re-provisioning a server made its node drop the key in the snapshot's profile; keep the live one.
      const restored = initialProfiles.map((profile) => provisioned.get(profile.id) ?? profile);
      await daemonClient.setConfig(restored).catch((error) => {
        console.warn("connect: profile restore failed", sanitizeLog(error));
      });
    }
    const cancelledDuringCleanup = !committed && isCancelled(attempt);
    endAttempt(attempt);
    connectionAttemptRunning = false;
    if (cancelledDuringCleanup) {
      return { ok: false, error: "cancelled" };
    }
  }
}

// Provisions and connects, falling back to the profile the daemon already
// holds when the hub is unreachable. Switching has no such fallback.
async function provisionAndConnect(
  serverIds: readonly string[],
  entryServerId: string | null = null
): Promise<ConnectResult> {
  try {
    return await provisionAcrossServers(serverIds, "connect", entryServerId);
  } catch (err) {
    if (!isHubReachabilityFailure(err)) throw err;
    console.warn("connect: hub unreachable, trying the last working profile", sanitizeLog(err));
    let reconnected: boolean;
    try {
      reconnected = await reconnectExistingProfile();
    } catch (fallbackErr) {
      if (fallbackErr instanceof HostOfflineError) return { ok: false, error: "offline" };
      if (fallbackErr instanceof ConnectCancelledError) return { ok: false, error: "cancelled" };
      throw fallbackErr;
    }
    if (reconnected) {
      return {
        ok: true,
        ...(lastServerId ? { serverId: lastServerId } : {}),
        ...(lastEntryServerId ? { entryServerId: lastEntryServerId } : {})
      };
    }
    throw err;
  }
}

async function provisionAndSwitch(
  serverIds: readonly string[],
  entryServerId: string | null = null
): Promise<ConnectResult> {
  return provisionAcrossServers(serverIds, "switch", entryServerId);
}

/** Stop the in-flight connect attempt; never tears down a wanted connection. */
async function cancelConnectAttempt(): Promise<void> {
  const cancelled = cancelAttempt();
  if (!cancelled) return;

  // Straight to disconnect, with no status round-trip first: the daemon
  // interrupts its own in-flight connect, and a redundant one is a no-op there.
  try {
    await daemonClient.disconnect({ keepKillSwitch: lockdownEnabled, reason: "cancel-attempt" });
  } catch (err) {
    console.warn("cancel: daemon teardown failed", sanitizeLog(err));
  }
  await refreshTrayStatus();
}

function connectionOptions(): {
  allowLAN: boolean;
  lockdown: boolean;
  preferredTransport?: "tectonic" | "cloak" | "naive" | "reality" | "hysteria2" | "shadowsocks" | "anytls" | "tuic" | "wss" | "cdn" | "cdnws" | "snowflake" | "wireguard";
  disableTransportRace?: boolean;
  gamingMode?: boolean;
} {
  return {
    allowLAN: allowLanEnabled,
    lockdown: lockdownEnabled,
    ...(preferredTransport !== "auto" && { preferredTransport }),
    // Racing only ever applies to auto mode, so a pinned transport never sends it.
    ...(preferredTransport === "auto" && !transportRaceEnabled && { disableTransportRace: true }),
    ...(gamingModeEnabled && { gamingMode: true })
  };
}

function getSettingsPath(): string {
  return path.join(getUserStateDir(), "settings.json");
}

// Reads a desktop state file, falling back to the copy the daemon's directory
// may still hold from before these moved to the user directory.
async function readStateFile(fileName: string): Promise<string> {
  const fs = (await import("node:fs/promises")).default;
  try {
    return await fs.readFile(path.join(getUserStateDir(), fileName), "utf8");
  } catch (err) {
    const legacyPath = getLegacyStateFilePath(fileName);
    if (!legacyPath || !isMissingFile(err)) {
      throw err;
    }
    return await fs.readFile(legacyPath, "utf8");
  }
}

// Reads the user copy, falling back to one an older build left in the daemon's
// directory. Read-only: the next write lands in the user directory for good.
async function readSettingsFile(): Promise<Record<string, unknown>> {
  return readSettings({ primary: getSettingsPath(), legacy: getLegacyStateFilePath("settings.json") });
}

async function writeSettingsFile(settings: Record<string, unknown>): Promise<void> {
  const dir = await (await import("./platformPaths")).ensureUserStateDir();
  await writeSettings(path.join(dir, "settings.json"), settings);
}

let settingsWriteChain: Promise<void> = Promise.resolve();

// Serializes every settings.json read-modify-write behind one queue, so two
// unserialized writers can't interleave and resurrect a key the other deleted.
function updateSettings(mutate: (settings: Record<string, unknown>) => void, label: string): Promise<void> {
  const run = settingsWriteChain
    .catch(() => {})
    .then(async () => {
      const settings = await readSettingsFile();
      mutate(settings);
      await writeSettingsFile(settings);
    })
    .catch((err) => {
      console.warn(`Failed to persist ${label}:`, sanitizeLog(err));
    });
  settingsWriteChain = run;
  return run;
}

interface SettingChannels {
  get: string;
  set: string;
}

// Registers a get/set IPC pair for a simple boolean toggle. `apply` performs
// the side effect and returns the exact value to persist and to hand back on get.
function registerBoolSetting(
  channels: SettingChannels,
  settingsKey: string,
  label: string,
  apply: (value: unknown) => boolean,
  read: () => boolean
): void {
  ipcMain.handle(channels.set, async (_event, value: unknown) => {
    const stored = apply(value);
    await updateSettings((settings) => {
      settings[settingsKey] = stored;
    }, label);
  });
  ipcMain.handle(channels.get, async () => read());
}

// Same as registerBoolSetting, but the set channel returns the stored value —
// used when the renderer needs to see a request get normalized or rejected.
function registerStoredSetting<T>(
  channels: SettingChannels,
  settingsKey: string,
  label: string,
  apply: (value: unknown) => T,
  read: () => T
): void {
  ipcMain.handle(channels.set, async (_event, value: unknown) => {
    const stored = apply(value);
    await updateSettings((settings) => {
      settings[settingsKey] = stored;
    }, label);
    return stored;
  });
  ipcMain.handle(channels.get, async () => read());
}

/** Writes both flags together and drops the pre-split `alwaysConnected` key. */
async function persistStartupSettings(): Promise<void> {
  await updateSettings((settings) => {
    settings.lockdown = lockdownEnabled;
    settings.autoConnect = autoConnectEnabled;
    settings.notifications = notificationsEnabled;
    delete settings.alwaysConnected;
  }, "lockdown/auto-connect settings");
}

async function persistHubIp(ip: string): Promise<void> {
  await updateSettings((settings) => {
    settings.hubIp = ip;
  }, "hub IP");
}

async function persistHubRoutes(routes: HubRoutes): Promise<void> {
  await updateSettings((settings) => {
    settings.hubRoutes = routes;
  }, "hub routes");
}

async function persistHubShadowsocks(creds: HubShadowsocksCreds[]): Promise<void> {
  await updateSettings((settings) => {
    settings.hubShadowsocks = creds;
  }, "hub Shadowsocks credentials");
}

async function persistHubReality(creds: HubRealityCreds[]): Promise<void> {
  await updateSettings((settings) => {
    settings.hubReality = creds;
  }, "hub REALITY credentials");
}

async function persistFrontedEndpoints(endpoints: string[]): Promise<void> {
  await updateSettings((settings) => {
    settings.frontedEndpoints = endpoints;
  }, "fronted endpoints");
}

async function persistDeadDropState(state: { seq: number; lastAttemptMs: number }): Promise<void> {
  await updateSettings((settings) => {
    settings.deadDropSeq = state.seq;
    settings.deadDropLastAttempt = state.lastAttemptMs;
  }, "dead drop state");
}

/** The node list, so a client that cannot reach the hub still knows where the
 *  servers are. Cleared on logout, which passes an empty list. */
async function persistServers(servers: ServerInfo[]): Promise<void> {
  await updateSettings((settings) => {
    if (servers.length === 0) {
      delete settings.servers;
    } else {
      settings.servers = servers;
    }
  }, "server list");
}

// Reconstructs a clean object from known-safe fields only, so stray properties
// (e.g. leftover credentials) never survive into the renderer-facing cache.
const maxSetConfigProfiles = 64;

function sanitizePublicServer(candidate: unknown): PublicServerInfo | null {
  const s = candidate as Partial<PublicServerInfo> | null;
  if (!s || typeof s !== "object" || Array.isArray(s)) return null;
  if (typeof s.id !== "string" || s.id.trim().length === 0) return null;
  if (typeof s.name !== "string" || s.name.trim().length === 0) return null;
  if (typeof s.region !== "string" || typeof s.country !== "string") return null;
  return {
    id: s.id,
    name: s.name,
    region: s.region,
    country: s.country,
    load: typeof s.load === "number" ? s.load : null,
    naive: Boolean(s.naive),
    reality: Boolean(s.reality),
    hysteria2: Boolean(s.hysteria2),
    shadowsocks: Boolean(s.shadowsocks),
    anytls: Boolean(s.anytls),
    tuic: Boolean(s.tuic),
    wss: Boolean(s.wss),
    cdn: Boolean(s.cdn),
    cdnws: Boolean(s.cdnws),
    snowflake: Boolean(s.snowflake)
  };
}

/** Validated, deduplicated (by id, order preserved) list for the on-disk
 *  renderer-facing server cache — never trust a user-writable file blind. */
function sanitizePublicServers(stored: unknown): PublicServerInfo[] {
  if (!Array.isArray(stored)) return [];
  const out: PublicServerInfo[] = [];
  for (const candidate of stored) {
    const safe = sanitizePublicServer(candidate);
    if (!safe) continue;
    if (out.some((s) => s.id === safe.id)) continue;
    out.push(safe);
  }
  return out;
}

// The renderer is untrusted input to a privileged daemon, so validate the
// shape here; shared-types is ESM and cannot be required from CommonJS main.
function asProfilePayload(value: unknown): Profile[] | null {
  if (!Array.isArray(value) || value.length > maxSetConfigProfiles) {
    return null;
  }
  for (const entry of value) {
    if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
      return null;
    }
    const candidate = entry as { id?: unknown; name?: unknown };
    if (typeof candidate.id !== "string" || candidate.id.length === 0) {
      return null;
    }
    if (typeof candidate.name !== "string" || candidate.name.length === 0) {
      return null;
    }
  }
  return value as Profile[];
}

// Blanks WireGuard keys and per-transport passwords before a daemon config
// crosses into the renderer, which only ever displays it in diagnostics.
function redactConfigForRenderer(config: ConfigResponse): ConfigResponse {
  return {
    ...config,
    profiles: config.profiles.map((profile) => ({
      ...profile,
      cloak: { ...profile.cloak, uid: "<redacted>", password: "<redacted>" },
      naive: profile.naive ? { ...profile.naive, password: "<redacted>" } : profile.naive,
      reality: profile.reality
        ? { ...profile.reality, uuid: "<redacted>", shortId: "<redacted>" }
        : profile.reality,
      hysteria2: profile.hysteria2
        ? { ...profile.hysteria2, password: "<redacted>", obfsPassword: "<redacted>" }
        : profile.hysteria2,
      shadowsocks: profile.shadowsocks
        ? { ...profile.shadowsocks, password: "<redacted>" }
        : profile.shadowsocks,
      anytls: profile.anytls
        ? { ...profile.anytls, password: "<redacted>" }
        : profile.anytls,
      tuic: profile.tuic
        ? { ...profile.tuic, uuid: "<redacted>", password: "<redacted>" }
        : profile.tuic,
      tectonic: profile.tectonic
        ? { ...profile.tectonic, keyId: "<redacted>", deviceKey: "<redacted>" }
        : profile.tectonic,
      wss: profile.wss ? { ...profile.wss, uuid: "<redacted>", path: "<redacted>" } : profile.wss,
      cdn: profile.cdn ? { ...profile.cdn, uuid: "<redacted>", path: "<redacted>" } : profile.cdn,
      cdnws: profile.cdnws ? { ...profile.cdnws, uuid: "<redacted>", path: "<redacted>" } : profile.cdnws,
      wireguard: { ...profile.wireguard, configText: redactWireGuardKeys(profile.wireguard.configText) }
    }))
  };
}

function redactWireGuardKeys(configText: string): string {
  return configText
    .split(/\r?\n/)
    .map((line) => {
      if (/^\s*PrivateKey\s*=/.test(line) || /^\s*PresharedKey\s*=/.test(line)) {
        const separator = line.includes("=") ? "=" : " =";
        return `${line.split("=")[0]?.trim() ?? "Key"} ${separator} <redacted>`;
      }
      return line;
    })
    .join("\n");
}

async function persistProvisionedProfiles(): Promise<void> {
  await updateSettings((settings) => {
    settings.provisionedProfiles = provisionedProfiles;
  }, "provisioned profiles");
}

/** The hub's last word on the plan, so an unreachable hub does not present a
 *  paying user with "no subscription". Cleared on logout, which passes null. */
async function persistSubscription(cached: CachedSubscription | null): Promise<void> {
  await updateSettings((settings) => {
    if (cached === null) {
      delete settings.subscription;
    } else {
      settings.subscription = cached;
    }
  }, "subscription");
}

/** Refreshes the cached subscription in the background; never throws. Called at
 *  every point the answer could have changed: launch, sign-in, connect. */
function refreshSubscriptionCache(reason: string): void {
  if (!pangeaApiClient.getLicenseKey()) return;
  void pangeaApiClient.getSubscription().catch((err: unknown) => {
    console.warn(`subscription refresh (${reason}) failed:`, sanitizeLog(err));
  });
}

async function persistLastConnection(): Promise<void> {
  await updateSettings((settings) => {
    settings.lastServerId = lastServerId;
    settings.lastProfileId = lastConnectedProfileId;
    settings.lastEntryServerId = lastEntryServerId;
  }, "last connection");
}

const FRIENDLY_ADJECTIVES = [
  "Swift", "Bold", "Bright", "Calm", "Cool", "Dark", "Fast", "Free",
  "Grand", "Iron", "Kind", "Light", "Neat", "Nord", "Open", "Pale",
  "Pure", "Rare", "Rich", "Safe", "Slim", "Star", "True", "Wild"
];
const FRIENDLY_NOUNS = [
  "Bear", "Buck", "Crow", "Deer", "Dove", "Eagle", "Elk", "Falcon",
  "Fox", "Hawk", "Jay", "Kite", "Lion", "Lynx", "Moose", "Owl",
  "Puma", "Raven", "Stag", "Swan", "Tiger", "Wolf", "Wren"
];

function generateFriendlyName(): string {
  const adj = FRIENDLY_ADJECTIVES[Math.floor(Math.random() * FRIENDLY_ADJECTIVES.length)];
  const noun = FRIENDLY_NOUNS[Math.floor(Math.random() * FRIENDLY_NOUNS.length)];
  return `${adj} ${noun}`;
}

async function handleConnectIpc(profileId: unknown): Promise<OkResponse> {
  if (typeof profileId !== "string" || profileId.trim() === "") {
    return { ok: false };
  }
  if (connectionAttemptRunning) {
    return { ok: false };
  }
  userDisconnected = false;
  connectionAttemptRunning = true;
  const attempt = beginAttempt();
  try {
    // The daemon is the authority on which profiles exist; refuse to chase
    // a profileId it doesn't recognize.
    const config = await withDaemonRestartOnUnavailable(
      () => daemonClient.getConfig(),
      "connect-profile-check",
      { allowRestart: false }
    );
    if (!config.profiles.some((profile) => profile.id === profileId)) {
      return { ok: false };
    }
    if (isCancelled(attempt)) {
      return { ok: false };
    }
    const result = await connectWithRecovery(profileId);
    if (isCancelled(attempt)) {
      // Stop landed while the daemon was connecting; it can't be un-sent.
      if (result.ok) {
        await daemonClient
          .disconnect({ keepKillSwitch: lockdownEnabled })
          .catch((err) => console.warn("cancel: connect teardown failed", sanitizeLog(err)));
      }
      return { ok: false };
    }
    if (result.ok) {
      lastConnectedProfileId = profileId;
      void persistLastConnection();
      // The tunnel is up, so the hub is reachable through it even when it was
      // not before — the most reliable point to re-cache the renewal date.
      refreshSubscriptionCache("connect");
    }
    return result;
  } finally {
    endAttempt(attempt);
    connectionAttemptRunning = false;
    void refreshTrayStatus();
  }
}

async function handleAuthLoginIpc(vpnToken: string): Promise<AuthState> {
  if (!vpnToken || typeof vpnToken !== "string" || vpnToken.trim().length === 0) {
    return { authenticated: false, user: null, error: "INVALID_ACCOUNT_NUMBER" };
  }

  try {
    const data = await pangeaApiClient.tokenLogin(vpnToken.trim());
    await auth.saveLicenseKey(data.vpnAccessToken);

    // Generate identity keypair for device registration
    const { generateKeyPairSync } = await import("node:crypto");
    const { publicKey: pubKeyObj, privateKey: privKeyObj } = generateKeyPairSync("x25519");
    const privDer = privKeyObj.export({ type: "pkcs8", format: "der" }) as Buffer;
    const pubDer = pubKeyObj.export({ type: "spki", format: "der" }) as Buffer;
    const identityPrivateKey = privDer.subarray(16).toString("base64");
    const identityPublicKey = pubDer.subarray(12).toString("base64");

    // Generate a friendly name for this device
    const friendlyName = generateFriendlyName();

    // Reserves a device slot (max 4 per user). The hub returns the *effective*
    // name, which differs from ours if this identityPubkey already had one.
    let effectiveFriendlyName: string | null = friendlyName;
    try {
      const regResponse = await pangeaApiClient.registerDevice(identityPublicKey, friendlyName);
      if (regResponse.friendlyName) {
        effectiveFriendlyName = regResponse.friendlyName;
      }
    } catch (regErr) {
      console.warn("device registration failed:", sanitizeLog(regErr));
      const message = regErr instanceof Error ? regErr.message : "Device registration failed";

      // Device limit: keep the key in memory so the renderer can list/remove
      // devices. The on-disk key is cleared, re-saved on a successful retry.
      const isDeviceLimit =
        message.includes("DEVICE_LIMIT_REACHED") || message.includes("Device limit");
      if (isDeviceLimit) {
        await auth.clearLicenseKey();
        // Do NOT call pangeaApiClient.clearCache() — licenseKey must remain for device management
        return { authenticated: false, user: null, error: "DEVICE_LIMIT_REACHED" };
      }

      await auth.clearLicenseKey();
      pangeaApiClient.clearCache();
      const classified = classifyLoginError(regErr);
      return {
        authenticated: false,
        user: null,
        error: classified === "UNKNOWN" ? "REGISTRATION_FAILED" : classified
      };
    }

    // Registration succeeded — persist identity keypair and set on API client.
    // A failure past this point must not leave the hub's device slot orphaned.
    try {
      await auth.saveIdentityKeyPair({ privateKey: identityPrivateKey, publicKey: identityPublicKey });
      pangeaApiClient.identityPubkey = identityPublicKey;

      const authState = await auth.loginWithToken(data.vpnAccessToken, data.user);
      // The hub is demonstrably reachable right now — the cheapest moment this
      // device will ever get to learn its renewal date.
      refreshSubscriptionCache("sign-in");
      return { ...authState, friendlyName: effectiveFriendlyName, signInMethod: signInMethodFor(data.vpnAccessToken) };
    } catch (postRegErr) {
      console.warn("post-registration setup failed:", sanitizeLog(postRegErr));
      await pangeaApiClient.deregisterDevice(identityPublicKey).catch(() => {});
      await auth.clearLicenseKey();
      pangeaApiClient.clearCache();
      const classified = classifyLoginError(postRegErr);
      return {
        authenticated: false,
        user: null,
        error: classified === "UNKNOWN" ? "REGISTRATION_FAILED" : classified
      };
    }
  } catch (err) {
    // The message stays in the log for support; the user gets a code the UI
    // can phrase in their language.
    console.warn("token login failed:", sanitizeLog(err));
    return { authenticated: false, user: null, error: classifyLoginError(err) };
  }
}

async function handleAuthLogoutIpc(): Promise<void> {
  // Stop any in-flight cascade first, or it can resume after we've cleared
  // the license key and claim a managed profile for the wrong account.
  cancelAttempt();
  endBrowserSignIn();
  pendingBrowserCredential = null;

  try {
    const status = await daemonClient.getStatus();
    if (status.state === "CONNECTED" || status.state === "CONNECTING") {
      await daemonClient.disconnect({ keepKillSwitch: lockdownEnabled, reason: "logout" });
    }
  } catch {
    // daemon may be unavailable
  }

  // Best-effort deregister device from hub before clearing local state
  try {
    const identityKeys = await auth.loadIdentityKeyPair();
    if (identityKeys && pangeaApiClient.getLicenseKey()) {
      await pangeaApiClient.deregisterDevice(identityKeys.publicKey);
    }
  } catch {
    // best-effort — server may be unreachable
  }

  // A browser sign-in's token is this computer's own sign-in: end it on the
  // server too. Last, because the deregister above still authenticates with it.
  if (isAppToken(pangeaApiClient.getLicenseKey())) {
    try {
      await pangeaApiClient.revokeAppToken();
    } catch (err) {
      console.warn("app token revoke failed:", sanitizeLog(err));
    }
  }

  if (managedProfileId) {
    try {
      const config = await daemonClient.getConfig();
      const profiles = config.profiles.filter((p) => p.id !== managedProfileId);
      await daemonClient.setConfig(profiles);
    } catch {
      // best-effort cleanup
    }
    managedProfileId = null;
  }

  // The cached peers belong to the account that is signing out.
  await discardProvisionedProfiles();
  pangeaApiClient.clearCache();
  await auth.logout();
  void refreshTrayStatus();
}

// ---- Browser sign-in (desktop link) ----
// The website seals the credential to an ephemeral key held only here; the
// code that comes back (redirect or typed) is worthless without it. The
// credential then goes through handleAuthLoginIpc like a typed account number.

const BROWSER_SIGN_IN_TTL_MS = 10 * 60 * 1000;

interface BrowserSignInSession {
  keys: DesktopLinkKeys;
  loopback: LoopbackCallback;
  busy: boolean;
}

let browserSignIn: BrowserSignInSession | null = null;
/** Held only while the device-limit screen is up for a browser sign-in, so
 *  Continue can retry without sending the credential to the renderer. */
let pendingBrowserCredential: { token: string; namesWrap: Buffer | null } | null = null;

function signInMethodFor(credential: string | null): SignInMethod {
  return isAppToken(credential) ? "browser" : "accountNumber";
}

/** Drops the session, and with it the only copy of the ephemeral key. */
function endBrowserSignIn(session: BrowserSignInSession | null = browserSignIn): void {
  if (!session) return;
  if (browserSignIn === session) browserSignIn = null;
  session.loopback.close();
}

function browserSignInPageText(raw: unknown): LoopbackPageText | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const { done, invalid } = raw as Record<string, unknown>;
  if (typeof done !== "string" || typeof invalid !== "string") return undefined;
  if (done.length === 0 || invalid.length === 0 || done.length > 300 || invalid.length > 300) return undefined;
  return { done, invalid };
}

async function rememberAccountNumberSecret(accountNumber: string): Promise<void> {
  // A token is this computer's sign-in, not an account number to offer again.
  if (isAppToken(accountNumber.trim())) return;
  const dir = path.join(app.getPath("appData"), "pangeavpn-desktop");
  await fs.mkdir(dir, { recursive: true, mode: 0o700 });
  await writeSecret(path.join(dir, "remembered-account.dat"), accountNumber.trim());
}

/** The typed-number path with the app's own token. Nothing is remembered
 *  for the cached-number button (a token is not an account number, and any
 *  number already remembered stays as it was); the names wrap key is kept. */
async function finishBrowserSignIn(token: string, namesWrap: Buffer | null): Promise<AuthState> {
  const state = await handleAuthLoginIpc(token);
  if (state.authenticated) {
    pendingBrowserCredential = null;
    await storeNamesWrapKey(namesWrap);
  } else if (state.error === "DEVICE_LIMIT_REACHED") {
    pendingBrowserCredential = { token, namesWrap };
    // The device-limit screen lists devices by name, which needs the wrap key now.
    pangeaApiClient.setNamesWrapKey(namesWrap);
  } else {
    pendingBrowserCredential = null;
    revokeUnusedToken(token);
  }
  return state;
}

function revokeUnusedToken(token: string): void {
  pangeaApiClient.revokeUnusedAppToken(token).catch((err) => {
    console.warn("unused app token revoke failed:", sanitizeLog(err));
  });
}

/** Leaving the device-limit screen without Continue: the held token will never be used. */
function dropPendingBrowserCredential(): void {
  if (pendingBrowserCredential) revokeUnusedToken(pendingBrowserCredential.token);
  pendingBrowserCredential = null;
}

/** Device names degrade to labels without it, so a failure here never fails sign-in. */
async function storeNamesWrapKey(namesWrap: Buffer | null): Promise<void> {
  pangeaApiClient.setNamesWrapKey(namesWrap);
  try {
    if (namesWrap) await auth.saveNamesWrapKey(namesWrap);
    else await auth.clearNamesWrapKey();
  } catch (err) {
    console.warn("storing names wrap key failed:", sanitizeLog(err));
  }
}

function openNamesWrap(sealed: string | null, keys: DesktopLinkKeys): Buffer | null {
  if (!sealed) return null;
  try {
    return openDesktopLinkNamesWrap(sealed, keys);
  } catch (err) {
    console.warn("names wrap key did not open; device names stay as labels:", sanitizeLog(err));
    return null;
  }
}

async function redeemBrowserSignIn(session: BrowserSignInSession, code: string): Promise<AuthState> {
  session.busy = true;
  try {
    const redeemed = await pangeaApiClient.redeemDesktopLink(code);
    const token = openDesktopLinkSeal(redeemed.sealed, session.keys);
    // Browser sign-in only ever hands over the app's own token, never an account number.
    if (!isAppToken(token)) throw new DesktopLinkSealError("browser sign-in did not return an app token");
    const namesWrap = openNamesWrap(redeemed.namesWrapSealed, session.keys);
    // Cancelled or replaced while redeeming: don't sign in behind the user's back.
    if (browserSignIn !== session) {
      revokeUnusedToken(token);
      return { authenticated: false, user: null, sessionEnded: true };
    }
    endBrowserSignIn(session);
    const state = await finishBrowserSignIn(token, namesWrap);
    return state.authenticated || state.error === "DEVICE_LIMIT_REACHED" ? state : { ...state, sessionEnded: true };
  } catch (err) {
    // A typo or a network blip leaves the session up so the user can try the code again.
    console.warn("browser sign-in redeem failed:", sanitizeLog(err));
    return { authenticated: false, user: null, error: classifyLoginError(err) };
  } finally {
    session.busy = false;
  }
}

function sendBrowserSignInResult(state: AuthState): void {
  showMainWindow();
  mainWindow?.webContents.send(IPC_CHANNELS.authBrowserSignInResult, state);
}

function watchBrowserSignInRedirect(session: BrowserSignInSession): void {
  session.loopback.code.then(
    async (code) => {
      if (browserSignIn !== session || session.busy) return;
      sendBrowserSignInResult(await redeemBrowserSignIn(session, code));
    },
    () => {
      // Cancelled or replaced: nobody is waiting. Timed out: tell the screen.
      if (browserSignIn !== session) return;
      endBrowserSignIn(session);
      sendBrowserSignInResult({ authenticated: false, user: null, error: "INVALID_CODE", sessionEnded: true });
    }
  );
}

async function handleBrowserSignInStart(rawText: unknown): Promise<BrowserSignInStartResult> {
  endBrowserSignIn();
  dropPendingBrowserCredential();
  let session: BrowserSignInSession | null = null;
  try {
    const keys = generateDesktopLinkKeys();
    const state = newDesktopLinkState();
    const loopback = await startLoopbackCallback({
      state,
      timeoutMs: BROWSER_SIGN_IN_TTL_MS,
      text: browserSignInPageText(rawText)
    });
    session = { keys, loopback, busy: false };
    browserSignIn = session;
    watchBrowserSignInRedirect(session);
    const url = buildDesktopLinkUrl(keys.k, state, loopback.port);
    if (!isSafeExternalUrl(url)) throw new Error("browser sign-in URL refused");
    await shell.openExternal(url);
    return { ok: true, pairingCode: desktopLinkPairingCode(keys.publicKey) };
  } catch (err) {
    console.warn("browser sign-in start failed:", sanitizeLog(err));
    endBrowserSignIn(session);
    return { ok: false, error: "UNKNOWN" };
  }
}

async function handleBrowserSignInCode(rawCode: unknown): Promise<AuthState> {
  const code = normalizeDesktopLinkCode(rawCode);
  const session = browserSignIn;
  // No session means no key to open the seal with: the code can't work here.
  if (!session) return { authenticated: false, user: null, error: "INVALID_CODE", sessionEnded: true };
  if (!code) return { authenticated: false, user: null, error: "INVALID_CODE" };
  if (session.busy) return { authenticated: false, user: null, error: "UNKNOWN" };
  return redeemBrowserSignIn(session, code);
}

function registerBrowserSignInHandlers(): void {
  ipcMain.handle(IPC_CHANNELS.authBrowserSignInStart, async (_event, text: unknown) => handleBrowserSignInStart(text));
  ipcMain.handle(IPC_CHANNELS.authBrowserSignInCode, async (_event, code: unknown) => handleBrowserSignInCode(code));
  ipcMain.handle(IPC_CHANNELS.authBrowserSignInRetry, async (): Promise<AuthState> => {
    if (!pendingBrowserCredential) return { authenticated: false, user: null, error: "INVALID_CODE" };
    return finishBrowserSignIn(pendingBrowserCredential.token, pendingBrowserCredential.namesWrap);
  });
  ipcMain.handle(IPC_CHANNELS.authBrowserSignInCancel, async () => {
    endBrowserSignIn();
    dropPendingBrowserCredential();
  });
}

/** Probes each candidate name against the node's 443, so one report says which
 *  disguises reach the node untouched and which something decrypts. */
async function collectDarwinSnapshotWithSniProbe(): Promise<string> {
  return collectDarwinHostSnapshot(await sniProbeTargets(), SNI_PROBE_CANDIDATES);
}

const SURVEY_AFTER_EXHAUSTION_GAP_MS = 30 * 60 * 1000;
let lastExhaustionSurveyAtMs = 0;
let lastExhaustionSurvey: string | null = null;

/** Asks the daemon how this network treats each name the server's routes dial: the last
 *  session's server unless told which, plus one offering wss when that one doesn't. */
async function runNetworkSurvey(profileId: string | null = lastConnectedProfileId): Promise<string> {
  const groups = planSurvey(pangeaApiClient.getCachedServers(), profileId);
  if (groups.length === 0) return "<no cached server has a route the survey can ask about>";
  const lines = await daemonClient.survey(groups.flatMap((group) => group.targets));
  return formatSurvey(groups, lines, new Date());
}

/** Once every transport has failed, the network that refused them is the one worth asking
 *  about, and it may be gone by the time a report is sent: survey it now, log it, and keep
 *  it for the next report. At most once every half hour. */
function surveyAfterExhaustion(profileId: string | null): void {
  const now = Date.now();
  if (now - lastExhaustionSurveyAtMs < SURVEY_AFTER_EXHAUSTION_GAP_MS) return;
  lastExhaustionSurveyAtMs = now;
  void runNetworkSurvey(profileId)
    .then((text) => {
      lastExhaustionSurvey = text;
      for (const line of text.split("\n")) console.info(`[survey] ${line}`);
    })
    .catch((error) => console.warn("[survey] could not run after every transport failed:", sanitizeLog(error)));
}

/** The report's survey: a fresh one, and the one taken when every transport last failed. */
async function networkSurveyForReport(): Promise<string> {
  const fresh = await runNetworkSurvey().catch(
    (error) => `<survey could not run: ${error instanceof Error ? error.message : String(error)}>`
  );
  return lastExhaustionSurvey ? `${fresh}\n\nwhen every transport last failed:\n${lastExhaustionSurvey}` : fresh;
}

async function sniProbeTargets(): Promise<SniProbeTarget[]> {
  try {
    const config = await daemonClient.getConfig();
    // One node answers for the whole network, so probe the one in use.
    const preferred =
      config.profiles.find((profile) => profile.id === lastConnectedProfileId) ??
      config.profiles.find((profile) => profile.tectonic || profile.reality);
    if (!preferred) return [];
    const targets: SniProbeTarget[] = [];
    const node = preferred.tectonic
      ? splitNode(preferred.tectonic.node)
      : preferred.reality
        ? splitNode(preferred.reality.remoteHost)
        : null;
    // REALITY's host is the node's address too, so 443 is probed either way.
    if (node) {
      targets.push({
        host: node.host,
        port: node.port ?? 443,
        pins: preferred.tectonic?.pins ?? []
      });
    }
    if (preferred.reality) {
      targets.push({
        host: preferred.reality.remoteHost,
        port: preferred.reality.remotePort,
        pins: [],
        issuerOnly: true
      });
    }
    return targets;
  } catch {
    return [];
  }
}

function registerConnectionHandlers(): void {
  ipcMain.handle(IPC_CHANNELS.getStatus, async () => {
    const status = await withDaemonRestartOnUnavailable(() => daemonClient.getStatus(), "status", { allowRestart: false });
    const serverId = status.profileId ? serverIdForProfile(status.profileId) : null;
    return serverId ? { ...status, serverId } : status;
  });
  ipcMain.handle(IPC_CHANNELS.connect, async (_event, profileId: unknown) => handleConnectIpc(profileId));
  ipcMain.handle(IPC_CHANNELS.disconnect, async () => {
    userDisconnected = true;
    // Stop any main-process cascade (network recovery, launch auto-connect)
    // so it can't silently reconnect moments after the user's Disconnect.
    cancelAttempt();
    const result = await withDaemonRestartOnUnavailable(
      () => daemonClient.disconnect({ keepKillSwitch: lockdownEnabled, reason: "user" }),
      "disconnect"
    );
    void refreshTrayStatus();
    return result;
  });
  ipcMain.handle(IPC_CHANNELS.getLogs, async (_event, since?: number) =>
    withDaemonRestartOnUnavailable(() => daemonClient.getLogs(since), "logs", { allowRestart: false })
  );
  ipcMain.handle(IPC_CHANNELS.getConfig, async () => {
    const config = await withDaemonRestartOnUnavailable(() => daemonClient.getConfig(), "config", { allowRestart: false });
    return redactConfigForRenderer(config);
  });
  ipcMain.handle(IPC_CHANNELS.setConfig, async (event, profiles: unknown) => {
    if (!event.senderFrame || !event.senderFrame.url.startsWith("file://")) {
      throw new Error("setConfig: untrusted sender");
    }
    const parsed = asProfilePayload(profiles);
    if (!parsed) {
      throw new Error("Invalid profiles payload");
    }
    return withDaemonRestartOnUnavailable(() => daemonClient.setConfig(parsed), "setConfig");
  });
  ipcMain.handle(IPC_CHANNELS.restartDaemon, async () => {
    daemonRecoveryInProgress = true;
    try {
      await daemonProcess.restartElevated(() => {
        daemonRecoveryInProgress = false;
      });
      lastDaemonRestartAttemptAtMs = 0;
      void refreshTrayStatus();
      return { ok: true };
    } catch (error) {
      console.warn("elevated daemon recovery failed", sanitizeLog(error));
      return { ok: false, error: sanitizeLog(error) };
    } finally {
      daemonRecoveryInProgress = false;
    }
  });
  // A macOS account outside the pangeavpn group: Restart service joins it, so say so.
  ipcMain.handle(IPC_CHANNELS.needsAccountSetup, async () => process.platform === "darwin" && daemonTokenUnreadable());
  ipcMain.handle(IPC_CHANNELS.getAppVersion, async () => app.getVersion());

  ipcMain.handle(IPC_CHANNELS.openExternal, async (_event, url: string) => {
    const { shell } = await import("electron");
    if (isSafeExternalUrl(url)) {
      await shell.openExternal(url);
    }
  });

  ipcMain.handle(IPC_CHANNELS.openLogsFolder, async () => {
    const dir = app.getPath("logs");
    const failure = await shell.openPath(dir);
    return failure.length === 0;
  });

  ipcMain.handle(IPC_CHANNELS.sendDiagnostics, async (_event, note: unknown): Promise<DiagnosticsSendResult> => {
    try {
      const payload = await collectDiagnostics({
        appVersion: app.getVersion(),
        platform: process.platform,
        arch: process.arch,
        osRelease: os.release(),
        logDir: app.getPath("logs"),
        appSupportDir: getAppSupportDir(),
        crashDumpsDir: app.getPath("crashDumps"),
        logFileName: LOG_FILE_NAME,
        daemonRing: () => daemonClient.getLogs(0),
        daemonFileLog: () => daemonClient.getFileLogs(),
        daemonCrashLog: () => daemonClient.getCrashLog(),
        daemonStatus: () => daemonClient.getStatus(),
        hostSnapshot:
          process.platform === "win32"
            ? collectWindowsHostSnapshot
            : process.platform === "darwin"
              ? collectDarwinSnapshotWithSniProbe
              : undefined,
        networkSurvey: networkSurveyForReport,
        note: typeof note === "string" ? note : undefined
      });
      // The hub can be unreachable for minutes at a time; keep the report beside
      // the logs so a failed send still leaves something to attach or re-send.
      await spoolDiagnostics(payload, app.getPath("logs")).catch((err) =>
        console.warn("diagnostics: could not spool the report", sanitizeLog(err))
      );
      return await uploadDiagnostics(payload, {
        send: (route, report, signal) => pangeaApiClient.anonymousRequest("POST", route, report, { timeoutMs: 30000, signal })
      });
    } catch (err) {
      console.warn("sendDiagnostics failed", sanitizeLog(err));
      return { ok: false, reason: "unreachable" };
    }
  });
}

function registerAuthHandlers(): void {
  ipcMain.handle(IPC_CHANNELS.authLogin, async (_event, vpnToken: string) => handleAuthLoginIpc(vpnToken));

  ipcMain.handle(IPC_CHANNELS.authLogout, async () => handleAuthLogoutIpc());
  registerBrowserSignInHandlers();

  ipcMain.handle(IPC_CHANNELS.authGetState, async (): Promise<AuthState> => {
    const state = await auth.getAuthState();
    // If authenticated and license key loaded but not yet in API client, restore it
    if (state.authenticated && !pangeaApiClient.getLicenseKey()) {
      const savedKey = await auth.loadLicenseKey().catch(() => null);
      if (savedKey) {
        pangeaApiClient.setLicenseKey(savedKey);
        if (isAppToken(savedKey)) pangeaApiClient.setNamesWrapKey(await auth.loadNamesWrapKey());
      }
    }
    if (!state.authenticated) return state;
    const credential = pangeaApiClient.getLicenseKey() ?? (await auth.loadLicenseKey().catch(() => null));
    return { ...state, signInMethod: signInMethodFor(credential) };
  });
}

function registerTransportSettingsHandlers(): void {
  registerBoolSetting(
    { get: IPC_CHANNELS.getDoh, set: IPC_CHANNELS.setDoh },
    "dohEnabled",
    "DoH setting",
    (enabled) => {
      const value = enabled as boolean;
      pangeaApiClient.setDohEnabled(value);
      return value;
    },
    () => pangeaApiClient.isDohEnabled()
  );

  // settings.json is hand-editable and IPC is callable directly, so this is
  // the authority on the invariant (never zero enabled methods); the UI only reflects it.
  ipcMain.handle(IPC_CHANNELS.setHubMethod, async (_event, method: unknown, enabled: unknown) => {
    const current = pangeaApiClient.getHubMethods();
    if (!isHubMethod(method)) {
      return { methods: current, applied: false };
    }
    const { methods, applied } = applyHubMethod(current, method, enabled === true);
    if (!applied) {
      return { methods: current, applied: false };
    }
    pangeaApiClient.setHubMethods(methods);
    await updateSettings((settings) => {
      // Stamped with the rev, so this deliberate choice is not overwritten by
      // the next default change the way a pre-rev file's would be.
      settings.hubMethods = persistableHubMethods(methods);
      // Drop the keys this replaced so a later downgrade cannot resurrect them.
      delete settings.directIpEnabled;
      delete settings.directIpOnly;
    }, "hubMethods setting");
    return { methods, applied: true };
  });

  registerBoolSetting(
    { get: IPC_CHANNELS.getDeadDrop, set: IPC_CHANNELS.setDeadDrop },
    "deadDrop",
    "dead drop setting",
    (enabled) => {
      const on = enabled === true;
      pangeaApiClient.setDeadDropEnabled(on);
      return on;
    },
    () => pangeaApiClient.getDeadDropEnabled()
  );

  ipcMain.handle(IPC_CHANNELS.getHubMethods, async () => pangeaApiClient.getHubMethods());

  ipcMain.handle(IPC_CHANNELS.getHubStatus, async () => pangeaApiClient.getHubStatus());

  // Probes one method on demand. Rejecting an unknown name rather than
  // defaulting keeps a stray IPC call from starting the daemon's proxy.
  ipcMain.handle(IPC_CHANNELS.testHubMethod, async (_event, method: unknown) => {
    if (!isHubMethod(method)) {
      throw new Error("Unknown hub method");
    }
    return pangeaApiClient.testHubMethod(method);
  });

  registerBoolSetting(
    { get: IPC_CHANNELS.getPostQuantum, set: IPC_CHANNELS.setPostQuantum },
    "postQuantum",
    "postQuantum setting",
    (enabled) => {
      const value = !!enabled;
      pangeaApiClient.setPostQuantumEnabled(value);
      return value;
    },
    () => pangeaApiClient.isPostQuantumEnabled()
  );

  // Returns the stored MTU, which differs from the requested one when it was
  // rejected — the renderer uses that mismatch to flag invalid input.
  registerStoredSetting(
    { get: IPC_CHANNELS.getWireguardMtu, set: IPC_CHANNELS.setWireguardMtu },
    "wireguardMtu",
    "wireguardMtu setting",
    (mtu) => pangeaApiClient.setWireguardMtu(mtu),
    () => pangeaApiClient.getWireguardMtu()
  );

  registerStoredSetting(
    { get: IPC_CHANNELS.getCustomDns, set: IPC_CHANNELS.setCustomDns },
    "customDns",
    "customDns setting",
    (value) => pangeaApiClient.setCustomDns(value),
    () => pangeaApiClient.getCustomDns()
  );

  registerBoolSetting(
    { get: IPC_CHANNELS.getHubInTunnel, set: IPC_CHANNELS.setHubInTunnel },
    "hubInTunnel",
    "hubInTunnel setting",
    (enabled) => {
      pangeaApiClient.setHubInTunnel(enabled === true);
      return pangeaApiClient.getHubInTunnel();
    },
    () => pangeaApiClient.getHubInTunnel()
  );

  ipcMain.handle(IPC_CHANNELS.setPreferredTransport, async (_event, value: "auto" | "tectonic" | "cloak" | "naive" | "reality" | "hysteria2" | "shadowsocks" | "anytls" | "tuic" | "wss" | "cdn" | "cdnws" | "snowflake" | "wireguard") => {
    preferredTransport =
      value === "cloak" ||
      value === "naive" ||
      value === "reality" ||
      value === "hysteria2" ||
      value === "shadowsocks" ||
      value === "tectonic" ||
      value === "anytls" ||
      value === "tuic" ||
      value === "wss" ||
      value === "cdn" ||
      value === "cdnws" ||
      value === "snowflake" ||
      value === "wireguard"
        ? value
        : "auto";
    await updateSettings((settings) => {
      settings.preferredTransport = preferredTransport;
    }, "preferredTransport setting");
  });

  ipcMain.handle(IPC_CHANNELS.getPreferredTransport, async () => preferredTransport);

  registerBoolSetting(
    { get: IPC_CHANNELS.getTransportRace, set: IPC_CHANNELS.setTransportRace },
    "transportRace",
    "transportRace setting",
    (enabled) => {
      transportRaceEnabled = !!enabled;
      return transportRaceEnabled;
    },
    () => transportRaceEnabled
  );

  registerBoolSetting(
    { get: IPC_CHANNELS.getGamingMode, set: IPC_CHANNELS.setGamingMode },
    "gamingMode",
    "gamingMode setting",
    (enabled) => {
      gamingModeEnabled = !!enabled;
      return gamingModeEnabled;
    },
    () => gamingModeEnabled
  );
}

function registerStartupSettingsHandlers(): void {
  registerBoolSetting(
    { get: IPC_CHANNELS.getAllowLan, set: IPC_CHANNELS.setAllowLan },
    "allowLan",
    "allowLan setting",
    (enabled) => {
      allowLanEnabled = !!enabled;
      return allowLanEnabled;
    },
    () => allowLanEnabled
  );

  ipcMain.handle(IPC_CHANNELS.setLaunchAtStartup, async (_event, enabled: boolean) => {
    launchAtStartupEnabled = !!enabled;
    await updateSettings((settings) => {
      settings.launchAtStartup = launchAtStartupEnabled;
    }, "launchAtStartup setting");
    try {
      await applyLoginItem();
    } catch (err) {
      console.warn("Failed to apply login item:", err);
    }
  });

  ipcMain.handle(IPC_CHANNELS.getLaunchAtStartup, async () => {
    // Lockdown and auto-connect force the login item on, so return the stored
    // preference rather than the OS state.
    if (lockdownEnabled || autoConnectEnabled) {
      return launchAtStartupEnabled;
    }
    // Self-heal: re-derive from OS in case the user toggled it elsewhere, and
    // persist the correction so a relaunch doesn't resurrect the stale value.
    try {
      const live = await isLoginItemEnabled();
      if (live !== launchAtStartupEnabled) {
        launchAtStartupEnabled = live;
        await updateSettings((settings) => {
          settings.launchAtStartup = live;
        }, "launchAtStartup setting");
      }
      return live;
    } catch {
      return launchAtStartupEnabled;
    }
  });

  ipcMain.handle(IPC_CHANNELS.setLockdown, async (_event, enabled: boolean) => {
    const previouslyEnabled = lockdownEnabled;
    lockdownEnabled = !!enabled;
    await persistStartupSettings();
    try {
      await applyLoginItem();
    } catch (err) {
      console.warn("Failed to apply login item for lockdown:", err);
    }
    if (!previouslyEnabled && lockdownEnabled) {
      // Sent unconditionally: while connected the daemon only records it as a
      // Lockdown lock, and skipping left Locked:false on disk, cleared as stale.
      try {
        await daemonClient.engageKillSwitch({
          profileId: lastConnectedProfileId ?? undefined,
          allowLAN: allowLanEnabled
        });
      } catch (err) {
        console.warn("Failed to engage kill switch on lockdown on:", err);
      }
    } else if (previouslyEnabled && !lockdownEnabled) {
      try {
        const status = await daemonClient.getStatus();
        if (status.state !== "CONNECTED" && status.state !== "CONNECTING") {
          await daemonClient.clearKillSwitch();
        }
      } catch (err) {
        console.warn("Failed to clear kill switch on lockdown off:", err);
      }
    }
  });

  ipcMain.handle(IPC_CHANNELS.getLockdown, async () => lockdownEnabled);

  ipcMain.handle(IPC_CHANNELS.setAutoConnect, async (_event, enabled: boolean) => {
    autoConnectEnabled = !!enabled;
    if (autoConnectEnabled) userDisconnected = false;
    await persistStartupSettings();
    try {
      await applyLoginItem();
    } catch (err) {
      console.warn("Failed to apply login item for auto-connect:", err);
    }
  });

  ipcMain.handle(IPC_CHANNELS.getAutoConnect, async () => autoConnectEnabled);

  registerBoolSetting(
    { get: IPC_CHANNELS.getNotifications, set: IPC_CHANNELS.setNotifications },
    "notifications",
    "notifications setting",
    (enabled) => {
      notificationsEnabled = !!enabled;
      return notificationsEnabled;
    },
    () => notificationsEnabled
  );

  registerBoolSetting(
    { get: IPC_CHANNELS.getShowInDock, set: IPC_CHANNELS.setShowInDock },
    "showInDock",
    "showInDock setting",
    (enabled) => {
      showInDockEnabled = !!enabled;
      setDockIconVisible(showInDockEnabled);
      return showInDockEnabled;
    },
    () => showInDockEnabled
  );

  registerBoolSetting(
    { get: IPC_CHANNELS.getIconMatchesAccent, set: IPC_CHANNELS.setIconMatchesAccent },
    "iconMatchesAccent",
    "iconMatchesAccent setting",
    (enabled) => {
      iconMatchesAccentEnabled = !!enabled;
      applyDockIcon();
      return iconMatchesAccentEnabled;
    },
    () => iconMatchesAccentEnabled
  );

  ipcMain.handle(IPC_CHANNELS.setIconAccent, async (_event, accent: unknown) => {
    if (!isDockIconAccent(accent)) throw new Error("unknown accent");
    if (accent === iconAccent) return;
    iconAccent = accent;
    applyDockIcon();
    await updateSettings((settings) => {
      settings.iconAccent = iconAccent;
    }, "iconAccent setting");
  });

  registerBoolSetting(
    { get: IPC_CHANNELS.getPanicWipe, set: IPC_CHANNELS.setPanicWipe },
    "panicWipe",
    "panic wipe setting",
    (enabled) => {
      panicWipeEnabled = !!enabled;
      if (!applyPanicShortcut() && panicWipeEnabled) {
        panicWipeEnabled = false;
        throw new Error("the panic wipe shortcut is held by another app");
      }
      return panicWipeEnabled;
    },
    () => panicWipeEnabled && globalShortcut.isRegistered(PANIC_WIPE_ACCELERATOR)
  );

  ipcMain.handle(IPC_CHANNELS.getLastServer, async () => ({
    lastServerId,
    lastProfileId: lastConnectedProfileId,
    lastEntryServerId
  }));

  ipcMain.handle(IPC_CHANNELS.clearLastServer, async () => {
    lastServerId = null;
    lastConnectedProfileId = null;
    lastEntryServerId = null;
    await persistLastConnection();
  });

  ipcMain.handle(IPC_CHANNELS.getMultihop, async () => multihopPrefs);

  ipcMain.handle(IPC_CHANNELS.setMultihop, async (_event, prefs: unknown) => {
    multihopPrefs = normalizeMultihopPrefs(prefs);
    await updateSettings((settings) => {
      settings.multihop = multihopPrefs;
    }, "multihop");
  });

  ipcMain.handle(IPC_CHANNELS.getLocale, async () => localePref);

  ipcMain.handle(IPC_CHANNELS.setLocale, async (_event, locale: string) => {
    // Persist only — the change is applied on next launch (both the renderer
    // and the tray/menu read the locale once at startup).
    localePref = typeof locale === "string" && locale.length > 0 ? locale : "system";
    await updateSettings((settings) => {
      settings.locale = localePref;
    }, "locale setting");
  });

  ipcMain.handle(IPC_CHANNELS.getIsPackaged, async () => app.isPackaged);
}

function registerServerAndDeviceHandlers(): void {
  ipcMain.handle(IPC_CHANNELS.getCachedServers, async () => {
    try {
      const raw = await readStateFile("server-cache.json");
      return sanitizePublicServers(JSON.parse(raw));
    } catch {
      return [];
    }
  });

  ipcMain.handle(IPC_CHANNELS.cacheServers, async (_event, servers: unknown) => {
    if (!Array.isArray(servers) || servers.length > 4096) {
      return;
    }
    const safe = sanitizePublicServers(servers);
    try {
      const dir = await (await import("./platformPaths")).ensureUserStateDir();
      const fs = (await import("node:fs/promises")).default;
      const finalPath = path.join(dir, "server-cache.json");
      const tmpPath = `${finalPath}.tmp-${process.pid}-${Date.now()}`;
      await fs.writeFile(tmpPath, JSON.stringify(safe), "utf8");
      await fs.rename(tmpPath, finalPath);
    } catch (err) {
      console.warn("Failed to persist server cache:", sanitizeLog(err));
    }
  });

  ipcMain.handle(IPC_CHANNELS.getServers, async () => {
    try {
      const servers = await pangeaApiClient.getServers();
      return servers.map(toPublicServerInfo);
    } catch (err) {
      if (err instanceof AuthError) {
        pangeaApiClient.clearCache();
        await auth.logout();
        mainWindow?.webContents.send(IPC_CHANNELS.authInvalidated);
        return [];
      }
      throw err;
    }
  });

  ipcMain.handle(IPC_CHANNELS.rememberAccountNumber, async (_event, accountNumber: unknown) => {
    if (typeof accountNumber !== "string" || accountNumber.trim().length === 0) return;
    await rememberAccountNumberSecret(accountNumber);
  });

  ipcMain.handle(IPC_CHANNELS.getRememberedAccountNumber, async () => {
    try {
      const dir = path.join(app.getPath("appData"), "pangeavpn-desktop");
      const remembered = await readSecret(path.join(dir, "remembered-account.dat"));
      // Never offer a token on the cached-number button, whatever wrote it.
      return remembered && !isAppToken(remembered.trim()) ? remembered : null;
    } catch {
      return null;
    }
  });

  ipcMain.handle(IPC_CHANNELS.getAccountNumber, async (): Promise<AccountNumberResult> => {
    if (!(await auth.getAuthState()).authenticated) return { kind: "none" };
    const credential = await auth.loadLicenseKey();
    if (!credential) return { kind: "none" };
    // A browser sign-in holds its own token, not the account number: say so instead.
    if (isAppToken(credential)) return { kind: "browser" };
    return { kind: "number", value: credential };
  });

  ipcMain.handle(IPC_CHANNELS.clearRememberedAccountNumber, async () => {
    try {
      const dir = path.join(app.getPath("appData"), "pangeavpn-desktop");
      await (await import("node:fs/promises")).default.rm(path.join(dir, "remembered-account.dat"), { force: true });
    } catch {
      // best-effort
    }
  });

  ipcMain.handle(IPC_CHANNELS.listDevices, async () => {
    const devices = await pangeaApiClient.listDevices();
    // Flag our row by pubkey (rename-proof); strip the pubkey from the renderer.
    const myPubkey = pangeaApiClient.identityPubkey;
    return devices.map(({ identityPubkey, ...rest }) => ({
      ...rest,
      isCurrentDevice: Boolean(myPubkey && identityPubkey === myPubkey)
    }));
  });

  ipcMain.handle(IPC_CHANNELS.removeDevice, async (_event, deviceId: string) => {
    await pangeaApiClient.removeDevice(deviceId);
  });

  ipcMain.handle(IPC_CHANNELS.renameDevice, async (_event, deviceId: string, friendlyName: string) => {
    await pangeaApiClient.renameDevice(deviceId, friendlyName);
  });

  ipcMain.handle(IPC_CHANNELS.getSubscription, async () => {
    return pangeaApiClient.getSubscription();
  });

  ipcMain.handle(IPC_CHANNELS.provisionAndConnect, async (_event, serverPlan: unknown, entryServer: unknown) => {
    userDisconnected = false;
    try {
      const result = await provisionAndConnect(normalizeServerPlan(serverPlan), normalizeEntryServer(entryServer));
      void refreshTrayStatus();
      return result;
    } catch (err) {
      if (err instanceof AuthError) {
        pangeaApiClient.clearCache();
        await auth.logout();
        mainWindow?.webContents.send(IPC_CHANNELS.authInvalidated);
        return { ok: false };
      }
      throw err;
    }
  });

  ipcMain.handle(IPC_CHANNELS.cancelConnect, async () => {
    await cancelConnectAttempt();
  });

  ipcMain.handle(IPC_CHANNELS.provisionAndSwitch, async (_event, serverPlan: unknown, entryServer: unknown) => {
    userDisconnected = false;
    try {
      const result = await provisionAndSwitch(normalizeServerPlan(serverPlan), normalizeEntryServer(entryServer));
      void refreshTrayStatus();
      return result;
    } catch (err) {
      if (err instanceof AuthError) {
        pangeaApiClient.clearCache();
        await auth.logout();
        mainWindow?.webContents.send(IPC_CHANNELS.authInvalidated);
        return { ok: false };
      }
      throw err;
    }
  });
}

function assertAppFrame(event: IpcMainInvokeEvent, channel: string): void {
  if (!event.senderFrame || !event.senderFrame.url.startsWith("file://")) {
    throw new Error(`${channel}: untrusted sender`);
  }
}

function boundedStrings(value: unknown, max: number, channel: string): string[] {
  if (!Array.isArray(value) || value.length > max || !value.every((item) => typeof item === "string" && item.length <= 4096)) {
    throw new Error(`${channel}: expected at most ${max} strings`);
  }
  return value as string[];
}

// Electron logs a rejected handler's error to app.log, and daemon bodies or fs errors can quote app paths.
function withoutPaths<T>(pending: Promise<T>, label: string): Promise<T> {
  return pending.catch((error: unknown) => {
    if (error instanceof DaemonHttpError) throw new Error(`${label}: daemon request failed (${error.status})`);
    const code = (error as NodeJS.ErrnoException | null)?.code;
    throw typeof code === "string" ? new Error(`${label}: ${code}`) : error;
  });
}

function registerSplitTunnelHandlers(): void {
  const catalog = createAppCatalog();
  const readConfig = () =>
    withDaemonRestartOnUnavailable(() => daemonClient.getSplitTunnel(), "split tunnel", { allowRestart: false });
  const writer = createSplitTunnelWriter(
    {
      get: readConfig,
      set: (body, current) =>
        withDaemonRestartOnUnavailable(() => daemonClient.setSplitTunnel(body, current), "split tunnel update")
    },
    { platform: process.platform, protect: () => protectRulesFor(process.execPath, process.platform) }
  );

  ipcMain.handle(IPC_CHANNELS.getSplitTunnel, async () => withoutPaths(readConfig(), "getSplitTunnel"));

  ipcMain.handle(IPC_CHANNELS.setSplitTunnelEnabled, async (event, enabled: unknown) => {
    assertAppFrame(event, "setSplitTunnelEnabled");
    if (typeof enabled !== "boolean") throw new Error("setSplitTunnelEnabled: expected a boolean");
    return withoutPaths(writer.setEnabled(enabled), "setSplitTunnelEnabled");
  });

  ipcMain.handle(IPC_CHANNELS.setSplitTunnelApp, async (event, rule: unknown, excluded: unknown) => {
    assertAppFrame(event, "setSplitTunnelApp");
    if (typeof rule !== "string" || rule.length === 0 || rule.length > 4096 || typeof excluded !== "boolean") {
      throw new Error("setSplitTunnelApp: expected a rule and a boolean");
    }
    return withoutPaths(writer.setApp(rule, excluded), "setSplitTunnelApp");
  });

  ipcMain.handle(IPC_CHANNELS.setSplitTunnelCidrs, async (event, text: unknown) => {
    assertAppFrame(event, "setSplitTunnelCidrs");
    if (typeof text !== "string" || text.length > 65536) throw new Error("setSplitTunnelCidrs: expected text");
    return withoutPaths(writer.setCidrs(text), "setSplitTunnelCidrs");
  });

  ipcMain.handle(IPC_CHANNELS.splitTunnelListApps, async (event, options: unknown) => {
    assertAppFrame(event, "listSplitTunnelApps");
    const refresh = typeof options === "object" && options !== null && (options as { refresh?: unknown }).refresh === true;
    return withoutPaths(catalog.list(refresh), "listSplitTunnelApps");
  });

  ipcMain.handle(IPC_CHANNELS.splitTunnelDescribeApps, async (event, rules: unknown) => {
    assertAppFrame(event, "describeSplitTunnelApps");
    return withoutPaths(catalog.describe(boundedStrings(rules, 512, "describeSplitTunnelApps")), "describeSplitTunnelApps");
  });

  ipcMain.handle(IPC_CHANNELS.splitTunnelGetIcons, async (event, keys: unknown) => {
    assertAppFrame(event, "getSplitTunnelIcons");
    return withoutPaths(catalog.icons(boundedStrings(keys, 256, "getSplitTunnelIcons")), "getSplitTunnelIcons");
  });

  ipcMain.handle(IPC_CHANNELS.splitTunnelBrowseApp, async (event) => {
    assertAppFrame(event, "browseSplitTunnelApp");
    if (!mainWindow || nativeDialogOpen) return null;
    nativeDialogOpen = true;
    let picked: string | undefined;
    try {
      const result = await dialog.showOpenDialog(mainWindow, catalog.dialogOptions());
      picked = result.canceled ? undefined : result.filePaths[0];
    } finally {
      nativeDialogOpen = false;
      if (mainWindow?.isVisible()) mainWindow.focus();
    }
    return picked ? withoutPaths(catalog.describePick(picked), "browseSplitTunnelApp") : null;
  });
}

function registerIpcHandlers(): void {
  registerConnectionHandlers();
  registerAuthHandlers();
  registerTransportSettingsHandlers();
  registerStartupSettingsHandlers();
  registerServerAndDeviceHandlers();
  registerSplitTunnelHandlers();
}

type DaemonRetryOptions = {
  allowRestart?: boolean;
};

async function withDaemonRestartOnUnavailable<T>(
  operation: () => Promise<T>,
  action: string,
  options: DaemonRetryOptions = {}
): Promise<T> {
  const allowRestart = options.allowRestart !== false;
  try {
    return await operation();
  } catch (firstError) {
    if (!isDaemonUnavailableError(firstError)) {
      throw firstError;
    }
    const shouldForceRestart = isTokenMissingError(firstError) || isUnauthorizedError(firstError);
    if (!allowRestart && !shouldForceRestart) {
      throw firstError;
    }

    const now = Date.now();
    if (now - lastDaemonRestartAttemptAtMs < daemonRestartBackoffMs) {
      throw firstError;
    }
    lastDaemonRestartAttemptAtMs = now;
    console.warn(`daemon unavailable during ${action}; attempting restart`, firstError);
    await daemonProcess.ensureRunning({
      forceRestart: shouldForceRestart
    });
    return operation();
  }
}

function isDaemonUnavailableError(error: unknown): boolean {
  if (!(error instanceof Error)) {
    return false;
  }

  const message = error.message.toLowerCase();
  return (
    message.includes("fetch failed") ||
    message.includes("failed to fetch") ||
    message.includes("econnrefused") ||
    message.includes("socket hang up") ||
    message.includes("daemon token not found") ||
    message.includes("daemon unauthorized")
  );
}

function isTokenMissingError(error: unknown): boolean {
  if (!(error instanceof Error)) {
    return false;
  }
  return error.message.toLowerCase().includes("daemon token not found");
}

function isUnauthorizedError(error: unknown): boolean {
  if (!(error instanceof Error)) {
    return false;
  }
  return error.message.toLowerCase().includes("daemon unauthorized");
}

async function connectWithRecovery(profileId: string): Promise<OkResponse> {
  const opts = connectionOptions();
  const firstAttempt = await withDaemonRestartOnUnavailable(() => daemonClient.connect(profileId, opts), "connect");
  if (firstAttempt.ok) {
    return firstAttempt;
  }

  if (!(process.platform === "darwin" && app.isPackaged)) {
    return firstAttempt;
  }

  try {
    await daemonProcess.ensureRunning({ forceRestart: true });
    return await daemonClient.connect(profileId, opts);
  } catch (error) {
    console.warn("mac connect recovery failed", error);
    return firstAttempt;
  }
}

// Applies settings.json (hand-editable, so every field is defensively typed)
// onto module state at launch. Mirrors the validation each IPC setter applies.
function applyPersistedSettings(settings: Record<string, unknown>): void {
  // DoH defaults on, so a saved false is the only value that changes anything.
  if (typeof settings.dohEnabled === "boolean") {
    pangeaApiClient.setDohEnabled(settings.dohEnabled);
  }
  // Reads the current shape, and migrates the directIpEnabled/directIpOnly
  // pair it replaced. Always yields at least one enabled method.
  pangeaApiClient.setHubMethods(normalizeHubMethods(settings.hubMethods ?? settings));
  if (settings.allowLan === false) {
    allowLanEnabled = false;
  }
  // Racing defaults on, so a saved false is the only value that changes anything.
  if (settings.transportRace === false) {
    transportRaceEnabled = false;
  }
  gamingModeEnabled = settings.gamingMode === true;
  pangeaApiClient.setPostQuantumEnabled(settings.postQuantum === true);
  // settings.json is hand-editable, so this goes through the same normalizer
  // as IPC input — anything unusable falls back to the default.
  pangeaApiClient.setWireguardMtu(settings.wireguardMtu);
  if (settings.customDns !== undefined) {
    try {
      pangeaApiClient.setCustomDns(settings.customDns);
    } catch {
      // Ignore invalid hand-edited settings and use the VPN server default.
    }
  }
  pangeaApiClient.setHubInTunnel(settings.hubInTunnel === true);
  if (
    settings.preferredTransport === "cloak" ||
    settings.preferredTransport === "naive" ||
    settings.preferredTransport === "reality" ||
    settings.preferredTransport === "hysteria2" ||
    settings.preferredTransport === "shadowsocks" ||
    settings.preferredTransport === "tectonic" ||
    settings.preferredTransport === "anytls" ||
    settings.preferredTransport === "tuic" ||
    settings.preferredTransport === "wss" ||
    settings.preferredTransport === "cdn" ||
    settings.preferredTransport === "cdnws" ||
    settings.preferredTransport === "snowflake" ||
    settings.preferredTransport === "wireguard"
  ) {
    preferredTransport = settings.preferredTransport;
  }
  if (typeof settings.launchAtStartup === "boolean") {
    launchAtStartupEnabled = settings.launchAtStartup;
  }
  // `alwaysConnected` was both settings at once; installs that predate the
  // split inherit it for each until the user changes one.
  const legacyAlwaysConnected =
    typeof settings.alwaysConnected === "boolean" ? settings.alwaysConnected : null;
  if (typeof settings.lockdown === "boolean") {
    lockdownEnabled = settings.lockdown;
  } else if (legacyAlwaysConnected !== null) {
    lockdownEnabled = legacyAlwaysConnected;
  }
  if (typeof settings.autoConnect === "boolean") {
    autoConnectEnabled = settings.autoConnect;
  } else if (legacyAlwaysConnected !== null) {
    autoConnectEnabled = legacyAlwaysConnected;
  }
  if (typeof settings.notifications === "boolean") {
    notificationsEnabled = settings.notifications;
  }
  if (typeof settings.showInDock === "boolean") {
    showInDockEnabled = settings.showInDock;
  }
  if (typeof settings.iconMatchesAccent === "boolean") {
    iconMatchesAccentEnabled = settings.iconMatchesAccent;
  }
  if (isDockIconAccent(settings.iconAccent)) {
    iconAccent = settings.iconAccent;
  }
  panicWipeEnabled = settings.panicWipe === true;
  // Last known good hub IP: the only way to reach the hub once a Lockdown
  // lock is engaged, since the lock permits that IP but blocks DNS and DoH.
  pangeaApiClient.setCachedHubIp(settings.hubIp);
  // Was a single object before every node's credentials were cached, so an
  // existing install still has one to migrate.
  pangeaApiClient.setCachedHubShadowsocks(settings.hubShadowsocks);
  pangeaApiClient.setCachedHubReality(settings.hubReality);
  pangeaApiClient.setCachedHubRoutes(settings.hubRoutes);
  // Edge relays, and the last node list the hub gave us. Both are what stands
  // between a blocked hub and a client with nowhere left to go.
  pangeaApiClient.setCachedFrontedEndpoints(settings.frontedEndpoints);
  // The replay guard travels with the switch: without the last accepted seq a
  // reinstall would accept a stale blob it has already moved past.
  pangeaApiClient.setDeadDropEnabled(settings.deadDrop !== false);
  pangeaApiClient.setDeadDropState(settings.deadDropSeq, settings.deadDropLastAttempt);
  pangeaApiClient.setCachedServers(settings.servers);
  pangeaApiClient.setCachedSubscription(settings.subscription);
  if (typeof settings.lastServerId === "string") {
    lastServerId = settings.lastServerId;
  }
  if (typeof settings.lastProfileId === "string") {
    lastConnectedProfileId = settings.lastProfileId;
  }
  if (typeof settings.lastEntryServerId === "string") {
    lastEntryServerId = settings.lastEntryServerId;
  }
  multihopPrefs = normalizeMultihopPrefs(settings.multihop);
  provisionedProfiles = dropExpired(parseProfileRecords(settings.provisionedProfiles), Date.now());
  if (typeof settings.locale === "string") {
    localePref = settings.locale;
  }
  if (settings.trayHintShown === true) {
    trayHintShown = true;
  }
}

// Lock down navigation, new windows, embeds, permissions, and TLS.
function installSecurityGuards(): void {
  app.on("web-contents-created", (_event, contents) => {
    contents.setWindowOpenHandler(({ url }) => {
      if (isSafeExternalUrl(url)) {
        void shell.openExternal(url);
      }
      return { action: "deny" };
    });
    contents.on("will-navigate", (event, url) => {
      if (!url.startsWith("file://")) {
        event.preventDefault();
      }
    });
    contents.on("will-attach-webview", (event) => {
      event.preventDefault();
    });
  });
  session.defaultSession.setPermissionRequestHandler((_wc, _perm, cb) => cb(false));
  app.on("certificate-error", (event, _wc, _url, _err, _cert, cb) => {
    event.preventDefault();
    cb(false);
  });
}

// Wires pangeaApiClient's resolved/changed events to disk persistence and the
// renderer, and connects it to the daemon for post-quantum keys and the SS proxy.
function wirePangeaApiClient(): void {
  // Registered before the restore below so a first run with no settings file
  // still persists the hub IP once it is learned.
  pangeaApiClient.onHubIp((ip) => void persistHubIp(ip));
  pangeaApiClient.onHubStatusChanged((status) => {
    mainWindow?.webContents.send(IPC_CHANNELS.hubStatusChanged, status);
  });
  pangeaApiClient.onHubShadowsocksResolved((creds) => void persistHubShadowsocks(creds));
  pangeaApiClient.onHubRealityResolved((creds) => void persistHubReality(creds));
  pangeaApiClient.onHubRoutesChanged((routes) => void persistHubRoutes(routes));
  pangeaApiClient.onFrontedEndpointsResolved((endpoints) => void persistFrontedEndpoints(endpoints));
  pangeaApiClient.onDeadDropStateChanged((state) => void persistDeadDropState(state));
  pangeaApiClient.onServersResolved((servers) => void persistServers(servers));
  pangeaApiClient.onSubscriptionResolved((cached) => void persistSubscription(cached));

  // Same split for post-quantum key material: the daemon holds it, the
  // client only carries public halves to and from the hub. Every hub request
  // is sealed with it, so launch-time requests wait for the daemon to start.
  pangeaApiClient.setPostQuantum(daemonClient);
  pangeaApiClient.setDaemonStarted(daemonStarted);

  // The daemon owns the proxy; the client only decides when to ask for it.
  pangeaApiClient.setShadowsocksHubProxy({
    start: async (creds) => {
      try {
        return await daemonClient.startSsProxy(creds);
      } catch (err) {
        console.warn("Failed to start the Shadowsocks hub proxy:", sanitizeLog(err));
        return null;
      }
    },
    stop: async () => {
      try {
        await daemonClient.stopSsProxy();
      } catch {
        // best-effort
      }
    }
  });
  pangeaApiClient.setRealityHubProxy({
    start: async (creds) => {
      try {
        return await daemonClient.startRealityProxy(creds);
      } catch (err) {
        console.warn("Failed to start the REALITY hub proxy:", sanitizeLog(err));
        return null;
      }
    },
    stop: async () => {
      try {
        await daemonClient.stopRealityProxy();
      } catch {
        // best-effort
      }
    }
  });
}

// macOS only. Hidden, the Dock icon and the Cmd+Tab entry go and PangeaVPN
// lives in the menu bar alone; the tray icon is there either way.
function setDockIconVisible(visible: boolean): void {
  const dock = app.dock;
  if (process.platform !== "darwin" || !dock || dock.isVisible() === visible) return;
  // Keep the popover open across the switch when the toggle was flipped in it.
  const refocus = mainWindow?.isVisible() === true;
  dockSwitching = true;
  const settle = () => {
    if (refocus) {
      app.focus({ steal: true });
      mainWindow?.focus();
    }
    setTimeout(() => {
      dockSwitching = false;
    }, 500);
  };
  if (visible) {
    dock
      .show()
      .then(applyDockIcon)
      .catch((err) => console.warn("dock show failed:", sanitizeLog(err)))
      .finally(settle);
  } else {
    dock.hide();
    settle();
  }
}

// The accent icon while matching is on, otherwise the app bundle's own. The
// override lasts while the app runs; macOS shows the bundle icon once it quits.
function applyDockIcon(): void {
  const dock = app.dock;
  if (process.platform !== "darwin" || !dock) return;
  const iconPath = iconMatchesAccentEnabled
    ? getDockIconPath(__dirname, iconAccent)
    : getMacAppIconPath(__dirname);
  if (!iconPath) return;
  const icon = nativeImage.createFromPath(iconPath);
  if (icon.isEmpty()) {
    console.warn(`failed loading dock icon: ${iconPath}`);
    return;
  }
  dock.setIcon(icon);
}

// Only macOS has a global menu bar; elsewhere this is a strip of chrome
// inside the window, which a tray popover has no use for.
function buildApplicationMenu(): void {
  if (process.platform !== "darwin") {
    Menu.setApplicationMenu(null);
    return;
  }
  const appMenu = Menu.buildFromTemplate([
    {
      label: "PangeaVPN",
      submenu: [
        { role: "about" },
        { type: "separator" },
        {
          label: mt("menu.hideWindow"),
          accelerator: "CmdOrCtrl+H",
          click: () => {
            if (!nativeDialogOpen) hideMainWindow();
          }
        },
        { type: "separator" },
        {
          label: mt("menu.quit"),
          accelerator: "CmdOrCtrl+Q",
          click: () => {
            isQuitting = true;
            app.quit();
          }
        }
      ]
    },
    {
      label: mt("menu.edit"),
      submenu: [
        { role: "undo" },
        { role: "redo" },
        { type: "separator" },
        { role: "cut" },
        { role: "copy" },
        { role: "paste" },
        { role: "selectAll" }
      ]
    }
  ]);
  Menu.setApplicationMenu(appMenu);
}

// Ensures the daemon is running and, on first launch with no persisted lock
// state, re-engages Lockdown. Fire-and-forget: boot() does not await this.
// Settles once launch has tried to start the daemon, whether or not it came up.
let markDaemonStarted: () => void = () => {};
const daemonStarted = new Promise<void>((resolve) => {
  markDaemonStarted = resolve;
});

async function runDaemonStartupSequence(): Promise<void> {
  try {
    try {
      await daemonProcess.ensureRunning();
    } finally {
      markDaemonStarted();
    }
    // The daemon outlives the app, so its transport memory has to be dropped
    // here rather than on quit, which a crash or force-kill never reaches.
    try {
      await daemonClient.clearTransportMemory();
    } catch (err) {
      console.warn("failed to clear transport memory on startup", sanitizeLog(err));
    }

    // Covers the case where no lock state was persisted yet; the daemon
    // re-applies persisted locks itself. No-ops if already up or engaged.
    if (!lockdownEnabled) return;
    const status = await daemonClient.getStatus();
    if (status.state !== "CONNECTED" && status.state !== "CONNECTING") {
      await daemonClient.engageKillSwitch({
        profileId: lastConnectedProfileId ?? undefined,
        allowLAN: allowLanEnabled
      });
    }
  } catch (err) {
    console.error("failed to ensure daemon / engage lockdown on startup", sanitizeLog(err));
    // Lockdown could not be confirmed engaged — surface it rather than let
    // the UI keep reporting the kill switch as active while traffic flows.
    if (lockdownEnabled) {
      trayStatusState = "ERROR";
      trayStatusDetail = "lockdown failed to engage";
      updateTrayMenu();
      mainWindow?.webContents.send("lockdown:engage-failed");
    }
  }
}

let panicInProgress = false;

function buildPanicContext(): PanicWipeContext {
  return {
    platform: process.platform,
    isPackaged: app.isPackaged,
    appPid: process.pid,
    homeDir: os.homedir(),
    appDataDir: app.getPath("appData"),
    userDataDir: app.getPath("userData"),
    logsDir: app.getPath("logs"),
    userStateDir: getUserStateDir()
  };
}

function notifyPanic(phase: PanicPhase): void {
  if (!Notification.isSupported()) return;
  const key = phase === "done" ? "panicDone" : phase === "error" ? "panicFailed" : "panicStart";
  try {
    new Notification({ title: mt(`notify.${key}Title`), body: mt(`notify.${key}Body`), silent: true }).show();
  } catch {
    // A failed toast must never block the wipe.
  }
}

// Panic removal: disconnect, lower the kill switch, erase local state, and
// uninstall. Bound to a hardcoded global shortcut, inert until opted in.
async function triggerPanicWipe(): Promise<void> {
  if (panicInProgress) return;
  panicInProgress = true;
  isQuitting = true;
  cancelAttempt();
  await performPanicWipe(buildPanicContext(), {
    lowerLock: async () => {
      try {
        await daemonClient.disconnect({ keepKillSwitch: false, reason: "panic-wipe" });
      } catch (err) {
        console.warn("panic wipe: disconnect failed", sanitizeLog(err));
      }
      try {
        await daemonClient.clearKillSwitch();
      } catch (err) {
        console.warn("panic wipe: clear kill switch failed", sanitizeLog(err));
      }
    },
    requestDaemonUninstall: async (appPid) => {
      await daemonClient.selfUninstall(appPid);
    },
    stopDaemonProcess: () => daemonProcess.stop(),
    removeLoginItem: () => setLoginItemEnabled(false),
    removePath: (target) => fs.rm(target, { recursive: true, force: true }),
    spawnDetached: (file, args) => {
      const child = spawn(file, args, { detached: true, stdio: "ignore", windowsHide: true });
      child.unref();
    },
    notify: (phase) => notifyPanic(phase),
    quit: () => setTimeout(() => app.quit(), 1200),
    logf: (message) => console.warn(message)
  });
}

let panicLastPressAtMs = 0;

// Registers the shortcut only while the setting is on; a second press within the
// window wipes, so a single stray chord never does. False if the chord could not be taken.
function applyPanicShortcut(): boolean {
  try {
    if (!panicWipeEnabled) {
      if (globalShortcut.isRegistered(PANIC_WIPE_ACCELERATOR)) {
        globalShortcut.unregister(PANIC_WIPE_ACCELERATOR);
      }
      return true;
    }
    if (globalShortcut.isRegistered(PANIC_WIPE_ACCELERATOR)) {
      return true;
    }
    const ok = globalShortcut.register(PANIC_WIPE_ACCELERATOR, () => {
      const now = Date.now();
      if (now - panicLastPressAtMs <= PANIC_DOUBLE_PRESS_WINDOW_MS) {
        panicLastPressAtMs = 0;
        void triggerPanicWipe();
        return;
      }
      panicLastPressAtMs = now;
    });
    if (!ok) {
      console.warn(`could not register panic shortcut ${PANIC_WIPE_ACCELERATOR}`);
    }
    return ok;
  } catch (err) {
    console.warn("failed to apply panic shortcut", sanitizeLog(err));
    return false;
  }
}

async function boot(): Promise<void> {
  await app.whenReady();

  // A packaged app's stdout goes nowhere, so tee it to a file support can ask for.
  installConsoleFileSink(app.getPath("logs"));

  // Toasts are attributed to the AUMID's Start Menu shortcut, which only an
  // install has — an unpackaged run must claim electron.exe, not the shipped id.
  app.setAppUserModelId(app.isPackaged ? "com.pangea.pangeavpn" : process.execPath);

  installSecurityGuards();

  wirePangeaApiClient();

  // Restore persisted settings
  try {
    const settings = JSON.parse(await readStateFile("settings.json")) as Record<string, unknown>;
    applyPersistedSettings(settings);
  } catch {
    // no settings file yet
  }

  // Before any window exists. Without LSUIElement the icon still shows while
  // the app launches, which keeps the Dock-on default free of any flicker.
  setDockIconVisible(showInDockEnabled);
  applyDockIcon();

  // Resolve the display locale for the tray/menu (built below). The language
  // is fixed for this run; changing it applies on the next launch.
  setMainLocale(resolveMainLocale(localePref, app.getLocale()));

  // Reconcile OS login-item state with our persisted preference (handles reinstalls).
  try {
    await applyLoginItem();
  } catch (err) {
    console.warn("Failed to reconcile login item:", err);
  }

  const savedKey = await auth.loadLicenseKey().catch(() => null);
  if (savedKey) {
    pangeaApiClient.setLicenseKey(savedKey);
    // A browser sign-in can't derive the device-names wrap key; restore the one it was handed.
    if (isAppToken(savedKey)) pangeaApiClient.setNamesWrapKey(await auth.loadNamesWrapKey());
  }

  // Restore persistent identity keypair (if exists from previous sign-in)
  const identityKeys = await auth.loadIdentityKeyPair().catch(() => null);
  if (identityKeys) {
    pangeaApiClient.identityPubkey = identityKeys.publicKey;
  }

  // Off the startup path: the window must not wait on a hub that may be blocked.
  refreshSubscriptionCache("launch");

  buildApplicationMenu();

  registerIpcHandlers();
  createWindow();
  // A resolver, not a snapshot, so this stays correct across window recreates.
  setupAutoUpdater(
    () => mainWindow,
    {
      ready: () => pangeaApiClient.hubPathReady(),
      fetchLatest: (timeoutMs) =>
        pangeaApiClient.anonymousRequest("GET", latestReleaseRoute(LATEST_ROUTE, app.getVersion()), undefined, { timeoutMs })
    },
    (pkgPath, sha256) => daemonClient.installUpdate(pkgPath, sha256)
  );
  createTray();
  applyPanicShortcut();
  watchDisplayChanges();
  if (!hiddenLaunch) {
    showMainWindow();
  }
  void runDaemonStartupSequence();

  startNetworkWatcher();
  onNetworkChange(() => {
    recoverFromNetworkChange().catch((err) => {
      console.warn("network recovery failed:", sanitizeLog(err));
    });
  });
}

app.on("window-all-closed", () => {
  if (process.platform !== "darwin") {
    app.quit();
  }
});

app.on("activate", () => {
  showMainWindow();
});

// Synchronous and never cancelled: macOS asks the app to quit before a restart
// or shutdown, and preventDefault() here answers no, so macOS reports that
// PangeaVPN interrupted the restart.
app.on("before-quit", () => {
  isQuitting = true;
  stopTrayStatusPolling();
  tray?.destroy();
  tray = null;
  trayDefaultImage = null;
  trayConnectedImage = null;

  // Quitting the app is not Disconnect: the daemon keeps the session and its
  // lock, and a spawned dev daemon leaves both for its next start to resume.
  daemonProcess.stop();
});

// Chromium encrypts its cookie store with a keychain key, and an ad-hoc
// signature cannot hold the ACL, so macOS asks for the password every launch.
if (process.platform === "darwin") {
  app.commandLine.appendSwitch("use-mock-keychain");
}

// Ensure only one instance of the app is running (Windows especially)
const gotTheLock = app.requestSingleInstanceLock();
if (!gotTheLock) {
  app.quit();
} else {
  app.on("second-instance", () => {
    showMainWindow();
  });

  boot().catch((err) => {
    console.error("failed to boot desktop app", err);
  });
}
