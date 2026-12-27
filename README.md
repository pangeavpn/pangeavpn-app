<div align="center">

<img src="docs/assets/banner.webp" alt="PangeaVPN. One internet. No borders." width="100%" />

An open-source VPN client for networks that block VPNs. It runs WireGuard inside<br/>
ten different disguises. Most of them look like ordinary web traffic.

[![Release](https://img.shields.io/github/v/release/pangeavpn/pangeavpn-app?style=flat-square&color=C3562B&label=release)](https://github.com/pangeavpn/pangeavpn-app/releases/latest)
[![License](https://img.shields.io/badge/license-GPL--3.0-434C59?style=flat-square)](LICENSE)
[![Platforms](https://img.shields.io/badge/platforms-Windows%20%7C%20macOS%20%7C%20Linux%20%7C%20Android-434C59?style=flat-square)](#install)
[![Languages](https://img.shields.io/badge/languages-8-434C59?style=flat-square)](#languages)
[![Website](https://img.shields.io/badge/site-pangeavpn.org-C3562B?style=flat-square)](https://pangeavpn.org)

[Install](#install) · [Transports](#transports) · [Tectonic](#tectonic-our-own-transport-beta) · [How it works](#how-it-works) · [Verify your download](#verify-your-download) · [Security](#security) · [Build from source](#build-from-source) · [Docs](#documentation)

<br/>

<img src="docs/assets/showcase.webp" alt="The PangeaVPN app connected to London through Stealth, next to the list of its seven regions: London, Amsterdam, Spain, New York, Brazil, Singapore and Sydney. The traffic and load figures are samples." width="100%" />

</div>

---

## What this is

PangeaVPN is a desktop VPN client for Windows, macOS and Linux. It's made for networks that go looking for VPNs and block them: national firewalls, ISP-level DPI, corporate filters, captive Wi-Fi, hotel networks.

It runs WireGuard entirely in-process and wraps it in an obfuscation transport, so the network doesn't see a recognisable VPN handshake. With most of the transports it sees what looks like ordinary web traffic instead. If one gets blocked, the client tries the others by itself.

There is no Pangea app to download for iPhone or iPad yet. An iPhone or iPad can use the network through Shadowrocket, a separate paid app from the App Store that isn't ours. It connects over Cloak only, with no fallback to the other transports. [pangeavpn.org/download](https://pangeavpn.org/download) has the steps.

> [!NOTE]
> **The client is open source. The network is a paid service.**
> The app in this repository is GPL-3.0, and yours to read, build, fork and audit. Connecting to the Pangea network needs an account. The software that runs on our servers is not in this repository.
>
> A new account can try the network free for 24 hours, with no card. The 24 hours start when you ask for them on the website. Adding a card gives you 4 more free days, and then the plan you picked starts. Turn auto-renew off before that day and you pay nothing.
>
> Plans cost £5.49 every 30 days, £12.99 every 90 days, or £32.99 a year (about £2.75 a month). One plan covers up to 6 devices. You can cancel any purchase within 14 days of paying. A card payment is refunded in full once per customer, a renewal in full every time, and at least 90% of a first crypto payment comes back in the same coin. Paying with crypto, Monero included, needs no email address and has no free trial. See [pangeavpn.org/pricing](https://pangeavpn.org/pricing).
>
> The client speaks a documented HTTP API, so you could point it at your own infrastructure, but that isn't a supported path yet.

## Why it exists

Most VPNs give themselves away somehow: an odd port, a WireGuard handshake signature, a TLS fingerprint that doesn't match any real browser. Deep packet inspection spots these and drops the connection. Worse, once a protocol has been fingerprinted, everyone using it goes down at the same moment.

PangeaVPN doesn't bet on one obfuscation scheme holding up forever. The daemon carries several and falls back between them on its own, so blocking one usually doesn't take you offline. No VPN can promise to get through every network, and this one doesn't either.

## Transports

In auto mode the daemon works down this list and uses the first transport that actually carries traffic. It dials a few ahead in parallel, so one that's being silently dropped doesn't hold up the rest. You can also pin a single transport.

| # | Transport, and its name in the app | What the network sees |
|:-:|---|---|
| 1 | **VLESS + REALITY** (Stealth) | A TLS handshake that borrows a real third-party site's certificate |
| 2 | **Cloak** (Decoy) | A TLS session to a harmless-looking web host |
| 3 | **Shadowsocks** (Scramble) | An encrypted stream on its own port with no TLS shape at all, so a block aimed at the TLS ones above doesn't touch it |
| 4 | **Hysteria2** (QUIC) | Random-looking data over UDP: QUIC with every packet scrambled, so it reads as neither a VPN nor a website. Needs UDP to get through |
| 5 | **TUIC** (HTTP/3) | QUIC with an HTTP/3 handshake, like a browser on a modern site. Needs UDP to get through |
| 6 | **NaiveProxy** (Browser) | Traffic carrying a genuine Chrome TLS fingerprint. Not in the Linux build yet, which has the other nine |
| 7 | **AnyTLS** (Padded) | A TLS session whose record sizes are padded to blunt the TLS-in-TLS fingerprint |
| 8 | **CDN (VMess)** (CDN Sealed) | An HTTPS connection to a content delivery network edge, never to our servers, so it survives every node address being blocked. It also works behind school and office filters that decrypt HTTPS, and a filter that does sees only a browser-style WebSocket and VMess ciphertext. Slower |
| 9 | **CDN (VLESS)** (CDN) | The same CDN route with VLESS over HTTPUpgrade, tried when a node's VMess route is missing or refused. A filter that decrypts HTTPS can read the node credential it carries. Slower |
| 10 | **Tectonic** *(beta)* | Several short-lived TLS connections that look like Chrome loading an ordinary website. [Our own transport](#tectonic-our-own-transport-beta) |

Cloak is always available. The others switch on when the hub provisions them, so your exact cascade depends on your account and the node you land on. The app also has a **WebSocket** transport. It works only where a server is set up for it, so it isn't counted among the ten.

The client also remembers which transport worked on each network and puts it first the next time you connect there. A network that blocks REALITY only costs you the fallback delay once.

Whichever transport comes up, the tunnel inside it is always WireGuard, and it never shells out to `wg`, `wg-quick` or any other external binary. You can also pick **plain WireGuard** with no transport at all. It's the fastest option and the only one that is recognisable on the wire as a VPN, which is why auto mode never chooses it.

A Snowflake transport (WebRTC, as used by Tor) is written and wired up but switched off in current releases, because its peer address is only discovered at runtime and the kill switch can't permit it in advance. See `snowflakeReleaseGated` in [`daemon/internal/api/service.go`](daemon/internal/api/service.go).

### Tectonic: our own transport (beta)

Tectonic is the transport we built for PangeaVPN, and the one we mean to make the default once it has proven itself in the field.

Almost every other transport carries the whole tunnel inside one long-lived connection, and one connection is easy to single out. A firewall can throttle it, reset it, or flag it just for staying open for hours. Tectonic spreads WireGuard across a small pool of short-lived TLS 1.3 connections called lanes. Each lane looks like Chrome loading an ordinary website, and lanes are swapped out every few tens of seconds to minutes, the way a browser cycles its connections.

- **Hard to throttle.** If the network caps each connection, Tectonic notices and opens more lanes. Under a 4 Mbit/s per-connection cap it carried 10–24 Mbit/s, where a single-connection transport can never beat 4.
- **Made for bad links.** Every lane has its own congestion window, so a lost packet slows one lane instead of the whole tunnel. With 1% packet loss it carried 1.4–3.7× as much as REALITY and AnyTLS.
- **Responsive under load.** While the link is saturated, ping stays around 3× its idle value. REALITY's climbs to 12–17×.
- **Shrugs off resets.** When a lane gets reset, the others carry on and a replacement opens. The longest stall measured was 139 ms. A REALITY transfer hit by the same reset carried nothing more.
- **No speed tax.** The first packet reaches the node within about two round trips, and on a clean link it runs at 91–97% of plain WireGuard, level with REALITY.
- **Probes find a real website.** Each node serves a real site on its own domain with a real certificate. The login is tied to the TLS session it rides in, so a captured login is useless anywhere else, and anything that fails it just gets the website.
- **Survives network changes.** A session belongs to your device, not to a connection. Moving from Wi-Fi to mobile data rejoins the same session instead of starting over.
- **Gaming mode.** Optionally sends game traffic over two lanes at once, so a lost packet doesn't freeze the game.
- **No home-made cryptography.** Real TLS 1.3 outside and WireGuard inside. Tectonic adds only the login, framing, scheduling and traffic shaping, built from standard primitives.

It's open source under the same licence: [pangeavpn/Tectonic](https://github.com/pangeavpn/Tectonic). The [design write-up](https://github.com/pangeavpn/Tectonic/blob/master/docs/design.md) explains every choice, and the [benchmark results](https://github.com/pangeavpn/Tectonic/tree/master/bench) have the full numbers behind the claims above.

> [!WARNING]
> **Tectonic is in beta.** It's implemented and covered by tests, including end-to-end runs with real WireGuard, but it hasn't been field-tested at scale. The numbers above come from our network lab, not from real-world networks, and part of its traffic shaping still uses placeholder values until we've recorded real Chrome sessions. That's why auto mode tries it last.
>
> To try it now, choose **Tectonic** in Settings under Censorship Bypass. If it connects, the app remembers that for the network, and auto mode tries it first there next time. We'd love to hear how it goes.
>
> It won't connect through a filter that decrypts HTTPS, which many schools and offices use. That's deliberate: its login only works over an unbroken TLS session. Auto mode moves on to the other transports there.

## Features

| | |
|---|---|
| **Ten transports, automatic fallback** | When one is blocked the client tries the others, a few at once, and it remembers what worked on each network |
| **Tectonic** *(beta)* | Our own transport: WireGuard spread over short-lived, Chrome-like TLS connections that hold up under loss, resets and per-connection throttling |
| **WireGuard core** | Modern crypto, low latency, fully in-process |
| **Post-quantum tunnel keys** *(optional)* | Off until you turn it on in Settings. An ML-KEM-768 exchange sets WireGuard's pre-shared key, so breaking X25519 later isn't enough to decrypt traffic recorded today |
| **Multihop** | Enter through one server and leave through another. The network you're on only ever sees the entry |
| **Kill switch** | OS firewall rules block traffic if the tunnel drops (Windows WFP, Linux nftables/iptables, macOS PF) |
| **Lockdown mode** | Optionally keeps the kill switch armed after you disconnect |
| **Split tunnelling** | Pick apps or IPv4 ranges that skip the VPN, with no kernel driver. DNS stays in the tunnel, unless your own Tailscale network overrides DNS servers |
| **Works beside Tailscale** | Your own Tailscale app stays connected while the VPN is on, with nothing to set |
| **Encrypted hub channel** | Each request is sealed with hybrid X25519 + ML-KEM-768 and AES-256-GCM, so it survives proxies that intercept TLS |
| **Hub access when blocked** | Cached IP, DNS-over-HTTPS, REALITY, Shadowsocks and a CDN relay. The client can also learn new addresses from a [signed public file](docs/deaddrop-bootstrap-design.md) if every known one has been blocked; none is published yet |
| **8 languages** | Including Persian, Arabic, Chinese, Russian and Ukrainian |
| **Native desktop** | Compact taskbar popover, dark and light themes, system tray, auto-start at login |
| **Real installers** | NSIS on Windows, a signed and notarized `.pkg` that sets up launchd on macOS, a `.deb`, an `.rpm` and an Arch package that set up the systemd service on Linux |

## Languages

English · Español · Français · Русский · Українська · 中文 · العربية · فارسی

Translation fixes are welcome. The locale files are in [`apps/desktop/src/renderer/i18n/locales/`](apps/desktop/src/renderer/i18n/locales/).

## Install

Download from [pangeavpn.org/download](https://pangeavpn.org/download) or the [Releases](../../releases) page.

| Platform | Download | Notes |
|---|---|---|
| Windows 10/11 (x64, arm64) | `Setup.exe` (NSIS) | Installs `PangeaDaemon` as a Windows service, so you aren't prompted every time you connect |
| macOS 14 or newer (Intel, Apple Silicon) | `.pkg` | Signed and notarized. Installs the app and registers the launchd daemon, so there are no password prompts at runtime. On macOS 12 or 13, use [version 0.8.2](https://github.com/pangeavpn/pangeavpn-app/releases/tag/v0.8.2) |
| Linux (x64, arm64) | `.deb`, `.rpm`, `.pkg.tar.zst` | `.deb` for Ubuntu 26.04 and other Debian-family systems, `.rpm` for Fedora 44 and openSUSE Tumbleweed, `.pkg.tar.zst` for Arch (x64). Each installs the app and the daemon's systemd service, and each needs GTK 4.22 and libadwaita 1.9 or newer. Anywhere else, [build from source](#linux-from-source) |
| Android 7.0+ (phone, tablet, TV) | `.apk` | `PangeaVPN-<version>-android.apk` for phones and tablets, `-androidtv.apk` for Android TV. Signed; sideloaded, so allow your browser or file manager to install apps when Android asks |

### Linux package

```bash
sudo apt install ./PangeaVPN_*_amd64.deb             # Ubuntu, Debian family (or _arm64.deb)
sudo dnf install ./PangeaVPN-*.x86_64.rpm            # Fedora (or .aarch64.rpm)
sudo zypper install ./PangeaVPN-*.x86_64.rpm         # openSUSE
sudo pacman -U ./pangeavpn-bin-*-x86_64.pkg.tar.zst  # Arch
```

The package manager brings in what the app needs and the package sets up the rest: `pangea-daemon.service`, running as root and started at boot, the `pangeavpn` group that may talk to it, and you in that group. **Sign out and back in once** after the first install, so your session has the group; until then the app cannot reach the daemon. Updating is the same command with the newer file. `sudo apt remove pangeavpn` stops the daemon and lifts the kill switch before it goes; `sudo apt purge pangeavpn` also deletes the daemon's state in `/etc/pangeavpn`.

The package needs **GTK 4.22 and libadwaita 1.9 or newer**, which Ubuntu 26.04 has and Ubuntu 24.04 does not: `apt` refuses it there rather than installing an app that cannot start. If you installed with the script below before, the package takes over from it.

The `.rpm` and the Arch package hold the same files and set the service up the same way. CI installs each on its distribution (Fedora, openSUSE Tumbleweed, Arch) and checks that the service runs and the app starts. The Arch package is built from the `PKGBUILD` in the release's `pangeavpn-aur` artifact, which is what an AUR `pangeavpn-bin` package is made of. On Fedora the daemon has not been tried with SELinux enforcing on a real machine: if it does not start there, please open an issue.

**Not supported by a package:** Ubuntu 24.04, Debian 13, Linux Mint 22, Pop!_OS 24.04, RHEL and its rebuilds, and Fedora 43 or older ship a GTK or libadwaita older than the app needs, so it cannot run on them. There is no Flatpak or Snap (a sandboxed app cannot install the root service), and NixOS, Gentoo and Alpine have no package.

There is no AppImage on the Releases page. An AppImage cannot install a system service, and without the daemon running as root the app can sign in but not connect.

### Linux from source

For a distribution with no package, or to run your own build:

```bash
git clone https://github.com/pangeavpn/pangeavpn-app.git
cd pangeavpn-app
./scripts/install-linux.sh
```

The Linux app is a GTK 4 and libadwaita program, and it needs **GTK 4.22 and libadwaita 1.9 or newer** both to build and to run. Ubuntu 26.04 and Fedora 44 ship them; older releases do not, and the script stops with a message saying so before it builds anything.

You also need Go and Node.js on `PATH` (Node only runs the build scripts; nothing is installed from npm) and `sudo`. On apt, dnf and pacman systems the script installs the rest itself: a C compiler, pkg-config, the GTK 4, libadwaita and GObject introspection development packages, `iproute2` and `wireguard-tools`. It then builds the app and the daemon, installs the app to `/opt/PangeaVPN`, and sets up `pangea-daemon.service`, the `pangeavpn` group and the desktop entry. Run it again to update. If an earlier version of the script installed the Electron AppImage, this replaces it in place.

## Verify your download

> [!WARNING]
> **Windows releases are not code-signed yet.** We'd rather tell you here than have you find out from a SmartScreen prompt.

Until they are, Windows will show *"Windows protected your PC"* when you run the installer (click **More info → Run anyway**). Signing them is on the roadmap. The macOS `.pkg` is already signed with an Apple Developer ID and notarized by Apple, so Gatekeeper opens it without a warning.

You don't have to take our word for anything:

- **Check the hash.** Every release publishes a `SHA256SUMS.txt` with a checksum for each file: the Windows installers, the macOS packages, the Linux packages and the Android APKs. Compare before installing:

  ```bash
  # macOS / Linux
  shasum -a 256 PangeaVPN-Setup-*.exe
  sha256sum --check --ignore-missing SHA256SUMS.txt   # Linux: every file you downloaded
  ```

  ```powershell
  # Windows
  Get-FileHash .\PangeaVPN-Setup-*.exe -Algorithm SHA256
  ```

- **Check where it was built.** Every release file comes out of [GitHub Actions](.github/workflows/build-desktop.yml) from the tagged commit, in public, with public logs.
- **Build it yourself.** See [Build from source](#build-from-source). Then you don't have to trust our binaries at all.
- **Read the code.** That's what the licence is for.

The bundled `wintun.dll` and `wireguard.dll` are the official Authenticode-signed builds from WireGuard LLC. We don't rebuild them.

## How it works

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/how-it-works-dark.svg" />
  <img src="docs/assets/how-it-works-light.svg" alt="Your device sends a WireGuard tunnel wrapped in an obfuscation transport, here REALITY, to a Pangea node. A firewall watching the wire sees an ordinary HTTPS session." width="100%" />
</picture>

1. **You sign in.** The app seals the request under the hub's pinned keys, with a fresh key per request, and POSTs it to the hub.
2. **The hub provisions a peer** on the best node and sends back a WireGuard config and transport credentials over the same encrypted channel.
3. **The local daemon builds the tunnel.** It tries the transports on the list, a few at once, until one connects, brings WireGuard up over it, and routes your traffic in.
4. **The kill switch arms**, so a dropped tunnel can't leak your real IP.

## Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/architecture-dark.svg" />
  <img src="docs/assets/architecture-light.svg" alt="On the device, the native app draws the interface and calls the Go core it links in-process. The core talks to the Pangea hub through a sealed envelope and to the privileged Go daemon over Bearer-authenticated HTTP on 127.0.0.1:8787. The daemon runs WireGuard in-process inside an obfuscation transport that reaches a VPN node." width="100%" />
</picture>

The desktop app is a native program on each platform, with no browser engine in it. These are the parts, all in this repo:

- **`apps/desktop-windows`**, **`apps/desktop-macos`**, **`apps/desktop-linux`**: the three native shells, in WinUI 3 (C#), SwiftUI/AppKit and GTK 4/libadwaita (Go). A shell draws the screens and carries out OS calls (window, tray, notifications). It holds no logic of its own.
- **`daemon/desktopcore`**: the Go core every shell links in-process. It holds the UI's logic, the hub client, the session and credentials, and drives the daemon. It runs as the user and never touches a network interface.
- **`daemon`**: a Go HTTP daemon on `127.0.0.1:8787` with token auth, rate limiting, a 1 MB body cap and sanitised errors. It owns the state machine and the in-process WireGuard and transport managers.
- **`apps/desktop`**: the reference UI. The Electron app the native apps replaced is gone from the repository; what stays is its page (HTML, CSS and strings), which a browser draws for the native screens to be measured against, and which the Go core's strings and the mobile apps' are generated from.
- **`packages/shared-types`**: the Zod schemas the TypeScript in `apps/desktop` uses for the daemon's API.

[docs/architecture.md](docs/architecture.md) goes into the details.

### Platform implementations

| Platform | WireGuard | Transports | Daemon model | Kill switch |
|---|---|---|---|---|
| Windows | In-process (`wireguard/windows` + Wintun) | In-process | Windows service (LocalSystem) | WFP filters |
| macOS | In-process (Go library + utun) | In-process | launchd system daemon | PF rules |
| Linux | In-process (Go library + TUN, policy routing + fwmark) | In-process | systemd service | nftables, falling back to iptables |

No platform spawns an external `wg`, `wg-quick`, `wireguard-go` or `ck-client` binary, and [`daemon/internal/wg/no_exec_test.go`](daemon/internal/wg/no_exec_test.go) fails the build if anything tries.

## Security

PangeaVPN is open source so you can check every claim below instead of believing it.

### Encrypted hub channel

The app talks to the hub over its own encrypted channel *inside* HTTPS. The threat model includes captive portals and corporate proxies that intercept TLS on purpose, so the outer TLS can't be the thing you rely on.

For each request, the app:

1. generates a fresh X25519 key pair and runs ECDH against the hub's pinned X25519 key;
2. asks the local daemon for an ML-KEM-768 encapsulation to the hub's second pinned key;
3. feeds both secrets through HKDF-SHA256 to get separate AES-256 keys for each direction;
4. encrypts the inner `{method, route, headers, body}` with AES-256-GCM, binding the reply to the request it answers;
5. sends it to `/v2/secure`, where only an allowlist of client-facing routes is reachable.

The desktop app never falls back to `/v1/secure`: until the daemon can encapsulate, hub requests wait for it to start and are refused if it can't, rather than sent under X25519 alone. [docs/post-quantum.md](docs/post-quantum.md) covers both the channel and the tunnel keys.

> [!IMPORTANT]
> **About `rejectUnauthorized: false`.** Yes, the outer TLS layer skips CA validation, and yes, that's deliberate. On a network where a middlebox already terminates and re-signs TLS, validation either fails outright or passes against the middlebox's own certificate, and neither result tells you anything. The trust anchors are the pinned hub keys. Without the matching private keys an interceptor can't read or forge the inner payload, whatever it does to the outer TLS. Please read [docs/architecture.md](docs/architecture.md) before proposing a change here.

### App hardening

- The apps contain no browser engine, JavaScript runtime or web view. The interface is native controls (WinUI 3, SwiftUI/AppKit, GTK 4), so there is no page to navigate, no content to inject script into, and no web permission to grant
- The app runs as the ordinary user. Everything privileged is in the daemon, and the app only reaches it through the local API below
- Links leave the app only through one check: an `http` or `https` URL on `github.com`, `pangeavpn.org` or `pangeavpn.it` (or a subdomain) is handed to the system browser, and anything else is dropped ([`externalurl.go`](daemon/desktopcore/app/externalurl.go))
- The session, licence key and device identity are stored encrypted with AES-256-GCM, under a random key kept in a file beside them in the user's own data directory (written with mode `0600`). That keeps them from other accounts on the machine. It does not protect them from other programs running as the same user, and the OS keychain is not used ([`securestore.go`](daemon/desktopcore/store/securestore.go))
- The macOS app and the daemon inside it are signed with the hardened runtime and no entitlements ([`PangeaVPN.entitlements`](apps/desktop-macos/PangeaVPN.entitlements) explains why none is needed)

### Daemon hardening

- Every endpoint except `/ping` needs the token. On macOS and Linux the app never sends it: each request carries an HMAC of its method, path, body, timestamp and nonce, so whatever grabs the port while the daemon restarts gets nothing reusable
- The token file is `0600`, machine-scoped (`%ProgramData%`) for the Windows service and user-scoped elsewhere
- Token-bucket rate limit (2000 burst, refilling at about 33/s), a 1 MB request cap, and sanitised error messages
- It listens on loopback only and never binds a network interface. Requests with a non-loopback `Host` or `Origin` are refused, so a web page can't reach it

### Reporting a vulnerability

Please report security issues privately through [pangeavpn.org/contact](https://pangeavpn.org/contact) instead of opening a public issue.

## Build from source

### Prerequisites

- **Go** at the version `daemon/go.mod` names, on `PATH`
- **Node.js** and npm. Node runs the build and packaging scripts and the TypeScript tests; nothing from npm ends up in the apps
- The platform's own toolchain:
  - Windows: the .NET SDK, a mingw C compiler for each target architecture (the Go core is a cgo DLL), `goversioninfo` and 7-Zip. The packaging script downloads NSIS itself
  - macOS: Xcode and XcodeGen
  - Linux: a C compiler, pkg-config and the development packages of GTK 4.22 and libadwaita 1.9 or newer, plus `dpkg-dev` to build the `.deb`
- For NaiveProxy, cgo and a C toolchain. Without the `naive_cgo` build tag it compiles to a stub that reports itself unavailable

### Build and run the app

Each platform has its own app over the same Go core. [docs/native-desktop.md](docs/native-desktop.md#building) has the build command for each, and the preview option that runs an app on mock data with no daemon or hub.

On Linux, `./scripts/install-linux.sh` builds and installs everything in one step (see [Install](#linux-from-source)).

### Commands

| Command | What it does |
|---|---|
| `npm run build` | Compile `shared-types` and build the daemon into `daemon/bin` |
| `node scripts/build-core.mjs` | Build the Go core for the Windows and macOS apps (`pangeacore.dll`, `libpangeacore.a`). The Linux app imports it as a Go package |
| `npm run package:windows` | NSIS installers for x64 and arm64 (`package:windows:x64` for one). Run on Windows |
| `npm run package:macos` | `.pkg` for Apple Silicon and Intel (`package:macos:arm64` for one). Run on a Mac |
| `node scripts/package-linux.mjs --app <app> --daemon <daemon> --version <v>` | `.deb` and AppImage around a built app and daemon. Run on Linux |
| `./scripts/install-linux.sh` | Build the Linux app and daemon and install them with the systemd service |
| `cd daemon && go test ./...` | Go tests: the daemon and the core |
| `npm test --workspace @pangeavpn/desktop` | Checks that the strings, the page and the drawings the Go core embeds are those of the reference UI |
| `npm run preview` | The reference UI alone in a browser at `127.0.0.1:5199`, on a fake daemon and hub; query options like `?sub=expired&state=CONNECTED&lang=ru` pick the scenario |

[docs/binaries-and-packaging.md](docs/binaries-and-packaging.md) has the per-platform details.

<details>
<summary><strong>Project layout</strong></summary>

```
apps/desktop-windows/   Windows app (WinUI 3, C#) and its NSIS installer script
apps/desktop-macos/     macOS app (SwiftUI/AppKit), an XcodeGen project
apps/desktop-linux/     Linux app (GTK 4 + libadwaita, Go)
apps/desktop/           The reference UI: the page of the Electron app these replaced, with no Electron
  src/renderer/         HTML, CSS and i18n locales: the look the native apps are measured against, in a browser
  src/shared/           What the page imports
  build/                Icons, installer art and macOS pkg scripts the native installers use
daemon/                 Go daemon and the apps' Go core
  cmd/daemon/           Entry point + Windows service host
  cmd/pangeacore/       C ABI over the core, for the Windows and macOS apps
  desktopcore/          The apps' core: UI logic, hub client, session, daemon client
  internal/clientkit/   Pure helpers the core shares
  internal/api/         HTTP handlers (rate-limited, sanitised)
  internal/auth/        Token management and request auth
  internal/state/       State machine, config store, log store
  internal/cloak/       In-process Cloak runtime
  internal/naive/       NaiveProxy transport (cgo)
  internal/tectonic/    Tectonic transport (links github.com/pangeavpn/tectonic)
  internal/pq/          ML-KEM-768 key exchange
  internal/wg/          In-process WireGuard manager (build-tagged per OS)
  internal/platform/    Paths, kill switch, routes, WFP
packages/shared-types/  Zod schemas + TS types apps/desktop uses for the daemon's API
infra/edge-relay/       Cloudflare Worker that relays the hub envelope
scripts/                Dev + packaging scripts (Node MJS)
docs/                   Architecture and packaging deep-dives
```

</details>

## Documentation

| Document | What's in it |
|---|---|
| [Architecture](docs/architecture.md) | Trust boundaries, the local API, reaching the hub, the connection lifecycle, the kill switch and the health loop |
| [Binaries and packaging](docs/binaries-and-packaging.md) | Build prerequisites, installer contents, service setup and release CI |
| [Post-quantum protection](docs/post-quantum.md) | The ML-KEM-768 exchange behind WireGuard's pre-shared key and the `/v2/secure` channel |
| [Dead-drop bootstrap](docs/deaddrop-bootstrap-design.md) | How a client that can't reach the hub learns new addresses from a signed public file |
| [Edge relay](infra/edge-relay/README.md) | The CDN relay behind the `fronted` hub method, and how to deploy one |
| [Tectonic design](https://github.com/pangeavpn/Tectonic/blob/master/docs/design.md) | How our own transport works, its threat model, and how its speed is measured |

## Roadmap

Roughly in priority order:

- **Mobile in the stores.** Native iOS and Android apps are built from this repo ([`apps/ios`](apps/ios/README.md), [`apps/android`](apps/android/README.md)) on the same Go core as the desktop. Android APKs are on the Releases page and iOS builds are in TestFlight; neither is in its store yet.
- **Code-signed Windows releases.** macOS releases are already signed and notarized.
- **Tectonic out of beta**, once it has proven itself in the field, and then the first transport auto mode tries.
- **Auto-connect rules** for untrusted Wi-Fi, on boot, and after leaving a captive portal.
- **Snowflake.** It's written but not switched on in production yet.
- **SNI rotation and domain fronting**, to get past single-fingerprint blocks.
- **Reproducible builds**, so anyone can confirm a release matches this source.
- **Kernel WireGuard** on Windows and Linux, for gigabit throughput.

## Contributing

PRs and issues are welcome. A few things to know first:

- Keep one commit per logical change. It's easier to review and easier to revert.
- Don't change `rejectUnauthorized` on the secure channel. It's deliberate; if it looks wrong, read [docs/architecture.md](docs/architecture.md) first.
- Don't shell out to `wg`, `wireguard-go` or `ck-client`. Everything runs in-process for a reason, and `no_exec_test.go` enforces it.
- Run `npm test` before you open a PR.

## Links

- Website: [pangeavpn.org](https://pangeavpn.org)
- Privacy policy: [pangeavpn.org/legal/privacy](https://pangeavpn.org/legal/privacy)
- Warrant canary: [pangeavpn.org/canary](https://pangeavpn.org/canary)

## License

[GPL-3.0](LICENSE). If you ship a fork, ship the source.
