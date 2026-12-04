// DOM-state oracle for the native rewrite. It drives the Electron renderer
// (served by apps/desktop/scripts/preview, with its mock bridge) in headless
// Chrome at 640x440 and 1x through the scenarios in
// daemon/desktopcore/ui/testdata/parity/scenarios.json, and at each
// checkpoint records the state of every element: tag, id, classes,
// attributes, inline style, own text, form value and checked state, and the
// focused element. The Go port of the renderer replays the same scenarios and
// must produce the same records.
//
//   node scripts/parity/dom-oracle.mjs [--port=5301] [--only=name1,name2]
//                                      [--out=daemon/desktopcore/ui/testdata/parity]
//
// writes <out>/<scenario>.json for each scenario. The preview server must be
// running (node apps/desktop/scripts/preview/serve.mjs --port=5301).
//
// Each scenario runs in its own browser context, so localStorage starts empty
// (seeded from the scenario's "storage" before any page script runs). t0 is
// Page.loadEventFired; steps run in order, each as its own Runtime.evaluate:
//   {"wait": ms}                 sleep, real time
//   {"checkpoint": name}         snapshot, atMs = ms since t0
//   {"click": sel}               el.click()
//   {"input": sel, "value": v}   el.value = v, "input" event
//   {"change": sel, "value": v}  el.value = v, "input" then "change" events
//   {"key": k, "target"?: sel}   keydown at target, else activeElement or body
//   {"focus": sel}               el.focus()
//   {"pointerdown": sel}         pointerdown event
//
// Snapshot (the Go mirror implements exactly this): pre-order walk from
// <html> (path "html"). A child's path is "#"+id if it has an id, else
// parent path + ">" + localName + "[" + i + "]", where i counts every element
// child; <head> and <script> are skipped (but counted). Each record is
// {path, tag, id?, cls?, attrs?, style?, text?, value?, checked?, svg?}:
// attrs is every attribute but class, style and id in attribute order; style
// is the style attribute split on ";", each non-blank part split at its first
// ":" (no ":" gives value ""), name and value trimmed; text concatenates the
// direct child text nodes that are not blank; value is set on
// input/select/textarea, checked on checkbox/radio inputs. An <svg> element
// is not descended into: svg is the first 16 hex chars of the sha1 of its
// canonical content (text as is, elements as <name attrs>children</name>
// with attributes sorted by name as ` name="raw value"`).
//
// Output: the first checkpoint carries "full", the whole record list; later
// ones carry "changed" (records new or different by path), "removed" (paths
// gone) and, only when the order is not the previous order minus removed
// plus new paths appended, "order" (every path). reconstruct() below reads
// it back, and every file is checked against the snapshots that made it.
import { spawn } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..", "..");
const scenariosFile = path.join(repoRoot, "daemon", "desktopcore", "ui", "testdata", "parity", "scenarios.json");

// Rebuilds every checkpoint's full record list from a fixture.
export function reconstruct(fixture) {
  const out = [];
  let order = [];
  let byPath = new Map();
  for (const cp of fixture.checkpoints) {
    if (cp.full) {
      order = cp.full.map((r) => r.path);
      byPath = new Map(cp.full.map((r) => [r.path, r]));
    } else {
      const removed = new Set(cp.removed);
      const added = cp.changed.filter((r) => !byPath.has(r.path)).map((r) => r.path);
      order = cp.order ?? order.filter((p) => !removed.has(p)).concat(added);
      byPath = new Map(byPath);
      for (const p of removed) byPath.delete(p);
      for (const r of cp.changed) byPath.set(r.path, r);
    }
    out.push({ name: cp.name, atMs: cp.atMs, focus: cp.focus, records: order.map((p) => byPath.get(p)) });
  }
  return out;
}

