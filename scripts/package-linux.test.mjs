// node --test scripts/package-linux.test.mjs
import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import {
  APP_ICON,
  APP_PATH,
  BASE_DEPENDS,
  RESOURCE_ICONS,
  appImageFileName,
  appRun,
  bootLockUnit,
  controlFile,
  daemonUnit,
  debFileName,
  debVersion,
  desktopEntry,
  mergeDepends,
  pacmanInstall,
  pacmanVersion,
  parseShlibs,
  pkgbuild,
  postinst,
  postrm,
  prerm,
  rpmFileName,
  rpmSpec,
  serviceSetup,
  serviceTeardown,
  validVersion
} from "./package-linux.mjs";

const root = path.resolve(import.meta.dirname, "..");

// A plain numeric compare is enough for the fixtures below.
const gt = (a, b) => a.localeCompare(b, undefined, { numeric: true }) > 0;

test("the package keeps the Electron .deb's name, path and artifact names", () => {
  const control = controlFile({ version: "0.9.0", arch: "amd64", installedSizeKiB: 12345, depends: BASE_DEPENDS });
  assert.match(control, /^Package: pangeavpn$/m);
  assert.match(control, /^Version: 0\.9\.0$/m);
  assert.match(control, /^Architecture: amd64$/m);
  assert.match(control, /^Installed-Size: 12345$/m);
  assert.match(control, /^Maintainer: Pangea <support@pangeavpn\.org>$/m);
  assert.match(control, /^Description: PangeaVPN\n .+\n$/m);
  assert.equal(APP_PATH, "/opt/PangeaVPN/pangeavpn");
  assert.equal(debFileName("0.9.0", "amd64"), "PangeaVPN_0.9.0_amd64.deb");
  assert.equal(appImageFileName("0.9.0", "amd64"), "PangeaVPN-0.9.0.AppImage");
  assert.equal(appImageFileName("0.9.0", "arm64"), "PangeaVPN-0.9.0-arm64.AppImage");
});

test("Depends carries the GTK runtime and the Electron package's tools, nothing of Electron's", () => {
  const depends = controlFile({ version: "1", arch: "amd64", installedSizeKiB: 1, depends: BASE_DEPENDS })
    .match(/^Depends: (.*)$/m)[1];
  for (const want of ["libgtk-4-1 (>= 4.22)", "libadwaita-1-0 (>= 1.9)", "iproute2", "wireguard-tools", "polkitd | policykit-1"]) {
    assert.ok(depends.split(", ").includes(want), `${want} in ${depends}`);
  }
  for (const electron of ["libnss3", "libxss1", "libgtk-3-0", "libasound2", "libgbm1"]) {
    assert.ok(!depends.includes(electron), `${electron} in ${depends}`);
  }
});

test("dpkg-shlibdeps output merges in, the stricter minimum winning", () => {
  const shlibs = parseShlibs("shlibs:Depends=libadwaita-1-0 (>= 1.9.2), libc6 (>= 2.38), libgtk-4-1 (>= 4.10), libglib2.0-0t64 (>= 2.80)\n");
  assert.deepEqual(shlibs, ["libadwaita-1-0 (>= 1.9.2)", "libc6 (>= 2.38)", "libgtk-4-1 (>= 4.10)", "libglib2.0-0t64 (>= 2.80)"]);
  const merged = mergeDepends(BASE_DEPENDS, shlibs, gt);
  assert.ok(merged.includes("libgtk-4-1 (>= 4.22)"), "a lower symbols minimum does not loosen GTK");
  assert.ok(merged.includes("libadwaita-1-0 (>= 1.9.2)"), "a higher one tightens libadwaita");
  assert.ok(!merged.includes("libadwaita-1-0 (>= 1.9)"));
  assert.ok(merged.includes("libc6 (>= 2.38)"));
  assert.ok(merged.includes("polkitd | policykit-1"));
  assert.equal(merged.filter((d) => d.startsWith("libgtk-4-1")).length, 1);
  assert.deepEqual(parseShlibs("nothing here"), []);
});

test("the desktop entry runs the installed binary under the old file's name and icon", () => {
  const entry = desktopEntry(APP_PATH);
  assert.match(entry, /^\[Desktop Entry\]$/m);
  assert.match(entry, /^Exec=\/opt\/PangeaVPN\/pangeavpn %U$/m);
  assert.match(entry, /^Icon=pangeavpn$/m);
  assert.match(entry, /^Categories=Network;$/m);
  assert.match(entry, /^Type=Application$/m);
});

test("postinst links /usr/bin/pangeavpn through the alternative Electron registered", () => {
  const s = postinst();
  assert.match(s, /^#!\/bin\/sh\nset -e\n/);
  assert.match(s, /update-alternatives --install "\$LINK" 'pangeavpn' "\$APP" 100/);
  assert.match(s, /APP='\/opt\/PangeaVPN\/pangeavpn'/);
  assert.match(s, /LINK='\/usr\/bin\/pangeavpn'/);
  assert.ok(!s.includes("chrome-sandbox"), "no Electron sandbox step");
  assert.match(s, /^\s+configure\)$/m);
});

