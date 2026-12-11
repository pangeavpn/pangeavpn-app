#!/usr/bin/env node
// Measures the PangeaVPN app installed in /Applications while it sits at
// sign-in: the Electron app and the native one are read the same way, on the
// same machine, by .github/workflows/measure-footprint.yml.
//
//   measure-footprint-macos.mjs <label> <out dir> <pkg> <macos-window-wait>
//
// What is counted is every process running from inside the app bundle, which
// is all of either app (Electron's main, GPU, network and renderer helpers;
// the native app's one) and not the daemon, which runs from
// /Library/Application Support and is the same program under both.
//
// Memory is the physical footprint, the figure Activity Monitor shows as
// "Memory": what the process is charged for, compressed and swapped pages
// included, shared library pages not. Summed over processes it counts
// nothing twice, which resident size would.
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const [label, outDir, pkg, windowWait] = process.argv.slice(2);
if (!label || !outDir || !pkg || !windowWait) {
  console.error("usage: measure-footprint-macos.mjs <label> <out dir> <pkg> <macos-window-wait>");
  process.exit(2);
}
const APP = "/Applications/PangeaVPN.app";
const EXE = `${APP}/Contents/MacOS/PangeaVPN`;

const run = (cmd, args) => spawnSync(cmd, args, { encoding: "utf8", maxBuffer: 64 << 20 });
const out = (cmd, args) => run(cmd, args).stdout ?? "";
const sleep = (seconds) => spawnSync("sleep", [String(seconds)]);
const pids = () => out("pgrep", ["-f", `^${APP}/`]).split("\n").filter(Boolean).map(Number);
const median = (values) => {
  const sorted = [...values].sort((a, b) => a - b);
  if (!sorted.length) return 0;
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
};
const UNIT = { K: 1024, M: 1024 ** 2, G: 1024 ** 3 };

function quit() {
  for (const pid of pids()) run("kill", [String(pid)]);
  for (let i = 0; i < 40 && pids().length; i++) sleep(0.25);
  for (const pid of pids()) run("kill", ["-9", String(pid)]);
  for (let i = 0; i < 20 && pids().length; i++) sleep(0.25);
}

// vmmap's "Physical footprint", else footprint's "Footprint", in bytes.
function footprintOf(pid) {
  let m = /Physical footprint:\s+([\d.]+)([KMG])/.exec(out("sudo", ["vmmap", "-summary", String(pid)]));
  if (m) return Number(m[1]) * UNIT[m[2]];
  m = /Footprint:\s+([\d.]+)\s+([KMG])B/.exec(out("sudo", ["footprint", String(pid)]));
  return m ? Number(m[1]) * UNIT[m[2]] : null;
}

// "1:02.34" or "1:02:03" of ps, in seconds.
function cpuSeconds(text) {
  return text.trim().split(":").reduce((total, part) => total * 60 + Number(part), 0);
}

function sample() {
  const rows = [];
  for (const pid of pids()) {
    const ps = out("ps", ["-o", "rss=,time=,command=", "-p", String(pid)]).trim();
    const m = /^(\d+)\s+(\S+)\s+(.*)$/.exec(ps);
    if (!m) continue;
    const footprint = footprintOf(pid);
    if (footprint == null) continue;
    const type = /--type=([a-z-]+)/.exec(m[3]);
    const sub = /--utility-sub-type=([A-Za-z0-9_.]+)/.exec(m[3]);
    rows.push({
      pid,
      kind: type ? (sub ? `${type[1]} (${sub[1]})` : type[1]) : "main",
      footprint,
      rss: Number(m[1]) * 1024,
      cpu: cpuSeconds(m[2])
    });
  }
  const sum = (key) => rows.reduce((total, row) => total + row[key], 0);
  return { at: Date.now(), processes: rows.length, footprint: sum("footprint"), rss: sum("rss"), cpu: sum("cpu"), rows };
}

fs.mkdirSync(outDir, { recursive: true });

// Launches first, so the figures after them are of an app that has sat
// still: the first start after the install, then four more.
const launchMs = [];
for (let i = 0; i < 5; i++) {
  quit();
  sleep(3);
  const r = run(windowWait, [EXE]);
  const ms = Number((r.stdout ?? "").trim());
  launchMs.push(Number.isFinite(ms) && ms > 0 ? ms : null);
}
console.log(`window on screen after (ms): ${launchMs.join(", ")}`);

sleep(60);
run("screencapture", ["-x", path.join(outDir, `macos-${label}.png`)]);
const samples = [];
for (let i = 0; i < 13; i++) {
  if (i) sleep(5);
  samples.push(sample());
}
fs.writeFileSync(path.join(outDir, `macos-${label}-footprint.txt`), out("sudo", ["footprint", ...pids().map(String)]));

const first = samples[0];
const last = samples[samples.length - 1];
const files = out("find", [APP, "-type", "f"]).split("\n").filter(Boolean);
const installedBytes = files.reduce((total, file) => {
  try { return total + fs.lstatSync(file).size; } catch { return total; }
}, 0);
const result = {
  label,
  machine: `macOS ${out("sw_vers", ["-productVersion"]).trim()}, ${out("sysctl", ["-n", "machdep.cpu.brand_string"]).trim()}, ${os.cpus().length} cores, ${(os.totalmem() / 1024 ** 3).toFixed(1)} GB`,
  installerBytes: fs.statSync(pkg).size,
  installed: { files: files.length, bytes: installedBytes },
  samples: samples.length,
  processes: median(samples.map((s) => s.processes)),
  footprintBytes: median(samples.map((s) => s.footprint)),
  residentBytes: median(samples.map((s) => s.rss)),
  // Of one core, over the minute of samples.
  idleCpuPercent: Number((100 * (last.cpu - first.cpu) / ((last.at - first.at) / 1000)).toFixed(3)),
  launchMs,
  perProcess: [...last.rows].sort((a, b) => b.footprint - a.footprint)
};
fs.writeFileSync(path.join(outDir, `macos-${label}.json`), JSON.stringify(result, null, 2) + "\n");
const mb = (bytes) => (bytes / 1024 ** 2).toFixed(1);
console.log(`${label}: ${result.processes} process(es), ${mb(result.footprintBytes)} MB footprint, ${mb(result.residentBytes)} MB resident, ${result.idleCpuPercent}% of a core idle, ${mb(installedBytes)} MB installed in ${files.length} files`);
for (const row of result.perProcess) console.log(`  ${row.kind.padEnd(28)} ${mb(row.footprint).padStart(8)} MB footprint`);
if (!result.processes) {
  console.error("no process of the app was running");
  process.exit(1);
}