// Runs in the page.
function snapshotInPage() {
  const SVG = "http://www.w3.org/2000/svg";
  const active = document.activeElement;
  const records = [];
  let focus = null;
  const canon = (node) => {
    let s = "";
    for (const c of node.childNodes) {
      if (c.nodeType === 3) s += c.data;
      else if (c.nodeType === 1) {
        const attrs = [...c.attributes]
          .map((a) => [a.name, a.value])
          .sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0));
        s += "<" + c.localName + attrs.map(([n, v]) => " " + n + '="' + v + '"').join("") + ">" + canon(c) + "</" + c.localName + ">";
      }
    }
    return s;
  };
  const walk = (el, p) => {
    if (el === active) focus = p;
    const rec = { path: p, tag: el.localName };
    if (el.id) rec.id = el.id;
    if (el.classList.length) rec.cls = [...el.classList];
    const attrs = {};
    let anyAttr = false;
    for (const a of el.attributes) {
      if (a.name === "class" || a.name === "style" || a.name === "id") continue;
      attrs[a.name] = a.value;
      anyAttr = true;
    }
    if (anyAttr) rec.attrs = attrs;
    const st = el.getAttribute("style");
    if (st) {
      const style = {};
      let anyStyle = false;
      for (const part of st.split(";")) {
        if (part.trim() === "") continue;
        const i = part.indexOf(":");
        const name = (i < 0 ? part : part.slice(0, i)).trim();
        style[name] = i < 0 ? "" : part.slice(i + 1).trim();
        anyStyle = true;
      }
      if (anyStyle) rec.style = style;
    }
    let text = "";
    for (const n of el.childNodes) if (n.nodeType === 3 && n.data.trim() !== "") text += n.data;
    if (text) rec.text = text;
    const tag = el.localName;
    if (tag === "input" || tag === "select" || tag === "textarea") rec.value = el.value;
    if (tag === "input" && (el.type === "checkbox" || el.type === "radio")) rec.checked = el.checked;
    const isSvg = el.namespaceURI === SVG && tag === "svg";
    if (isSvg) rec.svg = canon(el);
    records.push(rec);
    if (isSvg) return;
    const kids = el.children;
    for (let i = 0; i < kids.length; i++) {
      const c = kids[i];
      if (c.localName === "head" || c.localName === "script") continue;
      walk(c, c.id ? "#" + c.id : p + ">" + c.localName + "[" + i + "]");
    }
  };
  walk(document.documentElement, "html");
  return { records, focus };
}

// Runs in the page; returns an error message or null.
function stepInPage(step) {
  const find = (sel) => {
    const el = document.querySelector(sel);
    if (!el) throw new Error("no element matches " + sel);
    return el;
  };
  try {
    if ("click" in step) find(step.click).click();
    else if ("input" in step) {
      const el = find(step.input);
      el.value = step.value;
      el.dispatchEvent(new Event("input", { bubbles: true }));
    } else if ("change" in step) {
      const el = find(step.change);
      el.value = step.value;
      el.dispatchEvent(new Event("input", { bubbles: true }));
      el.dispatchEvent(new Event("change", { bubbles: true }));
    } else if ("key" in step) {
      const t = step.target ? find(step.target) : document.activeElement || document.body;
      t.dispatchEvent(new KeyboardEvent("keydown", { key: step.key, bubbles: true, cancelable: true }));
    } else if ("focus" in step) find(step.focus).focus();
    else if ("pointerdown" in step) find(step.pointerdown).dispatchEvent(new PointerEvent("pointerdown", { bubbles: true }));
    else throw new Error("unknown step " + JSON.stringify(step));
    return null;
  } catch (e) {
    return String((e && e.message) || e);
  }
}

function delta(prev, cur) {
  const prevJson = new Map(prev.map((r) => [r.path, JSON.stringify(r)]));
  const curPaths = new Set(cur.map((r) => r.path));
  const changed = cur.filter((r) => prevJson.get(r.path) !== JSON.stringify(r));
  const removed = prev.map((r) => r.path).filter((p) => !curPaths.has(p));
  const removedSet = new Set(removed);
  const expected = prev
    .map((r) => r.path)
    .filter((p) => !removedSet.has(p))
    .concat(changed.filter((r) => !prevJson.has(r.path)).map((r) => r.path));
  const order = cur.map((r) => r.path);
  const out = { changed, removed };
  if (expected.length !== order.length || expected.some((p, i) => p !== order[i])) out.order = order;
  return out;
}

// One record (or path) per line, so fixture diffs read well.
function serialize(fixture) {
  const J = JSON.stringify;
  const list = (key, items) =>
    items.length ? `${J(key)}: [\n${items.map((x) => "   " + J(x)).join(",\n")}\n  ]` : `${J(key)}: []`;
  const lines = [
    "{",
    ` "scenario": ${J(fixture.scenario)},`,
    ` "query": ${J(fixture.query)},`,
    ` "storage": ${J(fixture.storage)},`,
    ` "userAgent": ${J(fixture.userAgent)},`
  ];
  if (fixture.error) lines.push(` "error": ${J(fixture.error)},`);
  const cps = fixture.checkpoints.map((cp) => {
    const head = `  {"name": ${J(cp.name)}, "atMs": ${J(cp.atMs)}, "focus": ${J(cp.focus)}, `;
    if (cp.full) return head + list("full", cp.full) + "}";
    const parts = [list("changed", cp.changed), list("removed", cp.removed)];
    if (cp.order) parts.push(list("order", cp.order));
    return head + parts.join(", ") + "}";
  });
  lines.push(cps.length ? ` "checkpoints": [\n${cps.join(",\n")}\n ]` : ` "checkpoints": []`);
  lines.push("}");
  return lines.join("\n") + "\n";
}

