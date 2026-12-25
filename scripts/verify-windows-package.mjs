// Checks a native Windows package: either the staged install layout or a
// built PangeaVPN-Setup-*.exe (listed and partly unpacked with 7-Zip, which
// reads NSIS installers). It fails when something the installed app or the
// installer's service steps need is missing, a binary is built for the wrong
// architecture or with the wrong Go, or any Electron, Chromium or Node file
// made it in.
//
//   node scripts/verify-windows-package.mjs [--arch x64|arm64] [<installer.exe | staged dir> ...]
//
// With no paths it checks dist/bin/windows/installer/<arch>/*.exe. The arch
// comes from --arch or, for an installer, from its -<arch>.exe suffix.
// scripts/package-windows.mjs runs the same checks on every build.

import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
import { goVersionProblems } from "./lib/windows-go.mjs";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");

// Installed paths, relative to the install directory.
export const REQUIRED_FILES = [
  // the WinUI app and the core it loads
  "PangeaVPN.exe",
  "PangeaVPN.dll",
  "PangeaVPN.deps.json",
  "PangeaVPN.runtimeconfig.json",
  // its resource index and compiled XAML, which a plain publish leaves out
  "PangeaVPN.pri",
  "App.xbf",
  "MainWindow.xbf",
  "pangeacore.dll",
  "Assets/logo-africa.png",
  // self-contained .NET and Windows App SDK
  "hostfxr.dll",
  "hostpolicy.dll",
  "coreclr.dll",
  "System.Private.CoreLib.dll",
  "WinRT.Runtime.dll",
  "Microsoft.WindowsAppRuntime.dll",
  "Microsoft.WindowsAppRuntime.Bootstrap.dll",
  "Microsoft.ui.xaml.dll",
  "Microsoft.UI.Xaml.Controls.pri",
  // what the installer's service steps copy to %ProgramData%\PangeaVPN
  "resources/daemon/PangeaDaemon.exe",
  "resources/daemon/wireguard.dll",
  "resources/daemon/wintun.dll",
  "resources/bin/win/wintun.dll",
  // what the core's resource lookup and the toast registration read
  "resources/build/PangeaVPN.ico",
  "resources/build/PangeaVPN_connected.ico",
  "resources/build/PangeaVPN.png",
  "resources/build/PangeaVPN_connected.png"
];

// Written by the installer itself (the icon Apps & features shows, and the
// uninstaller WriteUninstaller emits), so only in the installer's listing.
const INSTALLER_ONLY_FILES = ["uninstallerIcon.ico", "Uninstall PangeaVPN.exe"];

// Native code that must match the installer's arch. resources/bin/win/wintun.dll
// is left out: the Electron installer shipped the same x64 copy on both
// arches, and nothing loads it (the daemon uses resources/daemon's).
const ARCH_CHECKED = [
  "PangeaVPN.exe",
  "pangeacore.dll",
  "hostfxr.dll",
  "coreclr.dll",
  "Microsoft.WindowsAppRuntime.dll",
  "Microsoft.ui.xaml.dll",
  "resources/daemon/PangeaDaemon.exe",
  "resources/daemon/wireguard.dll",
  "resources/daemon/wintun.dll"
];

// Go binaries, which must come from the arch's own toolchain where it has one.
const GO_BINARIES = ["pangeacore.dll", "resources/daemon/PangeaDaemon.exe"];

// Electron, Chromium and Node: none of it may ship.
const FORBIDDEN_NAMES = new Set(
  [
    "electron.exe",
    "node.exe",
    "node.dll",
    "libnode.dll",
    "chrome_100_percent.pak",
    "chrome_200_percent.pak",
    "resources.pak",
    "icudtl.dat",
    "snapshot_blob.bin",
    "v8_context_snapshot.bin",
    "natives_blob.bin",
    "ffmpeg.dll",
    "libegl.dll",
    "libglesv2.dll",
    "vk_swiftshader.dll",
    "vk_swiftshader_icd.json",
    "vulkan-1.dll",
    "d3dcompiler_47.dll",
    "dxcompiler.dll",
    "dxil.dll",
    "electron_wer.dll",
    "license.electron.txt",
    "licenses.chromium.html",
    "app-update.yml",
    "elevate.exe",
    "package.json"
  ].map((name) => name.toLowerCase())
);
const FORBIDDEN_PATTERNS = [
  /\.asar$/i,
  /(^|\/)app\.asar\.unpacked(\/|$)/i,
  /(^|\/)node_modules(\/|$)/i,
  /\.node$/i,
  /\.pak$/i,
  /^locales\//i,
  /^resources\/app(\/|$)/i,
  /\.pdb$/i
];