// The package was once the app alone, as Electron's was, with the service
// left to install-linux.sh. Since releases carry it, installing it is the
// whole install.
test("postinst sets the daemon's service up, and only where there is a systemd to ask", () => {
  const s = postinst();
  assert.match(s, /groupadd --system 'pangeavpn'/);
  assert.match(s, /usermod -aG 'pangeavpn' "\$member"/);
  assert.match(s, /installer="\$\{SUDO_USER:-\}"/);
  assert.match(s, /mkdir -p '\/etc\/pangeavpn'/);
  assert.match(s, /systemctl enable 'pangea-killswitch-boot\.service' 'pangea-daemon\.service'/);
  // Every call that needs a running systemd is behind the check for one.
  for (const call of ["daemon-reload", "restart 'pangea-daemon.service'"]) {
    const at = s.indexOf(`systemctl ${call}`);
    assert.ok(at > 0, call);
    const guard = s.lastIndexOf("if [ -d /run/systemd/system ]; then", at);
    assert.ok(guard > 0 && !s.slice(guard, at).includes("\n      fi"), `${call} is guarded`);
  }
  // An install the script made gives way: its units would be read first.
  assert.match(s, /grep -qs '\^ExecStart=\/usr\/local\/bin\/pangea-daemon' '\/etc\/systemd\/system\/pangea-daemon\.service'/);
});

test("the units start the daemon the package installs, with its state in /etc/pangeavpn", () => {
  for (const unit of [daemonUnit(), bootLockUnit()]) {
    assert.match(unit, /^ExecStart=\/opt\/PangeaVPN\/resources\/daemon\/daemon/m);
    assert.match(unit, /^Environment=PANGEA_APP_SUPPORT_DIR=\/etc\/pangeavpn$/m);
    assert.match(unit, /^WantedBy=multi-user\.target$/m);
  }
  assert.match(bootLockUnit(), /--arm-boot-lock$/m);
  assert.match(bootLockUnit(), /^Before=network-pre\.target/m);
  assert.match(bootLockUnit(), /^After=.* nftables\.service netfilter-persistent\.service /m);
  assert.match(daemonUnit(), /^After=network-online\.target pangea-killswitch-boot\.service$/m);
});

test("prerm stops the daemon and lifts the kill switch on a remove, never on an upgrade", () => {
  const s = prerm();
  assert.match(s, /^#!\/bin\/sh\nset -e\n/);
  assert.match(s, /^\s+remove\|deconfigure\)$/m);
  assert.match(s, /systemctl stop 'pangea-daemon\.service'/);
  assert.match(s, /'\/opt\/PangeaVPN\/resources\/daemon\/daemon' --clear-killswitch/);
  assert.ok(!/upgrade/.test(s));
});

