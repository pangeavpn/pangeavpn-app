// Builds the native Windows installers: PangeaVPN-Setup-<version>-<arch>.exe.
//
//   node scripts/package-windows.mjs [--arch x64|arm64|x64,arm64] [--skip-build]
//
// Per arch it builds the daemon (scripts/build-daemon.mjs) and pangeacore.dll
// (scripts/build-core.mjs), publishes the WinUI app self-contained, stages the
// install layout, verifies it, and compiles apps/desktop-windows/installer/
// pangeavpn.nsi with plain makensis. --skip-build reuses daemon/bin, the
// native/<arch> DLL and an existing publish, for iterating on the installer.
//
// Output:
//   dist/installers/PangeaVPN-Setup-<version>-<arch>.exe
//   dist/bin/windows/installer/<arch>/PangeaVPN-Setup-<version>-<arch>.exe  (CI uploads these)
//   dist/bin/windows/daemon/{PangeaDaemon,wireguard,wintun}-<arch>.*
//   dist/bin/windows/manifest.json
//
// The installed layout keeps electron-builder's resources\ tree, which the
// core (platform.Host: ResourcesPath = <exe dir>\resources) and the installer's
// service steps read:
//   PangeaVPN.exe, pangeacore.dll, .NET + Windows App SDK runtime   (dotnet publish)
//   resources\daemon\PangeaDaemon.exe, wireguard.dll, wintun.dll
//   resources\bin\win\wintun.dll
//   resources\build\PangeaVPN.ico, PangeaVPN_connected.ico, PangeaVPN.png, PangeaVPN_connected.png
//
// Toolchain: Go (+ goversioninfo for the daemon), a mingw C compiler per arch
// for cgo (CC_AMD64 / CC_ARM64, else <triple>-clang or -gcc found on PATH),
// the .NET SDK, 7-Zip, and NSIS. NSIS is electron-builder's own pinned bundle
// (NSIS 3.04 plus the StdUtils and WinShell plugins it used), downloaded once
// and checked against electron-builder's SHA-256; PANGEA_NSIS_DIR and
// PANGEA_NSIS_PLUGINS_DIR point at local copies instead.

import { spawnSync } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
import { peMachineProblems, resolveSevenZip, verifyInstaller, verifyStagedLayout } from "./verify-windows-package.mjs";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const desktopDir = path.join(rootDir, "apps", "desktop");
const winAppDir = path.join(rootDir, "apps", "desktop-windows");
const csproj = path.join(winAppDir, "PangeaVPN", "PangeaVPN.csproj");
const nsiScript = path.join(winAppDir, "installer", "pangeavpn.nsi");
const daemonBin = path.join(rootDir, "daemon", "bin");

// Artwork and icons electron-builder packed, from where they live today.
const art = {
  // win.icon / nsis.installerIcon / uninstallerIcon / installerHeaderIcon
  appIcon: path.join(desktopDir, "built", "pangeavpn.ico"),
  connectedIcon: path.join(desktopDir, "build", "PangeaVPN_connected.ico"),
  png: path.join(desktopDir, "build", "PangeaVPN.png"),
  connectedPng: path.join(desktopDir, "build", "PangeaVPN_connected.png"),
  header: path.join(desktopDir, "build", "installerHeader.bmp"),
  sidebar: path.join(desktopDir, "build", "installerSidebar.bmp"),
  // electron-builder's win.extraResources "resources/bin/win" -> "bin/win"
  binWin: path.join(desktopDir, "resources", "bin", "win")
};

// electron-builder's default NSIS toolset ("0.0.0"): the bundles and SHA-256s
// from app-builder-lib/out/toolsets/windows.js.
const NSIS_BUNDLE = {
  name: "nsis-3.0.4.1",
  url: "https://github.com/electron-userland/electron-builder-binaries/releases/download/nsis-3.0.4.1/nsis-3.0.4.1.7z",
  sha256: "9877df902530f96357d13a7a31ae2b9df67f48b11ffc9a1700a7c961574ec5fa"
};
const NSIS_RESOURCES = {
  name: "nsis-resources-3.4.1",
  url: "https://github.com/electron-userland/electron-builder-binaries/releases/download/nsis-resources-3.4.1/nsis-resources-3.4.1.7z",
  sha256: "593a9a92ef958321293ac6a2ee61e64bf1bd543142a5bd6b3d310709cc924103"
};

