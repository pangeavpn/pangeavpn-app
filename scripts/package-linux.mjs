// Packages the native Linux app (apps/desktop-linux, GTK 4 + libadwaita) as
// the .deb and AppImage electron-builder used to make.
//
//   node scripts/package-linux.mjs --app <pangeavpn> --daemon <daemon> --version <v>
//        [--arch amd64|arm64] [--out dist/linux] [--skip-deb] [--skip-rpm]
//        [--skip-appimage] [--appimagetool <path>] [--runtime <path>]
//   node scripts/package-linux.mjs --pkgbuild <dir> --version <v> --deb <file> [--deb <file>]
//
// --app is the built GTK binary (cd apps/desktop-linux && go build), --daemon
// the daemon (node scripts/build-daemon.mjs writes daemon/bin/daemon).
// Linux only: it needs dpkg-deb, and dpkg-shlibdeps (dpkg-dev) when present.
//
// Output, the first two named as electron-builder named them:
//   <out>/PangeaVPN_<version>_<arch>.deb
//   <out>/PangeaVPN-<version>.AppImage   (PangeaVPN-<version>-arm64.AppImage on arm64)
//   <out>/PangeaVPN-<version>.<x86_64|aarch64>.rpm   (where rpmbuild is installed)
//
// The .rpm (Fedora, openSUSE) installs the same tree and sets the daemon up
// with the same steps as the .deb. --pkgbuild writes the Arch package's
// PKGBUILD and install script, which take a release's .deb apart: makepkg
// builds the package from them, and they are what the AUR is given.
//
// The .deb keeps the Electron package's identity and layout so it upgrades
// it in place: package "pangeavpn" (electron-builder's name for the scoped
// @pangeavpn/desktop: the product name, lowercased by fpm), the app at
// /opt/PangeaVPN/pangeavpn (the path XDG autostart entries the old app wrote
// point at), the daemon at /opt/PangeaVPN/resources/daemon/daemon and the
// tray icons under resources/build (the core's platform.Host reads
// <exe dir>/resources), /usr/bin/pangeavpn through update-alternatives, and
// pangeavpn.desktop with the hicolor icon. dpkg removes the Electron files
// (chrome-sandbox, locales, app.asar, ...) itself, since the old package owns
// them and the new one does not ship them.
//
// Unlike the Electron .deb, it sets up the daemon as scripts/install-linux.sh
// does, so that installing the package is the whole install: the two units
// in /usr/lib/systemd/system (the daemon stays where the package puts it),
// the pangeavpn group with whoever ran the install in it, /etc/pangeavpn,
// and the services enabled and started. It takes over from an install the
// script made, and gives the kill switch back when it is removed.
//
// The AppImage does not bundle GTK or libadwaita. gotk4 calls GTK 4.22 and
// libadwaita 1.9 symbols unconditionally, so the app needs a distribution
// that ships them (Ubuntu 26.04, Fedora 44) either way; bundling GTK 4 would
// also mean carrying its GIO modules, schemas, pixbuf loaders and the
// fontconfig and Mesa it talks to, which break against the host's. It uses
// the static type2 runtime, so it needs fusermount but not libfuse2.

import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import process from "node:process";
import { fileURLToPath, pathToFileURL } from "node:url";
import { downloadPinned, sha256File } from "./lib/pinned-download.mjs";

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const buildDir = path.join(rootDir, "apps", "desktop", "build");

export const PACKAGE_NAME = "pangeavpn";
export const PRODUCT_NAME = "PangeaVPN";
export const INSTALL_DIR = "/opt/PangeaVPN";
export const EXECUTABLE = "pangeavpn";
export const APP_PATH = `${INSTALL_DIR}/${EXECUTABLE}`;
export const MAINTAINER = "Pangea <support@pangeavpn.org>";
export const DAEMON_PATH = `${INSTALL_DIR}/resources/daemon/daemon`;
export const DAEMON_GROUP = "pangeavpn";
export const DAEMON_STATE_DIR = "/etc/pangeavpn";
export const UNIT_DIR = "/usr/lib/systemd/system";
export const DAEMON_UNIT = "pangea-daemon.service";
export const BOOT_LOCK_UNIT = "pangea-killswitch-boot.service";
// What scripts/install-linux.sh leaves: units in /etc, which systemd reads
// before the package's, and a daemon of its own.
export const SCRIPT_UNIT_DIR = "/etc/systemd/system";
export const SCRIPT_DAEMON = "/usr/local/bin/pangea-daemon";
export const HOMEPAGE = "https://pangeavpn.org";
export const LICENSE = "GPL-3.0-only";
export const RELEASES = "https://github.com/pangeavpn/pangeavpn-app/releases/download";

