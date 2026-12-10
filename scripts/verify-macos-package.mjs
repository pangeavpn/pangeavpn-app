// Checks a native macOS package: a built PangeaVPN.app, or a
// PangeaVPN-<version>-<arch>.pkg (expanded with pkgutil, its app checked
// too). It fails when something differs from what electron-builder's pkg
// held and what the pkg scripts, the daemon's update check
// (daemon/internal/platform/selfupdate_darwin.go) and the updater's asset
// lookup (daemon/desktopcore/app/macupdatepackage.go) rely on.
//
//   node scripts/verify-macos-package.mjs [--arch arm64|x64] [--signed] [--notarized] [<pkg | app> ...]
//
// With no paths it checks dist/bin/mac/installer/<arch>/*.pkg. The arch comes
// from --arch or from the pkg's -<arch>.pkg suffix (an .app needs --arch).
// --signed (or MAC_CODESIGN_IDENTITY) requires Developer ID signatures;
// --notarized (or the APPLE_API_KEY* trio) requires a stapled, notarized pkg.
// scripts/package-macos.mjs runs the same checks on every build. macOS only.

import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import process from "node:process";
import { fileURLToPath } from "node:url";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const desktopDir = path.join(rootDir, "apps", "desktop");
const macAppDir = path.join(rootDir, "apps", "desktop-macos");

export const BUNDLE_ID = "com.pangea.pangeavpn";
export const PRODUCT_NAME = "PangeaVPN";
export const APP_NAME = `${PRODUCT_NAME}.app`;
// electron-builder's pkg.installLocation default; the daemon's update check,
// the pkg scripts and the managed LaunchDaemon all assume it.
export const INSTALL_LOCATION = "/Applications";
// The only daemon location postinstall and the core's managed-LaunchDaemon
// check accept (platform.BundledDaemonPath).
export const DAEMON_REL = "Contents/Resources/daemon/daemon";
export const ENTITLEMENTS_FILE = path.join(macAppDir, "PangeaVPN.entitlements");
export const PKG_SCRIPTS_DIR = path.join(desktopDir, "build", "pkg-scripts");
export const APPLE_ARCH = { arm64: "arm64", x64: "x86_64" };
// URL schemes the app registers. Electron registered none (no `protocols` in
// electron-builder's config, no setAsDefaultProtocolClient in main.ts).
export const EXPECTED_URL_SCHEMES = [];

// electron-builder's configureLocalhostAts.
const LOCALHOST_ATS = {
  NSTemporaryExceptionAllowsInsecureHTTPSLoads: false,
  NSIncludesSubdomains: false,
  NSTemporaryExceptionAllowsInsecureHTTPLoads: true,
  NSTemporaryExceptionMinimumTLSVersion: "1.0",
  NSTemporaryExceptionRequiresForwardSecrecy: false
};
const EXPECTED_ATS = {
  NSAllowsArbitraryLoads: true,
  NSAllowsLocalNetworking: true,
  NSExceptionDomains: { localhost: LOCALHOST_ATS, "127.0.0.1": LOCALHOST_ATS }
};

// Info.plist values electron-builder (or Electron's stock plist) set that the
// native app keeps.
const EXPECTED_INFO = {
  CFBundleIdentifier: BUNDLE_ID,
  CFBundleName: PRODUCT_NAME,
  CFBundleDisplayName: PRODUCT_NAME,
  CFBundleExecutable: PRODUCT_NAME,
  CFBundlePackageType: "APPL",
  CFBundleInfoDictionaryVersion: "6.0",
  LSApplicationCategoryType: "public.app-category.utilities",
  NSHighResolutionCapable: true,
  NSSupportsAutomaticGraphicsSwitching: true,
  NSRequiresAquaSystemAppearance: false,
  NSQuitAlwaysKeepsWindows: false
};

// The daemon's own patterns (selfupdate_darwin.go), so a pkg that passes here
// passes there.
const SIGNED_STATUS_RE = /^\s*Status: signed by a developer certificate issued by Apple for distribution\s*$/m;
const NOTARIZED_RE = /^source=Notarized Developer ID$/m;

// Electron, Chromium and Squirrel: none of it may ship.
const FORBIDDEN_PATTERNS = [
  /(^|\/)Electron Framework\.framework(\/|$)/,
  /(^|\/)Squirrel\.framework(\/|$)/,
  /(^|\/)Mantle\.framework(\/|$)/,
  /(^|\/)ReactiveObjC\.framework(\/|$)/,
  /(^|\/)PangeaVPN Helper[^/]*\.app(\/|$)/,
  /\.asar$/,
  /(^|\/)app\.asar\.unpacked(\/|$)/,
  /\.pak$/,
  /(^|\/)icudtl\.dat$/,
  /(^|\/)v8_context_snapshot[^/]*\.bin$/,
  /(^|\/)app-update\.yml$/,
  /(^|\/)node_modules(\/|$)/,
  /\.node$/
];

