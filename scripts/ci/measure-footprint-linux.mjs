#!/usr/bin/env node
// Measures a PangeaVPN app on Linux while it sits on its first screen, inside
// the X session this is run in (.github/workflows/measure-footprint.yml).
//
//   measure-footprint-linux.mjs <label> <out dir> <app dir> <package file> -- <command> [args]
//
// What is counted is every process whose executable is under <app dir>: all
// of the Electron app (main, zygotes, GPU, network, renderer) or the native
// app's one process. The daemon is installed elsewhere and is not counted.
//
// Memory is the proportional set size (Pss of /proc/<pid>/smaps_rollup): a
// process's private pages plus its share of each shared one, so the sum over
// Electron's processes counts the Chromium binary they share once.
import { spawn, spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";

const argv = process.argv.slice(2);
const split = argv.indexOf("--");
const [label, outDir, appDir, packageFile] = argv.slice(0, split);
const command = argv.slice(split + 1);
if (split < 0 || !label || !outDir || !appDir || !packageFile || !command.length) {
  console.error("usage: measure-footprint-linux.mjs <label> <out dir> <app dir> <package file> -- <command> [args]");
  process.exit(2);
}
const root = fs.realpathSync(appDir) + "/";

const out = (cmd, args) => spawnSync(cmd, args, { encoding: "utf8", maxBuffer: 64 << 20 }).stdout ?? "";
const sleep = (seconds) => spawnSync("sleep", [String(seconds)]);
const median = (values) => {
  const sorted = [...values].sort((a, b) => a - b);
  if (!sorted.length) return 0;
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
};

function pids() {
  const found = [];
  for (const name of fs.readdirSync("/proc")) {
    if (!/^\d+$/.test(name)) continue;
    try {
      if (fs.readlinkSync(`/proc/${name}/exe`).startsWith(root)) found.push(Number(name));
    } catch {
      // Gone, or not ours to read.
    }
  }
  return found;
}

function quit() {
  for (const pid of pids()) try { process.kill(pid, "SIGTERM"); } catch { /* gone */ }
  for (let i = 0; i < 40 && pids().length; i++) sleep(0.25);
  for (const pid of pids()) try { process.kill(pid, "SIGKILL"); } catch { /* gone */ }
  for (let i = 0; i < 20 && pids().length; i++) sleep(0.25);
}

function start() {
  const child = spawn(command[0], command.slice(1), { detached: true, stdio: "ignore" });
  child.unref();
}

const windowUp = () =>
  out("xdotool", ["search", "--onlyvisible", "--name", "^PangeaVPN$"]).trim() !== "" ||
  out("xdotool", ["search", "--onlyvisible", "--class", "(?i)pangeavpn"]).trim() !== "";

const TICK = Number(out("getconf", ["CLK_TCK"]).trim()) || 100;

function sample() {
  const rows = [];
  for (const pid of pids()) {
    try {
      const rollup = fs.readFileSync(`/proc/${pid}/smaps_rollup`, "utf8");
      const field = (name) => Number(new RegExp(`^${name}:\\s+(\\d+) kB`, "m").exec(rollup)?.[1] ?? 0) * 1024;
      const stat = fs.readFileSync(`/proc/${pid}/stat`, "utf8");
      const fields = stat.slice(stat.lastIndexOf(")") + 2).split(" ");
      const cmdline = fs.readFileSync(`/proc/${pid}/cmdline`, "utf8").replaceAll("\0", " ");
      const type = /--type=([a-z-]+)/.exec(cmdline);
      const sub = /--utility-sub-type=([A-Za-z0-9_.]+)/.exec(cmdline);
      rows.push({
        pid,
        kind: type ? (sub ? `${type[1]} (${sub[1]})` : type[1]) : "main",
        pss: field("Pss"),
        rss: field("Rss"),
        // utime + stime, fields 14 and 15 of stat.
        cpu: (Number(fields[11]) + Number(fields[12])) / TICK
      });
    } catch {
      // Gone between the listing and the read.
    }
  }
  const sum = (key) => rows.reduce((total, row) => total + row[key], 0);
  return { at: Date.now(), processes: rows.length, pss: sum("pss"), rss: sum("rss"), cpu: sum("cpu"), rows };
}

fs.mkdirSync(outDir, { recursive: true });

const launchMs = [];
for (let i = 0; i < 5; i++) {
  quit();
  sleep(3);
  const started = Date.now();
  start();
  let ms = null;
  while (Date.now() - started < 45_000) {
    if (windowUp()) { ms = Date.now() - started; break; }
  }
  launchMs.push(ms);
}
console.log(`window mapped after (ms): ${launchMs.join(", ")}`);

// A build that is older than the latest release opens its update notice a
// few seconds in, which the other app, being that release, does not. With
// PANGEA_MEASURE_CLICK="x,y" the notice's close button is clicked, so both
// sit on the same screen.
if (process.env.PANGEA_MEASURE_CLICK) {
  const [x, y] = process.env.PANGEA_MEASURE_CLICK.split(",");
  sleep(25);
  spawnSync("xdotool", ["mousemove", x, y, "click", "1"]);
}
sleep(60);
spawnSync("import", ["-window", "root", path.join(outDir, `linux-${label}.png`)]);
const samples = [];
for (let i = 0; i < 13; i++) {
  if (i) sleep(5);
  samples.push(sample());
}
const first = samples[0];
const last = samples[samples.length - 1];
const files = out("find", [root, "-type", "f"]).split("\n").filter(Boolean);
const installedBytes = files.reduce((total, file) => total + fs.lstatSync(file).size, 0);
const release = /^PRETTY_NAME="?([^"\n]+)/m.exec(fs.readFileSync("/etc/os-release", "utf8"))?.[1] ?? "Linux";
const result = {
  label,
  machine: `${release}, ${os.cpus()[0]?.model ?? "unknown CPU"}, ${os.cpus().length} cores, ${(os.totalmem() / 1024 ** 3).toFixed(1)} GB`,
  installerBytes: fs.statSync(packageFile).size,
  installed: { files: files.length, bytes: installedBytes },
  samples: samples.length,
  processes: median(samples.map((s) => s.processes)),
  pssBytes: median(samples.map((s) => s.pss)),
  residentBytes: median(samples.map((s) => s.rss)),
  idleCpuPercent: Number((100 * (last.cpu - first.cpu) / ((last.at - first.at) / 1000)).toFixed(3)),
  launchMs,
  perProcess: [...last.rows].sort((a, b) => b.pss - a.pss)
};
fs.writeFileSync(path.join(outDir, `linux-${label}.json`), JSON.stringify(result, null, 2) + "\n");
const mb = (bytes) => (bytes / 1024 ** 2).toFixed(1);
console.log(`${label}: ${result.processes} process(es), ${mb(result.pssBytes)} MB proportional, ${mb(result.residentBytes)} MB resident, ${result.idleCpuPercent}% of a core idle, ${mb(installedBytes)} MB in ${files.length} files`);
for (const row of result.perProcess) console.log(`  ${row.kind.padEnd(28)} ${mb(row.pss).padStart(8)} MB proportional`);
quit();
if (!result.processes) {
  console.error("no process of the app was running");
  process.exit(1);
}