// --- Chrome over CDP -------------------------------------------------------

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function launchChrome() {
  const chrome = process.env.CHROME ?? "C:/Program Files/Google/Chrome/Application/chrome.exe";
  const debugPort = 9300 + Math.floor(Math.random() * 500);
  const profile = fs.mkdtempSync(path.join(os.tmpdir(), "parity-dom-oracle-"));
  const proc = spawn(chrome, [
    "--headless=new",
    "--disable-gpu",
    "--hide-scrollbars",
    "--force-device-scale-factor=1",
    "--window-size=640,440",
    "--disable-background-timer-throttling",
    "--disable-renderer-backgrounding",
    "--disable-backgrounding-occluded-windows",
    `--remote-debugging-port=${debugPort}`,
    `--user-data-dir=${profile}`,
    "about:blank"
  ], { stdio: "ignore" });
  let wsUrl;
  for (let i = 0; i < 50 && !wsUrl; i++) {
    try {
      wsUrl = (await (await fetch(`http://127.0.0.1:${debugPort}/json/version`)).json()).webSocketDebuggerUrl;
    } catch {
      await sleep(200);
    }
  }
  if (!wsUrl) throw new Error("chrome did not open a debugging endpoint");

  const ws = new WebSocket(wsUrl);
  await new Promise((r) => ws.addEventListener("open", r, { once: true }));
  let nextId = 1;
  const pending = new Map();
  const listeners = new Set();
  ws.addEventListener("message", (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.id && pending.has(msg.id)) {
      pending.get(msg.id)(msg);
      pending.delete(msg.id);
    } else if (msg.method) {
      for (const l of listeners) l(msg);
    }
  });
  const send = (method, params = {}, sessionId) =>
    new Promise((resolve, reject) => {
      const id = nextId++;
      pending.set(id, (msg) => (msg.error ? reject(new Error(`${method}: ${JSON.stringify(msg.error)}`)) : resolve(msg.result)));
      ws.send(JSON.stringify(sessionId ? { id, method, params, sessionId } : { id, method, params }));
    });
  const close = () => {
    ws.close();
    proc.kill();
    // Chrome lets go of its profile a moment after it exits.
    fs.rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 300 });
  };
  return { send, listeners, close };
}

