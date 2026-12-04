// Layout oracle for the native rewrite. It renders the Electron renderer
// (served by apps/desktop/scripts/preview, with its mock bridge) in headless
// Chrome at 640x440 and 1x, which is Chromium's layout like Electron's. It
// then writes a screenshot and the box of every visible element, so a
// native screen can be checked against the real thing pixel for pixel.
//
//   node scripts/parity/oracle.mjs <query> <out-prefix> [--port=5199]
//        [--eval=<js run after load, e.g. document.getElementById('menuBtn').click()>]
//        [--wait=<ms after the eval, default 1200>] [--theme=light]
//
// writes <out-prefix>.png and <out-prefix>.json. The preview server must be
// running (npm run preview in apps/desktop, or serve.mjs --port=5199).
import { spawn } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const [query = "", outPrefix = "oracle"] = process.argv.slice(2).filter((a) => !a.startsWith("--"));
const flag = (name) => process.argv.find((a) => a.startsWith(`--${name}=`))?.slice(name.length + 3);
const port = Number(flag("port") ?? 5199);
const evalJs = flag("eval");
const evalWait = Number(flag("wait") ?? 1200);
const chrome = process.env.CHROME ?? "C:/Program Files/Google/Chrome/Application/chrome.exe";
const debugPort = 9300 + Math.floor(Math.random() * 500);
const profile = fs.mkdtempSync(path.join(os.tmpdir(), "parity-oracle-"));

const proc = spawn(chrome, [
  "--headless=new",
  "--disable-gpu",
  "--hide-scrollbars",
  "--force-device-scale-factor=1",
  "--window-size=640,440",
  `--remote-debugging-port=${debugPort}`,
  `--user-data-dir=${profile}`,
  "about:blank"
], { stdio: "ignore" });

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function target() {
  for (let i = 0; i < 50; i++) {
    try {
      const list = await (await fetch(`http://127.0.0.1:${debugPort}/json`)).json();
      const page = list.find((t) => t.type === "page");
      if (page) return page.webSocketDebuggerUrl;
    } catch {}
    await sleep(200);
  }
  throw new Error("chrome did not open a debugging target");
}

let nextId = 1;
const pending = new Map();
const ws = new WebSocket(await target());
await new Promise((r) => ws.addEventListener("open", r, { once: true }));
ws.addEventListener("message", (ev) => {
  const msg = JSON.parse(ev.data);
  if (msg.id && pending.has(msg.id)) {
    pending.get(msg.id)(msg);
    pending.delete(msg.id);
  }
});
const send = (method, params = {}) =>
  new Promise((resolve, reject) => {
    const id = nextId++;
    pending.set(id, (msg) => (msg.error ? reject(new Error(JSON.stringify(msg.error))) : resolve(msg.result)));
    ws.send(JSON.stringify({ id, method, params }));
  });

try {
  await send("Emulation.setDeviceMetricsOverride", { width: 640, height: 440, deviceScaleFactor: 1, mobile: false });
  await send("Page.enable");
  await send("Page.navigate", { url: `http://127.0.0.1:${port}/?${query}` });
  // Fonts, the first status poll and the CSS transitions (1.4s drift) settle.
  await sleep(3500);
  if (evalJs) {
    // Clicks and the like, as a user would, before the boxes are read.
    const r = await send("Runtime.evaluate", { expression: `(async () => { ${evalJs} })()`, awaitPromise: true });
    if (r.exceptionDetails) throw new Error("eval failed: " + JSON.stringify(r.exceptionDetails));
    await sleep(evalWait);
  }
  const { result } = await send("Runtime.evaluate", {
    returnByValue: true,
    expression: `(() => {
      const out = [];
      const path = (el) => {
        const parts = [];
        for (let e = el; e && e !== document.body; e = e.parentElement) {
          let p = e.tagName.toLowerCase();
          if (e.id) { parts.unshift(p + "#" + e.id); break; }
          if (e.classList.length) p += "." + [...e.classList].join(".");
          parts.unshift(p);
        }
        return parts.join(" > ");
      };
      for (const el of document.querySelectorAll("body *")) {
        const r = el.getBoundingClientRect();
        if (r.width === 0 && r.height === 0) continue;
        const cs = getComputedStyle(el);
        if (cs.visibility === "hidden" || cs.display === "none") continue;
        const own = [...el.childNodes].filter((n) => n.nodeType === 3).map((n) => n.textContent.trim()).join(" ").trim();
        out.push({
          path: path(el),
          id: el.id || undefined,
          cls: typeof el.className === "string" && el.className ? el.className : undefined,
          x: +r.x.toFixed(2), y: +r.y.toFixed(2), w: +r.width.toFixed(2), h: +r.height.toFixed(2),
          text: own || undefined,
          font: own ? cs.fontFamily + " | " + cs.fontSize + " | " + cs.fontWeight + " | lh " + cs.lineHeight : undefined
        });
      }
      return out;
    })()`
  });
  fs.writeFileSync(`${outPrefix}.json`, JSON.stringify(result.value, null, 1));
  const shot = await send("Page.captureScreenshot", { format: "png" });
  fs.writeFileSync(`${outPrefix}.png`, Buffer.from(shot.data, "base64"));
  console.log(`wrote ${outPrefix}.png and ${outPrefix}.json (${result.value.length} boxes)`);
} finally {
  ws.close();
  proc.kill();
  // Chrome lets go of its profile a moment after it exits.
  fs.rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 300 });
}