// --- expectations ------------------------------------------------------------

export function packageVersion() {
  return JSON.parse(fs.readFileSync(path.join(desktopDir, "package.json"), "utf8")).version;
}

// electron-builder's appInfo.buildVersion: the version, plus ".<n>" when one
// of the CI build-number variables it reads is set.
export function bundleVersion(version) {
  const env = process.env;
  const buildNumber =
    env.BUILD_NUMBER || env.TRAVIS_BUILD_NUMBER || env.APPVEYOR_BUILD_NUMBER || env.CIRCLE_BUILD_NUM || env.BUILD_BUILDNUMBER || env.CI_PIPELINE_IID;
  return buildNumber && buildNumber.trim() !== "" ? `${version}.${buildNumber}` : version;
}

// The deployment target in apps/desktop-macos/project.yml, which becomes the
// app's LSMinimumSystemVersion and the pkg's allowed-os-versions.
export function minimumSystemVersion() {
  const yml = fs.readFileSync(path.join(macAppDir, "project.yml"), "utf8");
  const match = yml.match(/deploymentTarget:[\s\S]*?\n\s*macOS:\s*"?([0-9.]+)"?/);
  if (!match) {
    throw new Error("no deploymentTarget.macOS in apps/desktop-macos/project.yml");
  }
  return match[1];
}

// What app.MacPackageAssetFor looks for in a release.
export function pkgFileName(version, arch) {
  return `${PRODUCT_NAME}-${version}-${arch}.pkg`;
}

// The Electron app's extraResources (the build.mac and build blocks
// apps/desktop/package.json had), at the paths the core reads them from, with the file each must
// equal. logo-africa.png is the native login screen's brand mark.
export function expectedResources() {
  const build = path.join(desktopDir, "build");
  const res = "Contents/Resources";
  const map = {
    [`${res}/build/PangeaVPN.icns`]: path.join(desktopDir, "built", "pangeavpn.icns"),
    [`${res}/build/PangeaVPN.png`]: path.join(build, "PangeaVPN.png"),
    [`${res}/build/PangeaVPN_connected.png`]: path.join(build, "PangeaVPN_connected.png"),
    [`${res}/PangeaVPN.icns`]: path.join(build, "PangeaVPN.icns"),
    [`${res}/logo-africa.png`]: path.join(build, "PangeaVPN_linux.png")
  };
  for (const name of fs.readdirSync(build)) {
    if (/^(PangeaVPN|PangeaVPN_connected)Template.*\.png$/.test(name)) {
      map[`${res}/build/${name}`] = path.join(build, name);
    }
  }
  for (const name of fs.readdirSync(path.join(build, "dock"))) {
    if (!name.startsWith(".")) {
      map[`${res}/build/dock/${name}`] = path.join(build, "dock", name);
    }
  }
  return map;
}

export function allowedEntitlements() {
  return plistKeys(stripXmlComments(fs.readFileSync(ENTITLEMENTS_FILE, "utf8")));
}

// Until none is left: removing one comment can leave the makings of another
// ("<!-<!-- -->- x -->").
function stripXmlComments(xml) {
  let previous;
  do {
    previous = xml;
    xml = xml.replace(/<!--[\s\S]*?-->/g, "");
  } while (xml !== previous);
  return xml;
}

export function teamFromIdentity(identity) {
  const match = identity?.match(/\(([A-Z0-9]{10})\)\s*$/);
  return match ? match[1] : null;
}

// --- the app -----------------------------------------------------------------

/**
 * Problems with a built PangeaVPN.app (empty when it is fine).
 * opts: { arch, version, bundleVersion?, signed, team? }
 */
