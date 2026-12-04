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

| Electron today | Native |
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
2. **Old tests are the spec, and they are not edited to make new code pass.**
   `npm run test:conformance` (apps/desktop) runs the old `*.test.ts` files
   unchanged against Go. A resolve hook swaps each ported module for an
   adapter that forwards to `daemon/cmd/pangeacore-conformance`. Where no
   TS test exists (index.ts, pangeaApiClient.ts), the port is proven
   differentially against the TypeScript running on the same inputs.
3. **Logic lives in Go, not in each UI.** The shells draw what the presenter
   says and send back what the user did. They hold no rules of their own.
4. **Port from the TypeScript, not from `daemon/mobile`.** The mobile ports
   are typed and differ on untrusted input. The desktop functions take
   `unknown` (a settings file may hold anything), and their tests pin that
   behaviour. JavaScript semantics the TS relied on (String(), toLowerCase,
   number formatting, UTF-8 decoding) are reproduced by the `JS*` helpers
   in clientkit.
5. Each ported module gets an entry in `apps/desktop/conformance/ported/`
   and a commit of its own.

## Status

### Ported and passing their old tests through conformance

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
  `--preview` never start it. `mainproc/testdata/differential/record.mjs`
  runs the real main.ts under Node against recording fakes of Electron and
  of every module that reaches outside the process, and
  `mainproc/differential_test.go` replays the same scenarios against Go:
  every host call, dependency call, push, IPC reply, console line and file
  written must match. Re-record after changing main.ts:
  `node --no-warnings --import ./daemon/desktopcore/mainproc/testdata/differential/register.mjs daemon/desktopcore/mainproc/testdata/differential/record.mjs`.

### In progress

- pangeaApiClient, deadDropKeys, appCatalog, autoUpdater.
- `index.ts` → `desktopcore/ui`, with a Go port of the preview's mock
  bridge, so `--preview=<query>` shows exactly what the renderer's preview
  shows.
- Windows: the main and sign-in screens are at parity; settings, the
  picker, popovers, modals, toasts, logs and the remaining full screens
  are being built. `Shell/HostService.cs` implements every `host.Host` call
  (`--host-selftest=<file>` exercises them).
- Windows installer: native NSIS that upgrades over the Electron install
  (`npm run package:windows`); built in CI, never run on a dev machine yet.
- Linux: `apps/desktop-linux`, GTK 4 + libadwaita through gotk4. The main
  and sign-in screens, the drift map (cairo) and the header menu are built;
  `internal/gtkui/host.go` implements every `host.Host` call (tray over SNI
  and dbusmenu, org.freedesktop.Notifications, the GlobalShortcuts portal
  or XGrabKey, login1 sleep, GtkFileDialog, xdg-open, X11 placement). The
  logic is in GTK-free packages tested on any OS; the GTK code is only
  type-checked off Linux (`go run ./tools/cgocheck ./...`) and is built,
  smoke-run and pixel-diffed by `.github/workflows/build-desktop-linux-native.yml`.

### Not started

- The macOS (SwiftUI) shell, and its packaging (pkg with notarization).
- Linux: settings, the server picker, popovers, modals, toasts, logs and
  the remaining full screens.
- Removing Electron from the repository.

## Building

```
node scripts/build-core.mjs --arch arm64   # pangeacore.dll (Windows) / libpangeacore.a (macOS)
cd apps/desktop && npm run test:conformance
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

## Open decisions

- macOS minimum goes from 12 to 14 so the iOS app's `@Observable` stores
  can be shared.
- Installers: Windows is packaged natively (`node scripts/package-windows.mjs`,
  apps/desktop-windows/installer/pangeavpn.nsi, checked by
  scripts/verify-windows-package.mjs). Linux is packaged natively too
  (`node scripts/package-linux.mjs --app <pangeavpn> --daemon <daemon>
  --version <v>`): a .deb that keeps the Electron package's name and
  /opt/PangeaVPN layout so it upgrades it in place, depending on GTK 4.22 and
  libadwaita 1.9 instead of Electron's libraries, and an AppImage that does
  not bundle GTK; CI builds both, installs and removes the .deb in its
  container. Neither installs the daemon's systemd service, which
  scripts/install-linux.sh still sets up, as with Electron. The macOS pkg is
  still driven by electron-builder.
