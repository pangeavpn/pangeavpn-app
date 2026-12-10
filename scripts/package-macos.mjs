// Builds the native macOS installers: PangeaVPN-<version>-<arch>.pkg, the
// SwiftUI/AppKit app (apps/desktop-macos) over the Go core, in place of
// electron-builder's pkg (the removed scripts/build-bin/mac.mjs, "mac.mjs" below).
//
//   node scripts/package-macos.mjs [--arch arm64|x64|arm64,x64]
//
// Per arch it builds the daemon (with_utls, plus naive_cgo when it resolves,
// as mac.mjs did), builds the app with xcodebuild against the universal
// libpangeacore.a (scripts/build-core.mjs, once), stages it with the daemon,
// signs it inside-out, builds the pkg with pkgbuild + productbuild the way
// electron-builder's PkgTarget did, notarizes it when the API key is set, and
// checks the app and the pkg with scripts/verify-macos-package.mjs.
//
// Output, the same names and manifest mac.mjs wrote:
//   dist/installers/PangeaVPN-<version>-arm64.pkg, PangeaVPN-<version>.pkg (x64)
//   dist/bin/mac/installer/<arch>/PangeaVPN-<version>-<arch>.pkg   (CI uploads these)
//   dist/bin/mac/daemon/daemon-<arch>
//   dist/bin/mac/manifest.json
// Work files go to dist/macos/<arch>.
//
// Signing, as mac.mjs set electron-builder up:
//   MAC_CODESIGN_IDENTITY="Name (TEAMID)"  "Developer ID Application: <it>" for the
//     app and daemon (hardened runtime, apps/desktop-macos/PangeaVPN.entitlements,
//     secure timestamp), "Developer ID Installer: <it>" for the pkg. Unset: ad-hoc.
//   APPLE_API_KEY, APPLE_API_KEY_ID, APPLE_API_ISSUER  notarytool + stapler + spctl.
//   PANGEA_REQUIRE_NAIVE=1  fail instead of building the daemon's naive stub.
//   PANGEA_CORE_PREBUILT=1  reuse apps/desktop-macos/Core/build/libpangeacore.a.
//
// Toolchain: Xcode (xcodebuild, codesign, pkgbuild, productbuild, notarytool),
// XcodeGen (brew install xcodegen), Go, Node.

import { spawnSync } from "node:child_process";
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";
import { resolveNaiveCgoConfig } from "./lib/naive-cgo.mjs";
import {
  APP_NAME,
  APPLE_ARCH,
  BUNDLE_ID,
  DAEMON_REL,
  ENTITLEMENTS_FILE,
  INSTALL_LOCATION,
  PKG_SCRIPTS_DIR,
  PRODUCT_NAME,
  bundleVersion,
  isMachO,
  packageVersion,
  pkgFileName,
  teamFromIdentity,
  verifyAppBundle,
  verifyPackage
} from "./verify-macos-package.mjs";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const daemonDir = path.join(rootDir, "daemon");
const daemonBinDir = path.join(daemonDir, "bin");
const macAppDir = path.join(rootDir, "apps", "desktop-macos");
const xcodeProject = path.join(macAppDir, "PangeaVPNMac.xcodeproj");
const coreArchive = path.join(macAppDir, "Core", "build", "libpangeacore.a");
const macToolsSourceDir = path.join(rootDir, "apps", "desktop", "resources", "bin", "mac");
const installersDir = path.join(rootDir, "dist", "installers");
const binOut = path.join(rootDir, "dist", "bin", "mac");

const allTargets = [
  { arch: "arm64", goArch: "arm64" },
  { arch: "x64", goArch: "amd64" }
];

if (process.platform !== "darwin") {
  console.error("package-macos must run on macOS.");
  process.exit(1);
}

