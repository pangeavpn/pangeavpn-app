// Sets a native screen's element boxes (from the app's --dump-layout) against
// the renderer's (from oracle.mjs) and prints every pair that is off by more
// than half a pixel.
//
//   node scripts/parity/compare.mjs <oracle.json> <native.json> <map.json> [--rtl]
//
// map.json pairs a native name (x:Name, or a Tag for repeated elements) with
// a renderer selector: "#id", ".class" (first match), ".class[n]" (n-th) or
// "~div.parent > h1" (the end of the element's path in the oracle dump).
// Repeated native names take "[n]" the same way.
import fs from "node:fs";

const [oracleFile, nativeFile, mapFile] = process.argv.slice(2).filter((a) => !a.startsWith("--"));
const oracle = JSON.parse(fs.readFileSync(oracleFile, "utf8"));
const native = JSON.parse(fs.readFileSync(nativeFile, "utf8").replace(/^﻿/, ""));
const map = JSON.parse(fs.readFileSync(mapFile, "utf8"));
// The renderer's <html dir>: compare.mjs ... --rtl for Arabic and Persian.
const rtl = process.argv.includes("--rtl");

function pick(list, key, match) {
  const m = key.match(/^(.*?)(?:\[(\d+)\])?$/);
  const base = m[1];
  const index = m[2] ? Number(m[2]) : 0;
  return list.filter((b) => match(b, base))[index];
}

const fromOracle = (sel) =>
  pick(oracle, sel, (b, base) =>
    base.startsWith("#")
      ? b.id === base.slice(1)
      : base.startsWith("~")
        ? b.path.endsWith(base.slice(1))
        : (b.cls ?? "").split(/\s+/).includes(base.slice(1))
  );
const fromNative = (name) => pick(native, name, (b, base) => b.name === base);

let worst = 0;
let rows = 0;
for (const [name, sel] of Object.entries(map)) {
  const n = fromNative(name);
  const o = fromOracle(sel);
  // Shown in neither: the element belongs to another state.
  if (!n && !o) continue;
  if (!n || !o) {
    console.log(`${name.padEnd(22)} ${!n ? "missing in native" : ""}${!o ? " missing in renderer" : ""}`);
    continue;
  }
  const d = { x: n.x - o.x, y: n.y - o.y, w: n.w - o.w, h: n.h - o.h };
  // A block of text in the renderer is as wide as its container, a TextBlock
  // as wide as its text, so a narrower native text box is not a difference.
  // Right to left, such a TextBlock hugs the right edge: set the edges there.
  const textual = (o.text !== undefined || n.w === 0) && d.w < 0;
  if (textual && rtl) d.x = n.x + n.w - (o.x + o.w);
  // Right to left, the narrower box hugs the text's right edge instead.
  const fromRight = textual && Math.abs(d.x + d.w) <= 0.5;
  const off = Math.max(
    ...Object.entries(d)
      .filter(([k]) => !(textual && k === "w") && !(fromRight && k === "x"))
      .map(([, v]) => Math.abs(v))
  );
  worst = Math.max(worst, off);
  rows++;
  if (off > 0.5) {
    const f = (v) => (v >= 0 ? "+" : "") + v.toFixed(1);
    console.log(`${name.padEnd(22)} dx ${f(d.x).padStart(6)} dy ${f(d.y).padStart(6)} dw ${f(d.w).padStart(6)} dh ${f(d.h).padStart(6)}   renderer ${o.x},${o.y} ${o.w}x${o.h}`);
  }
}
console.log(`${rows} pairs compared, worst offset ${worst.toFixed(2)}px`);
