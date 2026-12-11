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
  controlFile,
  debFileName,
  debVersion,
  desktopEntry,
  mergeDepends,
  parseShlibs,
  postinst,
  postrm,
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
  assert.ok(!/systemctl/.test(s), "the daemon's service stays install-linux.sh's");
  assert.match(s, /^\s+configure\)$/m);
});

test("postrm only unlinks on remove or purge, never on upgrade", () => {
  const s = postrm();
  assert.match(s, /^#!\/bin\/sh\nset -e\n/);
  assert.match(s, /^\s+remove\|purge\)$/m);
  assert.match(s, /update-alternatives --remove 'pangeavpn' '\/opt\/PangeaVPN\/pangeavpn'/);
  assert.ok(!/upgrade/.test(s.replace(/^#.*$/gm, "")));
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