const developerIdIdentity = process.env.MAC_CODESIGN_IDENTITY?.trim() || null;
const notaryKeyPath = process.env.APPLE_API_KEY?.trim() || null;
const notaryKeyId = process.env.APPLE_API_KEY_ID?.trim() || null;
const notaryIssuer = process.env.APPLE_API_ISSUER?.trim() || null;
const notarize = Boolean(notaryKeyPath && notaryKeyId && notaryIssuer);
const team = teamFromIdentity(developerIdIdentity);
if (notarize && !developerIdIdentity) {
  fail("notarization needs a Developer ID build. Set MAC_CODESIGN_IDENTITY.");
}
if (developerIdIdentity && !team) {
  fail(`MAC_CODESIGN_IDENTITY must be "Name (TEAMID)", got "${developerIdIdentity}".`);
}
const appIdentity = developerIdIdentity ? `Developer ID Application: ${developerIdIdentity}` : "-";
const installerIdentity = developerIdIdentity ? `Developer ID Installer: ${developerIdIdentity}` : null;
console.log(
  developerIdIdentity
    ? `Signing with Developer ID "${developerIdIdentity}"${notarize ? " and notarizing" : " (not notarizing)"}.`
    : "No MAC_CODESIGN_IDENTITY; ad-hoc signing."
);

const goCmd = resolveGoCommand();
if (!goCmd) {
  fail("Go executable not found. Install Go 1.22+ or put go on PATH.");
}
for (const [tool, args, hint] of [
  ["xcodebuild", ["-version"], "install Xcode"],
  ["xcodegen", ["--version"], "brew install xcodegen"],
  ["pkgbuild", ["--help"], "install Xcode's command line tools"],
  ["productbuild", ["--help"], "install Xcode's command line tools"]
]) {
  const probe = spawnSync(tool, args, { stdio: "ignore", shell: false });
  if (probe.error) {
    fail(`${tool} not found: ${hint}`);
  }
}

const targets = selectTargets();
const version = packageVersion();
const buildVersion = bundleVersion(version);
// electron-builder's default: "Copyright © <build year> <author.name>".
const copyright = `Copyright © ${new Date().getFullYear()} Pangea`;

cleanOutput();
copyStandaloneMacTools();
buildCore();
run("xcodegen", ["generate", "--spec", "project.yml"], { cwd: macAppDir });

const artifacts = [];
for (const target of targets) {
  console.log(`\n--- macOS ${target.arch} (${version}) ---`);
  const workDir = path.join(rootDir, "dist", "macos", target.arch);
  fs.rmSync(workDir, { recursive: true, force: true });
  fs.mkdirSync(workDir, { recursive: true });

  const daemonArchPath = path.join(daemonBinDir, `daemon-${target.arch}`);
  buildDaemon(target.goArch, daemonArchPath);
  // The project's copy phase bundles daemon/bin/daemon when it exists.
  fs.copyFileSync(daemonArchPath, path.join(daemonBinDir, "daemon"));
  fs.chmodSync(path.join(daemonBinDir, "daemon"), 0o755);

  const builtApp = buildApp(target, workDir);
  const app = stageApp(builtApp, daemonArchPath, workDir);
  signApp(app);

  const verifyOpts = { arch: target.arch, version, bundleVersion: buildVersion, signed: Boolean(developerIdIdentity), team };
  const appProblems = verifyAppBundle(app, verifyOpts);
  if (appProblems.length > 0) {
    fail(`the ${target.arch} app failed verification:\n  ${appProblems.join("\n  ")}`);
  }

  const pkgPath = buildPkg(target, app, workDir);
  // Stapling rewrites the pkg, so it happens before the copy records its digest.
  if (notarize) {
    notarizeAndStaple(pkgPath);
  }

  const installerOut = path.join(binOut, "installer", target.arch, pkgFileName(version, target.arch));
  const installerArtifact = copyArtifact(pkgPath, installerOut, "installer", target.arch);
  const pkgProblems = verifyPackage(installerOut, { ...verifyOpts, notarized: notarize });
  if (pkgProblems.length > 0) {
    fail(`${path.basename(installerOut)} failed verification:\n  ${pkgProblems.join("\n  ")}`);
  }
  console.log(`built ${relPath(installerOut)}`);

  artifacts.push(installerArtifact);
  artifacts.push(copyArtifact(daemonArchPath, path.join(binOut, "daemon", `daemon-${target.arch}`), "daemon", target.arch, target.goArch));
}

// mac.mjs's manifest, field for field.
const manifestPath = path.join(binOut, "manifest.json");
fs.writeFileSync(
  manifestPath,
  `${JSON.stringify({ generatedAt: new Date().toISOString(), platform: "mac", targets: targets.map((t) => t.arch), artifacts }, null, 2)}\n`
);
console.log(`\npackage-macos completed. Manifest: ${relPath(manifestPath)}`);