test("postrm only unlinks on remove or purge, never on upgrade", () => {
  const s = postrm();
  assert.match(s, /^#!\/bin\/sh\nset -e\n/);
  assert.match(s, /^\s+remove\|purge\)$/m);
  assert.match(s, /update-alternatives --remove 'pangeavpn' '\/opt\/PangeaVPN\/pangeavpn'/);
  assert.ok(!/upgrade/.test(s.replace(/^#.*$/gm, "")));
  // The daemon's state goes with a purge, not with a remove.
  assert.match(s, /if \[ "\$1" = purge \]; then\n\s+rm -rf '\/etc\/pangeavpn'/);
});

test("AppRun starts the binary beside it, where resources/ sits", () => {
  assert.match(appRun(), /exec "\$HERE\/pangeavpn" "\$@"/);
});

test("the artwork the package ships exists", () => {
  for (const icon of [APP_ICON, ...RESOURCE_ICONS]) {
    assert.ok(fs.statSync(path.join(root, "apps", "desktop", "build", icon)).isFile(), icon);
  }
});

test("versions are checked against Debian's alphabet", () => {
  assert.ok(validVersion("0.8.3-rc.4"));
  assert.ok(validVersion("0.0.0-ci.17"));
  assert.ok(validVersion("1.0~beta1"));
  assert.ok(!validVersion("v1.0"));
  assert.ok(!validVersion("1.0 beta"));
  assert.ok(!validVersion(""));
});

test("a pre-release is older than its release to dpkg", () => {
  assert.equal(debVersion("0.8.3-rc.5"), "0.8.3~rc.5");
  assert.equal(debVersion("1.0.0-beta.1"), "1.0.0~beta.1");
  assert.equal(debVersion("0.8.3"), "0.8.3");
  // CI's own builds are pre-releases of 0.0.0.
  assert.equal(debVersion("0.0.0-ci.123"), "0.0.0~ci.123");
  // Already Debian's, or not semver: as given.
  assert.equal(debVersion("0.8.3~rc.5"), "0.8.3~rc.5");
  assert.equal(debVersion("2026.1"), "2026.1");
  for (const v of ["0.8.3-rc.5", "0.8.3", "1.0.0-beta.1"]) {
    assert.ok(validVersion(debVersion(v)), v);
  }
});

test("every package sets the daemon up and takes it down with the same steps", () => {
  const setup = serviceSetup();
  const teardown = serviceTeardown();
  assert.match(setup, /systemctl enable 'pangea-killswitch-boot\.service' 'pangea-daemon\.service'/);
  assert.match(teardown, /--clear-killswitch/);
  for (const text of [postinst(), rpmSpec({ version: "0.8.3", stage: "/stage" }), pacmanInstall()]) {
    assert.ok(text.includes(setup));
  }
  for (const text of [prerm(), rpmSpec({ version: "0.8.3", stage: "/stage" }), pacmanInstall()]) {
    assert.ok(text.includes(teardown));
  }
});

test("the .rpm packs the staged tree, requires the toolkit by either distribution's name", () => {
  const spec = rpmSpec({ version: "0.8.3-rc.5", stage: "/stage" });
  assert.match(spec, /^Name: pangeavpn$/m);
  // rpm orders a tilde as dpkg does.
  assert.match(spec, /^Version: 0\.8\.3~rc\.5$/m);
  assert.match(spec, /^Requires: \(gtk4 >= 4\.22 or libgtk-4-1 >= 4\.22\)$/m);
  assert.match(spec, /^Requires: \(libadwaita >= 1\.9 or libadwaita-1-0 >= 1\.9\)$/m);
  assert.match(spec, /^cp -a '\/stage'\/\. %\{buildroot\}\/$/m);
  for (const file of ["/opt/PangeaVPN", "/usr/bin/pangeavpn", "/usr/lib/systemd/system/pangea-daemon.service", "/usr/lib/systemd/system/pangea-killswitch-boot.service"]) {
    assert.ok(spec.split("\n").includes(file), file);
  }
  // The daemon is taken down on a real removal only: an upgrade runs the
  // old package's %preun with 1.
  const preun = spec.slice(spec.indexOf("%preun\n"), spec.indexOf("%postun\n"));
  assert.match(preun, /^if \[ "\$1" = 0 \]; then$/m);
  // Nothing is compiled or stripped, and no percent sign of a script is
  // read as a macro.
  assert.match(spec, /^%global debug_package %\{nil\}$/m);
  const scripts = spec.slice(spec.indexOf("%post\n")).replace(/^%(post|preun|postun)$/gm, "");
  assert.ok(!scripts.includes("%"));
  assert.equal(rpmFileName("0.8.3", "amd64"), "PangeaVPN-0.8.3.x86_64.rpm");
  assert.equal(rpmFileName("0.8.3", "arm64"), "PangeaVPN-0.8.3.aarch64.rpm");
});

test("the PKGBUILD takes the release's .deb apart, for the architectures it is given", () => {
  const both = pkgbuild({ version: "0.8.3-rc.5", debs: { amd64: { sha256: "a".repeat(64) }, arm64: { sha256: "b".repeat(64) } } });
  assert.match(both, /^pkgname=pangeavpn-bin$/m);
  assert.match(both, /^pkgver=0\.8\.3rc\.5$/m);
  assert.match(both, /^arch=\('x86_64' 'aarch64'\)$/m);
  assert.match(both, /^provides=\('pangeavpn'\)$/m);
  assert.match(both, /^install=pangeavpn\.install$/m);
  assert.ok(both.includes('source_x86_64=("PangeaVPN_0.8.3-rc.5_amd64.deb::https://github.com/pangeavpn/pangeavpn-app/releases/download/v0.8.3-rc.5/PangeaVPN_0.8.3-rc.5_amd64.deb")'));
  assert.ok(both.includes(`sha256sums_aarch64=('${"b".repeat(64)}')`));
  assert.match(both, /'gtk4>=4\.22' 'libadwaita>=1\.9'/);
  const one = pkgbuild({ version: "0.8.3", debs: { amd64: { sha256: "a".repeat(64) } } });
  assert.match(one, /^arch=\('x86_64'\)$/m);
  assert.ok(!one.includes("aarch64"));
  const install = pacmanInstall();
  for (const fn of ["post_install()", "post_upgrade()", "pre_remove()", "post_remove()"]) assert.ok(install.includes(fn), fn);
});

test("a pre-release is older than its release to pacman", () => {
  // pacman allows no hyphen, and reads "3rc" as before "3".
  assert.equal(pacmanVersion("0.8.3-rc.5"), "0.8.3rc.5");
  assert.equal(pacmanVersion("0.8.3"), "0.8.3");
});
