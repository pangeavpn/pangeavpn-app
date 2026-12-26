# PangeaVPN Android + Android TV

Kotlin/Compose clients for phone, tablet, and Android TV. The tunnel and hub
control plane are shared with the desktop app via a Go core compiled to an AAR
with `gomobile`. WireGuard runs in-process inside the same transports as desktop
(REALITY, Cloak, Shadowsocks, Hysteria2, TUIC, NaiveProxy on arm64-v8a, AnyTLS,
CDN over VMess and over VLESS, and Tectonic, which is in beta), and auto mode walks them in the same order.

## Modules

| Module | What it is |
|---|---|
| `daemon/mobile` (Go) | gomobile source: secure channel, DoH transport, provisioning, WireGuard and its transports on the VpnService TUN fd. Builds to `pangeacore.aar`. |
| `core` | VpnService, `TunnelBridge` (AAR wrapper), `SecretStore`, repositories, ViewModels, shared models. |
| `ui-common` | Compose theme + reusable components + localized `strings.xml` (8 languages). |
| `app-mobile` | Phone/tablet app (`org.pangeavpn.app`). |
| `app-tv` | Android TV app (`org.pangeavpn.tv`), D-pad / leanback. |

The Go layer exposes a JSON API (`Login`, `ListServers`, `Prepare`, `Start(fd)`,
`Stop`, `State`, …) plus three callbacks: `SocketProtector` (VpnService.protect),
`StatusSink` (state pushes), `SecretStore` (encrypted persistence). See
`daemon/mobile/mobile.go`.

## Prerequisites

- Android SDK (compileSdk 35) + platform-tools
- Android NDK r30 (`ANDROID_NDK` in `.github/workflows/build-android.yml`). Older
  NDKs are fine until you link the naive engine, whose libc++abi carries PAuth
  relocations r27's lld rejects.
- JDK 17
- Go 1.25+ and `gomobile`:
  ```bash
  go install golang.org/x/mobile/cmd/gomobile@latest
  gomobile init
  ```
- `local.properties` with `sdk.dir` (and `ndk.dir` if not auto-detected)

## Build

### 1. Build the Go core AAR

From `daemon/`, the Go module root:

```bash
gomobile bind -target=android -androidapi 24 -javapkg=org.pangeavpn \
  -tags=with_utls -ldflags=-checklinkname=0 \
  -o ../apps/android/core/libs/pangeacore.aar \
  ./mobile
```

`with_utls` is required too: without it sing-box compiles REALITY's client out,
and AnyTLS and CDN fall back to Go's own ClientHello instead of Chrome's.

`-checklinkname=0` is required: sing-box pulls in `wlynxg/anet`, which
`//go:linkname`s into `net.zoneCache` to read interfaces on Android, and Go
1.23+ rejects that push without the flag.

This produces `org.pangeavpn.mobile.Mobile` and drops the AAR where `:core`
consumes it. Re-run whenever `daemon/mobile` changes.

The filename matters: `core/libs` is a `flatDir` repository declared in
`settings.gradle.kts`, so `pangeacore.aar` resolves as the module `:pangeacore`
rather than as a file. It has to be a module — `lintVital` bundles `:core` into
an AAR on release builds, and AGP rejects that outright when an `.aar` appears
as a file dependency. A missing AAR now fails resolution instead of failing
later at compilation.

### 1b. Stage the NaiveProxy engine (optional, arm64-v8a only)

```bash
node scripts/fetch-naive-android.mjs   # from the repo root
```

This downloads the pinned `libpangea_naive.a` from the naiveproxy fork's release
into `daemon/internal/naive/android/arm64-v8a/` (gitignored). Use
`-tags=with_utls,naive_cgo` in the `gomobile bind` above to link it; without the
tag, or on the other three ABIs, the cascade skips NaiveProxy.