// --- build steps ------------------------------------------------------------

function cleanOutput() {
  removeOutput(binOut);
  for (const target of targets) {
    fs.mkdirSync(path.join(binOut, "installer", target.arch), { recursive: true });
    fs.rmSync(path.join(installersDir, electronBuilderPkgName(target.arch)), { force: true });
  }
  fs.mkdirSync(path.join(binOut, "daemon"), { recursive: true });
  fs.mkdirSync(path.join(binOut, "bin", "mac"), { recursive: true });
  fs.mkdirSync(installersDir, { recursive: true });
  fs.mkdirSync(daemonBinDir, { recursive: true });
}

function removeOutput(target) {
  try {
    fs.rmSync(target, { recursive: true, force: true });
  } catch (error) {
    if (error?.code === "EACCES" || error?.code === "EPERM") {
      fail(
        `cannot remove ${target} (permission denied). An older relocatable pkg install may have written root-owned files ` +
          `into dist/. Repair ownership, then retry: sudo chown -R "$(id -un)":staff ${target}`
      );
    }
    throw error;
  }
}

// mac.mjs's copy of apps/desktop/resources/bin/mac into dist/bin/mac/bin/mac.
function copyStandaloneMacTools() {
  for (const entry of fs.readdirSync(macToolsSourceDir, { withFileTypes: true })) {
    if (entry.isFile()) {
      const dst = path.join(binOut, "bin", "mac", entry.name);
      fs.copyFileSync(path.join(macToolsSourceDir, entry.name), dst);
      fs.chmodSync(dst, 0o755);
    }
  }
}

// One universal archive serves both arches.
function buildCore() {
  if (process.env.PANGEA_CORE_PREBUILT === "1" && fs.existsSync(coreArchive)) {
    console.log(`pangeacore: prebuilt ${relPath(coreArchive)}`);
  } else {
    run(process.execPath, [path.join(rootDir, "scripts", "build-core.mjs")]);
  }
  const archs = capture("lipo", ["-archs", coreArchive]).split(/\s+/);
  for (const target of targets) {
    if (!archs.includes(APPLE_ARCH[target.arch])) {
      fail(`${relPath(coreArchive)} has no ${APPLE_ARCH[target.arch]} slice (it has ${archs.join(", ")})`);
    }
  }
}

function buildDaemon(goArch, outPath) {
  // with_utls is required by VLESS+REALITY (sing-box compiles uTLS out by
  // default); naive_cgo goes on top only when the lib and toolchain resolve.
  const naiveCgo = resolveNaiveCgoConfig(goArch, rootDir);
  if (naiveCgo) {
    console.log(`naive_cgo: enabled for ${goArch} (pangea_naive lib found and toolchain resolved)`);
  }
  const buildTags = ["with_utls", ...(naiveCgo ? naiveCgo.tags : [])];
  run(goCmd, ["build", "-tags", buildTags.join(","), "-o", outPath, "./cmd/daemon"], {
    cwd: daemonDir,
    env: { ...goEnv(), GOOS: "darwin", GOARCH: goArch, ...(naiveCgo ? naiveCgo.env : {}) }
  });
  fs.chmodSync(outPath, 0o755);
}

function buildApp(target, workDir) {
  const symroot = path.join(workDir, "xcode");
  run(
    "xcodebuild",
    [
      "-project",
      xcodeProject,
      "-target",
      "PangeaVPN",
      "-configuration",
      "Release",
      `SYMROOT=${symroot}`,
      `OBJROOT=${path.join(workDir, "obj")}`,
      `ARCHS=${APPLE_ARCH[target.arch]}`,
      "ONLY_ACTIVE_ARCH=NO",
      // electron-builder's CFBundleShortVersionString / CFBundleVersion /
      // NSHumanReadableCopyright. The version is also what the daemon's
      // update check compares and what the app reports.
      `MARKETING_VERSION=${version}`,
      `CURRENT_PROJECT_VERSION=${buildVersion}`,
      `PANGEA_COPYRIGHT=${copyright}`,
      // Signed below, after the daemon is in, so one pass covers everything.
      "CODE_SIGNING_ALLOWED=NO",
      "build"
    ],
    { cwd: macAppDir, env: { ...process.env, PANGEA_CORE_PREBUILT: "1" } }
  );
  const app = path.join(symroot, "Release", APP_NAME);
  if (!fs.existsSync(path.join(app, "Contents", "MacOS", PRODUCT_NAME))) {
    fail(`xcodebuild did not produce ${app}`);
  }
  return app;
}