const MACHINE = { 0x8664: "x64", 0xaa64: "arm64", 0x14c: "x86", 0x1c4: "arm" };

/** Problems with a staged install layout (empty when it is fine). */
export function verifyStagedLayout(dir, arch) {
  if (!fs.existsSync(dir)) {
    return [`${dir} does not exist`];
  }
  const files = walk(dir).map((file) => toRel(path.relative(dir, file)));
  const problems = [...checkListing(files, REQUIRED_FILES)];
  for (const rel of ARCH_CHECKED) {
    const full = path.join(dir, rel);
    if (fs.existsSync(full)) {
      problems.push(...peMachineProblems(full, arch, rel));
      if (GO_BINARIES.includes(rel)) {
        problems.push(...goVersionProblems(full, arch, rel));
      }
    }
  }
  return problems;
}

/**
 * Problems with a built installer. With stageDir, its listing must also hold
 * exactly the staged files, so nothing was dropped or added on the way.
 */
export function verifyInstaller(installerPath, arch, { sevenZip = resolveSevenZip(), stageDir } = {}) {
  if (!fs.existsSync(installerPath)) {
    return [`${installerPath} does not exist`];
  }
  const listing = run(sevenZip, ["l", "-slt", "-sccUTF-8", installerPath]);
  if (listing.status !== 0) {
    return [`7-Zip could not list ${installerPath}: ${listing.stderr || listing.stdout}`];
  }
  const entries = parseListing(listing.stdout);
  // NSIS files outside $INSTDIR are the installer's own plugins.
  const files = entries.filter((p) => !p.startsWith("$PLUGINSDIR/") && !p.startsWith("$"));
  const problems = checkListing(files, [...REQUIRED_FILES, ...INSTALLER_ONLY_FILES]);

  if (stageDir) {
    const staged = new Set(walk(stageDir).map((file) => toRel(path.relative(stageDir, file)).toLowerCase()));
    const listed = new Set(files.map((p) => p.toLowerCase()));
    const missing = [...staged].filter((p) => !listed.has(p));
    const extra = [...listed].filter((p) => !staged.has(p) && !INSTALLER_ONLY_FILES.some((f) => f.toLowerCase() === p));
    if (missing.length > 0) {
      problems.push(`staged but not in the installer: ${missing.slice(0, 20).join(", ")}${missing.length > 20 ? " ..." : ""}`);
    }
    if (extra.length > 0) {
      problems.push(`in the installer but not staged: ${extra.slice(0, 20).join(", ")}${extra.length > 20 ? " ..." : ""}`);
    }
  }

  // Unpack the native binaries and check what they were built for.
  const scratch = fs.mkdtempSync(path.join(os.tmpdir(), "pangea-verify-"));
  try {
    const wanted = ARCH_CHECKED.filter((rel) => files.some((p) => p.toLowerCase() === rel.toLowerCase()));
    const extract = run(sevenZip, ["x", "-y", `-o${scratch}`, installerPath, ...wanted.map((rel) => rel.replaceAll("/", "\\"))]);
    if (extract.status !== 0) {
      problems.push(`7-Zip could not unpack ${wanted.join(", ")}: ${extract.stderr || extract.stdout}`);
    } else {
      for (const rel of wanted) {
        problems.push(...peMachineProblems(path.join(scratch, rel), arch, rel));
        if (GO_BINARIES.includes(rel)) {
          problems.push(...goVersionProblems(path.join(scratch, rel), arch, rel));
        }
      }
    }
  } finally {
    fs.rmSync(scratch, { recursive: true, force: true });
  }
  return problems;
}

/** The PE machine of a binary, as "x64" / "arm64" / ... */
export function peMachine(file) {
  const fd = fs.openSync(file, "r");
  try {
    const header = Buffer.alloc(4096);
    fs.readSync(fd, header, 0, header.length, 0);
    if (header.readUInt16LE(0) !== 0x5a4d) {
      return null;
    }
    const peOffset = header.readUInt32LE(0x3c);
    if (peOffset + 6 > header.length || header.readUInt32LE(peOffset) !== 0x4550) {
      return null;
    }
    const machine = header.readUInt16LE(peOffset + 4);
    return MACHINE[machine] ?? `0x${machine.toString(16)}`;
  } finally {
    fs.closeSync(fd);
  }
}