async function runScenario(cdp, sc, port) {
  const fixture = { scenario: sc.name, query: sc.query, storage: sc.storage ?? null, userAgent: null, checkpoints: [] };
  const snapshots = [];
  const { browserContextId } = await cdp.send("Target.createBrowserContext", { disposeOnDetach: true });
  const { targetId } = await cdp.send("Target.createTarget", { url: "about:blank", browserContextId, width: 640, height: 440 });
  const { sessionId } = await cdp.send("Target.attachToTarget", { targetId, flatten: true });
  const send = (method, params) => cdp.send(method, params, sessionId);

  let navigated = false;
  let onLoad;
  const loaded = new Promise((r) => (onLoad = r));
  const listener = (msg) => {
    if (msg.sessionId !== sessionId) return;
    if (msg.method === "Page.frameNavigated" && !msg.params.frame.parentId && msg.params.frame.url.startsWith("http")) navigated = true;
    else if (msg.method === "Page.loadEventFired" && navigated) onLoad(Date.now());
    else if (msg.method === "Runtime.exceptionThrown") {
      const d = msg.params.exceptionDetails;
      console.warn(`  [${sc.name}] page exception: ${d.exception?.description ?? d.text}`);
    }
  };
  cdp.listeners.add(listener);

  const evaluate = async (expression) => {
    const res = await send("Runtime.evaluate", { expression, returnByValue: true });
    if (res.exceptionDetails) throw new Error(res.exceptionDetails.exception?.description ?? res.exceptionDetails.text);
    return res.result.value;
  };

  try {
    await send("Emulation.setDeviceMetricsOverride", { width: 640, height: 440, deviceScaleFactor: 1, mobile: false });
    await send("Emulation.setFocusEmulationEnabled", { enabled: true });
    await send("Page.enable");
    await send("Runtime.enable");
    if (sc.storage) {
      // Seed once per tab: a reload by the app must not undo what it stored.
      const sets = Object.entries(sc.storage).map(([k, v]) => `localStorage.setItem(${JSON.stringify(k)}, ${JSON.stringify(v)});`).join("");
      await send("Page.addScriptToEvaluateOnNewDocument", {
        source: `if (location.protocol.startsWith("http") && !sessionStorage.getItem("__paritySeeded")) { ${sets} sessionStorage.setItem("__paritySeeded", "1"); }`
      });
    }
    await send("Page.navigate", { url: `http://127.0.0.1:${port}/?${sc.query}` });
    const t0 = await Promise.race([loaded, sleep(20000).then(() => Promise.reject(new Error("page did not load in 20s")))]);
    fixture.userAgent = await evaluate("navigator.userAgent");

    for (const [i, step] of sc.steps.entries()) {
      if ("wait" in step) await sleep(step.wait);
      else if ("checkpoint" in step) {
        const atMs = Math.round(Date.now() - t0);
        const snap = await evaluate(`(${snapshotInPage})()`);
        for (const r of snap.records) if (r.svg !== undefined) r.svg = crypto.createHash("sha1").update(r.svg, "utf8").digest("hex").slice(0, 16);
        const seen = new Set();
        for (const r of snap.records) {
          if (seen.has(r.path)) throw new Error(`step ${i} (checkpoint ${step.checkpoint}): duplicate path ${r.path}`);
          seen.add(r.path);
        }
        const prev = snapshots.at(-1);
        const cp = { name: step.checkpoint, atMs, focus: snap.focus };
        Object.assign(cp, prev ? delta(prev.records, snap.records) : { full: snap.records });
        fixture.checkpoints.push(cp);
        snapshots.push({ name: step.checkpoint, atMs, focus: snap.focus, records: snap.records });
      } else {
        const err = await evaluate(`(${stepInPage})(${JSON.stringify(step)})`);
        if (err) throw new Error(`step ${i} ${JSON.stringify(step)}: ${err}`);
      }
    }
  } catch (e) {
    fixture.error = e.message;
  } finally {
    cdp.listeners.delete(listener);
    await cdp.send("Target.closeTarget", { targetId }).catch(() => {});
    await cdp.send("Target.disposeBrowserContext", { browserContextId }).catch(() => {});
  }
  return { fixture, snapshots };
}

function selfCheck(file, snapshots) {
  const back = reconstruct(JSON.parse(fs.readFileSync(file, "utf8")));
  if (back.length !== snapshots.length) throw new Error(`${file}: ${back.length} checkpoints read back, ${snapshots.length} taken`);
  for (const [i, s] of snapshots.entries()) {
    if (JSON.stringify(back[i]) !== JSON.stringify(s)) throw new Error(`${file}: checkpoint ${s.name} does not read back as recorded`);
  }
}

async function main() {
  const arg = (name) => process.argv.find((a) => a.startsWith(`--${name}=`))?.slice(name.length + 3);
  const port = Number(arg("port") ?? 5301);
  const outDir = arg("out") ? path.resolve(arg("out")) : path.dirname(scenariosFile);
  const only = arg("only")?.split(",").filter(Boolean);
  let scenarios = JSON.parse(fs.readFileSync(scenariosFile, "utf8"));
  if (only) {
    const unknown = only.filter((n) => !scenarios.some((s) => s.name === n));
    if (unknown.length) throw new Error(`unknown scenario(s): ${unknown.join(", ")}`);
    scenarios = scenarios.filter((s) => only.includes(s.name));
  }
  fs.mkdirSync(outDir, { recursive: true });

  const cdp = await launchChrome();
  let failed = 0;
  try {
    for (const sc of scenarios) {
      const started = Date.now();
      const { fixture, snapshots } = await runScenario(cdp, sc, port);
      const file = path.join(outDir, `${sc.name}.json`);
      fs.writeFileSync(file, serialize(fixture));
      selfCheck(file, snapshots);
      const secs = ((Date.now() - started) / 1000).toFixed(1);
      if (fixture.error) {
        failed++;
        console.log(`FAIL ${sc.name}: ${snapshots.length} checkpoint(s) before: ${fixture.error} (${secs}s)`);
      } else {
        console.log(`ok   ${sc.name}: ${snapshots.length} checkpoint(s), ${snapshots.at(-1)?.records.length ?? 0} elements (${secs}s)`);
      }
    }
  } finally {
    cdp.close();
  }
  if (failed) {
    console.log(`${failed} scenario(s) failed`);
    process.exitCode = 1;
  }
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main().catch((e) => {
    console.error(e);
    process.exit(1);
  });
}