It is arm64-v8a only on purpose. Measured on the debug APK, linking it takes
`lib/arm64-v8a/libgojni.so` from 27.3 MB to 43.9 MB (+16.6 MB); the other three
ABIs come out byte-identical. Everything since 2019 is 64-bit ARM, so the ABIs
paying nothing are also the ones nobody ships to.

Chromium opens its own sockets, so the
engine is handed a protect callback (`naive.ProtectFD`) that reaches
`VpnService.protect()`; without it naive would dial its server through the TUN
it is establishing and hang rather than fail.

### 2. Build the apps

```bash
cd apps/android
./gradlew :app-mobile:assembleRelease   # phone/tablet APK
./gradlew :app-tv:assembleRelease       # Android TV APK
```

Debug: swap `assembleDebug`. Play App Bundle: `:app-mobile:bundleRelease`.

Release builds run R8 (`isMinifyEnabled`). The gomobile boundary is bound by
name over JNI, so its keeps live in `core/consumer-rules.pro`.

## Versioning

`versionName` is read from the repo's root `package.json` by
`apps/android/build.gradle.kts`, so the apps ride the desktop's version line.
`versionCode` is derived from it (`0.5.2` → `502`); bump the version there.

## Release signing

Both app modules pick up a release `signingConfig` from a gitignored
`apps/android/keystore.properties`, falling back to environment variables:

```properties
storeFile=/absolute/path/to/pangea-release.jks
storePassword=...
keyAlias=pangea
keyPassword=...
```

Env equivalents: `PANGEA_KEYSTORE_FILE`, `PANGEA_KEYSTORE_PASSWORD`,
`PANGEA_KEY_ALIAS`, `PANGEA_KEY_PASSWORD`. With none of them set the release
build still runs and simply comes out unsigned, so pull request builds need
no secrets.

Generate the keystore once and keep it out of the repo:

```bash
keytool -genkeypair -v -keystore pangea-release.jks -alias pangea \
  -keyalg RSA -keysize 4096 -validity 10000
```

Keep that file and its passwords somewhere that outlives any one machine.
Android only updates an app over one signed with the same key, so a lost
keystore means every user has to uninstall and install again.

## Releases

A release tag (`v*`) builds both apps in the release workflow
(`build-desktop.yml` calls `build-android.yml`), signs them and attaches
`PangeaVPN-<version>-android.apk` and `PangeaVPN-<version>-androidtv.apk` to
the GitHub release, listed in its `SHA256SUMS.txt`. The keystore reaches the
build from four repository secrets:

```bash
base64 -w0 pangea-release.jks | gh secret set ANDROID_KEYSTORE_BASE64
gh secret set ANDROID_KEYSTORE_PASSWORD
gh secret set ANDROID_KEY_ALIAS          # pangea, as generated above
gh secret set ANDROID_KEY_PASSWORD
```

Without them the release still goes out, with no Android apps and a warning
in its log: an unsigned APK installs nowhere. The job runs `apksigner verify`
on each APK before it is handed over.

## Localization

`strings.xml` for all 8 locales is generated from the desktop translations:

```bash
node scripts/gen-android-strings.mjs
```

Edit the key map / mobile-only strings in that script, not the generated XML.

## Notes

- `minSdk 24` (maximizes Android TV coverage), `targetSdk 35`.
- The kill switch is Android's system *Always-on VPN → Block connections without
  VPN*; the app deep-links to it. While a tunnel is wanted the app keeps an
  interface up (fail-closed) through reconnects and server switches, until the
  user disconnects.
- Only sockets that egress the real network are `protect()`ed; the WireGuard↔Cloak
  hop is loopback and isn't captured by the TUN.
- Wi-Fi↔mobile handovers are rebuilt, not roamed. WireGuard survives a changed
  address but the TCP transport under it does not, so `NetworkMonitor` watches
  the non-VPN networks (via the same fingerprint the cascade keys its memory on)
  and `PangeaVpnService` re-establishes over the network that replaced it. The
  `NOT_VPN` capability keeps our own tunnel from registering as a change, and
  the first emission is the baseline rather than a rebuild trigger.