export function verifyAppBundle(appPath, opts) {
  const problems = [];
  if (!fs.existsSync(appPath)) {
    return [`${appPath} does not exist`];
  }
  const files = walk(appPath).map((file) => toRel(path.relative(appPath, file)));
  const fileSet = new Set(files);

  // Layout and resources.
  const resources = expectedResources();
  for (const rel of ["Contents/Info.plist", `Contents/MacOS/${PRODUCT_NAME}`, DAEMON_REL, ...Object.keys(resources)]) {
    if (!fileSet.has(rel)) {
      problems.push(`missing ${rel}`);
    }
  }
  for (const [rel, source] of Object.entries(resources)) {
    if (fileSet.has(rel) && !sameBytes(path.join(appPath, rel), source)) {
      problems.push(`${rel} differs from ${toRel(path.relative(rootDir, source))}`);
    }
  }
  for (const rel of files) {
    if (FORBIDDEN_PATTERNS.some((re) => re.test(rel))) {
      problems.push(`Electron leftover: ${rel}`);
    }
  }
  for (const rel of [`Contents/MacOS/${PRODUCT_NAME}`, DAEMON_REL]) {
    const full = path.join(appPath, rel);
    if (fs.existsSync(full) && (fs.statSync(full).mode & 0o111) === 0) {
      problems.push(`${rel} is not executable`);
    }
  }

  // Every Mach-O is built for this arch and only this arch, as Electron's
  // per-arch pkgs were.
  const appleArch = APPLE_ARCH[opts.arch];
  for (const rel of files.filter((f) => isMachO(path.join(appPath, f)))) {
    const archs = run("lipo", ["-archs", path.join(appPath, rel)]).stdout.trim().split(/\s+/).filter(Boolean);
    if (archs.length !== 1 || archs[0] !== appleArch) {
      problems.push(`${rel} is built for ${archs.join(",") || "nothing"}, expected ${appleArch}`);
    }
  }

  problems.push(...verifyInfoPlist(appPath, opts));
  problems.push(...verifyAppSignature(appPath, opts));
  return problems;
}

function verifyInfoPlist(appPath, opts) {
  const problems = [];
  const plistPath = path.join(appPath, "Contents", "Info.plist");
  if (!fs.existsSync(plistPath)) {
    return problems;
  }
  const converted = run("plutil", ["-convert", "json", "-o", "-", plistPath]);
  if (converted.status !== 0) {
    return [`Info.plist does not parse: ${converted.stderr.trim()}`];
  }
  const info = JSON.parse(converted.stdout);
  const expected = {
    ...EXPECTED_INFO,
    CFBundleShortVersionString: opts.version,
    LSMinimumSystemVersion: minimumSystemVersion(),
    ...(opts.bundleVersion ? { CFBundleVersion: opts.bundleVersion } : {})
  };
  for (const [key, value] of Object.entries(expected)) {
    if (!deepEqual(info[key], value)) {
      problems.push(`Info.plist ${key} is ${JSON.stringify(info[key])}, expected ${JSON.stringify(value)}`);
    }
  }
  if (!deepEqual(info.NSAppTransportSecurity, EXPECTED_ATS)) {
    problems.push(`Info.plist NSAppTransportSecurity is ${JSON.stringify(info.NSAppTransportSecurity)}, expected electron-builder's ${JSON.stringify(EXPECTED_ATS)}`);
  }
  if (!/^Copyright © \d{4} Pangea$/.test(String(info.NSHumanReadableCopyright ?? ""))) {
    problems.push(`Info.plist NSHumanReadableCopyright is ${JSON.stringify(info.NSHumanReadableCopyright)}, expected "Copyright © <year> Pangea"`);
  }
  // Electron started with a Dock icon and hid it at run time; an agent app
  // (LSUIElement) or background-only app would never show one.
  for (const key of ["LSUIElement", "LSBackgroundOnly"]) {
    if (info[key] !== undefined && info[key] !== false && info[key] !== "0") {
      problems.push(`Info.plist sets ${key}; the Electron app had none`);
    }
  }
  const schemes = (Array.isArray(info.CFBundleURLTypes) ? info.CFBundleURLTypes : [])
    .flatMap((type) => (Array.isArray(type?.CFBundleURLSchemes) ? type.CFBundleURLSchemes : []))
    .sort();
  if (!deepEqual(schemes, [...EXPECTED_URL_SCHEMES].sort())) {
    problems.push(`Info.plist registers URL schemes ${JSON.stringify(schemes)}, expected ${JSON.stringify(EXPECTED_URL_SCHEMES)}`);
  }
  for (const key of Object.keys(info).filter((k) => k.endsWith("UsageDescription"))) {
    problems.push(`Info.plist has ${key}; the app asks for no such access (see project.yml)`);
  }
  const icon = String(info.CFBundleIconFile ?? "");
  const iconFile = icon.endsWith(".icns") ? icon : `${icon}.icns`;
  if (!icon || !fs.existsSync(path.join(appPath, "Contents", "Resources", iconFile))) {
    problems.push(`Info.plist CFBundleIconFile ${JSON.stringify(icon)} names no file in Contents/Resources`);
  }
  return problems;
}

