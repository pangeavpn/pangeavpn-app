# Native desktop apps (replacing Electron)

Branch `feat/native-desktop`. Only the Electron app is being replaced. The
privileged Go daemon (`daemon/`) stays exactly as it is.

```
 macOS    SwiftUI     ── libpangeacore.a (C ABI) ──┐
 Windows  WinUI 3/C#  ── pangeacore.dll  (C ABI) ──┼─> daemon/desktopcore (Go) ── HTTP 127.0.0.1:8787 ──> daemon
 Linux    GTK4/gotk4  ── Go import ────────────────┘        │
                                                            └── sealed v2 envelope ──> hub
```

| Electron today | Native |
| --- | --- |
| `src/renderer` (HTML/CSS/TS UI) | One native UI per platform: `apps/desktop-macos`, `apps/desktop-windows`, `apps/desktop-linux` |
| `src/main` (Node main process) | `daemon/desktopcore` (Go), with shared pure logic in `daemon/internal/clientkit` |
| `src/shared` (pure helpers used by both) | `daemon/internal/clientkit` (Go) |
| `preload.ts`, IPC channels | `Core.Call(method, json)` + `Core.NextEvent()` ([C ABI](../daemon/cmd/pangeacore/main.go)) |

## Rules

1. **It must look and behave exactly like the Electron app.** Each native
   screen is rebuilt from `src/renderer/index.html` and `styles.css`:
   the same layout, colours, accent themes, type scale, spacing, copy and
   animation. The iOS app already redraws the brand in SwiftUI (DriftMap,
   PillButton and others), so the Mac app reuses that code. Windows uses
   custom XAML templates and Linux uses GTK CSS, both drawn from the same
   tokens. Stock controls are allowed only where the OS draws the element
   itself (menus, file pickers, notifications).
2. **Old tests are the spec, and they are not edited to make new code pass.**
   `npm run test:conformance` (apps/desktop) runs the old `*.test.ts` files
   unchanged against Go. A resolve hook swaps each ported module for an
   adapter that forwards to `daemon/cmd/pangeacore-conformance`. A test
   moves to Go or Swift/C# only when it tests something with no Go
   equivalent (Electron window placement, for example), and the move keeps
   every case.
3. **View logic lives in Go, not in each UI.** The renderer's pure helpers
   (`autoConnect`, `connectionProgress`, `hubStatusText`, `serverPick`,
   `splitTunnelView`, `regions` and others) are ported to Go as presenter
   functions. That way three front ends cannot drift apart, and the
   renderer's tests run against them through conformance.
4. **Port from the TypeScript, not from `daemon/mobile`.** The mobile ports
   are typed and differ on untrusted input. The desktop functions take
   `unknown` (a settings file may hold anything), and their tests pin that
   behaviour. Once a desktop port matches, the mobile code can move onto it.
5. Each ported module gets an entry in `apps/desktop/conformance/ported.json`
   and a commit of its own.

## Port map

Status: ✅ ported and passing its old tests through conformance, ⏳ not yet.

### `src/shared` → `daemon/internal/clientkit`

| Module | Status | Notes |
| --- | --- | --- |
| ipLiteral, mtu, dns | ✅ | batch 1 |
| wireguardEndpoint, naiveEndpoint, multihop, hubHosts | ⏳ | |
| shadowsocksProfile, anytlsProfile, cdnProfile, tectonicProfile, tuicProfile | ⏳ | profile builders; `tuicProfile` has no test |
| hubCredList, hubRealityCreds, hubShadowsocksCreds, frontedEndpoints | ⏳ | |
| hubMethods, deadDropBlob, postQuantum | ⏳ | hub reachability order and dead drop |
| cachedServers, cachedSubscription, splitTunnel, sniCandidates | ⏳ | |

### `src/main` → `daemon/desktopcore`

| Module | Status | Notes |
| --- | --- | --- |
| daemonTokenPaths, daemonClient (status/connect/switch/disconnect/ping) | ✅ | the rest of daemonClient falls through to TS |
| daemonClient (pq, split tunnel, logs, config, killswitch, proxies) | ⏳ | |
| secureChannel, hubTransport, hubProbePath, hubRouteMemory, sniProbe | ⏳ | the hub envelope; pinned keys, `rejectUnauthorized:false` stays |
| pangeaApiClient, auth, authFiles, loginError, deviceName | ⏳ | sign-in, devices, servers, subscription |
| deadDrop, deadDropKeys, serverFallback, serverRotation, profileCache | ⏳ | |
| secureStore, settingsFile, runtimeFiles, platformPaths | ⏳ | DPAPI / Keychain / libsecret replace Electron safeStorage |
| diagnosticsRedact, diagnosticsReport, diagnosticsUpload, diagnosticsSpool, logSanitize, logFileSink, hostSnapshot | ⏳ | |
| loopbackCallback, desktopLink, externalUrl | ⏳ | browser sign-in hand-back; deep links registered natively |
| updatePolicy, macUpdatePackage, autoUpdater | ⏳ | replaces electron-updater |
| panicWipe, macLaunchDaemon, daemonProcess, userTrustedRoots, networkRecovery, networkWatcher, connectAttempt, statusNotifications | ⏳ | |
| appCatalog, appCatalogParse | ⏳ | the split-tunnel app list |
| main.ts | ⏳ | orchestration; split across the core's methods |

### Native-only (per platform)

| Electron | Native replacement |
| --- | --- |
| windowAnchor, trayHint | NSStatusItem/MenuBarExtra popover · Shell_NotifyIcon flyout · StatusNotifierItem over D-Bus (GTK4 has no tray) |
| loginItem | SMAppService · HKCU Run key · XDG autostart |
| panic-wipe global shortcut | Carbon RegisterEventHotKey · RegisterHotKey · desktop portal GlobalShortcuts |
| notifications | UNUserNotificationCenter · AppNotificationManager · GNotification |
| i18n (8 locales) | String Catalog · .resw · gettext, generated from the shared translation table like iOS/Android |
| preload, IPC | gone: C ABI / Go import |

### `src/renderer` pure helpers → Go presenters

accentThemes, accountNumber, autoConnect, connectionProgress, daemonHealth,
dnsPresets, flags, hubStatusText, loginErrorText, multihop, regionStyles,
regions, serverPick, serverRotation, splitTunnelView: all ⏳.

## Building

```
node scripts/build-core.mjs            # pangeacore.dll (Windows) / libpangeacore.a (macOS)
cd apps/desktop && npm run test:conformance
cd daemon && go test ./desktopcore/
```

- **macOS:** `cd apps/desktop-macos && xcodegen && open PangeaVPNMac.xcodeproj`
- **Windows:** `dotnet build apps/desktop-windows/PangeaVPN -p:Platform=x64`
- **Linux:** `cd apps/desktop-linux && go build .` (needs `libgtk-4-dev libadwaita-1-dev`)

## Open decisions

- macOS minimum goes from 12 to 14 so the iOS app's `@Observable` stores
  can be shared.
- Installers: Windows is packaged natively (`node scripts/package-windows.mjs`,
  apps/desktop-windows/installer/pangeavpn.nsi, checked by
  scripts/verify-windows-package.mjs). The pkg, AppImage and deb packaging is
  still driven by electron-builder and has to be rebuilt per platform.
