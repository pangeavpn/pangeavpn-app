# Native desktop apps (replacing Electron)

Branch `feat/native-desktop`. Only the Electron app is being replaced. The
privileged Go daemon (`daemon/`) stays exactly as it is.

```
             thin native shell                      daemon/desktopcore (Go)
 macOS    SwiftUI/AppKit ─ libpangeacore.a ─┐   ┌ ui: index.ts's logic over a mini-DOM ─┐
 Windows  WinUI 3/C#     ─ pangeacore.dll  ─┼─> ┤                                      ├ bridge.Bus (the IPC channels)
 Linux    GTK4/gotk4     ─ Go import ───────┘   └ main.ts and its modules ─────────────┘   │
                                                     │            │                         │
                                         host.Host (OS calls)   HTTP 127.0.0.1:8787 ─> daemon
                                         back to the shell       sealed v2 envelope ─> hub
```

| Electron (gone from the repository) | Native |
| --- | --- |
| `src/renderer/index.ts` (the UI's logic) | `daemon/desktopcore/ui`: a line-for-line port over a mini-DOM parsed from `index.html`. Shells render it by element id. |
| `src/renderer` look (`index.html`, `styles.css`) | One native view tree per platform: `apps/desktop-windows`, `apps/desktop-macos`, `apps/desktop-linux`. Each element is named after its id (`settingsBtn` → `SettingsBtn`). |
| `src/main` (Node main process) | `daemon/desktopcore` (Go), with shared pure logic in `daemon/internal/clientkit` |
| `src/shared` (pure helpers used by both) | `daemon/internal/clientkit` (Go) |
| `preload.ts`, `ipcMain`/`ipcRenderer` | `bridge.Bus`: the same channel names (generated from `shared/ipc.ts`, checked by a test) and the same payloads. `Core.Call("pangea:getServers", "[...]")` invokes a channel; pushes arrive as events named after their channel. |
| Electron's BrowserWindow, Tray, Menu, Notification, globalShortcut, dialog, shell, screen, app | `host.Host`: main.ts calls it where it called Electron. The shell carries the calls out (`host.call` events, answered by `host.reply`), and reports what the OS did through `host.event`. |

## Rules

1. **It must look and behave exactly like the Electron app.** Each native
   screen is rebuilt from `index.html` and `styles.css`, and measured
   against the renderer with `scripts/parity` (box positions within half a
   pixel, and pixel diffs down to the anti-aliasing floor). See
   `scripts/parity/README.md` for the workflow and what it has taught.
2. **The Go was ported under the Electron app's own tests.** While the
   port was made, `npm run test:conformance` ran the old `*.test.ts` files
   unchanged against Go, and where no TS test existed (index.ts, main.ts,
   pangeaApiClient.ts) the port was proven differentially against the
   TypeScript running on the same inputs. Those tests, the harness and the
   Electron sources left the repository once the port was whole; the
   recordings of the differential runs stay, and the Go tests replay them.
3. **Logic lives in Go, not in each UI.** The shells draw what the presenter
   says and send back what the user did. They hold no rules of their own.
4. **Port from the TypeScript, not from `daemon/mobile`.** The mobile ports
   are typed and differ on untrusted input. The desktop functions take
   `unknown` (a settings file may hold anything), and their tests pin that
   behaviour. JavaScript semantics the TS relied on (String(), toLowerCase,
   number formatting, UTF-8 decoding) are reproduced by the `JS*` helpers
   in clientkit.

## Status

### Ported under their old tests

Each of these passed its TypeScript module's tests, unchanged, before
those tests were removed. What tests them now is the Go tests beside them,
which for some (the CDN and Shadowsocks profiles, the token path list, the
log sanitizer) are a few cases where the old file had many.

- **`src/shared`**: all of it (ipLiteral, mtu, dns, the endpoint and profile
  builders, hub hosts/creds/methods, fronted endpoints, deadDropBlob,
  postQuantum, cachedServers, cachedSubscription, splitTunnel, sniCandidates,
  multihop).
- **`src/renderer` helpers**: accentThemes, accountNumber, autoConnect,
  connectionProgress, daemonHealth, dnsPresets, flags, hubStatusText,
  loginErrorText, multihop, regionStyles, regions, serverPick,
  serverRotation, splitTunnelView, plus driftMap, the i18n catalogue
  (`scripts/export-i18n.mjs`) and the inline SVGs (`scripts/export-vectors.mjs`).
- **`src/main`**: daemonClient, daemonTokenPaths, secureChannel, hubTransport,
  hubRouteMemory, sniProbe, auth, authFiles, loginError, deviceName,
  deadDrop, serverFallback, serverRotation, profileCache, secureStore,
  settingsFile, runtimeFiles, platformPaths, resourcePaths, diagnostics*,
  logSanitize, logFileSink, hostSnapshot, loopbackCallback, desktopLink,
  externalUrl, updatePolicy, macUpdatePackage, panicWipe, macLaunchDaemon,
  daemonProcess, userTrustedRoots, networkRecovery, networkWatcher,
  connectAttempt, statusNotifications, loginItem, appCatalogParse,
  windowAnchor, trayHint.

### Ported and proven differentially

- **`main.ts`** → `daemon/desktopcore/mainproc`, function by function under
  main.ts's names. The shell starts it with the core method `app.ready`
  once its HostService answers (`desktopcore/mainprocess.go`); tests and
  `--preview` never start it. A recorder ran the real main.ts under Node
  against recording fakes of Electron and of every module that reaches
  outside the process, and `mainproc/differential_test.go` replays the
  same scenarios against Go: every host call, dependency call, push, IPC
  reply, console line and file written must match. main.ts and the
  recorder are gone, so `testdata/differential/fixtures.json` is what
  main.ts did, for good.

### Also ported

- **pangeaApiClient** → `desktopcore/api`, proven differentially against
  the TypeScript (`api/differential_test.go`); **deadDropKeys** →
  `desktopcore/deaddrop`, **appCatalog** → `desktopcore/appcatalog` and
  **autoUpdater** → `desktopcore/update`, each with Go tests of its own.
- **`index.ts`** → `desktopcore/ui`, with a Go port of the preview's mock
  bridge (`desktopcore/bridge/mock`), so `--preview=<query>` shows what the
  renderer's preview shows for the same query. `ui/parity_test.go` replays
  recorded renderer sessions (`ui/testdata/parity`).

### The three apps

Every screen is built on every platform: main, sign-in (and browser
sign-in), the header menu, settings and its panes, the server picker and
multihop popover, the update, devices and diagnostics modals, device limit,
expired, service recovery, loading, toasts and the logs panel. Each shell
implements every `host.Host` call (`--host-selftest=<file>` exercises them).

What is measured, against the renderer in headless Chrome at 640x440
(`scripts/parity`; the percentage is pixels differing by more than 15/255):

| | where it runs | boxes | pixels |
| --- | --- | --- | --- |
| Windows (WinUI 3) | a Windows machine with its display on: `scripts/parity/windows-parity.sh`, 22 previews | every mapped box within half a pixel, but for two text widths WinUI reports narrower (the sign-in subtitle, the expired kicker) | 0.7-8.5%, on a display at 150%: the screenshot is scaled to 96 DPI, which alone moves that many |
| macOS (SwiftUI) | CI: build-desktop-macos-native.yml, 23 previews | none: the app has no box dump (in a preview, views tagged `parityFrame` log where they landed) | 0.8-3.1%; the logs panel 5.1% |
| Linux (GTK 4) | CI: build-desktop-linux-native.yml, 22 previews | within 1px on screen; further down a scrolled pane the difference adds up (below) | 0.8-4.9% |

What the remaining difference is, where it is known:

- **Glyph drawing.** Each toolkit rasterises text its own way. GTK 4 has no
  subpixel antialiasing and places glyphs at fractional vertical positions;
  CI compares with greyscale antialiasing on both sides.
- **Fractional layout.** Chromium lays out in 1/64px units and rounds when
  it paints. SwiftUI is given the same fractions (`cssLineHeight`). GTK
  measures a label in whole pixels, so a paragraph at `line-height: 1.4`
  (17.47px a line) is up to a pixel taller there than in the renderer, and
  that adds up down a long pane: 5px at the bottom of settings, under 1px
  within any one section.
- **Paragraphs on macOS.** SwiftUI's `Text` will not leave a paragraph's
  last word alone on a line, and sets each line a whole number of pixels
  from the first, rounded up; Chromium takes every word that fits and
  rounds each line where it lands. Wrapped paragraphs are therefore broken
  by Core Text and drawn a line at a time (`Paragraph` in Primitives.swift),
  and a single line is as wide as its advance, not the pixel above. Three
  texts with a line limit and the logs (the one paragraph that can be
  selected, which only a `Text` can) keep `Text`'s paragraph: in the logs,
  at 18.09px a line, about half the lines sit a pixel low.
- **Edges within a pixel on macOS.** Chromium paints a box from the nearest
  whole pixel; SwiftUI antialiases a shape's edge where it falls. At 1x a
  pill whose text is 63.02px wide has one soft column; on a Retina display
  it is half that.
- **Scroll bars on macOS.** The settings panes and the region list hide
  their scroll indicators: AppKit's legacy scroller (system setting "always
  show") takes 15px from the content, which the renderer's thin bar did not.
- **The drift map** is animated and never in the same frame twice.

Installers:

- **Windows:** native NSIS that upgrades over the Electron install
  (`npm run package:windows`). The release workflow (build-desktop.yml)
  builds it and, for x64, runs `scripts/ci/windows-upgrade-test.ps1` on
  the runner: it installs the released Electron 0.8.2, starts it, installs
  the native installer silently over it, checks the files, the registry,
  the service and the shortcuts, starts the installed app and its host
  self-test, then starts it as a user does, with no preview: its main
  process starts, its window shows sign-in (which it reaches only once the
  service has answered) and a second start hands over to it. Started with
  `--hidden`, as its login item starts it, it shows no window until it is
  started again; started with the service stopped, it starts the service
  and still reaches sign-in. It installs
  once more over that running app, and uninstalls while it runs. A second
  job runs the whole test on a Windows on Arm runner, for the arm64
  installer and for the x64 one under emulation (half an hour, so on
  master, a tag or a manual run, not on a pull request). The installer, a 32-bit
  program, takes PowerShell from `Sysnative`: the x86 one it would
  otherwise start is emulated on Arm, at 70 seconds a start on that
  runner, which made an install 12 minutes. It has also been installed by
  hand over the Electron install on a dev machine (ARM64).
- **macOS:** the pkg without electron-builder (`npm run package:macos`, see
  [Packaging](#packaging)). The release workflow builds it; CI installs an
  ad-hoc build over Electron 0.8.2 and launches it: for the host
  self-test, and as a user does, where it reaches sign-in against the
  daemon the pkg installed (`ui.log` names each screen it shows), hands a
  second start over, and with `--hidden` has no window until it is opened
  again. The Developer ID path
  runs when the release workflow is dispatched by hand (`publish_release`
  off publishes nothing): both pkgs were signed, notarized ("Accepted"),
  stapled and accepted by `spctl` as "Notarized Developer ID", and passed
  the verify script, which holds them to the checks the daemon's updater
  makes before it installs one. Pull request builds never sign.
- **Linux:** `scripts/package-linux.mjs` (.deb, .rpm and AppImage, and the
  Arch package's PKGBUILD with `--pkgbuild`). A release carries the .deb and
  the .rpm for amd64 and arm64 and the Arch package for x86_64 (built from
  the release's .deb by `scripts/ci/arch-package.sh`). The
  `other-distributions` job installs the .rpm on Fedora and openSUSE
  Tumbleweed and the Arch package on Arch, each in a container running
  systemd (`scripts/ci/linux-package-on.sh`). The .deb is what the release workflow's
  `build-linux` job builds (both legs have run, the arm64 one on a GitHub
  arm runner with the same container). The package is the whole install:
  its scripts set up the daemon's two services, the group and whoever
  installed it in the group. The native workflow installs it on Ubuntu
  26.04 over what the install script would have left (units in /etc and a
  daemon of its own): the package's units and daemon take over, the
  service is enabled, running and answering, it comes back after a
  reinstall, and after a remove nothing runs, nothing holds the network
  and a purge deletes the daemon's state. The AppImage is a workflow
  artifact only: it cannot install a service.
  `scripts/install-linux.sh` builds and installs the GTK app in place of
  the Electron AppImage. The native workflow runs it on Ubuntu 26.04 over
  a stand-in Electron AppImage and autostart entry: it checks the binary,
  the icons, the desktop entry, the autostart entry it repoints, the
  group, both services and the daemon's answer, starts the installed app
  as a preview and then for real (it reaches sign-in, so the daemon
  answered it; with `--hidden` no window is mapped until a second start),
  then runs the script again over the running app and daemon. On Ubuntu
  24.04 it checks that the script refuses the older GTK and installs
  nothing.

Linux's logic is in GTK-free packages tested on any OS; the GTK code is only
type-checked off Linux (`go run ./tools/cgocheck ./...`) and is built,
smoke-run and compared by its workflow. `internal/flow` restates each
class's layout and `internal/stylesheet/*.css` its look.

### What a screen reader meets

Each shell tells its platform's accessibility API what the page told
Chromium: an element's role, name, description and states (pressed,
checked, expanded, selected), what its live regions gain, and what is
hidden or inert. The rules are the accessible-name computation, restated
once per shell with no toolkit in it (Linux `internal/a11y`, macOS
`DomAccessibility.swift`, Windows `Core/Aria.cs` and `Core/AriaLive.cs`); a
view only says which element it draws. So every name is the page's own, in
the user's language, and none is written in a shell.

- **Windows:** `scripts/a11y/windows-uia-survey.ps1` reads UI Automation's
  control view for a list of previews and fails on an interactive control
  without a name (none across 22 previews, 299 before the pass) and on a
  text or an image that says nothing: a status line with nothing written
  in it yet is in the raw view only. Live
  regions arrive as UI Automation notifications, polite or interrupting;
  a client listening on the window received the connection state and the
  sign-in error. With the settings, the picker, sign-in or the recovery
  screen up, what is behind is out of the tree. The release workflow runs
  the survey on the x64 app it built, and then has the pointer click the
  version five times, quickly: verbose errors must come on. They did not
  at first. With double taps on, WinUI raises no `Tapped` for the second
  of two quick taps, so a text the page listens on takes no double taps.
- **Linux:** the native workflow runs four previews on a session bus with
  the accessibility bus up, and `scripts/a11y/linux-atspi-survey.py` walks
  the AT-SPI tree: the app must stay up, GTK must not have refused a role
  or a property, every interactive widget must have a name (all do:
  8 on the main screen, 6 at sign-in, 43 in the settings, 5 in the
  picker), and no text or image that is showing may say nothing. A layer
  the page makes inert or hides carries GTK's hidden
  state, which takes it out of the tree: with the settings open the main
  screen's buttons are not in it. The keyboard has the page's focus ring,
  and the focus goes into an overlay as it opens. The same five clicks on
  the version are made there with `xdotool`, aimed by the app's own
  layout dump.
- **macOS:** the same reading, applied through SwiftUI's accessibility
  modifiers, with announcements for live regions.
  `scripts/a11y/macos-ax-survey.swift` reads the running app's tree
  through the API VoiceOver reads with (AXUIElement), and the native
  workflow runs it on eleven previews and on the installed app at sign-in:
  every interactive element must have a name (6 at sign-in, 8 on the main
  screen, 38 in the settings, 5 in the picker), no text, image or unknown
  element may be silent, and no control's frame may run past its window.
  A button with `aria-pressed` is a toggle with a state, as a checkbox is;
  the chosen one of a set says it is selected; a button with
  `aria-expanded` says collapsed or expanded. The survey can also press an
  element as VoiceOver does and click on one with the pointer, which is
  how CI clicks the version until verbose errors come on. What the first
  reading found, and the rules that came of it (`DomAccessibility.swift`):
  - `accessibilityHidden(false)` does not leave a view alone: it shows
    everything inside it, whatever a view further in says. One on the
    window's outer layer had the closed menu's items, the map, the
    click-catchers and the whole main screen under the settings in the
    tree. A view that holds others is hidden with `domLayerAway`, which
    hides or says nothing (`accessibilityHidden(true, isEnabled:)`,
    macOS 15).
  - macOS 14 has no such call. There a layer says nothing of itself and
    tells the views inside it through the environment, and each element
    (a text, a control, a field, a named image) hides itself: a false on
    an element shows nothing it should not. No runner has macOS 14, so
    `PANGEAVPN_AX_LEGACY_HIDING=1` takes that way on any macOS and CI
    reads the four previews with a hidden layer a second time with it: the
    same elements, but for
    a group, a grid or a scroll area in a hidden layer (the settings'
    own under a card), which holds other views and so stays, with no
    name and nothing in it. What macOS 14 itself does with all this has
    not been read.
  - A representation that chooses its stand-in inside itself takes the
    room its parent offered for its frame on macOS 26. The choice is made
    outside it.
  - SwiftUI has no way to say collapsed or expanded of a button. The
    stand-in of a button with `aria-expanded` is an AppKit element
    (`DomDisclosingElement`) that answers `AXExpanded`, a pop-up button
    where the page says `aria-haspopup`, as the renderer had it.

Nobody has yet used any of the three with Narrator, Orca or VoiceOver: the
above is what the accessibility APIs report, not how it sounds.

### What CI runs, and when

A pull request runs only what its change could break, so that a push is
answered in minutes:

| Changed | Runs on the pull request |
|---|---|
| `apps/desktop-macos` | build-desktop-macos-native.yml: build, self-test, accessibility, parity; pkg installed over Electron |
| `apps/desktop-linux` | build-desktop-linux-native.yml: vet, test, parity, accessibility, deb and AppImage; the deb installed and removed; install-linux.sh |
| `apps/desktop-windows`, `apps/desktop`, `packages`, `scripts` | build-desktop.yml: the tests on three systems, the Windows x64 installer, its smoke run, accessible names and the upgrade over Electron |
| `apps/desktop/src/renderer` | all three of the above: it is what the previews are compared with |
| `daemon` | all three, and the Android and iOS builds, which share the Go core |
| `apps/android`, `apps/ios` | their own workflow only (iOS renders one device's gallery) |
| docs only | nothing |

Left to a push to master, a tag and a manual run (`gh workflow run
<file> --ref <branch>` runs any of them on a branch): the Windows on Arm
upgrade tests, the arm64 Windows installer, the signed macOS pkgs and the
Linux packages of build-desktop.yml, the other three iOS galleries, and
CodeQL (also weekly). A tag also builds the Android apps there
(build-android.yml, called), signed for the release.

### When something goes wrong

What a diagnostics report carries beyond what the Electron app's did, all
redacted like the rest:

- **`core-crash.log`**: the Go runtime's own account of a crash in the
  core (a fatal error, an unrecovered panic, a fault in cgo), which
  otherwise went to a stderr nobody has. A panic the UI loop recovered is
  in the app log with its stack. At startup the app log says when the last
  run ended in a crash.
- **`ui.log`**: what each shell logs of itself (startup, what it could not
  draw, an exception it lived through), at `<user state>/logs/ui.log` on
  all three, kept within a megabyte.

On Windows an exception nothing caught is logged and the window stays up
(five within ten seconds still end the app), and a main process that does
not start leaves a window rather than an unseen process holding the
instance lock.

The x64 Windows build runs on Windows on Arm, under emulation, with the Go
runtime's asynchronous preemption off (`NativeMethods.Start`): with it on,
the emulator ends the process while the core loads (golang/go#60996).

### Electron: what is removed and what is left

- Removed: the Electron app. First everything that built or shipped it
  (`scripts/build-bin/`, electron-builder and its config, `electron-updater`,
  `scripts/verify-windows-installer.mjs`, the Electron AppImage build in
  `scripts/install-linux.sh`), then the program itself: its main process
  (`apps/desktop/src/main`), the shared modules only that used, its tests
  and the conformance harness that ran them against Go, the recorders of
  the differential fixtures, `npm run dev` and the `electron` dependency.
  No package in the repository depends on Electron, and nothing installed
  ever held a file of it.
- Left in `apps/desktop`, none of it Electron:
  - `src/renderer`: the page (HTML, CSS, its script and the locale files).
    A browser draws it for the parity oracle, the Go core embeds its
    strings, markup and drawings (`npm test` checks the copies are
    current), and the Android and iOS strings are generated from its
    locales. `src/main/i18n` holds the strings of the tray and the
    notifications for the same export.
  - `build`: icons, installer art and the macOS pkg scripts the native
    packaging reads. `package.json` carries the version the packaging
    scripts read.
- Still naming Electron, because users have it installed: the installers
  and `scripts/install-linux.sh`, which upgrade an Electron install in
  place and clear what it left, and the CI jobs that test that upgrade.

## Building

```
node scripts/build-core.mjs --arch arm64   # pangeacore.dll (Windows) / libpangeacore.a (macOS)
cd daemon && go test ./desktopcore/... ./internal/clientkit/...
```

- **Windows:** `dotnet build apps/desktop-windows/PangeaVPN -c Debug -p:Platform=ARM64 -r win-arm64`
  (or x64). `--preview=state=CONNECTED&theme=light` (or `--ui-preview=`) runs
  the presenter on the mock bridge with no daemon; `click=<id>,<id .class>,<id>=<text>,_`
  replays the oracle's clicks, 700 ms apart.
- **macOS:** `cd apps/desktop-macos && xcodegen && open PangeaVPNMac.xcodeproj`
- **Linux:** `cd apps/desktop-linux && go build .` (needs `libgtk-4-dev libadwaita-1-dev`
  at GTK >= 4.22 and libadwaita >= 1.9, which gotk4 is generated from: Ubuntu
  26.04, Fedora 44). `--ui-preview=state=CONNECTED&platform=linux` runs the
  presenter on the mock bridge; `accent=<name>` seeds the stored accent.

## Packaging

Each platform's installer is built without electron-builder and upgrades
over the Electron install in place: same names, identifiers, install
locations, scripts and service steps, so the release pipeline, the in-app
updater and an existing install see no difference.

- **Windows:** `npm run package:windows` (scripts/package-windows.mjs,
  apps/desktop-windows/installer/pangeavpn.nsi, checked by
  scripts/verify-windows-package.mjs).
- **macOS:** `npm run package:macos` (scripts/package-macos.mjs, checked by
  scripts/verify-macos-package.mjs), on a Mac with Xcode, XcodeGen and Go.
- **Linux:** `node scripts/package-linux.mjs --app <pangeavpn> --daemon <daemon>
  --version <v>`: a .deb that keeps the Electron package's name and
  /opt/PangeaVPN layout so it upgrades it in place, depending on GTK 4.22 and
  libadwaita 1.9 instead of Electron's libraries, and an AppImage that does
  not bundle GTK. A pre-release's Version field is written with a tilde
  (`0.8.3~rc.5`), so the release is an upgrade from its candidates. CI builds both, installs and removes the .deb in its
  container, and installs it again on a machine with systemd. The .deb
  sets up the daemon's systemd services (units in /usr/lib/systemd/system
  that start the daemon where the package puts it); the AppImage cannot.
  scripts/install-linux.sh does the same from a checkout, for systems the
  .deb is not for. That script
  builds the GTK app and installs it as a plain binary in the .deb's
  layout (/opt/PangeaVPN/pangeavpn, resources/build), and needs GTK 4.22
  and libadwaita 1.9, which it checks with pkg-config before building.

### macOS pkg

`scripts/package-macos.mjs [--arch arm64|x64]` replaced `build-bin:mac`
(scripts/build-bin/mac.mjs + electron-builder, both removed). Per arch:

| electron-builder / mac.mjs | package-macos.mjs |
| --- | --- |
| Electron app from `npm run build` | `xcodebuild` Release of apps/desktop-macos for the arch, over the universal `libpangeacore.a`; `MARKETING_VERSION` / `CURRENT_PROJECT_VERSION` from apps/desktop/package.json (electron-builder's `CFBundleShortVersionString` / `CFBundleVersion`) |
| daemon: `go build -tags with_utls[,naive_cgo]` | the same build, same caches, `PANGEA_REQUIRE_NAIVE` honoured |
| `extraResources` (daemon, icns, tray templates, dock icons, PNGs) | project.yml's copy phase, then the arch's daemon at `Contents/Resources/daemon/daemon`; the verify script compares every resource with its source |
| `mac.identity` + `hardenedRuntime` + entitlements | `codesign` inside-out, hardened runtime, apps/desktop-macos/PangeaVPN.entitlements, secure timestamp; `"Developer ID Application: $MAC_CODESIGN_IDENTITY"` or ad-hoc. Ad-hoc builds keep the hardened runtime too, so CI runs what a signed build runs |
| PkgTarget: `pkgbuild --analyze`, component plist (`isRelocatable: false`, scripts on the bundle, `ChildBundles` dropped), `pkgbuild --identifier com.pangea.pangeavpn --install-location /Applications --version <CFBundleShortVersionString> --scripts apps/desktop/build/pkg-scripts` | the same calls and edits |
| `productbuild --synthesize` with arch + minimum OS, `rootVolumeOnly`, `<domains>` (no anywhere / home), `productbuild --sign "Developer ID Installer: …"` | the same |
| notarytool + stapler + `spctl --assess --type install` | the same, when `APPLE_API_KEY`, `APPLE_API_KEY_ID`, `APPLE_API_ISSUER` are set |
| `dist/installers/PangeaVPN-<v>-arm64.pkg`, `PangeaVPN-<v>.pkg` (x64) → `dist/bin/mac/installer/<arch>/PangeaVPN-<v>-<arch>.pkg`, `dist/bin/mac/daemon/daemon-<arch>`, `dist/bin/mac/manifest.json` | the same paths, names and manifest fields |
| pkg-scripts check, `codesign --verify --deep --strict`, app/daemon Team ID match | verify-macos-package.mjs: those, plus the PackageInfo the daemon's update check reads (one component, identifier, version, `/Applications`), non-relocatable and `upgrade-bundle`, root-owned 755 daemon in the BOM, scripts byte for byte, Distribution arch and minimum OS, Info.plist keys, URL schemes, entitlements, hardened runtime, and the daemon's own Developer ID and notarization regexes |

The in-app updater downloads `PangeaVPN-<version>-<arch>.pkg`
(`app.MacPackageAssetFor`) and the root daemon installs it only if
`pkgutil --check-signature` shows Developer ID Installer of its own team,
`spctl` says notarized, the pkg has one component `com.pangea.pangeavpn`,
and its version is newer than `/Applications/PangeaVPN.app`'s
`CFBundleShortVersionString` (daemon/internal/platform/selfupdate_darwin.go).
A natively built pkg meets each of these only when built with
`MAC_CODESIGN_IDENTITY` and the notary key; an ad-hoc pkg installs by hand
but is refused by the updater, as an ad-hoc Electron pkg was.

Info.plist: the native app keeps every key electron-builder wrote except
Electron's and Chromium's own (the camera, microphone, audio capture and
Bluetooth usage descriptions, `NSMainNibFile`, `AtomApplication`,
`LSEnvironment`, `ElectronAsarIntegrity`). Neither app registers
`pangeavpn://` or sets `LSUIElement`. The icon is the same file under the
name `PangeaVPN.icns` instead of `icon.icns`. project.yml has the list.

Entitlements: none. Electron's only one, `com.apple.security.cs.allow-jit`,
was for V8; the reasons nothing else is needed (network, keychain, Apple
Events, library validation) are in apps/desktop-macos/PangeaVPN.entitlements.

CI (`package` in .github/workflows/build-desktop-macos-native.yml) builds the
arm64 pkg ad-hoc, verifies it, installs the released Electron 0.8.2 pkg and
then this one over it, and checks that nothing of Electron is left in the
bundle, the staged daemon was replaced and its launchd service runs, and
that the installed app runs `--host-selftest`.

## Open decisions

- macOS minimum goes from 12 to 14 so the iOS app's `@Observable` stores
  can be shared. The native pkg's Distribution allows macOS 14 and later
  (the app's `LSMinimumSystemVersion`), so on macOS 12 and 13 Installer
  refuses it, and the pkg's preinstall refuses as well, before it stops or
  replaces anything: a user there who updates in-app gets a failed install
  and stays on a working Electron app, and the updater offers the same
  release again.
  Either keep 12 (drop `@Observable` on the Mac), or have the hub stop
  offering native releases to macOS 12/13 before the first one ships.
- Node stays a build dependency (the oracle, the i18n and vector exports,
  the packaging scripts), and `apps/desktop` keeps the reference page under
  its old name. Still open: whether the page and its locales move somewhere
  named for what they are now.
- macOS preview runs log font metrics, the text measuring card
  (`--ink-grid`) and where the settings views land (`parityFrame`). They
  cost nothing outside a preview; keep them until parity is signed off, or
  remove them now.