function verifyAppSignature(appPath, opts) {
  const problems = [];
  const daemonPath = path.join(appPath, DAEMON_REL);
  // Apple Silicon kills unsigned code at exec, and a broken seal is what an
  // app modified after signing looks like.
  const deep = run("codesign", ["--verify", "--deep", "--strict", "--verbose=2", appPath]);
  if (deep.status !== 0) {
    problems.push(`codesign --verify --deep --strict failed: ${firstLines(deep.stderr || deep.stdout)}`);
  }
  if (fs.existsSync(daemonPath)) {
    const daemonVerify = run("codesign", ["--verify", "--strict", daemonPath]);
    if (daemonVerify.status !== 0) {
      problems.push(`the daemon's signature does not verify: ${firstLines(daemonVerify.stderr)}`);
    }
  }

  const app = codesignInfo(appPath);
  const daemon = codesignInfo(daemonPath);
  if (app.identifier !== BUNDLE_ID) {
    problems.push(`the app is signed as ${app.identifier ?? "nothing"}, expected ${BUNDLE_ID} (its designated requirement and keychain ACLs follow it)`);
  }
  for (const [label, info] of [["app", app], ["daemon", daemon]]) {
    if (!info.flags.includes("runtime")) {
      problems.push(`the ${label} is not signed with the hardened runtime (flags: ${info.flags.join(",") || "none"})`);
    }
  }
  if (opts.signed) {
    if (!app.authority?.startsWith("Developer ID Application: ")) {
      problems.push(`the app's signing authority is ${app.authority ?? "none"}, expected Developer ID Application`);
    }
    if (!daemon.authority?.startsWith("Developer ID Application: ")) {
      problems.push(`the daemon's signing authority is ${daemon.authority ?? "none"}, expected Developer ID Application`);
    }
    for (const [label, info] of [["app", app], ["daemon", daemon]]) {
      if (!info.timestamped) {
        problems.push(`the ${label}'s signature has no secure timestamp; notarization refuses it`);
      }
    }
  }
  // The app refuses to elevate a daemon whose Team ID differs from its own,
  // and the daemon only installs updates signed by its own team.
  if (opts.signed || app.team || daemon.team) {
    if (!app.team || app.team !== daemon.team) {
      problems.push(`Team ID mismatch: app ${app.team ?? "none"}, daemon ${daemon.team ?? "none"}`);
    }
    if (opts.team && app.team !== opts.team) {
      problems.push(`the app is signed by team ${app.team ?? "none"}, expected ${opts.team}`);
    }
  } else if (!app.adhoc || !daemon.adhoc) {
    problems.push(`expected ad-hoc signatures without an identity: app ${app.adhoc ? "ad-hoc" : "not ad-hoc"}, daemon ${daemon.adhoc ? "ad-hoc" : "not ad-hoc"}`);
  }

  const allowed = new Set(allowedEntitlements());
  for (const [label, target] of [["app", appPath], ["daemon", daemonPath]]) {
    for (const key of signedEntitlements(target)) {
      if (!allowed.has(key)) {
        problems.push(`the ${label} is signed with entitlement ${key}, which apps/desktop-macos/PangeaVPN.entitlements does not grant`);
      }
    }
  }
  return problems;
}

export function codesignInfo(target) {
  const result = run("codesign", ["-dv", "--verbose=4", target]);
  const text = `${result.stdout}\n${result.stderr}`;
  const team = text.match(/^TeamIdentifier=([A-Z0-9]{10})$/m)?.[1] ?? null;
  return {
    identifier: text.match(/^Identifier=(.+)$/m)?.[1]?.trim() ?? null,
    team,
    authority: text.match(/^Authority=(.+)$/m)?.[1]?.trim() ?? null,
    adhoc: /^Signature=adhoc$/m.test(text),
    timestamped: /^Timestamp=/m.test(text),
    flags: (text.match(/flags=0x[0-9a-f]+\(([^)]*)\)/)?.[1] ?? "").split(",").map((f) => f.trim()).filter(Boolean)
  };
}

function signedEntitlements(target) {
  if (!fs.existsSync(target)) {
    return [];
  }
  const result = run("codesign", ["-d", "--entitlements", "-", "--xml", target]);
  return plistKeys(result.stdout);
}

// --- the pkg -----------------------------------------------------------------

/**
 * Problems with a built pkg (empty when it is fine).
 * opts: { arch, version, bundleVersion?, signed, notarized, team?, checkName = true }
 */