// The pkg root holds the app and nothing else, as electron-builder's did:
// pkgbuild --analyze lists every bundle under it.
function stageApp(builtApp, daemonArchPath, workDir) {
  const root = path.join(workDir, "root");
  fs.rmSync(root, { recursive: true, force: true });
  fs.mkdirSync(root, { recursive: true });
  const app = path.join(root, APP_NAME);
  // No resource forks or extended attributes: codesign refuses "detritus".
  run("ditto", ["--norsrc", "--noextattr", builtApp, app]);

  // This arch's daemon, at the one path postinstall stages from and the core's
  // managed LaunchDaemon check accepts (Electron's extraResources daemon/daemon).
  const daemon = path.join(app, DAEMON_REL);
  fs.mkdirSync(path.dirname(daemon), { recursive: true });
  fs.copyFileSync(daemonArchPath, daemon);
  fs.chmodSync(daemon, 0o755);
  run("xattr", ["-cr", app]);
  return app;
}

// Inside-out: every nested bundle and loose Mach-O, deepest first, then the
// app, each with the hardened runtime and the same entitlements (Electron's
// entitlements/entitlementsInherit pair, which were one file too).
function signApp(app) {
  const args = ["--force", "--sign", appIdentity, "--options", "runtime", "--entitlements", ENTITLEMENTS_FILE];
  // Notarization needs a secure timestamp; ad-hoc signatures cannot have one.
  args.push(developerIdIdentity ? "--timestamp" : "--timestamp=none");
  const mainExecutable = path.join(app, "Contents", "MacOS", PRODUCT_NAME);
  const nested = [];
  const visit = (dir) => {
    for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
      const full = path.join(dir, entry.name);
      if (entry.isDirectory()) {
        visit(full);
        if (/\.(app|framework|xpc|appex|bundle|plugin)$/.test(entry.name)) {
          nested.push(full);
        }
      } else if (full !== mainExecutable && isMachO(full)) {
        nested.push(full);
      }
    }
  };
  visit(path.join(app, "Contents"));
  nested.sort((a, b) => b.split(path.sep).length - a.split(path.sep).length);
  for (const target of nested) {
    console.log(`codesign ${path.relative(app, target)}`);
    run("codesign", [...args, target]);
  }
  run("codesign", [...args, app]);
}