export function peMachineProblems(file, arch, label = file) {
  if (!fs.existsSync(file)) {
    return [`${label}: missing`];
  }
  const machine = peMachine(file);
  if (machine !== arch) {
    return [`${label}: built for ${machine ?? "a non-PE format"}, expected ${arch}`];
  }
  return [];
}

export function resolveSevenZip() {
  const candidates = [
    process.env.SEVEN_ZIP,
    path.join(process.env.ProgramFiles ?? "C:\\Program Files", "7-Zip", "7z.exe"),
    "C:\\Program Files (x86)\\7-Zip\\7z.exe"
  ];
  const found = candidates.find((p) => p && fs.existsSync(p));
  if (found) {
    return found;
  }
  const onPath = spawnSync("7z", ["i"], { stdio: "ignore" });
  if (!onPath.error && onPath.status === 0) {
    return "7z";
  }
  throw new Error("7-Zip not found. Install it, put 7z on PATH or set SEVEN_ZIP.");
}

function checkListing(files, required) {
  const problems = [];
  const lower = new Set(files.map((p) => p.toLowerCase()));
  const missing = required.filter((rel) => !lower.has(rel.toLowerCase()));
  if (missing.length > 0) {
    problems.push(`missing: ${missing.join(", ")}`);
  }
  const forbidden = files.filter(
    (rel) => FORBIDDEN_NAMES.has(path.posix.basename(rel).toLowerCase()) || FORBIDDEN_PATTERNS.some((re) => re.test(rel))
  );
  if (forbidden.length > 0) {
    problems.push(`Electron/Node/Chromium or debug files present: ${forbidden.join(", ")}`);
  }
  return problems;
}

// `7z l -slt` prints one blank-line-separated block per entry. Directories
// carry "Folder = +" (NSIS listings may omit it, so a Size is also required).
function parseListing(stdout) {
  const paths = [];
  for (const block of stdout.split(/\r?\n\r?\n/)) {
    const fields = {};
    for (const line of block.split(/\r?\n/)) {
      const match = /^(Path|Size|Folder|Type) = (.*)$/.exec(line);
      if (match) {
        fields[match[1]] = match[2];
      }
    }
    if (!fields.Path || fields.Type || fields.Folder === "+" || fields.Size === undefined) {
      continue;
    }
    paths.push(toRel(fields.Path));
  }
  return paths;
}

function toRel(p) {
  return p.replaceAll("\\", "/");
}

function walk(dir) {
  const out = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      out.push(...walk(full));
    } else {
      out.push(full);
    }
  }
  return out;
}

function run(command, args) {
  return spawnSync(command, args, { encoding: "utf8", maxBuffer: 256 * 1024 * 1024 });
}

function discoverInstallers() {
  const installerRoot = path.join(rootDir, "dist", "bin", "windows", "installer");
  if (!fs.existsSync(installerRoot)) {
    return [];
  }
  return fs
    .readdirSync(installerRoot, { withFileTypes: true })
    .filter((entry) => entry.isDirectory())
    .flatMap((archDir) =>
      fs
        .readdirSync(path.join(installerRoot, archDir.name))
        .filter((name) => name.toLowerCase().endsWith(".exe"))
        .map((name) => path.join(installerRoot, archDir.name, name))
    );
}

function main() {
  const args = process.argv.slice(2);
  const archFlag = args.indexOf("--arch");
  const forcedArch = archFlag !== -1 ? args[archFlag + 1] : null;
  const targets = args.filter((arg, i) => !arg.startsWith("--") && (archFlag === -1 || i !== archFlag + 1));
  const inputs = targets.length > 0 ? targets : discoverInstallers();
  if (inputs.length === 0) {
    console.error("Nothing to verify: no installers under dist/bin/windows/installer.");
    process.exit(1);
  }

  let failed = false;
  for (const input of inputs) {
    const label = path.relative(rootDir, path.resolve(input)) || input;
    const isDir = fs.existsSync(input) && fs.statSync(input).isDirectory();
    const arch = forcedArch ?? /-(x64|arm64)\.exe$/i.exec(input)?.[1]?.toLowerCase();
    if (!arch) {
      console.error(`FAIL ${label}: pass --arch x64|arm64`);
      failed = true;
      continue;
    }
    const problems = isDir ? verifyStagedLayout(input, arch) : verifyInstaller(input, arch);
    if (problems.length > 0) {
      console.error(`FAIL ${label} (${arch}):\n  ${problems.join("\n  ")}`);
      failed = true;
    } else {
      console.log(`OK   ${label} (${arch})`);
    }
  }
  process.exit(failed ? 1 : 0);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