export function verifyPackage(pkgPath, opts) {
  const problems = [];
  if (!fs.existsSync(pkgPath)) {
    return [`${pkgPath} does not exist`];
  }
  if (opts.checkName !== false && path.basename(pkgPath) !== pkgFileName(opts.version, opts.arch)) {
    problems.push(`${path.basename(pkgPath)} is not named ${pkgFileName(opts.version, opts.arch)}, which the updater downloads`);
  }

  const work = fs.mkdtempSync(path.join(os.tmpdir(), "pangeavpn-pkg-verify-"));
  try {
    const flat = path.join(work, "flat");
    const expanded = run("pkgutil", ["--expand", pkgPath, flat]);
    if (expanded.status !== 0) {
      return [...problems, `pkgutil --expand failed: ${firstLines(expanded.stderr)}`];
    }
    // The daemon's update check expands the pkg and wants exactly one
    // component, globbing *.pkg/PackageInfo.
    const components = fs.readdirSync(flat).filter((name) => name.endsWith(".pkg") && fs.existsSync(path.join(flat, name, "PackageInfo")));
    if (components.length !== 1) {
      return [...problems, `the pkg holds ${components.length} components, expected 1`];
    }
    const component = components[0];
    problems.push(...verifyPackageInfo(fs.readFileSync(path.join(flat, component, "PackageInfo"), "utf8"), opts));
    const distribution = path.join(flat, "Distribution");
    if (fs.existsSync(distribution)) {
      problems.push(...verifyDistribution(fs.readFileSync(distribution, "utf8"), opts));
    } else {
      problems.push("the pkg has no Distribution: it is a component pkg, not the product archive productbuild writes");
    }
    problems.push(...verifyBom(path.join(flat, component, "Bom")));

    const full = expandFull(pkgPath, flat, component, path.join(work, "full"));
    if (typeof full === "string") {
      problems.push(full);
    } else {
      problems.push(...verifyScripts(full.scripts));
      const top = fs.readdirSync(full.payload).filter((name) => name !== ".DS_Store");
      if (top.length !== 1 || top[0] !== APP_NAME) {
        problems.push(`the payload's top level is ${JSON.stringify(top)}, expected ["${APP_NAME}"]`);
      }
      problems.push(...verifyAppBundle(path.join(full.payload, APP_NAME), opts).map((p) => `payload: ${p}`));
      if (opts.signed || opts.team) {
        opts = { ...opts, team: opts.team ?? codesignInfo(path.join(full.payload, APP_NAME)).team };
      }
    }
  } finally {
    fs.rmSync(work, { recursive: true, force: true });
  }

  problems.push(...verifyPackageSignature(pkgPath, opts));
  return problems;
}

function verifyPackageInfo(packageInfo, opts) {
  const problems = [];
  const tag = packageInfo.match(/<pkg-info\b[^>]*>/)?.[0] ?? "";
  const attr = (name) => tag.match(new RegExp(`\\s${name}="([^"]*)"`))?.[1];
  if (attr("identifier") !== BUNDLE_ID) {
    problems.push(`PackageInfo identifier is ${attr("identifier") ?? "missing"}, expected ${BUNDLE_ID} (the daemon refuses anything else)`);
  }
  if (attr("version") !== opts.version) {
    problems.push(`PackageInfo version is ${attr("version") ?? "missing"}, expected ${opts.version} (the daemon compares it with the installed app)`);
  }
  if (attr("install-location") !== INSTALL_LOCATION) {
    problems.push(`PackageInfo install-location is ${attr("install-location") ?? "missing"}, expected ${INSTALL_LOCATION}`);
  }
  if (attr("auth") !== "root") {
    problems.push(`PackageInfo auth is ${attr("auth") ?? "missing"}, expected root`);
  }
  // mac.mjs's check: without these nothing stages the daemon or starts it.
  for (const name of ["preinstall", "postinstall"]) {
    if (!packageInfo.includes(`<${name} file="./${name}"`)) {
      problems.push(`PackageInfo lists no ${name} script`);
    }
  }
  const bundle = packageInfo.match(new RegExp(`<bundle\\b[^>]*\\bid="${escapeRe(BUNDLE_ID)}"[^>]*>`))?.[0] ?? "";
  if (!bundle.includes(`path="./${APP_NAME}"`)) {
    problems.push(`PackageInfo has no bundle ${BUNDLE_ID} at ./${APP_NAME}`);
  }
  // Relocation would install over wherever Launch Services last saw a bundle
  // with this id (a build folder, a copy in Downloads) instead of /Applications.
  const relocate = packageInfo.match(/<relocate>([\s\S]*?)<\/relocate>/)?.[1] ?? "";
  if (relocate.includes(`"${BUNDLE_ID}"`)) {
    problems.push("PackageInfo lets the bundle relocate (electron-builder had isRelocatable: false)");
  }
  // "upgrade" replaces the bundle on disk whole, so an Electron install's
  // Frameworks/ and Helpers go with it rather than breaking the new seal.
  const upgrade = packageInfo.match(/<upgrade-bundle>([\s\S]*?)<\/upgrade-bundle>/)?.[1] ?? "";
  if (!upgrade.includes(`"${BUNDLE_ID}"`)) {
    problems.push("PackageInfo does not upgrade the bundle in place: files of the previous (Electron) bundle would be left inside it");
  }
  return problems;
}