// electron-builder's PkgTarget (app-builder-lib/out/targets/pkg.js), step for
// step: a component pkg from pkgbuild with the analyzed component plist and
// the scripts, then a product archive from a synthesized distribution.
function buildPkg(target, app, workDir) {
  const root = path.dirname(app);
  const pkgWork = path.join(workDir, "pkg");
  fs.rmSync(pkgWork, { recursive: true, force: true });
  fs.mkdirSync(pkgWork, { recursive: true });

  // pkg.scripts "pkg-scripts", resolved against apps/desktop/build.
  const scriptsDir = path.join(pkgWork, "scripts");
  fs.mkdirSync(scriptsDir);
  for (const name of fs.readdirSync(PKG_SCRIPTS_DIR)) {
    if (!name.startsWith(".")) {
      fs.copyFileSync(path.join(PKG_SCRIPTS_DIR, name), path.join(scriptsDir, name));
      fs.chmodSync(path.join(scriptsDir, name), 0o755);
    }
  }

  const appInfo = readPlist(path.join(app, "Contents", "Info.plist"));
  // resolvePkgBuildVersion: the app's CFBundleShortVersionString.
  const pkgVersion = appInfo.CFBundleShortVersionString || version;
  // mac.minimumSystemVersion, which electron-builder put in both the app and
  // the pkg's requirements. Here it is the app's own.
  const minimumOs = appInfo.LSMinimumSystemVersion;
  if (!minimumOs) {
    fail("the app's Info.plist has no LSMinimumSystemVersion");
  }

  // buildComponentPackage: analyze, then adjust the first bundle the way
  // electron-builder did (pkg.isRelocatable false, the scripts registered on
  // the bundle as well, ChildBundles dropped).
  const componentPlist = path.join(pkgWork, `${BUNDLE_ID}.plist`);
  run("pkgbuild", ["--analyze", "--root", root, componentPlist]);
  const bundles = readPlist(componentPlist).filter((it) => it.RootRelativeBundlePath !== "Electron.dSYM");
  if (bundles.length === 0 || bundles[0].RootRelativeBundlePath !== APP_NAME) {
    fail(`pkgbuild --analyze found ${JSON.stringify(bundles.map((it) => it.RootRelativeBundlePath))}, expected ${APP_NAME} first`);
  }
  const bundle = bundles[0];
  delete bundle.ChildBundles;
  bundle.BundleIsRelocatable = false;
  // "upgrade" (pkgbuild's default) swaps the whole bundle, which is what takes
  // an Electron install's Frameworks and Helpers away.
  if (bundle.BundleOverwriteAction !== undefined && bundle.BundleOverwriteAction !== "upgrade") {
    fail(`pkgbuild --analyze proposes BundleOverwriteAction ${bundle.BundleOverwriteAction}, expected upgrade`);
  }
  for (const name of fs.readdirSync(scriptsDir)) {
    if (name.includes("preinstall")) {
      bundle.BundlePreInstallScriptPath = name;
    } else if (name.includes("postinstall")) {
      bundle.BundlePostInstallScriptPath = name;
    }
  }
  writePlist(componentPlist, bundles);

  // customizeDistributionConfiguration: synthesize with the arch and minimum
  // OS as requirements, then electron-builder's two edits.
  const requirements = path.join(pkgWork, "requirements.plist");
  writePlist(requirements, { arch: [APPLE_ARCH[target.arch]], os: [minimumOs] });
  const distribution = path.join(pkgWork, "distribution.xml");
  run("productbuild", ["--synthesize", "--product", requirements, "--component", app, distribution], { cwd: pkgWork });
  let dist = fs.readFileSync(distribution, "utf8");
  // applyRootVolumeOnly: allowAnywhere and allowCurrentUserHome are both false.
  dist = dist.replace("<options ", '<options rootVolumeOnly="true" ');
  const insertAt = dist.lastIndexOf("</installer-gui-script>");
  if (insertAt < 0) {
    fail("productbuild --synthesize wrote no </installer-gui-script>");
  }
  dist =
    dist.slice(0, insertAt) +
    '    <domains enable_anywhere="false" enable_currentUserHome="false" enable_localSystem="true" />\n' +
    dist.slice(insertAt);
  fs.writeFileSync(distribution, dist);

  // The component's file name is whatever the distribution refers to
  // (electron-builder named it <appId>.pkg, which is what synthesize writes).
  const componentName = dist.match(/<pkg-ref\b[^>]*>\s*#?([^<\s]+\.pkg)\s*<\/pkg-ref>/)?.[1] ?? `${BUNDLE_ID}.pkg`;
  run("pkgbuild", [
    "--root",
    root,
    "--identifier",
    BUNDLE_ID,
    "--component-plist",
    componentPlist,
    "--install-location",
    INSTALL_LOCATION,
    "--version",
    pkgVersion,
    "--scripts",
    scriptsDir,
    path.join(pkgWork, componentName)
  ]);

  const out = path.join(installersDir, electronBuilderPkgName(target.arch));
  fs.rmSync(out, { force: true });
  const args = installerIdentity ? ["--sign", installerIdentity, "--timestamp"] : [];
  args.push("--distribution", distribution, "--package-path", pkgWork, out);
  run("productbuild", args, { cwd: pkgWork });
  if (!fs.existsSync(out)) {
    fail(`productbuild did not write ${out}`);
  }
  return out;
}

function notarizeAndStaple(filePath) {
  console.log(`Notarizing ${path.basename(filePath)}...`);
  // Named, not echoed: the API key's path and ID are among the arguments.
  runAs("xcrun notarytool submit", "xcrun", [
    "notarytool",
    "submit",
    filePath,
    "--key",
    notaryKeyPath,
    "--key-id",
    notaryKeyId,
    "--issuer",
    notaryIssuer,
    "--wait",
    "--timeout",
    "1h"
  ]);
  run("xcrun", ["stapler", "staple", filePath]);
  // Gatekeeper's own verdict on the pkg, as a downloading user's Mac gives it.
  run("spctl", ["--assess", "--type", "install", "--verbose=2", filePath]);
}

// --- helpers ----------------------------------------------------------------

// electron-builder's default pkg artifactName, ${productName}-${version}-${arch}.${ext},
// drops the arch for x64 (its default arch); mac.mjs then added -x64 for dist/bin.
function electronBuilderPkgName(arch) {
  return arch === "x64" ? `${PRODUCT_NAME}-${version}.pkg` : `${PRODUCT_NAME}-${version}-${arch}.pkg`;
}

function readPlist(file) {
  return JSON.parse(capture("plutil", ["-convert", "json", "-o", "-", file]));
}

function writePlist(file, value) {
  const json = `${file}.json`;
  fs.writeFileSync(json, JSON.stringify(value));
  run("plutil", ["-convert", "xml1", "-o", file, json]);
  fs.rmSync(json, { force: true });
}

function copyArtifact(sourcePath, destinationPath, type, arch, goArch = null) {
  fs.mkdirSync(path.dirname(destinationPath), { recursive: true });
  fs.copyFileSync(sourcePath, destinationPath);
  if (type === "daemon") {
    fs.chmodSync(destinationPath, 0o755);
  }
  const bytes = fs.readFileSync(destinationPath);
  return {
    type,
    arch,
    ...(goArch ? { goArch } : {}),
    fileName: path.basename(destinationPath),
    sourcePath: relPath(sourcePath),
    outputPath: relPath(destinationPath),
    sizeBytes: bytes.length,
    sha256: crypto.createHash("sha256").update(bytes).digest("hex")
  };
}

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
  const selected = allTargets.filter((t) => wanted.includes(t.arch));
  console.log(`building macOS arch(es): ${selected.map((t) => t.arch).join(", ")}`);
  return selected;
}