const allTargets = [
  { arch: "x64", goArch: "amd64", rid: "win-x64", platform: "x64", triple: "x86_64-w64-mingw32" },
  { arch: "arm64", goArch: "arm64", rid: "win-arm64", platform: "ARM64", triple: "aarch64-w64-mingw32" }
];

if (process.platform !== "win32") {
  console.error("package-windows must run on Windows.");
  process.exit(1);
}

const skipBuild = process.argv.includes("--skip-build");
const targets = selectTargets();
const version = JSON.parse(fs.readFileSync(path.join(desktopDir, "package.json"), "utf8")).version;
const versionWin = windowsVersion(version);
const copyright = `Copyright © ${new Date().getFullYear()} Pangea`;

const sevenZip = resolveSevenZip();
const nsis = await resolveNsis();
const dotnet = resolveDotnet();

const outDir = path.join(rootDir, "dist", "installers");
const binOut = path.join(rootDir, "dist", "bin", "windows");
fs.rmSync(binOut, { recursive: true, force: true });
fs.mkdirSync(outDir, { recursive: true });
fs.mkdirSync(path.join(binOut, "daemon"), { recursive: true });

const artifacts = [];
for (const target of targets) {
  console.log(`\n--- Windows ${target.arch} (${version}) ---`);
  // dist/windows/<arch>/{publish,app}; PANGEA_WINDOWS_WORK_DIR moves it, e.g.
  // when a running copy of the staged app holds the default one open.
  const workDir = path.resolve(rootDir, process.env.PANGEA_WINDOWS_WORK_DIR ?? path.join("dist", "windows"), target.arch);
  const publishDir = path.join(workDir, "publish");
  const stageDir = path.join(workDir, "app");

  if (!skipBuild) {
    buildDaemon(target);
    buildCore(target);
    publishApp(target, publishDir);
  }
  stage(target, publishDir, stageDir);

  const problems = verifyStagedLayout(stageDir, target.arch);
  if (problems.length > 0) {
    fail(`staged layout for ${target.arch} is wrong:\n  ${problems.join("\n  ")}`);
  }

  const installerName = `PangeaVPN-Setup-${version}-${target.arch}.exe`;
  const installerPath = path.join(outDir, installerName);
  fs.rmSync(installerPath, { force: true });
  compileInstaller(target, stageDir, installerPath);

  const installerProblems = verifyInstaller(installerPath, target.arch, { sevenZip, stageDir });
  if (installerProblems.length > 0) {
    fail(`${installerName} failed verification:\n  ${installerProblems.join("\n  ")}`);
  }
  console.log(`built ${path.relative(rootDir, installerPath)}`);

  artifacts.push(copyArtifact(installerPath, path.join(binOut, "installer", target.arch, installerName), "installer", target));
  artifacts.push(copyArtifact(path.join(daemonBin, "PangeaDaemon.exe"), path.join(binOut, "daemon", `PangeaDaemon-${target.arch}.exe`), "daemon", target));
  artifacts.push(copyArtifact(path.join(daemonBin, "wireguard.dll"), path.join(binOut, "daemon", `wireguard-${target.arch}.dll`), "daemon-runtime", target));
  artifacts.push(copyArtifact(path.join(daemonBin, "wintun.dll"), path.join(binOut, "daemon", `wintun-${target.arch}.dll`), "daemon-runtime", target));
}

const manifestPath = path.join(binOut, "manifest.json");
fs.writeFileSync(
  manifestPath,
  `${JSON.stringify({ generatedAt: new Date().toISOString(), platform: "windows", version, targets: targets.map((t) => t.arch), artifacts }, null, 2)}\n`
);
console.log(`\npackage-windows completed. Manifest: ${path.relative(rootDir, manifestPath)}`);