function verifyDistribution(distribution, opts) {
  const problems = [];
  const hostArchs = distribution.match(/hostArchitectures="([^"]*)"/)?.[1];
  if (hostArchs !== APPLE_ARCH[opts.arch]) {
    problems.push(`Distribution hostArchitectures is ${hostArchs ?? "missing"}, expected ${APPLE_ARCH[opts.arch]}`);
  }
  const minOs = distribution.match(/<os-version\b[^>]*\bmin="([^"]*)"/)?.[1];
  if (minOs !== minimumSystemVersion()) {
    problems.push(`Distribution allows macOS from ${minOs ?? "any version"}, expected ${minimumSystemVersion()} (the app's LSMinimumSystemVersion)`);
  }
  if (!/<options\b[^>]*\brootVolumeOnly="true"/.test(distribution)) {
    problems.push("Distribution has no rootVolumeOnly=\"true\" (electron-builder adds it so macOS 26 does not ask for app data access)");
  }
  // productbuild writes the distribution back in its own form (attribute
  // order, quoting, self-closing or not), so the attributes are compared.
  const domains = distribution.match(/<domains\b([^>]*?)\/?>/);
  const attrs = Object.fromEntries([...(domains?.[1] ?? "").matchAll(/(\w+)\s*=\s*["']([^"']*)["']/g)].map((m) => [m[1], m[2]]));
  if (!domains || attrs.enable_anywhere !== "false" || attrs.enable_currentUserHome !== "false" || attrs.enable_localSystem !== "true") {
    problems.push(
      "Distribution's <domains> differs from electron-builder's (allowAnywhere/allowCurrentUserHome false, allowRootDirectory true): " +
        (domains ? domains[0] : "no <domains> element")
    );
  }
  if (!new RegExp(`<pkg-ref\\b[^>]*\\bid="${escapeRe(BUNDLE_ID)}"`).test(distribution)) {
    problems.push(`Distribution has no pkg-ref ${BUNDLE_ID}`);
  }
  return problems;
}

// Installer lays the payload down with the BOM's owners; postinstall refuses
// to stage a daemon (or trust a bundle) that is not root-owned.
function verifyBom(bomPath) {
  if (!fs.existsSync(bomPath)) {
    return ["the component has no Bom"];
  }
  const listed = run("lsbom", ["-p", "fmug", bomPath]);
  if (listed.status !== 0) {
    return [`lsbom failed: ${firstLines(listed.stderr)}`];
  }
  const problems = [];
  const entries = new Map();
  for (const line of listed.stdout.split("\n")) {
    const [file, mode, uid] = line.split("\t");
    if (!file) {
      continue;
    }
    entries.set(file.replace(/^\.\/?/, ""), { mode: parseInt(mode, 8), uid });
  }
  // "" is the payload root, /Applications itself, which Installer leaves alone.
  const notRoot = [...entries].filter(([file, entry]) => file !== "" && entry.uid !== "0").map(([file]) => file);
  if (notRoot.length > 0) {
    problems.push(`not root-owned in the payload: ${notRoot.slice(0, 5).join(", ")}${notRoot.length > 5 ? ` and ${notRoot.length - 5} more` : ""}`);
  }
  const daemon = entries.get(`${APP_NAME}/${DAEMON_REL}`);
  if (!daemon) {
    problems.push(`the payload has no ${APP_NAME}/${DAEMON_REL}`);
  } else if ((daemon.mode & 0o111) === 0 || (daemon.mode & 0o022) !== 0) {
    problems.push(`the daemon's mode in the payload is ${daemon.mode.toString(8)}, expected 755`);
  }
  return problems;
}

// The scripts must be apps/desktop/build/pkg-scripts, byte for byte.
function verifyScripts(scriptsDir) {
  const problems = [];
  for (const name of ["preinstall", "postinstall"]) {
    const packed = path.join(scriptsDir, name);
    if (!fs.existsSync(packed)) {
      problems.push(`the pkg's Scripts has no ${name}`);
      continue;
    }
    if (!sameBytes(packed, path.join(PKG_SCRIPTS_DIR, name))) {
      problems.push(`the pkg's ${name} differs from apps/desktop/build/pkg-scripts/${name}`);
    }
    if ((fs.statSync(packed).mode & 0o111) === 0) {
      problems.push(`the pkg's ${name} is not executable`);
    }
  }
  problems.push(...verifyPreinstallMinimumOs(fs.readFileSync(path.join(PKG_SCRIPTS_DIR, "preinstall"), "utf8"), minimumSystemVersion()));
  return problems;
}

