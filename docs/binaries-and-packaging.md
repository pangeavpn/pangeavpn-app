# Binaries and packaging

PangeaVPN ships a native app for each platform together with a native Go daemon.
The app is a thin shell (WinUI 3 on Windows, SwiftUI/AppKit on macOS, GTK 4 on
Linux) over one Go core. On Windows the installer also carries WireGuard runtime
DLLs for the matching architecture. macOS and Linux embed the daemon with no
separate tunnel executables.

No Electron, Chromium or Node file is in any package. Node only runs the build
and packaging scripts. Each installer keeps the names, identifiers, install
locations and service steps of the Electron installer it replaced, so it
upgrades an Electron install in place. [Native desktop apps](native-desktop.md)
has that comparison in detail.

> [!IMPORTANT]
> Every platform build is host-native. Build Windows on Windows, macOS on macOS
> and Linux on Linux.

**On this page:** [Build matrix](#build-matrix) ·
[Prerequisites](#prerequisites) · [Pipeline](#packaging-pipeline) ·
[Daemon build](#daemon-build) · [Windows](#windows-package) ·
[macOS](#macos-package) · [Linux](#linux-package) ·
[Environment](#architecture-selection-and-environment) ·
[Integrity](#manifests-and-integrity) · [CI](#ci-and-releases) ·
[Source map](#source-map)

## Build matrix

| Platform | Command | Architectures | Installers | Managed service |
| --- | --- | --- | --- | --- |
| Windows | `npm run package:windows` | x64, arm64 | NSIS `.exe` | Installed automatically as `PangeaDaemon` |
| macOS | `npm run package:macos` | arm64, x64 | `.pkg` | Installed and started by the `.pkg` |
| Linux | `node scripts/package-linux.mjs` | the build machine's (amd64 or arm64) | `.deb` and AppImage | The `.deb` installs and starts the systemd service; the AppImage cannot, and `install-linux.sh` does it from a checkout |

The Windows and macOS scripts build both architectures by default, stage
standalone daemon artifacts, and write a SHA-256 manifest to
`dist/bin/<platform>/`. The Linux script packages an app and a daemon that are
already built.

## Prerequisites

### All platforms

- Node.js 24, the version CI uses. The packaging scripts use no npm packages,
  so `npm ci` is only needed for the reference page's checks and previews.
- The Go version [`daemon/go.mod`](../daemon/go.mod) names. The Windows arm64
  installer is built with the newer one
  [`scripts/lib/windows-go.mjs`](../scripts/lib/windows-go.mjs) names, the first
  to use the AES instructions there; `go` downloads it by itself and checks it
  against the Go checksum database. Its own TLS, which the app uses for the hub,
  DNS over HTTPS, its probes and the QUIC transports, says hello as Go 1.27 does:
  AES ciphers come first, as on x64, and three ML-DSA signature algorithms are
  added, which no Go setting takes out. What poses as Chrome goes through uTLS and
  does not change.
- Network access for Go modules, the pinned build tools the scripts download
  (NSIS on Windows, appimagetool on Linux) and, if you want NaiveProxy, its
  native artifacts.
- The platform's standard compiler and packaging tools.

You don't need a separate `npm run build` first. Each packaging script builds
the daemon and the app itself, except on Linux, where you pass it the two
binaries.

### Windows

- The .NET SDK that
  [`PangeaVPN.csproj`](../apps/desktop-windows/PangeaVPN/PangeaVPN.csproj)
  targets (.NET 10). The app is published self-contained, with the Windows App
  SDK runtime inside.
- A mingw C compiler for each target architecture, because the Go core is a cgo
  DLL (`pangeacore.dll`). The script takes `CC_AMD64` / `CC_ARM64`, or finds
  `x86_64-w64-mingw32-clang` / `aarch64-w64-mingw32-clang` (or `-gcc`) on
  `PATH`. CI uses llvm-mingw, which has both.
- `goversioninfo` 1.7.0:

  ```powershell
  go install github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.7.0
  ```

- `wireguard.dll` and `wintun.dll` for each target architecture. They are in the
  repository.
- 7-Zip, which the script uses to unpack NSIS and to read back the installer it
  built.
- LLVM `clang-cl` and the Visual Studio C++ tools, for a build with NaiveProxy.

NSIS itself is not a prerequisite. The script downloads the pinned NSIS 3.04
bundle and plugins electron-builder used, checks their SHA-256, and keeps them
under `%LOCALAPPDATA%\pangeavpn-build`. `PANGEA_NSIS_DIR` and
`PANGEA_NSIS_PLUGINS_DIR` point it at local copies instead.

### macOS

- Xcode (`xcodebuild`, `codesign`, `pkgbuild`, `productbuild`, `notarytool`).
- XcodeGen (`brew install xcodegen`): the Xcode project is generated from
  [`project.yml`](../apps/desktop-macos/project.yml).
- The NaiveProxy native archive for each architecture you build, if you need
  NaiveProxy.

### Linux

- A C compiler, pkg-config and the development packages of **GTK 4.22 and
  libadwaita 1.9 or newer**, plus GObject introspection's. The app's bindings
  (gotk4) are generated from those versions and call their functions
  unconditionally, so the app needs them at run time too. Ubuntu 26.04 and
  Fedora 44 ship them. On Ubuntu:
  `libgtk-4-dev libadwaita-1-dev libgirepository1.0-dev pkg-config gcc libc6-dev`.
- `dpkg-deb` to build the `.deb`, and `dpkg-shlibdeps` (`dpkg-dev`) so its
  `Depends` lists the libraries the binaries link.
- Runtime networking tools. The `.deb` declares `iproute2`, `wireguard-tools`
  and `polkitd | policykit-1`, and the kill switch also expects nftables or the
  iptables fallback.

## Packaging pipeline

```mermaid
flowchart LR
    Daemon[Build Go daemon<br/>for target architecture] --> Core[Build Go core<br/>pangeacore.dll / libpangeacore.a]
    Core --> App[Build native app]
    App --> Stage[Stage app, daemon and<br/>platform resources]
    Stage --> Pack[makensis / pkgbuild + productbuild /<br/>dpkg-deb + appimagetool]
    Pack --> Verify[Verify the package]
    Verify --> Manifest[Copy standalone files and<br/>write SHA-256 manifest]
```

On Linux the app imports the core as a Go package, so there is no separate core
build, and no manifest is written.

| Entry point | What it does |
| --- | --- |
| [`scripts/build-daemon.mjs`](../scripts/build-daemon.mjs) | Builds one daemon for the requested `GOOS` and `GOARCH` |
| [`scripts/build-core.mjs`](../scripts/build-core.mjs) | Builds the Go core's C ABI: `pangeacore.dll` for Windows, a universal `libpangeacore.a` for macOS |
| [`scripts/package-windows.mjs`](../scripts/package-windows.mjs) | Builds, stages, packs and verifies Windows x64 and arm64, one after the other |
| [`scripts/package-macos.mjs`](../scripts/package-macos.mjs) | Builds, signs, packs and verifies macOS arm64 and x64 one after the other, notarizing each `.pkg` when signing is configured |
| [`scripts/package-linux.mjs`](../scripts/package-linux.mjs) | Packs a built app and daemon as a `.deb` and an AppImage |
| [`scripts/verify-windows-package.mjs`](../scripts/verify-windows-package.mjs), [`scripts/verify-macos-package.mjs`](../scripts/verify-macos-package.mjs) | The checks the packaging scripts run on what they built, which can also be run on their own |

The version in every package comes from
[`apps/desktop/package.json`](../apps/desktop/package.json), which has to match
the root `package.json` (the Windows daemon build fails when they differ).

## Daemon build

Production daemon builds always include the `with_utls` Go build tag, because
VLESS + REALITY relies on sing-box's uTLS support.

NaiveProxy only gets compiled in when its native archive, headers and compiler
toolchain all resolve, and in that case the builder adds the `naive_cgo` tag
too. Otherwise the daemon contains a stub that reports NaiveProxy as
unavailable.

| Target | NaiveProxy |
| --- | --- |
| Windows x64/arm64 | Native CGO engine, when the inputs and `clang-cl` resolve |
| macOS x64/arm64 | Native CGO engine, when the matching archive resolves |
| Linux x64/arm64 | Stub. The native resolver has no Linux implementation yet |
| Android arm64-v8a | Native CGO engine, linked into the gomobile AAR (+16.6 MB) |
| Android arm/x86/x86_64 | Unlinked; the cascade skips NaiveProxy |
| Windows/macOS CI | `PANGEA_REQUIRE_NAIVE=1` turns missing native support into a build failure |

The native inputs come from either a local NaiveProxy checkout or the pinned
cache under `.cache/pangea-naive/`. See
[`scripts/lib/naive-cgo.mjs`](../scripts/lib/naive-cgo.mjs) and
[`scripts/lib/naive-cgo-darwin.mjs`](../scripts/lib/naive-cgo-darwin.mjs).

Android takes the pinned prebuilt only. `scripts/fetch-naive-android.mjs` stages
`libpangea_naive.a` under `daemon/internal/naive/android/arm64-v8a/`, where the
cgo directives in `cgo_android.go` expect it, and `gomobile bind` then gets
`-tags naive_cgo`. Every socket Chromium opens is routed back through
`VpnService.protect()` by the fork's `PangeaNaiveSetSocketProtector` hook;
without it naive would dial its server through the TUN it is establishing.

## Runtime resources

A packaged app finds its bundled daemon and its icons in a `resources`
directory: beside the executable on Windows and Linux, and
`PangeaVPN.app/Contents/Resources` on macOS. This is the layout the Electron
app had, kept so that an upgraded install and the installers' service steps
find the same paths:

```text
resources/daemon/PangeaDaemon.exe   # Windows
resources/daemon/daemon             # macOS and Linux
resources/build/                    # tray and notification icons
```

The lookup is in
[`daemon/desktopcore/platform/resources.go`](../daemon/desktopcore/platform/resources.go).

There's no separate `wg`, `wg-quick`, `wireguard-go`, Cloak or NaiveProxy
executable in the bundle, since those engines all run in-process. The daemon
still uses standard OS tools for service management, routes, DNS and the
firewall.

Icons, installer artwork and the macOS package scripts are still kept in
[`apps/desktop/build`](../apps/desktop/build), where the Electron build had
them. The native packaging scripts read them from there.

### Windows binary inputs

The daemon builder needs both DLLs for the target Go architecture:

```text
apps/desktop/build/amd64/wireguard.dll
apps/desktop/build/amd64/wintun.dll
apps/desktop/build/arm64/wireguard.dll
apps/desktop/build/arm64/wintun.dll
```

The lower-level daemon builder also understands `x86` and `arm` source folders,
but the installer pipeline only produces x64 and arm64.

For each architecture, the build copies the matching files to:

```text
daemon/bin/PangeaDaemon.exe
daemon/bin/wireguard.dll
daemon/bin/wintun.dll
```

`package-windows.mjs` then puts that staged set under `resources/daemon/`.

> [!NOTE]
> The repository also carries `apps/desktop/resources/bin/win/wintun.dll`, which
> is packaged under `resources/bin/win/`. It's separate from the
> architecture-matched DLL set the daemon loads side by side.

## Windows package

### Build

```powershell
npm run package:windows          # x64 and arm64
npm run package:windows:x64      # x64 only
```

To build one architecture directly, to repack without rebuilding, or to verify
installers again:

```powershell
node scripts/package-windows.mjs --arch arm64
node scripts/package-windows.mjs --arch arm64 --skip-build
node scripts/verify-windows-package.mjs
```

For each architecture the script builds the daemon and `pangeacore.dll`,
publishes the WinUI app self-contained with `dotnet publish`, stages the install
layout under `dist/windows/<arch>/app`, and compiles
[`pangeavpn.nsi`](../apps/desktop-windows/installer/pangeavpn.nsi) with plain
`makensis`.

The verifier runs on the staged layout and again on the finished installer,
which it lists and partly unpacks with 7-Zip. It fails when something the
installed app or the service steps need is missing, when a binary is built for
the wrong architecture, or when any Electron, Chromium or Node file is present.

### Outputs

```text
dist/installers/PangeaVPN-Setup-<version>-<arch>.exe
dist/bin/windows/
|-- installer/
|   |-- x64/PangeaVPN-Setup-<version>-x64.exe
|   `-- arm64/PangeaVPN-Setup-<version>-arm64.exe
|-- daemon/
|   |-- PangeaDaemon-x64.exe
|   |-- PangeaDaemon-arm64.exe
|   |-- wireguard-x64.dll
|   |-- wireguard-arm64.dll
|   |-- wintun-x64.dll
|   `-- wintun-arm64.dll
`-- manifest.json
```

### Installer behavior

The assisted, per-machine NSIS installer:

1. installs the app, replacing an Electron install in the same directory;
2. stages the daemon and DLLs in `%ProgramData%\PangeaVPN\`;
3. creates `PangeaDaemon` as an automatic LocalSystem service;
4. sets it to restart on failure;
5. lets built-in users query and start the service;
6. starts the service;
7. optionally adds a desktop shortcut for all users.

The packaged app expects that service to exist. There's no packaged fallback
that runs the daemon portably.

Uninstalling removes the service binaries and shortcuts. It deliberately leaves
runtime state (configuration, token and logs) in the support directory. The
service steps are in
[`include/pangea.nsh`](../apps/desktop-windows/installer/include/pangea.nsh).

### Icons and artwork

| Asset | Used for |
| --- | --- |
| `apps/desktop/built/pangeavpn.ico` | The app executable, installer, uninstaller and installer header icon |
| `apps/desktop/build/PangeaVPN_connected.ico` | The runtime icon while connected |
| `apps/desktop/build/installerHeader.bmp` | NSIS header artwork |
| `apps/desktop/build/installerSidebar.bmp` | NSIS install and uninstall sidebar |

The primary icon is copied into the app resources as `build/PangeaVPN.ico` for
runtime use. The two BMPs are committed; on Windows,
`node apps/desktop/scripts/build-installer-art.mjs` regenerates them from
`apps/desktop/build/art-src`.

## macOS package

### Build

```bash
npm run package:macos                       # arm64 and x64
npm run package:macos:arm64                 # Apple Silicon only
node scripts/package-macos.mjs --arch x64   # Intel only
```

For each architecture the script builds the daemon, builds the app with
`xcodebuild` against the universal `libpangeacore.a`, stages the daemon at
`Contents/Resources/daemon/daemon`, signs inside-out, and builds the `.pkg` with
`pkgbuild` and `productbuild`. [Native desktop apps](native-desktop.md#macos-pkg)
lists each step beside the electron-builder step it reproduces.

### Outputs

```text
dist/installers/PangeaVPN-<version>-arm64.pkg
dist/installers/PangeaVPN-<version>.pkg        # x64
dist/bin/mac/
|-- installer/
|   |-- arm64/PangeaVPN-<version>-arm64.pkg
|   `-- x64/PangeaVPN-<version>-x64.pkg
|-- daemon/
|   |-- daemon-arm64
|   `-- daemon-x64
|-- bin/mac/
`-- manifest.json
```

`bin/mac/` collects any standalone files from `apps/desktop/resources/bin/mac/`.
For now that folder only holds repository placeholders.

### What the package installs

The `.pkg` is the whole install. Its scripts run as root:

| Script | What it does |
| --- | --- |
| `preinstall` | Quits a running app and boots out the old services, so nothing is replaced while it runs |
| `postinstall` | Copies the daemon to `/Library/Application Support/PangeaVPN/PangeaDaemon`, creates the split tunnelling group, installs `/Library/LaunchDaemons/com.pangea.pangeavpn.daemon.plist` (`RunAtLoad`, `KeepAlive`) and `com.pangea.pangeavpn.pf.plist`, then bootstraps and starts both |

The pf service enables pf at boot whenever a kill switch anchor is on disk. The
daemon creates its own token on first start.

[`scripts/install-mac-online.sh`](../scripts/install-mac-online.sh) stays for the
`curl -fsSL https://pangeavpn.org/install-mac.sh | bash` command that installed
apps up to 0.8.x show for updates. It downloads the release's `.pkg`, checks it
against `SHA256SUMS.txt` and Gatekeeper, and runs it. Releases from before the
`.pkg` was published only have the old installer DMG, which it falls back to.

See the package's [`preinstall`](../apps/desktop/build/pkg-scripts/preinstall)
and [`postinstall`](../apps/desktop/build/pkg-scripts/postinstall).

### In-app updates

From 0.8.2 the macOS app installs updates itself, with no password prompt.
It downloads the release's `.pkg` and `SHA256SUMS.txt`, checks the digest,
and hands the file to the root daemon (`POST /update/install`). The daemon
copies it into a root-only directory and installs it only if all of these hold:

- `pkgutil` reports a Developer ID Installer signature from the Team ID the
  daemon itself is signed with, so ad-hoc builds never self-update;
- Gatekeeper's verdict is `Notarized Developer ID` from that same team;
- the package identifier is `com.pangea.pangeavpn`;
- its version is newer than the root-owned installed app, which rules out
  downgrades.

`installer` then runs in its own session, because the package's `preinstall`
stops the daemon. It quits the app, `postinstall` restarts the services, and the
app reopens for the console user. A failed install re-bootstraps the services.
Anything that goes wrong in the app falls back to opening the release page.
Installs older than 0.8.2 update by hand once. A release-candidate install asks
the hub for newer candidates too.

## Linux package

### Build

The Linux script does not build anything. Build the app and the daemon, then
hand both to it:

```bash
VERSION=$(node -p 'require("./apps/desktop/package.json").version')
(cd apps/desktop-linux && go build -trimpath -ldflags "-X main.version=$VERSION" -o pangeavpn .)
node scripts/build-daemon.mjs
node scripts/package-linux.mjs --app apps/desktop-linux/pangeavpn --daemon daemon/bin/daemon \
  --version "$VERSION" --arch amd64
```

`--arch` is `amd64` or `arm64` and must match the binaries; the app is a cgo
program, so build it on the architecture it is for. `--skip-deb` and
`--skip-appimage` leave one package out. The script downloads pinned copies of
appimagetool and the static AppImage runtime into `<out>/.tools` and checks
their SHA-256.

### Outputs

```text
dist/linux/
|-- PangeaVPN_<version>_<arch>.deb
|-- PangeaVPN-<version>.<arch>.rpm       # where rpmbuild is installed
`-- PangeaVPN-<version>.AppImage        # PangeaVPN-<version>-arm64.AppImage on arm64
```

The `.rpm` (Fedora 44, openSUSE Tumbleweed) holds the same tree as the `.deb`
and its scriptlets set the service up the same way. The Arch package
(`pangeavpn-bin`) is a `PKGBUILD` that unpacks the release's `.deb`:
`node scripts/package-linux.mjs --pkgbuild <dir> --version <v> --deb <file>`
writes it with `pangeavpn.install`, and `scripts/ci/arch-package.sh` builds it
with `makepkg` in an Arch container.

The `.deb` keeps the Electron package's name (`pangeavpn`) and its
`/opt/PangeaVPN` layout, so it upgrades that package in place. It depends on GTK
4.22 and libadwaita 1.9 in place of Electron's libraries. The AppImage does not
bundle GTK or libadwaita, so it needs a distribution that ships those versions
as well.

### Service installation

The AppImage and `.deb` both include `resources/daemon/daemon`.

The `.deb` is a complete install. It ships `pangea-daemon.service` and
`pangea-killswitch-boot.service` in `/usr/lib/systemd/system`, both starting
the daemon at `/opt/PangeaVPN/resources/daemon/daemon` with its state in
`/etc/pangeavpn`. Its `postinst` creates the `pangeavpn` group, adds whoever
ran the install (`SUDO_USER`, or pkexec's user; every sign-in account when
neither is known, as under a software centre), enables both services and
starts the daemon. An install the script below made gives way: its units in
`/etc/systemd/system` and its daemon are removed, since systemd would read
those units first and nothing would ever update that daemon. `prerm` stops
and disables the services on a remove and runs the daemon's
`--clear-killswitch`, so no lock outlives the app; an upgrade stops nothing,
and `postinst` restarts the daemon on the new binary. A purge deletes
`/etc/pangeavpn`. Where there is no systemd (a container), every systemd step
is skipped and the package still installs.

The AppImage cannot install a service. Without one the app starts the bundled
daemon as the user, which can sign in but not bring a tunnel up, so the
AppImage is not attached to releases.

For a complete install from source, on systems the `.deb` is not for, run:

```bash
./scripts/install-linux.sh
```

That script checks for GTK 4.22 and libadwaita 1.9 with pkg-config, builds the
app and the daemon, and installs the app as a plain binary at
`/opt/PangeaVPN/pangeavpn` with its icons in `/opt/PangeaVPN/resources/build`,
the same paths the `.deb` uses. It stages the daemon at
`/usr/local/bin/pangea-daemon` and creates `/etc/pangeavpn/` and the `pangeavpn`
group. It then enables `pangea-daemon.service` along with
`pangea-killswitch-boot.service`, a oneshot that re-applies a held kill switch
after any firewall service has started and before `network-pre.target`.

Earlier versions of the script installed an Electron AppImage at
`/opt/PangeaVPN/PangeaVPN.AppImage`. Running the script again removes it,
rewrites the desktop entry, and repoints the installing user's launch-at-login
entry at the new binary.

Without a managed service, the desktop app starts its bundled daemon itself, as
the user it runs as. A working tunnel needs the root service the script
installs.

## Architecture selection and environment

Windows and macOS take an architecture filter on the command line or through the
environment:

```bash
node scripts/package-windows.mjs --arch x64
node scripts/package-macos.mjs --arch arm64
```

```text
PANGEA_BUILD_ARCHES=x64
PANGEA_BUILD_ARCHES=x64,arm64
```

| Variable | Purpose |
| --- | --- |
| `PANGEA_REQUIRE_NAIVE=1` | Fail if the native NaiveProxy engine can't be linked |
| `PANGEA_NAIVEPROXY_SRC` | Use a different local NaiveProxy source directory |
| `PANGEA_CLANG_CL` | Use a different path to `clang-cl.exe` on Windows |
| `PANGEA_BUILD_ARCHES` | Choose the Windows/macOS output architectures |
| `CC_AMD64`, `CC_ARM64` | The C compiler for the Windows Go core, per architecture |
| `PANGEA_NSIS_DIR`, `PANGEA_NSIS_PLUGINS_DIR` | Use local copies of NSIS and its plugins on Windows |
| `PANGEA_WINDOWS_WORK_DIR` | Move the Windows work directory from `dist/windows` |
| `PANGEA_CORE_PREBUILT=1` | Reuse an existing `libpangeacore.a` on macOS |
| `MAC_CODESIGN_IDENTITY`, `APPLE_API_KEY`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER` | macOS signing and notarization, below |
| `PANGEA_APP_SUPPORT_DIR` | Move the daemon's runtime state directory |

The build scripts normally set `GOOS`, `GOARCH`, the CGO variables and the
NaiveProxy compiler wrapper variables themselves.

## Manifests and integrity

The Windows and macOS manifests record:

- when they were generated and which architectures were selected;
- each artifact's type and filename;
- its source and output path;
- its size in bytes;
- its SHA-256 digest;
- the Go architecture, for daemon artifacts.

> [!NOTE]
> There's no Windows code-signing certificate yet. Release CI publishes
> `SHA256SUMS.txt` next to the installers so anyone can check a download
> independently.

### macOS signing and notarization

`package-macos.mjs` signs with Developer ID when `MAC_CODESIGN_IDENTITY` is set
to the shared part of the certificate names, `Name (TEAMID)`. The app and the
daemon inside it are signed with `Developer ID Application: Name (TEAMID)` under
the hardened runtime, and the pkg with `Developer ID Installer: Name (TEAMID)`.
Both certificates must be in a keychain on the search list. Without it, the
build is ad-hoc signed, still with the hardened runtime.

With `APPLE_API_KEY` (path to an App Store Connect `.p8` key), `APPLE_API_KEY_ID`
and `APPLE_API_ISSUER` also set, each pkg is notarized, stapled and checked
with `spctl`.

CI builds signed installers on every event except pull requests, from these
repository secrets:

| Secret | Value |
|---|---|
| `MAC_CERTS_P12_BASE64` | `base64 -i certs.p12`, one `.p12` holding both Developer ID certificates and their keys |
| `MAC_CERTS_P12_PASSWORD` | The `.p12` export password |
| `APPLE_API_KEY_P8_BASE64` | `base64 -i AuthKey_XXXXXXXXXX.p8` |
| `APPLE_API_KEY_ID` | The key's ID |
| `APPLE_API_ISSUER` | The issuer ID shown above the App Store Connect key list |

The package keeps a Developer ID daemon's signature when it copies it, so the
root service runs the binary Apple notarized. An ad-hoc daemon is re-signed
after the copy.

## CI and releases

[`build-desktop.yml`](../.github/workflows/build-desktop.yml):

1. runs the desktop tests, `go vet` and the Go tests on Ubuntu, Windows and
   macOS;
2. builds and verifies the Windows x64/arm64 NSIS installers, and starts the
   x64 app once;
3. builds the macOS arm64/x64 `.pkg` installers, Developer ID signed and
   notarized on every event except pull requests;
4. requires native NaiveProxy support for the Windows and macOS artifacts;
5. builds the Linux `.deb`, `.rpm` and AppImage for amd64 and arm64 in an
   Ubuntu 26.04 container and uploads them as workflow artifacts;
6. for tagged releases, builds the Android phone and TV apps by calling
   [`build-android.yml`](../.github/workflows/build-android.yml), which signs
   them with the repository's release keystore;
7. for tagged releases, publishes the Windows `.exe` files, the macOS `.pkg`
   files, the Linux `.deb` and `.rpm` files, the Arch package (built from the
   release's `.deb`, with its `PKGBUILD` in the `pangeavpn-aur` artifact), the
   Android `.apk` files and `SHA256SUMS.txt`, which lists them all.

Steps 3 and 5 are skipped on a pull request,
where the native workflows below build and install the macOS and Linux
packages instead.

The AppImage is not attached to releases, since it cannot install the daemon
service. The standalone daemons and the per-platform JSON manifests are also
build outputs only, not GitHub release assets. A release goes out without the
Android apps, with a warning in its log, when the repository has no release
keystore (`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`,
`ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`): an unsigned APK installs nowhere.
It also goes out without them when the Android build fails, as it does while
the pinned naive release has no Android engine (a release build refuses to
link the stub); the Android job stays red in the run.

A job's `timeout-minutes` can run out while GitHub is still looking for a
runner to take it, and macOS runners are the scarce ones. So the jobs of the
release workflow, and the macOS jobs of the iOS and macOS workflows, have two
hours on top of their work, and the steps that do the work carry the limits
that end a hang. GitHub also gives up by itself, after 15 minutes or so,
with "The job was not acquired by Runner of type hosted even after multiple
attempts". [`rerun-on-runner-shortage.yml`](../.github/workflows/rerun-on-runner-shortage.yml)
watches the build workflows: a run that failed so, and only such a run, has
its failed jobs run again five minutes later, up to five times, and a
tag's release, skipped behind them, runs with them.

Two more workflows build, test and screenshot the Linux and macOS apps when
their sources change:
[`build-desktop-linux-native.yml`](../.github/workflows/build-desktop-linux-native.yml)
and
[`build-desktop-macos-native.yml`](../.github/workflows/build-desktop-macos-native.yml).

## Source map

| Concern | Source of truth |
| --- | --- |
| Root build commands | [`package.json`](../package.json) |
| Package version | [`apps/desktop/package.json`](../apps/desktop/package.json) |
| Host daemon build | [`scripts/build-daemon.mjs`](../scripts/build-daemon.mjs) |
| Go core build | [`scripts/build-core.mjs`](../scripts/build-core.mjs) |
| Windows artifacts | [`scripts/package-windows.mjs`](../scripts/package-windows.mjs), [`scripts/verify-windows-package.mjs`](../scripts/verify-windows-package.mjs) |
| macOS artifacts | [`scripts/package-macos.mjs`](../scripts/package-macos.mjs), [`scripts/verify-macos-package.mjs`](../scripts/verify-macos-package.mjs) |
| Linux artifacts | [`scripts/package-linux.mjs`](../scripts/package-linux.mjs) |
| NaiveProxy native resolution | [`scripts/lib/naive-cgo.mjs`](../scripts/lib/naive-cgo.mjs) |
| Windows installer and service steps | [`apps/desktop-windows/installer`](../apps/desktop-windows/installer) |
| macOS package scripts | [`apps/desktop/build/pkg-scripts/`](../apps/desktop/build/pkg-scripts) |
| macOS entitlements | [`apps/desktop-macos/PangeaVPN.entitlements`](../apps/desktop-macos/PangeaVPN.entitlements) |
| macOS online installer | [`scripts/install-mac-online.sh`](../scripts/install-mac-online.sh) |
| Linux complete installer | [`scripts/install-linux.sh`](../scripts/install-linux.sh) |
| CI and release assets | [`.github/workflows/build-desktop.yml`](../.github/workflows/build-desktop.yml) |
| Runtime design | [Architecture](architecture.md) |