function resolveGoCommand() {
  for (const candidate of ["go", "/usr/local/go/bin/go", "/opt/homebrew/bin/go"]) {
    const check = spawnSync(candidate, ["version"], { stdio: "ignore", shell: false });
    if (!check.error && check.status === 0) {
      return candidate;
    }
  }
  return null;
}

// mac.mjs's caches, so the two builds share them.
function goEnv() {
  const cache = path.join(rootDir, ".cache");
  const env = {
    ...process.env,
    GOMODCACHE: path.join(cache, "go-mod"),
    GOCACHE: path.join(cache, "go-build"),
    GOTMPDIR: path.join(cache, "go-tmp")
  };
  for (const dir of [env.GOMODCACHE, env.GOCACHE, env.GOTMPDIR]) {
    fs.mkdirSync(dir, { recursive: true });
  }
  return env;
}

function relPath(filePath) {
  return path.relative(rootDir, filePath).split(path.sep).join("/");
}

function capture(command, args) {
  const result = spawnSync(command, args, { encoding: "utf8", shell: false, cwd: rootDir, maxBuffer: 64 * 1024 * 1024 });
  if (result.error || result.status !== 0) {
    fail(`${command} ${args.join(" ")} failed: ${result.error?.message ?? result.stderr?.trim() ?? result.status}`);
  }
  return result.stdout.trim();
}

function run(command, args, options = {}) {
  runAs(`${path.basename(command)} ${args.slice(0, 3).join(" ")} ...`, command, args, options);
}

// Runs a command; a failure is reported under `what`, which is all of the
// command line that reaches the log.
function runAs(what, command, args, options = {}) {
  const result = spawnSync(command, args, { stdio: "inherit", shell: false, cwd: rootDir, ...options });
  if (result.error) {
    fail(`${command} failed to start: ${result.error.message}`);
  }
  if (result.status !== 0) {
    fail(`${what} exited with ${result.status ?? result.signal}`);
  }
}

function fail(message) {
  console.error(`package-macos: ${message}`);
  process.exit(1);
}
