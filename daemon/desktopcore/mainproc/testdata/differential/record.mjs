// Records how the Electron main process (apps/desktop/src/main/main.ts)
// behaves in every scenario of scenarios.mjs: each Electron call, each call
// to the daemon, the hub client, auth, files and the OS modules, each push
// to the renderer, each IPC reply and each console line, in order, plus the
// files it left. The Go port replays the same scenarios against the same
// fakes and must produce the same record (../../differential_test.go).
//
//   node --no-warnings --import ./daemon/desktopcore/mainproc/testdata/differential/register.mjs \
//        daemon/desktopcore/mainproc/testdata/differential/record.mjs
//
// writes fixtures.json beside this file. Each scenario runs in its own
// process, since main.ts registers its app events once, at import.
import { execFileSync } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import fsp from "node:fs/promises";
import { createRequire, syncBuiltinESMExports } from "node:module";
import os from "node:os";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { scenarios, withDefaults } from "./scenarios.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const mainTs = path.resolve(here, "../../../../../apps/desktop/src/main/main.ts");

if (process.argv.length <= 2) {
  const fixtures = [];
  for (const scenario of scenarios) {
    const out = execFileSync(process.execPath, ["--no-warnings", "--import", pathToFileURL(path.join(here, "register.mjs")).href, fileURLToPath(import.meta.url), scenario.name], {
      encoding: "utf8",
      maxBuffer: 64 * 1024 * 1024
    });
    fixtures.push(JSON.parse(out));
  }
  // One event per line, so a change to main.ts reads as a small diff.
  const text = fixtures
    .map(({ events, ...scenario }) => {
      const head = JSON.stringify(scenario).slice(0, -1);
      return ` ${head},"events":[\n${events.map((e) => `  ${JSON.stringify(e)}`).join(",\n")}\n ]}`;
    })
    .join(",\n");
  fs.writeFileSync(path.join(here, "fixtures.json"), `[\n${text}\n]\n`);
  console.log(`recorded ${fixtures.length} scenarios`);
} else {
  const result = await runScenario(withDefaults(scenarios.find((s) => s.name === process.argv[2])));
  process.stdout.write(JSON.stringify(result));
}

async function runScenario(scenario) {
  const { world, record, installClock, drain, advance, formatPart, plain } = await import("./world.mjs");
  world.scenario = scenario;
  world.auth = structuredClone(scenario.auth);
  world.vfs = new Map(Object.entries(scenario.files ?? {}));
  world.loginItem = scenario.loginItem === true;
  world.networkListeners = [];
  world.apiHooks = {};
  world.notifications = new Map();
  world.appMenu = {};
  world.tray = null;

  const stubs = await import("./stubs.mjs");
  const electron = await import("./stub-electron.mjs");

  // The process as main.ts sees it.
  const output = process.stdout.write.bind(process.stdout);
  // info too: main.ts logs the survey with it, though the app's file sink never wrapped it.
  for (const level of ["log", "info", "warn", "error"]) {
    console[level] = (...parts) => record({ e: "log", level, text: parts.map(formatPart).join(" ") });
  }
  Object.defineProperty(process, "platform", { value: scenario.platform });
  Object.defineProperty(process, "arch", { value: "x64" });
  Object.defineProperty(process, "pid", { value: 4242 });
  process.execPath = "/app/PangeaVPN.exe";
  process.argv = scenario.argv;
  for (const key of Object.keys(process.env)) delete process.env[key];
  Object.assign(process.env, scenario.env);
  os.release = () => "10.0.1";
  os.homedir = () => scenario.paths.home;
  let randomIndex = 0;
  Math.random = () => scenario.random[randomIndex++ % scenario.random.length];
  const realGenerate = crypto.generateKeyPairSync;
  crypto.generateKeyPairSync = (type, ...rest) => {
    if (type !== "x25519") return realGenerate(type, ...rest);
    const der = Buffer.concat([Buffer.from("302e020100300506032b656e04220420", "hex"), Buffer.alloc(32, 0x11)]);
    const privateKey = crypto.createPrivateKey({ key: der, format: "der", type: "pkcs8" });
    return { privateKey, publicKey: crypto.createPublicKey(privateKey) };
  };
  Object.assign(fsp, stubs.fsPromises);
  syncBuiltinESMExports();
  const realRequire = createRequire(import.meta.url);
  globalThis.require = (id) => (id === "electron" ? electron : realRequire(id));
  globalThis.__dirname = "/app/dist/main";
  electron.app.isPackaged = scenario.isPackaged;
  if (scenario.platform === "darwin") electron.installDock();
  installClock();

  await import(pathToFileURL(mainTs).href);
  await drain();

  for (const step of scenario.steps) {
    record({ e: "step", step });
    await runStep(step, { world, record, drain, advance, plain, electron });
  }

  const files = {};
  for (const [p, raw] of [...world.vfs.entries()].sort(([a], [b]) => (a < b ? -1 : 1))) {
    try {
      files[p] = JSON.parse(raw);
    } catch {
      files[p] = raw;
    }
  }
  process.stdout.write = output;
  return { ...scenario, events: world.events, finalFiles: files };
}