// --- build steps ------------------------------------------------------------

function buildDaemon(target) {
  // build-daemon.mjs reads GOARCH and stages the matching wireguard/wintun DLLs.
  run(process.execPath, [path.join(rootDir, "scripts", "build-daemon.mjs")], {
    env: { ...process.env, GOOS: "windows", GOARCH: target.goArch }
  });
  assertPeMachine(path.join(daemonBin, "PangeaDaemon.exe"), target.arch);
}

function buildCore(target) {
  const env = { ...process.env, GOOS: "windows", GOARCH: target.goArch };
  const cc = resolveCCompiler(target);
  if (cc) {
    env.CC = cc;
    console.log(`pangeacore: CC=${cc}`);
  }
  run(process.execPath, [path.join(rootDir, "scripts", "build-core.mjs"), "--arch", target.goArch], { env });
}

function publishApp(target, publishDir) {
  fs.rmSync(publishDir, { recursive: true, force: true });
  run(dotnet, [
    "publish",
    csproj,
    "-c",
    "Release",
    "-r",
    target.rid,
    `-p:Platform=${target.platform}`,
    "--self-contained",
    "true",
    "-o",
    publishDir,
    "-nologo",
    // The exe's version resource and icon, as electron-builder stamped the
    // Electron exe (rcedit): same company, product, description, copyright.
    `-p:Version=${version}`,
    `-p:AssemblyVersion=${versionWin}`,
    `-p:FileVersion=${versionWin}`,
    `-p:InformationalVersion=${version}`,
    "-p:IncludeSourceRevisionInInformationalVersion=false",
    "-p:Company=Pangea",
    "-p:Product=PangeaVPN",
    "-p:AssemblyTitle=PangeaVPN",
    `-p:Copyright=${copyright}`,
    `-p:ApplicationIcon=${art.appIcon}`,
    // No symbols in the installer, as the Electron one had none.
    "-p:DebugType=None",
    "-p:DebugSymbols=false"
  ], { env: { ...process.env, DOTNET_CLI_TELEMETRY_OPTOUT: "1", DOTNET_NOLOGO: "1" } });
}

function stage(target, publishDir, stageDir) {
  if (!fs.existsSync(path.join(publishDir, "PangeaVPN.exe"))) {
    fail(`no published app in ${publishDir}; run without --skip-build first`);
  }
  fs.rmSync(stageDir, { recursive: true, force: true });
  fs.cpSync(publishDir, stageDir, { recursive: true });
  for (const pdb of walk(stageDir).filter((file) => file.toLowerCase().endsWith(".pdb"))) {
    fs.rmSync(pdb);
  }

  const resources = path.join(stageDir, "resources");
  copyInto(path.join(daemonBin, "PangeaDaemon.exe"), path.join(resources, "daemon", "PangeaDaemon.exe"));
  copyInto(path.join(daemonBin, "wireguard.dll"), path.join(resources, "daemon", "wireguard.dll"));
  copyInto(path.join(daemonBin, "wintun.dll"), path.join(resources, "daemon", "wintun.dll"));
  for (const name of fs.readdirSync(art.binWin)) {
    if (!name.startsWith(".")) {
      copyInto(path.join(art.binWin, name), path.join(resources, "bin", "win", name));
    }
  }
  copyInto(art.appIcon, path.join(resources, "build", "PangeaVPN.ico"));
  copyInto(art.connectedIcon, path.join(resources, "build", "PangeaVPN_connected.ico"));
  copyInto(art.png, path.join(resources, "build", "PangeaVPN.png"));
  copyInto(art.connectedPng, path.join(resources, "build", "PangeaVPN_connected.png"));
}