// electron-builder's linux.extraResources plus the top-level ones, which the
// tray and notifications read from <resources>/build.
export const RESOURCE_ICONS = [
  "PangeaVPN_linux.png",
  "PangeaVPN_connected_linux.png",
  "PangeaVPN.png",
  "PangeaVPN_connected.png"
];
// linux.icon; electron-builder installed it at its own size (1024x1024).
export const APP_ICON = "PangeaVPN_linux.png";
export const APP_ICON_SIZE = "1024x1024";

// deb.depends of the Electron build (iproute2, wireguard-tools, policykit-1),
// with policykit-1 now a transitional package that the distributions new
// enough for GTK 4.22 no longer have, plus the GTK runtime in place of
// Electron's. dpkg-shlibdeps adds the rest of the binaries' libraries.
export const BASE_DEPENDS = [
  "libgtk-4-1 (>= 4.22)",
  "libadwaita-1-0 (>= 1.9)",
  "iproute2",
  "wireguard-tools",
  "polkitd | policykit-1"
];

// Pinned build tools: appimagetool and the static type2 runtime it embeds
// (appimagetool would otherwise download the latest runtime at build time).
const APPIMAGETOOL = {
  version: "1.9.1",
  x86_64: "ed4ce84f0d9caff66f50bcca6ff6f35aae54ce8135408b3fa33abfc3cb384eb0",
  aarch64: "f0837e7448a0c1e4e650a93bb3e85802546e60654ef287576f46c71c126a9158"
};
const RUNTIME = {
  version: "20251108",
  x86_64: "2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d",
  aarch64: "00cbdfcf917cc6c0ff6d3347d59e0ca1f7f45a6df1a428a0d6d8a78664d87444"
};

const ARCHES = {
  amd64: { appImage: "x86_64", suffix: "", rpm: "x86_64", pacman: "x86_64" },
  arm64: { appImage: "aarch64", suffix: "-arm64", rpm: "aarch64", pacman: "aarch64" }
};

// What the .rpm requires by name; rpmbuild adds the binaries' libraries
// (libgtk-4.so.1()(64bit), ...) itself. Fedora and openSUSE name three of
// them differently, so each is either name. nftables is what the daemon's
// kill switch is written in.
export const RPM_REQUIRES = [
  "(gtk4 >= 4.22 or libgtk-4-1 >= 4.22)",
  "(libadwaita >= 1.9 or libadwaita-1-0 >= 1.9)",
  "(iproute or iproute2)",
  "wireguard-tools",
  "nftables",
  "polkit"
];

// The same for Arch, where pacman reads no library names from the binaries.
export const PACMAN_DEPENDS = ["gtk4>=4.22", "libadwaita>=1.9", "libx11", "iproute2", "wireguard-tools", "nftables", "polkit"];
// The Arch package's name: a build somebody else made, by the AUR's rule.
export const PACMAN_NAME = `${PACKAGE_NAME}-bin`;

// A Debian version: a digit first, then alphanumerics and . + ~ - only.
export function validVersion(version) {
  return /^[0-9][A-Za-z0-9.+~-]*$/.test(version);
}

// The package's Version field for an app version. dpkg reads "0.8.3-rc.5"
// as upstream 0.8.3 at revision rc.5, which is newer than "0.8.3": the
// release would be a downgrade from its own candidates, and apt would not
// install it over one. A "~" sorts before the end of the string, so a
// semver pre-release ("-rc.5", "-beta.1") is written "0.8.3~rc.5", older
// than 0.8.3 and newer than 0.8.2. The file keeps the app's version.
export function debVersion(version) {
  const m = /^(\d+\.\d+\.\d+)-([0-9A-Za-z.]+)$/.exec(version);
  return m ? `${m[1]}~${m[2]}` : version;
}

export function debFileName(version, arch) {
  return `${PRODUCT_NAME}_${version}_${arch}.deb`;
}

// rpm orders a "~" as dpkg does, so the Version field is the .deb's.
export function rpmFileName(version, arch) {
  return `${PRODUCT_NAME}-${version}.${ARCHES[arch].rpm}.rpm`;
}

// pacman allows no "-" in a version, and reads letters after a number as a
// pre-release: 0.8.3rc.5 is older than 0.8.3 and newer than 0.8.2.
export function pacmanVersion(version) {
  return version.replace("-", "");
}

export function appImageFileName(version, arch) {
  return `${PRODUCT_NAME}-${version}${ARCHES[arch].suffix}.AppImage`;
}

