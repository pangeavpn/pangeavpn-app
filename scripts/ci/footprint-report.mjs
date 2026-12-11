#!/usr/bin/env node
// Prints the readings of measure-footprint.yml as one markdown table per
// platform: footprint-report.mjs <dir of <platform>-<electron|native>.json>
import fs from "node:fs";
import path from "node:path";

const dir = process.argv[2] ?? "footprint";
const read = (name) => {
  try { return JSON.parse(fs.readFileSync(path.join(dir, name), "utf8").replace(/^﻿/, "")); } catch { return null; }
};
const mb = (bytes) => (bytes == null ? "" : `${(bytes / 1024 ** 2).toFixed(1)} MB`);
const median = (values) => {
  const sorted = values.filter((v) => v != null).sort((a, b) => a - b);
  if (!sorted.length) return null;
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
};
const ms = (value) => (value == null ? "" : `${Math.round(value)} ms`);
const memoryOf = (r) => r?.privateWorkingSetBytes ?? r?.footprintBytes ?? r?.pssBytes;
const MEMORY = { windows: "Memory (private working set)", macos: "Memory (physical footprint)", linux: "Memory (proportional set size)" };

for (const platform of ["windows", "macos", "linux"]) {
  const electron = read(`${platform}-electron.json`);
  const native = read(`${platform}-native.json`);
  if (!electron && !native) continue;
  console.log(`### ${platform}\n`);
  console.log(`${(native ?? electron).machine}\n`);
  console.log("| | Electron | Native | Change |");
  console.log("| --- | ---: | ---: | ---: |");
  const row = (name, pick, format) => {
    const a = electron ? pick(electron) : null;
    const b = native ? pick(native) : null;
    const change = a && b != null ? `${b <= a ? "-" : "+"}${Math.abs(100 * (b - a) / a).toFixed(0)}%` : "";
    console.log(`| ${name} | ${a == null ? "" : format(a)} | ${b == null ? "" : format(b)} | ${change} |`);
  };
  row(MEMORY[platform], memoryOf, mb);
  row("Processes", (r) => r.processes, String);
  row("Threads", (r) => r.threads, String);
  row("Idle CPU (of one core)", (r) => r.idleCpuPercent, (v) => `${v}%`);
  row("Window on screen, first start", (r) => r.launchMs?.[0], ms);
  row("Window on screen, median of the next four", (r) => median((r.launchMs ?? []).slice(1)), ms);
  row("Installed size", (r) => r.installed?.bytes, mb);
  row("Installed files", (r) => r.installed?.files, String);
  row("Download", (r) => r.installerBytes, mb);
  console.log("");
  for (const r of [electron, native, read(`${platform}-native-cairo.json`)]) {
    if (!r) continue;
    console.log(`${r.label}: ${mb(memoryOf(r))} in all, ${r.idleCpuPercent}% of a core idle; ${r.perProcess.map((p) => `${p.kind} ${mb(p.privateWorkingSet ?? p.footprint ?? p.pss)}`).join(", ")}\n`);
  }
}