// preinstall refuses a macOS older than the app runs on, before it stops
// anything. Its number must be the app's own minimum, or a raised deployment
// target would let the package replace a working app with one that cannot
// start.
export function verifyPreinstallMinimumOs(preinstall, minimumOs) {
  const declared = preinstall.match(/^MINIMUM_MACOS_MAJOR=([0-9]+)$/m)?.[1];
  const wanted = String(minimumOs).split(".")[0];
  if (declared === undefined) {
    return ["preinstall does not set MINIMUM_MACOS_MAJOR"];
  }
  if (declared !== wanted) {
    return [`preinstall refuses macOS below ${declared}, but the app needs ${minimumOs} (apps/desktop-macos/project.yml)`];
  }
  return [];
}

// Payload and Scripts unpacked: pkgutil --expand-full where it exists, else
// the archives --expand left, unpacked with bsdtar.
function expandFull(pkgPath, flat, component, dest) {
  const result = run("pkgutil", ["--expand-full", pkgPath, dest]);
  if (result.status === 0 && fs.existsSync(path.join(dest, component, "Payload"))) {
    return { payload: path.join(dest, component, "Payload"), scripts: path.join(dest, component, "Scripts") };
  }
  const payload = path.join(dest, "payload");
  const scripts = path.join(dest, "scripts");
  fs.rmSync(dest, { recursive: true, force: true });
  fs.mkdirSync(payload, { recursive: true });
  fs.mkdirSync(scripts, { recursive: true });
  for (const [archive, out] of [[path.join(flat, component, "Payload"), payload], [path.join(flat, component, "Scripts"), scripts]]) {
    if (!fs.existsSync(archive)) {
      return `the component has no ${path.basename(archive)}`;
    }
    const untar = run("tar", ["-xf", archive, "-C", out]);
    if (untar.status !== 0) {
      return `could not unpack ${path.basename(archive)}: ${firstLines(untar.stderr)}`;
    }
  }
  return { payload, scripts };
}

function verifyPackageSignature(pkgPath, opts) {
  const problems = [];
  const sig = run("pkgutil", ["--check-signature", pkgPath]);
  const sigText = `${sig.stdout}\n${sig.stderr}`;
  if (opts.signed) {
    if (sig.status !== 0 || !SIGNED_STATUS_RE.test(sigText)) {
      problems.push(`the pkg is not signed with a Developer ID certificate: ${firstLines(sigText)}`);
    } else if (opts.team) {
      // The daemon's leaf check, anchored on the line's end.
      const leaf = new RegExp(`^\\s*1\\. Developer ID Installer: .+ \\(${escapeRe(opts.team)}\\)\\s*$`, "m");
      if (!leaf.test(sigText)) {
        problems.push(`the pkg is not signed by Developer ID Installer of team ${opts.team}`);
      }
    }
  }
  if (opts.notarized) {
    const verdict = run("spctl", ["--assess", "--type", "install", "-vv", pkgPath]);
    const verdictText = `${verdict.stdout}\n${verdict.stderr}`;
    if (verdict.status !== 0 || !NOTARIZED_RE.test(verdictText)) {
      problems.push(`Gatekeeper does not see a notarized pkg: ${firstLines(verdictText)}`);
    } else if (opts.team) {
      const origin = new RegExp(`^origin=Developer ID Installer: .+ \\(${escapeRe(opts.team)}\\)$`, "m");
      if (!origin.test(verdictText)) {
        problems.push(`Gatekeeper attributes the pkg to someone other than team ${opts.team}`);
      }
    }
    const stapled = run("xcrun", ["stapler", "validate", pkgPath]);
    if (stapled.status !== 0) {
      problems.push(`the notarization ticket is not stapled: ${firstLines(stapled.stdout || stapled.stderr)}`);
    }
  }
  return problems;
}

// --- helpers -----------------------------------------------------------------

const MACHO_MAGIC = new Set([0xfeedface, 0xfeedfacf, 0xcefaedfe, 0xcffaedfe, 0xcafebabe, 0xbebafeca]);