// The package's desktop entry, as electron-builder wrote it with Exec on the
// installed binary. StartupWMClass is the GTK app's WM_CLASS instance (the
// program name GApplication takes from argv[0]); Electron's was the product name.
export function desktopEntry(exec) {
  return [
    "[Desktop Entry]",
    `Name=${PRODUCT_NAME}`,
    `Exec=${exec} %U`,
    "Terminal=false",
    "Type=Application",
    `Icon=${PACKAGE_NAME}`,
    `StartupWMClass=${EXECUTABLE}`,
    "Comment=Secure VPN client",
    "Categories=Network;",
    ""
  ].join("\n");
}

export function controlFile({ version, arch, installedSizeKiB, depends }) {
  return [
    `Package: ${PACKAGE_NAME}`,
    `Version: ${version}`,
    "Section: net",
    "Priority: optional",
    `Architecture: ${arch}`,
    `Maintainer: ${MAINTAINER}`,
    `Installed-Size: ${installedSizeKiB}`,
    `Depends: ${depends.join(", ")}`,
    `Homepage: ${HOMEPAGE}`,
    `Description: ${PRODUCT_NAME}`,
    " PangeaVPN desktop client.",
    ""
  ].join("\n");
}

// Files Electron left under the install directory that a dpkg upgrade could
// leave behind: directories that held files the old package did not own.
export const ELECTRON_LEFTOVERS = ["locales", "resources/app.asar.unpacked", "swiftshader"];

// The units scripts/install-linux.sh writes, with the daemon at the
// package's path. A lock the last session left must be back before any
// interface is configured; the daemon itself starts too late for that, so a
// oneshot re-applies it first. After any firewall service, as those may start by
// emptying the kernel's rules; one that isn't installed is ignored.
export function bootLockUnit() {
  return `[Unit]
Description=PangeaVPN kill switch (boot re-arm)
DefaultDependencies=no
After=local-fs.target nftables.service netfilter-persistent.service iptables.service ip6tables.service ufw.service firewalld.service
Wants=network-pre.target
Before=network-pre.target shutdown.target
Conflicts=shutdown.target

[Service]
Type=oneshot
ExecStart=${DAEMON_PATH} --arm-boot-lock
Environment=HOME=/root
Environment=PANGEA_APP_SUPPORT_DIR=${DAEMON_STATE_DIR}

[Install]
WantedBy=multi-user.target
`;
}

export function daemonUnit() {
  return `[Unit]
Description=PangeaVPN Daemon
After=network-online.target ${BOOT_LOCK_UNIT}
Wants=network-online.target

[Service]
Type=simple
ExecStart=${DAEMON_PATH}
Environment=HOME=/root
Environment=PANGEA_APP_SUPPORT_DIR=${DAEMON_STATE_DIR}
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
`;
}

// The daemon's service, set up: the steps every package's install script
// runs (the .deb's postinst, the .rpm's %post, the Arch package's
// post_install). Every systemd step is skipped where there is no systemd.
export function serviceSetup() {
  return `    # The root daemon writes its token file readable by this group, so the
    # app, running as the ordinary user, can read it without world access.
    if ! getent group '${DAEMON_GROUP}' > /dev/null 2>&1; then
      groupadd --system '${DAEMON_GROUP}' || true
    fi
    # Whoever ran the install is in it. Where nobody can be named (a
    # software centre), every account a person signs in to is: otherwise
    # the app could not reach the daemon and could not say how to fix it.
    # A new member's session has the group from the next sign-in on.
    installer="\${SUDO_USER:-}"
    if [ -z "$installer" ] && [ -n "\${PKEXEC_UID:-}" ]; then
      installer="$(getent passwd "$PKEXEC_UID" | cut -d: -f1)"
    fi
    if [ "$installer" = root ]; then
      installer=""
    fi
    if [ -n "$installer" ]; then
      members="$installer"
    else
      members="$(getent passwd | awk -F: '$3 >= 1000 && $3 < 60000 && $7 !~ /(nologin|false)$/ { print $1 }')"
    fi
    for member in $members; do
      usermod -aG '${DAEMON_GROUP}' "$member" || true
    done
    mkdir -p '${DAEMON_STATE_DIR}'

    # An install scripts/install-linux.sh made has units in /etc, which
    # systemd reads in place of the package's, and a daemon of its own that
    # no package would ever update. The package takes over from it.
    if grep -qs '^ExecStart=${SCRIPT_DAEMON}' '${SCRIPT_UNIT_DIR}/${DAEMON_UNIT}'; then
      if command -v systemctl > /dev/null 2>&1; then
        systemctl disable '${DAEMON_UNIT}' '${BOOT_LOCK_UNIT}' > /dev/null 2>&1 || true
      fi
      rm -f '${SCRIPT_UNIT_DIR}/${DAEMON_UNIT}' '${SCRIPT_UNIT_DIR}/${BOOT_LOCK_UNIT}' '${SCRIPT_DAEMON}'
    fi

    if command -v systemctl > /dev/null 2>&1; then
      if [ -d /run/systemd/system ]; then
        systemctl daemon-reload || true
      fi
      systemctl enable '${BOOT_LOCK_UNIT}' '${DAEMON_UNIT}' > /dev/null 2>&1 || true
      if [ -d /run/systemd/system ]; then
        systemctl restart '${DAEMON_UNIT}' || true
      fi
    fi
`;
}