async function runStep(step, { world, record, drain, advance, plain, electron }) {
  if (step.parallel) {
    for (const one of step.parallel) sendInvoke(one, { world, record, plain });
    await drain();
    return;
  }
  if (step.invoke) {
    sendInvoke(step, { world, record, plain });
    await drain();
    return;
  }
  if (step.advance !== undefined) {
    await advance(step.advance);
    return;
  }
  if (step.network) {
    for (const fn of world.networkListeners) fn();
    await drain();
    return;
  }
  if (step.loopback !== undefined) {
    world.loopback?.settle.resolve(step.loopback);
    await drain();
    return;
  }
  if (step.hook) {
    world.apiHooks[step.hook]?.(step.value);
    await drain();
    return;
  }
  const win = electron.windowState.win;
  switch (step.event) {
    case "tray.click":
      world.tray?.emit("click");
      break;
    case "tray.menu":
      electron.clickTrayItem(step.id);
      break;
    case "app.menu":
      world.appMenu[step.id]?.();
      break;
    case "window.blur":
      if (win) win.focused = false;
      win?.emit("blur");
      break;
    case "window.show":
    case "window.hide":
      win?.emit(step.event.slice(7));
      break;
    case "window.move":
      win?.emit("move");
      break;
    case "window.close":
      electron.closeWindow();
      break;
    case "notification.click":
      world.notifications.get(step.id)?.emit("click");
      break;
    case "shortcut":
      electron.pressShortcut(step.accelerator);
      break;
    case "app.secondInstance":
      electron.app.emit("second-instance");
      break;
    case "app.activate":
      electron.app.emit("activate");
      break;
    case "app.beforeQuit":
      electron.app.emit("before-quit");
      break;
    case "screen.changed":
      electron.screen.emit("display-metrics-changed");
      break;
    default:
      throw new Error(`unknown step ${JSON.stringify(step)}`);
  }
  await drain();
}

// An IPC invoke arriving: the handler runs now, its reply is recorded when
// its promise settles.
function sendInvoke(step, { world, record, plain }) {
  const channel = step.invoke;
  const handler = world.handlers.get(channel);
  if (!handler) {
    record({ e: "reply", channel, error: `Error invoking remote method '${channel}': Error: No handler registered for '${channel}'` });
    return;
  }
  const event = { senderFrame: { url: "file:///app/dist/renderer/index.html" } };
  let pending;
  try {
    pending = Promise.resolve(handler(event, ...(step.args ?? [])));
  } catch (err) {
    pending = Promise.reject(err);
  }
  pending.then(
    (value) => record({ e: "reply", channel, value: plain(value) }),
    (err) => record({ e: "reply", channel, error: `Error invoking remote method '${channel}': ${String(err)}` })
  );
}