export function isMachO(file) {
  let fd;
  try {
    // Opened first (a link is refused, as lstat saw it for what it was) and
    // then asked about, so the answer is about the file that is read.
    fd = fs.openSync(file, fs.constants.O_RDONLY | (fs.constants.O_NOFOLLOW ?? 0) | (fs.constants.O_NONBLOCK ?? 0));
    const stat = fs.fstatSync(fd);
    if (!stat.isFile() || stat.size < 4) {
      return false;
    }
    const head = Buffer.alloc(4);
    fs.readSync(fd, head, 0, 4, 0);
    return MACHO_MAGIC.has(head.readUInt32BE(0));
  } catch {
    return false;
  } finally {
    if (fd !== undefined) {
      fs.closeSync(fd);
    }
  }
}

function plistKeys(xml) {
  return [...String(xml ?? "").matchAll(/<key>([^<]+)<\/key>/g)].map((m) => m[1]);
}

function sameBytes(a, b) {
  return fs.existsSync(a) && fs.existsSync(b) && fs.readFileSync(a).equals(fs.readFileSync(b));
}

function deepEqual(a, b) {
  if (a === b) {
    return true;
  }
  if (typeof a !== "object" || typeof b !== "object" || a === null || b === null || Array.isArray(a) !== Array.isArray(b)) {
    return false;
  }
  const keys = new Set([...Object.keys(a), ...Object.keys(b)]);
  return [...keys].every((key) => deepEqual(a[key], b[key]));
}

function escapeRe(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function firstLines(text, count = 3) {
  return String(text ?? "").trim().split("\n").slice(0, count).join(" | ");
}

function toRel(p) {
  return p.split(path.sep).join("/");
}

// Files and symlinks under dir; symlinks are listed, not followed.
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
  const result = spawnSync(command, args, { encoding: "utf8", shell: false, maxBuffer: 256 * 1024 * 1024 });
  if (result.error) {
    return { status: -1, stdout: "", stderr: `${command}: ${result.error.message}` };
  }
  return { status: result.status, stdout: result.stdout ?? "", stderr: result.stderr ?? "" };
}

// --- CLI ---------------------------------------------------------------------

function discoverPackages(arches) {
  const found = [];
  for (const arch of arches) {
    const dir = path.join(rootDir, "dist", "bin", "mac", "installer", arch);
    if (!fs.existsSync(dir)) {
      continue;
    }
    for (const name of fs.readdirSync(dir)) {
      if (name.endsWith(".pkg")) {
        found.push(path.join(dir, name));
      }
    }
  }
  return found;
}

function main() {
  if (process.platform !== "darwin") {
    console.error("verify-macos-package must run on macOS (it uses codesign, pkgutil, lsbom and lipo).");
    process.exit(1);
  }
  const args = process.argv.slice(2);
  let archFlag = null;
  const paths = [];
  for (let i = 0; i < args.length; i += 1) {
    if (args[i] === "--arch") {
      archFlag = args[++i];
    } else if (args[i] === "--signed" || args[i] === "--notarized") {
      // read below
    } else {
      paths.push(path.resolve(args[i]));
    }
  }
  if (archFlag && !APPLE_ARCH[archFlag]) {
    console.error(`unknown arch ${archFlag}; known: ${Object.keys(APPLE_ARCH).join(", ")}`);
    process.exit(1);
  }
  const identity = process.env.MAC_CODESIGN_IDENTITY?.trim() || null;
  const signed = args.includes("--signed") || Boolean(identity);
  const notarized =
    args.includes("--notarized") ||
    Boolean(process.env.APPLE_API_KEY?.trim() && process.env.APPLE_API_KEY_ID?.trim() && process.env.APPLE_API_ISSUER?.trim());
  const version = packageVersion();
  const targets = paths.length > 0 ? paths : discoverPackages(archFlag ? [archFlag] : Object.keys(APPLE_ARCH));
  if (targets.length === 0) {
    console.error("nothing to verify: no dist/bin/mac/installer/<arch>/*.pkg; run scripts/package-macos.mjs first");
    process.exit(1);
  }

  let failed = false;
  for (const target of targets) {
    const arch = archFlag ?? path.basename(target).match(/-(arm64|x64)\.pkg$/)?.[1];
    if (!arch) {
      console.error(`${target}: cannot tell the arch; pass --arch`);
      failed = true;
      continue;
    }
    const opts = { arch, version, signed, notarized, team: teamFromIdentity(identity) };
    const problems = target.endsWith(".app") ? verifyAppBundle(target, opts) : verifyPackage(target, opts);
    if (problems.length > 0) {
      failed = true;
      console.error(`FAIL ${target}\n  ${problems.join("\n  ")}`);
    } else {
      console.log(`ok   ${target} (${arch}, ${version}, ${signed ? "Developer ID" : "ad-hoc"}${notarized ? ", notarized" : ""})`);
    }
  }
  process.exit(failed ? 1 : 0);
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