// And taken down, while the daemon's binary is still there to give back
// what it holds of the network.
export function serviceTeardown() {
  return `    if command -v systemctl > /dev/null 2>&1; then
      if [ -d /run/systemd/system ]; then
        systemctl stop '${DAEMON_UNIT}' || true
      fi
      systemctl disable '${DAEMON_UNIT}' '${BOOT_LOCK_UNIT}' > /dev/null 2>&1 || true
    fi
    if [ -x '${DAEMON_PATH}' ]; then
      HOME=/root PANGEA_APP_SUPPORT_DIR='${DAEMON_STATE_DIR}' '${DAEMON_PATH}' --clear-killswitch > /dev/null 2>&1 || true
    fi
`;
}

// postinst: what electron-builder's after-install did, less the
// chrome-sandbox setuid bit: /usr/bin/pangeavpn through alternatives (the
// same name, link and priority, so an upgrade from Electron finds its own
// entry already there), then the desktop and icon caches, then the daemon's
// service. Every systemd step is skipped where there is no systemd (a
// container, a chroot): the package still installs there.
export function postinst() {
  return `#!/bin/sh
set -e

APP='${APP_PATH}'
LINK='/usr/bin/${EXECUTABLE}'

case "$1" in
  configure)
    # A plain link left by an install without alternatives gives way to one.
    if [ -L "$LINK" ] && [ "$(readlink "$LINK")" != '/etc/alternatives/${EXECUTABLE}' ]; then
      rm -f "$LINK"
    fi
    if command -v update-alternatives > /dev/null 2>&1; then
      update-alternatives --install "$LINK" '${EXECUTABLE}' "$APP" 100 || ln -sf "$APP" "$LINK"
    else
      ln -sf "$APP" "$LINK"
    fi
    # Upgrading from the Electron package: dpkg removed the files it owned;
    # drop the directories that only held files it did not.
    for d in ${ELECTRON_LEFTOVERS.join(" ")}; do
      if [ -d '${INSTALL_DIR}'/"$d" ]; then
        rm -rf '${INSTALL_DIR}'/"$d"
      fi
    done
    if command -v update-desktop-database > /dev/null 2>&1; then
      update-desktop-database -q /usr/share/applications || true
    fi
    if command -v gtk-update-icon-cache > /dev/null 2>&1; then
      gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
    fi

${serviceSetup()}    ;;
esac

exit 0
`;
}

// prerm: on a real remove the daemon stops and gives back what it holds of
// the network, while its binary is still there to do it: a kill switch left
// armed with no app to lift it would leave the machine offline. An upgrade
// stops nothing; postinst restarts the daemon on the new binary.
export function prerm() {
  return `#!/bin/sh
set -e

case "$1" in
  remove|deconfigure)
${serviceTeardown()}    ;;
esac

exit 0
`;
}

// postrm: electron-builder's after-remove dropped /usr/bin/pangeavpn on
// every call, upgrades included. This one waits for a real remove, so an
// upgrade keeps the link, and names the alternative's path correctly. A
// purge also drops the daemon's state (its token, the session it kept).
export function postrm() {
  return `#!/bin/sh
set -e

case "$1" in
  remove|purge)
    if command -v update-alternatives > /dev/null 2>&1; then
      update-alternatives --remove '${EXECUTABLE}' '${APP_PATH}' || true
    fi
    if [ -L '/usr/bin/${EXECUTABLE}' ] && [ ! -e '/usr/bin/${EXECUTABLE}' ]; then
      rm -f '/usr/bin/${EXECUTABLE}'
    fi
    if command -v update-desktop-database > /dev/null 2>&1; then
      update-desktop-database -q /usr/share/applications || true
    fi
    if [ -d /run/systemd/system ] && command -v systemctl > /dev/null 2>&1; then
      systemctl daemon-reload || true
    fi
    if [ "$1" = purge ]; then
      rm -rf '${DAEMON_STATE_DIR}'
    fi
    ;;
esac

exit 0
`;
}

