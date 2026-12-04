// Electron as main.ts used it. Each call that changes something is recorded
// under the host.Host method the Go port makes for it ({e: "host", call,
// args}); queries answer from the state below and are not recorded (the Go
// port asks the shell differently: one windowState for isVisible/isFocused).
// The OS's own events (blur, a tray click) happen only when a step sends them.
import { EventEmitter } from "node:events";
import { world, later, nextReply, plain, normPath } from "./world.mjs";

const host = (call, ...args) => world.events.push({ e: "host", call, args: plain(args) });

export const screenState = {
  cursor: { x: 1800, y: 1060 },
  displays: [{ id: 1, bounds: { x: 0, y: 0, width: 1920, height: 1080 }, workArea: { x: 0, y: 0, width: 1920, height: 1040 }, scaleFactor: 1 }],
  trayBounds: { x: 1790, y: 1044, width: 24, height: 32 }
};

// ── app ─────────────────────────────────────────────────────

class App extends EventEmitter {
  constructor() {
    super();
    this.isPackaged = true;
    this.commandLine = { appendSwitch() {} };
    this.dock = undefined;
  }
  whenReady() {
    return new Promise((resolve) => setImmediate(resolve));
  }
  requestSingleInstanceLock() {
    return true;
  }
  getPath(name) {
    return world.scenario.paths[name];
  }
  getVersion() {
    return "1.2.3";
  }
  getLocale() {
    return world.scenario.osLocale ?? "en-US";
  }
  setAppUserModelId(id) {
    host("setAppUserModelId", normPath(id));
  }
  focus() {
    host("focusApp");
  }
  quit() {
    host("quit");
  }
}
export const app = new App();

export function installDock() {
  let visible = true;
  app.dock = {
    isVisible: () => visible,
    show() {
      visible = true;
      host("setDockVisible", true);
      return new Promise((resolve) => setImmediate(resolve));
    },
    hide() {
      visible = false;
      host("setDockVisible", false);
    },
    setIcon(image) {
      host("setDockIcon", normPath(image.path));
    }
  };
}

// ── BrowserWindow ───────────────────────────────────────────

export const windowState = { win: null };

export class BrowserWindow extends EventEmitter {
  constructor(opts) {
    super();
    this.visible = false;
    this.focused = false;
    this.minimized = false;
    this.destroyed = false;
    this.position = [opts.x ?? 0, opts.y ?? 0];
    this.webContents = Object.assign(new EventEmitter(), {
      send: (channel, payload) => world.events.push({ e: "push", channel, payload: plain(payload) })
    });
    windowState.win = this;
    const shaped = {
      width: opts.width,
      height: opts.height,
      ...(opts.x !== undefined ? { x: opts.x, y: opts.y } : {}),
      center: opts.center === true,
      frame: opts.frame !== false,
      useContentSize: opts.useContentSize === true,
      resizable: opts.resizable !== false,
      skipTaskbar: opts.skipTaskbar === true,
      alwaysOnTop: opts.alwaysOnTop === true,
      panel: opts.type === "panel",
      ...(opts.icon ? { iconPath: normPath(opts.icon) } : {})
    };
    host("createWindow", shaped);
  }
  loadFile() {
    return Promise.resolve();
  }
  isVisible() {
    return this.visible;
  }
  isFocused() {
    return this.focused;
  }
  isMinimized() {
    return this.minimized;
  }
  isDestroyed() {
    return this.destroyed;
  }
  getPosition() {
    return [...this.position];
  }
  setPosition(x, y) {
    this.position = [x, y];
    host("setWindowPosition", x, y);
  }
  setBounds(r) {
    if (r.x !== undefined) this.position = [r.x, r.y];
    host("setWindowBounds", { x: r.x, y: r.y, width: r.width, height: r.height });
  }
  setOpacity(o) {
    host("setWindowOpacity", Math.round(o * 1e9) / 1e9);
  }
  show() {
    this.visible = true;
    this.focused = true;
    host("showWindow");
  }
  hide() {
    this.visible = false;
    this.focused = false;
    host("hideWindow");
  }
  focus() {
    this.focused = true;
    host("focusWindow");
  }
  restore() {
    this.minimized = false;
    host("restoreWindow");
  }
  setVisibleOnAllWorkspaces(v) {
    host("setVisibleOnAllWorkspaces", v);
  }
}

// The shell's close button. Not prevented, the window goes for good.
export function closeWindow() {
  const win = windowState.win;
  if (!win || win.destroyed) return;
  let prevented = false;
  win.emit("close", { preventDefault: () => (prevented = true) });
  if (prevented) return;
  host("destroyWindow");
  win.destroyed = true;
  win.visible = false;
  win.emit("closed");
  app.emit("window-all-closed");
}