function compileInstaller(target, stageDir, installerPath) {
  // electron-builder's ESTIMATED_SIZE: the unpacked app, in KiB.
  const sizeKiB = Math.round(walk(stageDir).reduce((sum, file) => sum + fs.statSync(file).size, 0) / 1024);
  const defines = {
    VERSION: version,
    VERSION_WIN: versionWin,
    ARCH: target.arch,
    APP_DIR: stageDir,
    OUT_FILE: installerPath,
    PLUGINS_DIR: nsis.pluginsDir,
    INSTALLER_ICON: art.appIcon,
    HEADER_BMP: art.header,
    SIDEBAR_BMP: art.sidebar,
    COPYRIGHT: copyright,
    ESTIMATED_SIZE: String(sizeKiB)
  };
  const args = ["-V2", "-WX", "-INPUTCHARSET", "UTF8"];
  for (const [name, value] of Object.entries(defines)) {
    args.push(`-D${name}=${value}`);
  }
  args.push(nsiScript);
  run(nsis.makensis, args, { env: { ...process.env, NSISDIR: nsis.dir } });
  if (!fs.existsSync(installerPath)) {
    fail(`makensis did not write ${installerPath}`);
  }
}

// --- toolchain --------------------------------------------------------------

function resolveCCompiler(target) {
  const override = process.env[`CC_${target.goArch.toUpperCase()}`];
  if (override) {
    return override;
  }
  for (const name of [`${target.triple}-clang.exe`, `${target.triple}-gcc.exe`]) {
    const found = findOnPath(name);
    if (found) {
      return found;
    }
  }
  // A native build can use whatever gcc is on PATH; a cross build cannot.
  const hostArch = process.arch === "arm64" ? "arm64" : "amd64";
  if (target.goArch === hostArch && process.env.CC) {
    return null;
  }
  if (target.goArch === hostArch && findOnPath("gcc.exe")) {
    return null;
  }
  fail(
    `no C compiler for ${target.goArch} cgo: set CC_${target.goArch.toUpperCase()} or put ${target.triple}-clang ` +
      "(llvm-mingw) on PATH"
  );
}

async function resolveNsis() {
  const dirOverride = process.env.PANGEA_NSIS_DIR;
  const pluginsOverride = process.env.PANGEA_NSIS_PLUGINS_DIR;
  const dir = dirOverride ?? (await fetchToolset(NSIS_BUNDLE));
  const pluginsDir = pluginsOverride ?? path.join(await fetchToolset(NSIS_RESOURCES), "plugins", "x86-unicode");
  const makensis = [path.join(dir, "Bin", "makensis.exe"), path.join(dir, "makensis.exe")].find((p) => fs.existsSync(p));
  if (!makensis) {
    fail(`makensis.exe not found under ${dir}`);
  }
  for (const plugin of ["StdUtils.dll", "WinShell.dll"]) {
    if (!fs.existsSync(path.join(pluginsDir, plugin))) {
      fail(`NSIS plugin ${plugin} not found in ${pluginsDir}`);
    }
  }
  return { dir, makensis, pluginsDir };
}

// Downloads and unpacks a pinned electron-builder-binaries archive once, into
// %LOCALAPPDATA%\pangeavpn-build\<name>.
async function fetchToolset({ name, url, sha256 }) {
  const cacheRoot = path.join(process.env.LOCALAPPDATA ?? os.tmpdir(), "pangeavpn-build");
  const dest = path.join(cacheRoot, name);
  const marker = path.join(dest, ".sha256");
  if (fs.existsSync(marker) && fs.readFileSync(marker, "utf8").trim() === sha256) {
    return dest;
  }
  console.log(`downloading ${url}`);
  const response = await fetch(url, { redirect: "follow" });
  if (!response.ok) {
    fail(`download of ${url} failed: HTTP ${response.status}`);
  }
  const bytes = Buffer.from(await response.arrayBuffer());
  const actual = crypto.createHash("sha256").update(bytes).digest("hex");
  if (actual !== sha256) {
    fail(`${name}: SHA-256 ${actual} does not match the pinned ${sha256}`);
  }
  fs.mkdirSync(cacheRoot, { recursive: true });
  const temp = fs.mkdtempSync(path.join(cacheRoot, `${name}-`));
  try {
    const archive = path.join(temp, `${name}.7z`);
    fs.writeFileSync(archive, bytes);
    const unpacked = path.join(temp, "x");
    run(sevenZip, ["x", "-y", `-o${unpacked}`, archive], { stdio: "ignore" });
    fs.writeFileSync(path.join(unpacked, ".sha256"), sha256);
    fs.rmSync(dest, { recursive: true, force: true });
    fs.renameSync(unpacked, dest);
  } finally {
    fs.rmSync(temp, { recursive: true, force: true });
  }
  return dest;
}