// The .rpm's spec. It packs the staged tree as it is: nothing is compiled,
// stripped or given build-id links, and the files are root's. /usr/bin has
// a plain link, where the .deb goes through alternatives. On a system with
// SELinux the daemon is labelled as a program (bin_t), which files under
// /opt are not by default, so that systemd runs it as any other service.
// Removing the package leaves /etc/pangeavpn, as removing the .deb does.
export function rpmSpec({ version, stage }) {
  return `%global debug_package %{nil}
%global __os_install_post %{nil}
%global _build_id_links none
%global _missing_build_ids_terminate_build 0
%global __strip /bin/true

Name: ${PACKAGE_NAME}
Version: ${debVersion(version)}
Release: 1
Summary: ${PRODUCT_NAME} desktop client
License: ${LICENSE}
URL: ${HOMEPAGE}
Packager: ${MAINTAINER}
${RPM_REQUIRES.map((r) => `Requires: ${r}`).join("\n")}

%description
${PRODUCT_NAME} desktop client.

%install
mkdir -p %{buildroot}
cp -a '${stage}'/. %{buildroot}/

%files
%defattr(-,root,root,-)
${INSTALL_DIR}
/usr/bin/${EXECUTABLE}
/usr/share/applications/${PACKAGE_NAME}.desktop
/usr/share/icons/hicolor/${APP_ICON_SIZE}/apps/${PACKAGE_NAME}.png
${UNIT_DIR}/${DAEMON_UNIT}
${UNIT_DIR}/${BOOT_LOCK_UNIT}

%post
    if command -v update-desktop-database > /dev/null 2>&1; then
      update-desktop-database -q /usr/share/applications || true
    fi
    if command -v gtk-update-icon-cache > /dev/null 2>&1; then
      gtk-update-icon-cache -q -t -f /usr/share/icons/hicolor || true
    fi
    if command -v selinuxenabled > /dev/null 2>&1 && selinuxenabled; then
      if command -v semanage > /dev/null 2>&1; then
        semanage fcontext -a -t bin_t '${DAEMON_PATH}' > /dev/null 2>&1 || true
      fi
      chcon -t bin_t '${DAEMON_PATH}' > /dev/null 2>&1 || true
    fi
${serviceSetup()}exit 0

%preun
if [ "$1" = 0 ]; then
${serviceTeardown()}fi
exit 0

%postun
if [ "$1" = 0 ]; then
    if command -v update-desktop-database > /dev/null 2>&1; then
      update-desktop-database -q /usr/share/applications || true
    fi
    if command -v semanage > /dev/null 2>&1; then
      semanage fcontext -d '${DAEMON_PATH}' > /dev/null 2>&1 || true
    fi
    if [ -d /run/systemd/system ] && command -v systemctl > /dev/null 2>&1; then
      systemctl daemon-reload || true
    fi
fi
exit 0
`;
}

// The Arch package, as the AUR wants a prebuilt one: a PKGBUILD that takes
// the release's .deb apart, and the install script pacman runs around it.
// debs is { amd64: { sha256 }, arm64: { sha256 } }, either or both.
export function pkgbuild({ version, debs }) {
  const arches = Object.keys(ARCHES).filter((a) => debs[a]);
  const sources = arches.map((a) => {
    const name = debFileName(version, a);
    return `source_${ARCHES[a].pacman}=("${name}::${RELEASES}/v${version}/${name}")
sha256sums_${ARCHES[a].pacman}=('${debs[a].sha256}')`;
  });
  return `# Maintainer: ${MAINTAINER}
pkgname=${PACMAN_NAME}
pkgver=${pacmanVersion(version)}
pkgrel=1
pkgdesc="${PRODUCT_NAME} desktop client"
arch=(${arches.map((a) => `'${ARCHES[a].pacman}'`).join(" ")})
url="${HOMEPAGE}"
license=('${LICENSE}')
depends=(${PACMAN_DEPENDS.map((d) => `'${d}'`).join(" ")})
provides=('${PACKAGE_NAME}')
conflicts=('${PACKAGE_NAME}')
options=('!strip' '!debug')
install=${PACKAGE_NAME}.install
${sources.join("\n")}

package() {
  bsdtar -xf "$srcdir"/data.tar.* -C "$pkgdir"
  install -d "$pkgdir/usr/bin"
  ln -s '${APP_PATH}' "$pkgdir/usr/bin/${EXECUTABLE}"
}
`;
}