// ── Tray, Menu, nativeImage ─────────────────────────────────

const trayIds = ["status", "detail", null, "connect", "disconnect", null, "window", null, "quit"];

function shapeMenu(template, ids) {
  return template.map((item, i) => {
    if (item.type === "separator") return { enabled: true, separator: true };
    const out = {};
    const id = ids ? ids[i] : item.__id;
    if (id) out.id = id;
    if (item.label) out.label = item.label;
    out.enabled = item.enabled !== false;
    if (item.role) out.role = item.role;
    if (item.accelerator) out.accelerator = item.accelerator;
    if (item.submenu) out.submenu = shapeMenu(item.submenu, null);
    return out;
  });
}

export const Menu = {
  buildFromTemplate(template) {
    return { template };
  },
  setApplicationMenu(menu) {
    if (!menu) {
      host("setApplicationMenu", null);
      return;
    }
    // Labels are translated; assign ids by position (hide window, quit).
    const clickable = menu.template.flatMap((top) => top.submenu ?? []).filter((item) => item.click);
    clickable[0].__id = "hideWindow";
    clickable[1].__id = "quit";
    world.appMenu = { hideWindow: clickable[0].click, quit: clickable[1].click };
    host("setApplicationMenu", shapeMenu(menu.template, null));
  }
};

export const nativeImage = {
  createFromPath(p) {
    const image = {
      path: p,
      isEmpty: () => !p,
      resize: () => image,
      setTemplateImage() {}
    };
    return image;
  }
};

export class Tray extends EventEmitter {
  constructor(image) {
    super();
    world.tray = this;
    host("createTray", normPath(image.path), "");
  }
  setToolTip(text) {
    host("setTrayToolTip", text);
  }
  setImage(image) {
    host("setTrayImage", normPath(image.path));
  }
  setContextMenu(menu) {
    this.menu = menu.template;
    host("setTrayMenu", shapeMenu(menu.template, trayIds));
  }
  getBounds() {
    return screenState.trayBounds;
  }
  destroy() {
    host("destroyTray");
    world.tray = null;
  }
}

export function clickTrayItem(id) {
  const tray = world.tray;
  if (!tray || !tray.menu) return;
  const i = trayIds.indexOf(id);
  tray.menu[i]?.click?.();
}

// ── Notification, globalShortcut, dialog, shell, screen ─────

let notificationSeq = 0;
export class Notification extends EventEmitter {
  static isSupported() {
    return true;
  }
  constructor(opts) {
    super();
    this.opts = opts;
  }
  show() {
    const id = String(++notificationSeq);
    world.notifications.set(id, this);
    host("showNotification", {
      id,
      title: this.opts.title,
      body: this.opts.body,
      silent: this.opts.silent === true,
      ...(this.opts.icon ? { iconPath: normPath(this.opts.icon) } : {})
    });
  }
}

const shortcuts = new Map();
export const globalShortcut = {
  register(accelerator, fn) {
    host("registerShortcut", accelerator);
    const ok = world.scenario.shortcutTaken !== true;
    if (ok) shortcuts.set(accelerator, fn);
    return ok;
  },
  unregister(accelerator) {
    host("unregisterShortcut", accelerator);
    shortcuts.delete(accelerator);
  },
  isRegistered(accelerator) {
    return shortcuts.has(accelerator);
  }
};
export function pressShortcut(accelerator) {
  shortcuts.get(accelerator)?.();
}

export const dialog = {
  showOpenDialog(_win, opts) {
    world.events.push({ e: "host", call: "showOpenDialog", args: plain([opts]) });
    return new Promise((resolve) => setImmediate(() => resolve(nextReply("host.showOpenDialog").value ?? { canceled: true, filePaths: [] })));
  }
};

export const shell = {
  openExternal(url) {
    host("openExternal", url);
    return new Promise((resolve) => setImmediate(resolve));
  },
  openPath(p) {
    host("openPath", normPath(p));
    return new Promise((resolve) => setImmediate(() => resolve(nextReply("host.openPath").value ?? "")));
  }
};

export const screen = Object.assign(new EventEmitter(), {
  getCursorScreenPoint: () => screenState.cursor,
  getPrimaryDisplay: () => screenState.displays[0],
  getAllDisplays: () => screenState.displays
});

// ── ipcMain, session ────────────────────────────────────────

export const ipcMain = {
  handle(channel, fn) {
    if (world.handlers.has(channel)) throw new Error(`Attempted to register a second handler for '${channel}'`);
    world.handlers.set(channel, fn);
  }
};

export const session = {
  defaultSession: {
    setPermissionRequestHandler() {
      host("installSecurityGuards");
    }
  }
};

export default { app, BrowserWindow, Tray, Menu, nativeImage, Notification, globalShortcut, dialog, shell, screen, ipcMain, session };