function resolveDotnet() {
  const candidates = [findOnPath("dotnet.exe"), path.join(process.env.ProgramFiles ?? "C:\\Program Files", "dotnet", "dotnet.exe")];
  const found = candidates.find((p) => p && fs.existsSync(p));
  if (!found) {
    fail("dotnet not found: install the .NET SDK the csproj targets");
  }
  return found;
}

// --- helpers ----------------------------------------------------------------

function selectTargets() {
  const flag = process.argv.indexOf("--arch");
  const raw = flag !== -1 ? process.argv[flag + 1] : process.env.PANGEA_BUILD_ARCHES;
  if (!raw) {
    return allTargets;
  }
  const wanted = raw.split(",").map((value) => value.trim().toLowerCase()).filter(Boolean);
  const unknown = wanted.filter((value) => !allTargets.some((t) => t.arch === value));
  if (unknown.length > 0) {
    fail(`unknown arch(es): ${unknown.join(", ")}. Known: ${allTargets.map((t) => t.arch).join(", ")}`);
  }
  return allTargets.filter((t) => wanted.includes(t.arch));
}

// electron-builder's getVersionInWeirdWindowsForm: major.minor.patch.build,
// with the prerelease dropped (0.8.3-rc.4 -> 0.8.3.0).
function windowsVersion(semver) {
  const [major, minor = 0, patch = 0] = semver.split(".").map((part) => parseInt(part, 10));
  if ([major, minor, patch].some((n) => Number.isNaN(n))) {
    fail(`cannot derive a Windows version from ${semver}`);
  }
  const build = process.env.BUILD_NUMBER && /^\d+$/.test(process.env.BUILD_NUMBER) ? process.env.BUILD_NUMBER : "0";
  return `${major}.${minor}.${patch}.${build}`;
}

function assertPeMachine(file, arch) {
  const problems = peMachineProblems(file, arch);
  if (problems.length > 0) {
    fail(problems.join("; "));
  }
}

function copyInto(from, to) {
  if (!fs.existsSync(from)) {
    fail(`missing ${from}`);
  }
  fs.mkdirSync(path.dirname(to), { recursive: true });
  fs.copyFileSync(from, to);
}

function copyArtifact(from, to, type, target) {
  copyInto(from, to);
  const bytes = fs.readFileSync(to);
  return {
    type,
    arch: target.arch,
    ...(type === "daemon" ? { goArch: target.goArch } : {}),
    fileName: path.basename(to),
    sourcePath: path.relative(rootDir, from).replaceAll("\\", "/"),
    outputPath: path.relative(rootDir, to).replaceAll("\\", "/"),
    sizeBytes: bytes.length,
    sha256: crypto.createHash("sha256").update(bytes).digest("hex")
  };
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

function findOnPath(name) {
  for (const dir of (process.env.PATH ?? "").split(path.delimiter)) {
    if (!dir) {
      continue;
    }
    const candidate = path.join(dir, name);
    if (fs.existsSync(candidate)) {
      return candidate;
    }
  }
  return null;
}

function run(command, args, options = {}) {
  const result = spawnSync(command, args, { stdio: "inherit", shell: false, cwd: rootDir, ...options });
  if (result.error) {
    fail(`${command} failed to start: ${result.error.message}`);
  }
  if (result.status !== 0) {
    fail(`${path.basename(command)} ${args.slice(0, 3).join(" ")} ... exited with ${result.status ?? result.signal}`);
  }
}

function fail(message) {
  console.error(`package-windows: ${message}`);
  process.exit(1);
}