export function pacmanInstall() {
  return `post_install() {
${serviceSetup()}}

post_upgrade() {
  post_install
}

pre_remove() {
${serviceTeardown()}}

post_remove() {
  if [ -d /run/systemd/system ] && command -v systemctl > /dev/null 2>&1; then
    systemctl daemon-reload || true
  fi
}
`;
}

// AppRun: the AppImage's entry point. The app finds its daemon and icons in
// $APPDIR/resources, as the Electron AppImage laid them out.
export function appRun() {
  return `#!/bin/sh
HERE="$(dirname "$(readlink -f "$0")")"
exec "$HERE/${EXECUTABLE}" "$@"
`;
}

// The AppImage's desktop entry: appimagetool wants Exec; AppRun runs the app.
export function appImageDesktopEntry() {
  return desktopEntry("AppRun");
}

// Parses dpkg-shlibdeps -O output ("shlibs:Depends=a (>= 1), b, c | d").
export function parseShlibs(output) {
  const line = output.split("\n").find((l) => l.startsWith("shlibs:Depends="));
  if (!line) return [];
  return line
    .slice("shlibs:Depends=".length)
    .split(",")
    .map((s) => s.trim())
    .filter(Boolean);
}

function depName(dep) {
  return dep.split(/[\s(|]/)[0];
}

function depMinVersion(dep) {
  const m = dep.match(/^\S+\s*\(>=\s*([^)]+)\)$/);
  return m ? m[1].trim() : null;
}

// Merges dpkg-shlibdeps' list into the base list. A package both lists name
// keeps the stricter ">=" (compare is dpkg --compare-versions a gt b).
export function mergeDepends(base, shlibs, compare) {
  const out = [...base];
  for (const dep of shlibs) {
    const i = out.findIndex((d) => !d.includes("|") && depName(d) === depName(dep));
    if (i < 0) {
      if (!out.includes(dep)) out.push(dep);
      continue;
    }
    const a = depMinVersion(out[i]);
    const b = depMinVersion(dep);
    if (b && (!a || compare(b, a))) out[i] = dep;
  }
  return out;
}

function run(cmd, args, opts = {}) {
  const r = spawnSync(cmd, args, { stdio: opts.capture ? ["ignore", "pipe", "inherit"] : "inherit", encoding: "utf8", ...opts });
  if (r.error) throw new Error(`${cmd}: ${r.error.message}`);
  if (r.status !== 0) throw new Error(`${cmd} ${args.join(" ")} exited ${r.status}`);
  return r.stdout ?? "";
}

function has(cmd) {
  return spawnSync("sh", ["-c", `command -v ${cmd}`], { stdio: "ignore" }).status === 0;
}

function copy(src, dst, mode) {
  fs.mkdirSync(path.dirname(dst), { recursive: true });
  fs.copyFileSync(src, dst);
  fs.chmodSync(dst, mode);
}

function write(dst, text, mode) {
  fs.mkdirSync(path.dirname(dst), { recursive: true });
  fs.writeFileSync(dst, text);
  fs.chmodSync(dst, mode);
}

function sizeKiB(dir) {
  let bytes = 0;
  for (const e of fs.readdirSync(dir, { withFileTypes: true, recursive: true })) {
    if (e.isFile()) bytes += fs.statSync(path.join(e.parentPath, e.name)).size;
  }
  return Math.ceil(bytes / 1024);
}

// The app's own tree: the binary, resources/daemon/daemon, resources/build.
function stageApp(dir, { app, daemon }) {
  copy(app, path.join(dir, EXECUTABLE), 0o755);
  copy(daemon, path.join(dir, "resources", "daemon", "daemon"), 0o755);
  for (const icon of RESOURCE_ICONS) {
    copy(path.join(buildDir, icon), path.join(dir, "resources", "build", icon), 0o644);
  }
}

function shlibDepends(binaries) {
  if (!has("dpkg-shlibdeps")) {
    console.warn("dpkg-shlibdeps not found (dpkg-dev): Depends lists only the base libraries");
    return [];
  }
  // dpkg-shlibdeps reads debian/control from the working directory.
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "pangeavpn-shlibs-"));
  try {
    write(path.join(tmp, "debian", "control"), `Source: ${PACKAGE_NAME}\n\nPackage: ${PACKAGE_NAME}\nArchitecture: any\n`, 0o644);
    const out = run("dpkg-shlibdeps", ["-O", ...binaries.map((b) => `-e${path.resolve(b)}`)], { cwd: tmp, capture: true });
    return parseShlibs(out);
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true });
  }
}

function dpkgGreater(a, b) {
  return spawnSync("dpkg", ["--compare-versions", a, "gt", b], { stdio: "ignore" }).status === 0;
}

export function buildDeb({ app, daemon, version, arch, out }) {
  const stage = fs.mkdtempSync(path.join(os.tmpdir(), "pangeavpn-deb-"));
  try {
    stageSystem(stage, { app, daemon });
    const installedSizeKiB = sizeKiB(stage);
    const depends = mergeDepends(BASE_DEPENDS, shlibDepends([app, daemon]), dpkgGreater);
    write(path.join(stage, "DEBIAN", "control"), controlFile({ version: debVersion(version), arch, installedSizeKiB, depends }), 0o644);
    write(path.join(stage, "DEBIAN", "postinst"), postinst(), 0o755);
    write(path.join(stage, "DEBIAN", "prerm"), prerm(), 0o755);
    write(path.join(stage, "DEBIAN", "postrm"), postrm(), 0o755);
    chmodDirectories(stage);
    const deb = path.join(out, debFileName(version, arch));
    run("dpkg-deb", ["--root-owner-group", "-Zxz", "--build", stage, deb]);
    return deb;
  } finally {
    fs.rmSync(stage, { recursive: true, force: true });
  }
}

// The tree every package installs: the app under /opt, its desktop entry
// and icon, and the daemon's two units.
function stageSystem(stage, { app, daemon }) {
  stageApp(path.join(stage, INSTALL_DIR.slice(1)), { app, daemon });
  write(path.join(stage, "usr", "share", "applications", `${PACKAGE_NAME}.desktop`), desktopEntry(APP_PATH), 0o644);
  copy(
    path.join(buildDir, APP_ICON),
    path.join(stage, "usr", "share", "icons", "hicolor", APP_ICON_SIZE, "apps", `${PACKAGE_NAME}.png`),
    0o644
  );
  write(path.join(stage, UNIT_DIR.slice(1), BOOT_LOCK_UNIT), bootLockUnit(), 0o644);
  write(path.join(stage, UNIT_DIR.slice(1), DAEMON_UNIT), daemonUnit(), 0o644);
}

function chmodDirectories(stage) {
  // Directories 0755 whatever the umask was.
  for (const e of fs.readdirSync(stage, { withFileTypes: true, recursive: true })) {
    if (e.isDirectory()) fs.chmodSync(path.join(e.parentPath, e.name), 0o755);
  }
  fs.chmodSync(stage, 0o755);
}

// Needs rpmbuild (the rpm package, on Debian and Ubuntu too).
export function buildRpm({ app, daemon, version, arch, out }) {
  const top = fs.mkdtempSync(path.join(os.tmpdir(), "pangeavpn-rpm-"));
  try {
    const stage = path.join(top, "stage");
    stageSystem(stage, { app, daemon });
    fs.mkdirSync(path.join(stage, "usr", "bin"), { recursive: true });
    fs.symlinkSync(APP_PATH, path.join(stage, "usr", "bin", EXECUTABLE));
    chmodDirectories(stage);
    const spec = path.join(top, `${PACKAGE_NAME}.spec`);
    write(spec, rpmSpec({ version, stage }), 0o644);
    run("rpmbuild", [
      "-bb", "--target", ARCHES[arch].rpm,
      "--define", `_topdir ${top}`,
      "--define", `_rpmdir ${top}/RPMS`,
      "--define", "_rpmfilename package.rpm",
      spec
    ]);
    const rpm = path.join(out, rpmFileName(version, arch));
    fs.copyFileSync(path.join(top, "RPMS", "package.rpm"), rpm);
    return rpm;
  } finally {
    fs.rmSync(top, { recursive: true, force: true });
  }
}

// Writes PKGBUILD and the install script beside it, for the .deb files given.
export function writePkgbuild({ version, debs, out }) {
  fs.mkdirSync(out, { recursive: true });
  const hashed = {};
  for (const [arch, file] of Object.entries(debs)) hashed[arch] = { sha256: sha256File(file) };
  write(path.join(out, "PKGBUILD"), pkgbuild({ version, debs: hashed }), 0o644);
  write(path.join(out, `${PACKAGE_NAME}.install`), pacmanInstall(), 0o644);
  return path.join(out, "PKGBUILD");
}

function fetchPinned(url, sha256, dst) {
  // Kept when it is there with the pinned hash; missing, unreadable or
  // different, it is fetched again.
  try {
    if (sha256File(dst) === sha256) return dst;
  } catch {
    // Not there yet.
  }
  return downloadPinned(url, sha256, dst, { mode: 0o755 });
}

export async function buildAppImage({ app, daemon, version, arch, out, appimagetool, runtime }) {
  const a = ARCHES[arch].appImage;
  const tools = path.join(out, ".tools");
  appimagetool ??= await fetchPinned(
    `https://github.com/AppImage/appimagetool/releases/download/${APPIMAGETOOL.version}/appimagetool-${a}.AppImage`,
    APPIMAGETOOL[a],
    path.join(tools, `appimagetool-${APPIMAGETOOL.version}-${a}.AppImage`)
  );
  runtime ??= await fetchPinned(
    `https://github.com/AppImage/type2-runtime/releases/download/${RUNTIME.version}/runtime-${a}`,
    RUNTIME[a],
    path.join(tools, `runtime-${RUNTIME.version}-${a}`)
  );

  const appDir = fs.mkdtempSync(path.join(os.tmpdir(), "pangeavpn-appdir-"));
  try {
    stageApp(appDir, { app, daemon });
    write(path.join(appDir, "AppRun"), appRun(), 0o755);
    write(path.join(appDir, `${PACKAGE_NAME}.desktop`), appImageDesktopEntry(), 0o644);
    copy(path.join(buildDir, APP_ICON), path.join(appDir, `${PACKAGE_NAME}.png`), 0o644);
    fs.symlinkSync(`${PACKAGE_NAME}.png`, path.join(appDir, ".DirIcon"));
    const image = path.join(out, appImageFileName(version, arch));
    // No FUSE in containers: the tool runs from its extracted self.
    run(appimagetool, ["--no-appstream", "--runtime-file", runtime, appDir, image], {
      env: { ...process.env, ARCH: a, APPIMAGE_EXTRACT_AND_RUN: "1", VERSION: version }
    });
    return image;
  } finally {
    fs.rmSync(appDir, { recursive: true, force: true });
  }
}

function parseArgs(argv) {
  const opts = { arch: "amd64", out: path.join(rootDir, "dist", "linux") };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    const [key, inline] = a.split(/=(.*)/s, 2);
    const value = () => inline ?? argv[++i];
    switch (key) {
      case "--app": opts.app = value(); break;
      case "--daemon": opts.daemon = value(); break;
      case "--version": opts.version = value(); break;
      case "--arch": opts.arch = value(); break;
      case "--out": opts.out = value(); break;
      case "--appimagetool": opts.appimagetool = value(); break;
      case "--runtime": opts.runtime = value(); break;
      case "--skip-deb": opts.skipDeb = true; break;
      case "--skip-rpm": opts.skipRpm = true; break;
      case "--pkgbuild": opts.pkgbuild = value(); break;
      case "--deb": (opts.debs ??= []).push(value()); break;
      case "--skip-appimage": opts.skipAppImage = true; break;
      default: throw new Error(`unknown argument ${a}`);
    }
  }
  return opts;
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (opts.pkgbuild) {
    // Any system: it only reads the .deb files and writes two text files.
    if (!opts.version || !opts.debs?.length) throw new Error("usage: package-linux.mjs --pkgbuild <dir> --version <v> --deb <file> [--deb <file>]");
    const debs = {};
    for (const file of opts.debs) {
      const arch = Object.keys(ARCHES).find((a) => path.basename(file) === debFileName(opts.version, a));
      if (!arch) throw new Error(`${file} is not a .deb of version ${opts.version}`);
      debs[arch] = file;
    }
    console.log(`PKGBUILD: ${writePkgbuild({ version: opts.version, debs, out: opts.pkgbuild })}`);
    return;
  }
  if (process.platform !== "linux") throw new Error("package-linux must run on Linux");
  if (!opts.app || !opts.daemon || !opts.version) {
    throw new Error("usage: package-linux.mjs --app <pangeavpn> --daemon <daemon> --version <v> [--arch amd64|arm64]");
  }
  if (!ARCHES[opts.arch]) throw new Error(`unknown arch ${opts.arch}`);
  if (!validVersion(opts.version)) throw new Error(`not a Debian version: ${opts.version}`);
  for (const f of [opts.app, opts.daemon]) {
    if (!fs.statSync(f).isFile()) throw new Error(`${f} is not a file`);
  }
  fs.mkdirSync(opts.out, { recursive: true });
  if (!opts.skipDeb) console.log(`deb: ${buildDeb(opts)}`);
  // Where rpmbuild is: the release's build has it, a developer's machine
  // need not.
  if (!opts.skipRpm) {
    if (has("rpmbuild")) console.log(`rpm: ${buildRpm(opts)}`);
    else console.warn("rpmbuild not found (the rpm package): no .rpm");
  }
  if (!opts.skipAppImage) console.log(`AppImage: ${await buildAppImage(opts)}`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  main().catch((err) => {
    console.error(err instanceof Error ? err.message : String(err));
    process.exit(1);
  });
}
