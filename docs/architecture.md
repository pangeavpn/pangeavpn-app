# Architecture

PangeaVPN is a desktop VPN client made of a native app and a privileged Go
daemon. The app is a thin native shell on each platform (WinUI 3 on Windows,
SwiftUI/AppKit on macOS, GTK 4 on Linux) over one Go core that it links
in-process. The app handles the user and the remote control plane. The daemon
handles everything that touches the network: tunnel setup, transport selection,
routing, DNS and leak prevention.

The app used to be an Electron program. That program is gone from the
repository; [`apps/desktop`](../apps/desktop) keeps its page (HTML, CSS and
strings) as the reference the native screens are measured against. Each Go package of the core is a
port of the TypeScript module it names in its header.
[Native desktop apps](native-desktop.md) describes the port.

> [!NOTE]
> This document covers the client repository. The Pangea hub and VPN nodes live
> elsewhere, so server-side behavior only appears here where the client contract
> makes it observable.

**On this page:** [At a glance](#at-a-glance) ·
[Trust boundaries](#trust-and-privilege-boundaries) ·
[Local API](#local-daemon-api) · [Control plane](#remote-control-plane) ·
[Connection lifecycle](#connection-lifecycle) · [Data plane](#data-plane) ·
[Kill switch](#kill-switch-and-lockdown) ·
[Split tunnelling](#split-tunnelling) ·
[Beside Tailscale](#beside-tailscale) · [Health](#state-machine-and-health) ·
[Process models](#process-models) · [Runtime data](#runtime-data) ·
[Source map](#source-map)

## At a glance

| Layer | Location | Responsibility |
| --- | --- | --- |
| Native shell | [`apps/desktop-windows`](../apps/desktop-windows), [`apps/desktop-macos`](../apps/desktop-macos), [`apps/desktop-linux`](../apps/desktop-linux) | Draws the screens the core describes, sends back what the user did, and carries out OS calls: window, tray, notifications, dialogs |
| UI presenter | [`daemon/desktopcore/ui`](../daemon/desktopcore/ui) | The UI's logic: localization, user intent and connection presentation |
| Bridge | [`daemon/desktopcore/bridge`](../daemon/desktopcore/bridge) | The named channels between the presenter and the main-process port, with the names and payloads Electron IPC carried |
| Core | [`daemon/desktopcore`](../daemon/desktopcore) | Hub access, credentials, provisioning, daemon client, updater and recovery |
| Privileged daemon | [`daemon`](../daemon) | Local API, state machine, transports, WireGuard, routes, DNS and kill switch |
| Remote services | Pangea infrastructure | Authentication, node discovery, peer provisioning and VPN egress |

The Linux shell imports the core as a Go package. The Windows and macOS shells
reach it through the C ABI in
[`daemon/cmd/pangeacore`](../daemon/cmd/pangeacore) (`pangeacore.dll`,
`libpangeacore.a`): a method name and JSON in, JSON out, and a queue of events
to pull.

The daemon's request structures are in
[`daemon/internal/api/server.go`](../daemon/internal/api/server.go), and the
profile and status structures are in
[`daemon/internal/state/types.go`](../daemon/internal/state/types.go). The
core's client for them is
[`daemon/desktopcore/daemonclient`](../daemon/desktopcore/daemonclient). If you
change the local API, update both sides.

## System overview

```mermaid
flowchart LR
    subgraph Device[User device]
        Shell[Native shell] <-->|in-process calls and events| Main[Go core]
        Main -->|Bearer-authenticated HTTP<br/>127.0.0.1:8787| Daemon[Privileged Go daemon]
        OS[Application traffic and OS networking] --> WG[In-process WireGuard]
        WG --> Transport[In-process transport<br/>REALITY / Cloak / Shadowsocks / Hysteria2 / TUIC / Naive / AnyTLS / CDN VMess / CDN VLESS / Tectonic]
        Daemon -. owns .-> OS
        Daemon -. owns .-> WG
        Daemon -. owns .-> Transport
    end

    Main <-->|Encrypted request envelope<br/>inside HTTPS| Hub[Pangea hub]
    Transport <-->|Obfuscated tunnel traffic| Node[VPN node]
```

There are two separate paths:

| Path | Route |
| --- | --- |
| Control plane | Native shell → Go core → the local daemon or the remote hub |
| Data plane | OS traffic → WireGuard → the selected transport → the VPN node |

## Trust and privilege boundaries

### Native shell

The shell is the only part written per platform. It draws native controls from
the tree the UI presenter describes and reports clicks and text back. There is
no web view in it, so there is no page to navigate and no script to inject.

It also carries out the OS calls the core asks for through
[`host.Host`](../daemon/desktopcore/host/host.go): the window, the tray, menus,
notifications, dialogs, global shortcuts and opening a URL in the browser. A URL
only reaches that call after the core has checked it against a short list of
hosts ([`externalurl.go`](../daemon/desktopcore/app/externalurl.go)).

The shell and the core are one process running as the user. The boundary
between them is a code boundary, not a privilege boundary.

### Go core

The core is the unprivileged coordinator. The presenter and the main-process
port inside it talk over the named channels of
[`bridge`](../daemon/desktopcore/bridge) (status, connect, disconnect,
authentication, settings, updates and so on). The main-process port:

- stores and restores hub authentication;
- encrypts requests to the Pangea hub;
- provisions a fresh WireGuard peer for the selected server;
- writes the generated profiles to the daemon;
- handles server fallback and connect cancellation;
- watches daemon health and attempts recovery in whatever way suits the platform;
- decides what the tray, login item, updater and network-change integrations do.

It never configures network interfaces or firewall rules itself.

Relevant code: [`mainproc`](../daemon/desktopcore/mainproc) ·
[`ui`](../daemon/desktopcore/ui) ·
[`bridge/channels.go`](../daemon/desktopcore/bridge/channels.go)

### Go daemon

The daemon runs with enough privilege to create a TUN interface and change
system networking. It binds only to `127.0.0.1:8787` and requires a local Bearer
token on every endpoint except `/ping`.

> [!WARNING]
> The token stops unauthenticated requests, but don't treat it as a strong
> boundary between users on the same machine: service installs make it readable
> by the desktop app. Profiles in `config.json` hold sensitive WireGuard and
> transport credentials and have no application-level encryption.

## Local daemon API

[`daemonclient`](../daemon/desktopcore/daemonclient/client.go) is the core's
client for the HTTP API registered in
[`daemon/internal/api/server.go`](../daemon/internal/api/server.go) and
[`post_quantum.go`](../daemon/internal/api/post_quantum.go).

| Method | Route | Purpose |
| --- | --- | --- |
| `GET` | `/ping` | Unauthenticated liveness check |
| `GET` | `/status` | State, active transport, WireGuard counters, kill switch status, whether Tailscale answers DNS, and the daemon's build revision and start time |
| `POST` | `/connect` | Connect with a selected profile and transport preference |
| `POST` | `/disconnect` | Stop the tunnel, optionally keeping Lockdown |
| `POST` | `/switch` | Replace the active profile without dropping the kill switch first |
| `POST` | `/killswitch/engage` | Engage Lockdown while disconnected |
| `POST` | `/killswitch/permit` | Let hub control-plane IPv4 addresses through Lockdown |
| `POST` | `/killswitch/clear` | Clear an inactive-session lock |
| `POST` | `/transport-memory/clear` | Forget the last-good transport remembered for each network |
| `POST` | `/user-roots` | Hand over the roots the signed-in user trusts (such as a school's TLS-inspection CA), which the CDN dial adds to the system store; held in memory only |
| `POST` | `/diagnostics/survey` | Ask, from outside any tunnel, how the network treats up to 16 names the app chose: who answers TLS and whose root vouches for the certificate, what a plain GET gets, and whether a WebSocket upgrade gets through with Go's User-Agent and with a browser's. Sockets are pinned to the physical NIC like the CDN dial; nothing is sent through a certificate nobody trusts, and paths are never reported |
| `POST` | `/realityproxy/start`, `/realityproxy/stop` | Run the local REALITY proxy that carries hub traffic |
| `POST` | `/ssproxy/start`, `/ssproxy/stop` | Run the local Shadowsocks proxy that carries hub traffic |
| `POST` | `/pq/offer`, `/pq/finish`, `/pq/encapsulate` | ML-KEM-768 key material for the peer's pre-shared key and the hub channel |
| `GET` | `/logs?since=<id>` | Read in-memory daemon log entries |
| `GET` | `/logs/file?max=<bytes>`, `/logs/crash?max=<bytes>` | Tail the daemon's own log file and raw crash log, which only the daemon can read on a service install |
| `GET`, `POST` | `/config` | Read or replace stored profiles |
| `GET`, `POST` | `/split-tunnel` | Read or save the excluded apps and IPv4 ranges; answers without waiting on a running connect |

The two hub proxies are deliberately separate from `/connect`, because they have
to work before any profile exists.

Body-bearing routes are capped at 1 MiB and every route is rate-limited. Bearer
tokens are compared in constant time, and handler errors are sanitized before
they cross the API boundary.

## Remote control plane

The core sends hub requests through
[`desktopcore/api`](../daemon/desktopcore/api/client.go). Its
operations include token login, bootstrap, regions, subscription, device
registration, device management and peer registration.

### Secure request envelope

Hub payloads travel in an encrypted envelope built by
[`securechannel.go`](../daemon/desktopcore/hub/securechannel.go). Two versions
exist; the desktop app only ever sends v2.

**v2 (`/v2/secure`)**, hybrid classical and post-quantum:

1. Generate a fresh ephemeral X25519 key pair and derive a shared secret against
   the pinned static hub key.
2. Ask the daemon (`/pq/encapsulate`) for an ML-KEM-768 encapsulation to the
   hub's second pinned key, `SERVER_KEM_PUBLIC_KEY_B64`.
3. Run both secrets through HKDF-SHA256 to get two 32-byte keys, one for each
   direction.
4. Encrypt `{ method, route, headers, body }` with AES-256-GCM, authenticating
   the ephemeral key and KEM ciphertext as associated data.
5. Send `{ eph, kem, iv, ct, tag }` to `/v2/secure` over HTTPS.
6. Open the response with the server-to-client key and the same associated
   data, which ties the reply to the request it answers.

**v1 (`/v1/secure`)** is the same exchange with X25519 alone and a single key
for both directions. The desktop app no longer sends it: a request that can't
be sealed for v2 is refused instead. The mobile core falls back to it only if
its pinned KEM key can't be parsed. See [Post-quantum protection](post-quantum.md).

The pinned keys authenticate the payload independently of whatever carries it.
That's what lets the client use paths where the outer TLS session proves
nothing: direct-IP requests with no SNI turn off certificate verification, and
the fronted and proxied paths run through a party that terminates TLS itself.
None of them can read or forge an envelope.

> [!IMPORTANT]
> Neither version has full forward secrecy, because the hub's keys are static.
> Someone who later gets the hub's private X25519 key could open recorded v1
> envelopes; opening v2 envelopes would also take the private ML-KEM key.
> Rotating either pinned key needs a client update.

The remote route allowlist and the server-side crypto live outside this
repository. Don't infer them from the client alone.

### Reaching the hub

`ensureHub` works through the enabled methods in order and keeps the first one
that completes an encrypted probe. The user can switch each method off in
settings, but at least one has to stay on.

| # | Method | Setting | Gets past | Under Lockdown |
|:-:|---|---|---|:-:|
| 1 | Cached hub IP, no SNI | `directIp` | DNS altogether, since there's no lookup | Yes |
| 2 | DoH-resolved IP, no SNI | `directIp` | DNS poisoning and SNI-based blocking | No |
| 3 | Daemon's REALITY proxy | `reality` | A blackholed hub IP, while passing for ordinary TLS | Yes |
| 4 | Daemon's Shadowsocks proxy | `shadowsocks` | A blackholed hub IP | Yes |
| 5 | Edge relay | `fronted` | Enumeration of our address space, which takes out 1 to 4 at once | No |
| 6 | Plain HTTPS to the domain | `normal` (off by default) | Nothing. It's the baseline | No |

Under Lockdown, the proxies work because the daemon permits the node before it
dials, and the cached IP works because it needs no lookup. The relay and plain
HTTPS both need DNS, which Lockdown blocks.

Methods 1 to 4 all end on address space we own, so a censor who enumerates our
IPs and null-routes them defeats every one of them together. The edge relay is
there for that case. It answers on CDN anycast space shared with a large part of
the web, where a block costs the censor real collateral. It comes after our own
paths because it lets a third party see when our traffic flows, though never
what it says. See [`infra/edge-relay`](../infra/edge-relay).

Plain HTTPS comes last because it's the only method that puts the hub's hostname
on the wire in cleartext.

If every enabled method fails, the client fetches the signed
[dead drop](deaddrop-bootstrap-design.md) once, re-seeds its caches from it and
runs the list again. If that fails too and plain HTTPS is switched off,
`ensureHub` throws instead of falling back to it.

The hub advertises edge relays and control-plane REALITY and Shadowsocks
credentials. The client caches them in `settings.json` and moves whichever last
worked to the front. The app also ships seed relays and seed proxy credentials,
used until the hub sends its own list, so a fresh install has a way to the hub
before it has ever reached it. Each seeded proxy listener only forwards to the
hub, so a seed can't be used as a general-purpose proxy.

### Connecting with no hub at all

Provisioning needs the hub. `provision()` registers a fresh WireGuard key at
`/api/register`, so a cached node list can't produce a working profile on its
own.

Two caches cover the gap. The node list is persisted, so a cold start behind a
block still has servers to show and a retry plan to build. And when provisioning
fails because the hub can't be reached, `provisionAndConnect` falls back to the
profile the daemon already holds. That profile's WireGuard key was registered on
an earlier run, which makes it the only way to reach a node while the hub is
down.

The fallback is skipped for auth and subscription failures. Those mean the hub
did answer, and the peer that profile names will already have been
deprovisioned. Switching has no equivalent fallback, because a switch that can't
reach the hub unwinds to the connection the user already had.

## Connection lifecycle

The app and the daemon keep provisioning and tunnel setup apart on
purpose.

```mermaid
sequenceDiagram
    participant UI as Native shell
    participant Main as Go core
    participant Hub as Pangea hub
    participant D as Go daemon
    participant Node as VPN node

    UI->>Main: Connect(server, transport preference)
    Main->>Hub: Register fresh WireGuard public key
    Hub-->>Main: Peer details and assigned network config
    Main->>D: Store generated profile
    Main->>D: POST /connect or /switch
    D->>D: Preflight profile and arm kill switch
    loop Available transports in fallback order
        D->>Node: Start transport and WireGuard
        D->>D: Wait for a real WireGuard handshake and a DNS round trip
    end
    D-->>Main: CONNECTED or transport_exhausted
    Main-->>UI: Status and selected server
```

### Provisioning and server fallback

For each server candidate, the core:

1. generates a fresh WireGuard key pair and asks the daemon for a post-quantum
   offer (`/pq/offer`);
2. registers the public key and the offer with the hub;
3. turns the node's answer into the peer's `PresharedKey` (`/pq/finish`) and
   builds an `auto-<serverId>` daemon profile;
4. stores the profile through `/config`;
5. calls `/connect`, or `/switch` when it's replacing an active connection.

If every eligible transport fails in automatic mode, the core can move
on to the next server in its finite fallback plan. Cancellation and terminal
failures restore the original daemon profile. See
[`connectattempt.go`](../daemon/desktopcore/app/connectattempt.go) and
[`serverfallback.go`](../daemon/desktopcore/app/serverfallback.go).

### Multihop

With multihop on, the registration names the exit as its region and adds an
`entryRegion`. Every transport terminates on the entry node, and plain
WireGuard dials the entry's public relay port. The client never dials the exit
directly, which keeps it out of the kill switch permits. The profile id becomes
`auto-<exit>-via-<entry>`, so a cached single-hop peer is never reused for a
hop.

The user can pick the entry by hand. Otherwise the client takes the lightest
entry-capable server outside the exit's region, breaking ties by hub order. See
[`multihop.go`](../daemon/internal/clientkit/profile/multihop.go).

### Transport fallback

In automatic mode the daemon tries transports in this order:

1. VLESS + REALITY
2. Cloak
3. Shadowsocks
4. Hysteria2
5. TUIC
6. NaiveProxy
7. AnyTLS
8. Direct WebSocket (`wss`)
9. CDN over VMess (`cdnws`)
10. CDN over VLESS (`cdn`)
11. Snowflake
12. Tectonic (beta, so it comes last)

The order is `AutoCascadeOrder` in
[`daemon/internal/transport/cascade.go`](../daemon/internal/transport/cascade.go),
and the mobile core walks the same list. Only transports configured in the
selected profile are candidates, and the current profile model always includes
Cloak. `snowflakeReleaseGated` removes Snowflake from release builds, because
its WebRTC peer address is only found at runtime and the kill switch can't
permit it in advance. NaiveProxy is only available when the build linked its
native CGO engine (desktop when the native inputs resolve, Android on arm64-v8a
only); otherwise a stub reports it unavailable.

A candidate wins once it carries traffic, not just once it connects: WireGuard
has to complete a handshake over it within 10 seconds, and a DNS query then has
to make a round trip through the tunnel within 12 seconds. A transport that a
network lets handshake and then starves fails that second check.

By default the candidates race
([`daemon/internal/transport/race.go`](../daemon/internal/transport/race.go)).
Each one's connection to the node is dialled ahead, in rank order, 250 ms apart
and at most three at a time, and a failed dial lets the next start at once. A
dial still unanswered after 3 seconds stops counting towards the three, up to
five open in all; on iOS, where memory is short, the limit stays at two.
There is one WireGuard device, so the started candidates are then verified one
at a time. The next to go is the best-ranked one that has connected, as long as
everything ranked above it has failed or is still dialling after 3 seconds. On
a healthy network that keeps the ranked order, and only a transport that looks
blackholed loses its turn. Cloak and Shadowsocks only bind a local listener when
started, so they are never dialled ahead and are started as part of their own
check. One that has drawn no handshake in 3 seconds gives way to the best-ranked
transport that has connected, then goes again with its full 10. The losers'
connections are closed. `disableTransportRace` turns this
off, and the daemon then tries one candidate at a time, tearing each down before
the next starts.

The daemon remembers the last transport that worked on each network and can
move it to the front of the list. If that transport's data path later goes
silent, the daemon redials it first instead of sending it to the back. It's only
demoted if it dies again within 10 minutes (`transportFlapWindow`), which is how
the daemon tells a lossy stall apart from DPI killing it under load.

The user can also choose a single transport instead of automatic mode. That
turns fallback off entirely: the chosen transport is the only candidate, and a
profile with no configuration for it is refused rather than downgraded.

### Plain WireGuard

Selecting `wireguard` connects with no transport at all. The profile's
`wireguard.directEndpoint` (the node's own UDP listener, as the hub reported it)
replaces the loopback `Endpoint` in the config text. Nothing else about the
session changes: the kill switch, handshake gate, health checks and recovery all
work the same way.

It's the fastest method with the least overhead, and also the only one that is
recognizable on the wire as a VPN. So the automatic cascade never selects it,
and a direct session is never recorded as the network's last-good transport.

The orchestration is in
[`daemon/internal/api/service.go`](../daemon/internal/api/service.go).

## Data plane

```text
Application traffic
  -> OS routes
  -> WireGuard TUN (in-process)
  -> WireGuard UDP to a loopback transport listener
  -> selected transport (in-process)
  -> remote transport endpoint
  -> VPN node and internet egress
```

Tectonic skips the loopback step: WireGuard hands packets to its session
in-process ([`direct.go`](../daemon/internal/transport/direct.go)). The config
still names a loopback port, and the listener behind it serves only when no
device in the daemon has taken the session. On iOS the packets do go through the
listener: a session keeps more for a device that falls behind than the tunnel
extension has memory for.

| Transport | Implementation | Release status |
| --- | --- | --- |
| VLESS + REALITY | [`daemon/internal/reality`](../daemon/internal/reality) using embedded sing-box/uTLS | Enabled when provisioned |
| Cloak | [`daemon/internal/cloak`](../daemon/internal/cloak) using the Pangea Cloak Go module | Enabled; baseline transport |
| Shadowsocks | [`daemon/internal/shadowsocks`](../daemon/internal/shadowsocks) using embedded sing-box (AEAD / SS-2022) | Enabled when provisioned |
| Hysteria2 | [`daemon/internal/sbrelay`](../daemon/internal/sbrelay) using embedded sing-box (Hysteria2 over QUIC, scrambled with Salamander) | Enabled when provisioned |
| TUIC | [`daemon/internal/sbrelay`](../daemon/internal/sbrelay) using embedded sing-box (TUIC v5 over QUIC, node certificate pinned) | Enabled when provisioned |
| NaiveProxy | [`daemon/internal/naive`](../daemon/internal/naive) with a CGO-linked native engine and in-process relay | Windows and macOS builds when the native inputs resolve; release CI requires it. Android arm64-v8a |
| AnyTLS | [`daemon/internal/anytls`](../daemon/internal/anytls) using embedded sing-box (padded TLS session, WireGuard carried as UDP-over-TCP) | Enabled when provisioned |
| Direct WebSocket (`wss`) | [`daemon/internal/sbrelay`](../daemon/internal/sbrelay) using embedded sing-box (VMess over a WebSocket + TLS, dialled at the node's own address under its hostname, with the hostname's public certificate) | Enabled when the node's `wss` block is provisioned |
| CDN VMess (`cdnws`) | [`daemon/internal/sbrelay`](../daemon/internal/sbrelay) using embedded sing-box (VMess over a WebSocket + TLS, dialled at a CDN edge that proxies to the node) | Enabled when the node's `cdn` block carries a `vmess` route |
| CDN VLESS (`cdn`) | [`daemon/internal/sbrelay`](../daemon/internal/sbrelay) using embedded sing-box (VLESS over HTTPUpgrade + TLS, dialled at the same kind of edge) | Enabled when provisioned |
| Tectonic | [`daemon/internal/tectonic`](../daemon/internal/tectonic) using the [Tectonic](https://github.com/pangeavpn/Tectonic) library (WireGuard spread over short-lived TLS 1.3 lanes) | Beta. Enabled when the hub issues a credential, never under multihop; auto mode tries it last |
| Snowflake | [`daemon/internal/snowflake`](../daemon/internal/snowflake) using the Tor Snowflake library | Implemented but release-gated |
| Plain WireGuard | None. The tunnel dials the node directly and skips the loopback listener | Enabled on explicit user selection only |

CDN never dials the node, so it keeps working when every node address is
null-routed. It dials a CDN edge IP instead. Many other sites are served from
that same IP, so unlike a node's address it gets no route around the tunnel and
no permit for every app: only the daemon's own sockets, bound to the physical
network, may reach it from outside. Other apps reach those sites through the
tunnel.

Each node's edge has a hostname of its own, so a plain DNS lookup of it would
tell the network which node is meant, and behind a lock it would get no answer.
So `provision()` looks up the names it has no address for over DNS-over-HTTPS,
this server's first and then the others', and gives the daemon the address. The
edge still gets the name, in the handshake. The last good addresses stay in
`settings.json` for when no lookup gets through. The wait is short (three
seconds at most, plus one for the other servers), and it never fails a connect.
With DNS-over-HTTPS switched off or blocked and no address known, the daemon gets
the name and asks the system's resolver before the lock goes up, as it does for
profiles from an older app. Under Lockdown the lock is up already and holds back
both kinds of lookup, so CDN fails there until one has got through once. Nothing
is looked up when the hub sends the address itself (`cdn.remoteIp`).

CDN is also the transport that survives a filter that decrypts HTTPS, as many
schools and offices run. The filter re-signs the edge's certificate with its own
CA, which the user's device trusts, but often only for the signed-in user. The
daemon runs as root or LocalSystem and can't see that user's trust store. So
before each `/connect` and `/switch`, the app posts every root the signed-in
user trusts beyond the machine-wide store to `/user-roots`
([`usertrustedroots.go`](../daemon/desktopcore/store/usertrustedroots.go);
Linux has no per-user store, so nothing is sent there). The
daemon holds them in memory and adds them to the system store for the CDN dial
only. The OS verifier still runs first. Over `cdn` the filter then sees the VLESS
credential every client of that node shares, and WireGuard ciphertext it can't
read; the node only routes that credential to WireGuard. Over `cdnws` it sees a
browser-style WebSocket upgrade and then only VMess ciphertext, which is why auto
mode tries `cdnws` first. Both come from the node's one `cdn` block: the VLESS
fields build `cdn`, and its `vmess` route, when present, builds `cdnws`. Tectonic
deliberately refuses these filters, since its login only holds on an unbroken
TLS session.

`wss` is the same VMess-over-WebSocket shape without the CDN. It dials the
node's address directly, with the node's own hostname for SNI and `Host` and
the public certificate the node's web server holds for it, so a filter sees an
ordinary HTTPS site rather than a Cloudflare one. Because the address is the
node's own, it is permitted and routed like any other dedicated transport
endpoint, not treated as a shared edge. It offers only HTTP/1.1, so the web
server can't take the upgrade onto h2. By default it sends a client's
User-Agent rather than a browser's, because some filters answer a browser with
a sign-in or caution page that a tunnel can't follow. It trusts the same
user roots as CDN. When an upgrade is refused, the daemon asks again outside the
tunnel and logs who answered, where a redirect pointed (host and path only),
and whether the other kind of User-Agent got a different answer.

The daemon never launches a separate `wg`, `wg-quick`, `wireguard-go`, Cloak or
NaiveProxy process. "In-process" is about the tunnel engines, though, not every
platform operation: on macOS, and in the firewall backends, the daemon still
calls standard OS networking tools where it has to.

## WireGuard and platform networking

The daemon uses wireguard-go as a library on every supported platform. The
tunnel is IPv4-only for now: it rejects IPv6 interface addresses and DNS servers,
and leaves IPv6 `AllowedIPs` out (a config with no others is refused). The kill
switch blocks non-loopback IPv6.

| Platform | Tunnel and network setup | Kill switch | Managed daemon model |
| --- | --- | --- | --- |
| Windows | In-process WireGuard TUN; `winipcfg` sets addresses, routes, DNS and endpoint bypasses | Windows Filtering Platform (WFP) | `PangeaDaemon`, an automatic LocalSystem service |
| macOS | In-process utun; `ifconfig`, `route` and `networksetup` apply address, route and DNS changes | PF anchor through `pfctl` | Root `launchd` daemon, installed by the `.pkg` |
| Linux | In-process TUN; netlink plus routing table/fwmark `51820`; systemd-resolved over D-Bus or `/etc/resolv.conf` for DNS | nftables, falling back to iptables/ip6tables | Root systemd service, when installed with `install-linux.sh` |

Platform code lives in [`daemon/internal/wg`](../daemon/internal/wg) and
[`daemon/internal/platform`](../daemon/internal/platform).

Known transport endpoints and hub control-plane addresses are routed outside the
tunnel. That prevents routing loops and keeps recovery traffic flowing.

## Kill switch and Lockdown

The daemon engages the kill switch **before** it starts a transport or
WireGuard. The first rules permit only what's needed to bring the tunnel up:
loopback, the configured transport endpoints, hub bypass addresses, DHCP and,
optionally, LAN ranges. Once the handshake succeeds, the tunnel interface is
permitted too.

Because of that ordering, a failed connection fails closed. If every transport
fails, the kill switch stays on until a disconnect or an explicit recovery
clears it.

**Forwarded traffic.** The lock also covers traffic the host passes on for
guests (WSL2, Hyper-V NAT, Docker, libvirt, a hotspot), which never reaches the
socket-level rules. nftables and iptables carry a `forward` chain beside
`output`; Windows is described below. Frames bridged between containers on the
same bridge keep working. nftables lets guests reach each other only over
bridges it has seen to lead nowhere off the host. Nothing passes over a bridge
just made until the health loop's next look, a second or so later, and none at
boot until the daemon runs. A bridge once seen to lead outside counts as one for
as long as it exists and the lock is on. Guests may reach [excluded
ranges](#split-tunnelling) too. On Linux the `forward` chain lets traffic from
an excluded range through only as the reply to a connection a guest opened
(conntrack's reply direction). A guest whose own subnet lies inside an excluded
range therefore can't open connections to anywhere else off-tunnel. It is still
an excluded destination, though, so connections other hosts open to it (a
published or port-forwarded service, say) are forwarded and its replies pass.

**Guests on Windows.** What the host merely routes is blocked at the `IPFORWARD`
layers, except onto the tunnel. But Windows' own NAT, which WSL2, Hyper-V's
"Default Switch", containers with Hyper-V isolation, connection sharing and Mobile
hotspot go through, passes every WFP layer that knows IP addresses. Only as raw
Ethernet frames, coming in at the host's adapter on the guest's network, can such
traffic be stopped, and there it doesn't say where it will go. So the lock holds
back all of it: a persistent filter with a boot-time twin blocks unicast IP frames
at adapters with a Hyper-V address (`00-15-5D-…`), and another one those at an
adapter with a shared connection. An adapter with such an address that is the
machine's own way out, as in a VM, is excepted.

A permit lets guests through while there is a tunnel and everything Windows would
send to the internet goes into it, but for [excluded ranges](#split-tunnelling) and
the VPN's servers. For that the daemon reads the whole routing table at every
change of routes: a network's DHCP server can hand out a route for a part of the
internet, and that one wins over the tunnel's. If there is one, guests stay
offline and the log names it. The permit is in a dynamic WFP session, so it dies
with the daemon. The results:

- With the lock on and no tunnel, guests are offline, also towards the host's own
  addresses and also with Allow LAN on. A process-isolated container is offline
  for as long as the lock is on.
- Devices on a shared connection (ICS, Mobile hotspot) are online beside a tunnel
  only if it is the tunnel's own connection that is shared, and only with Allow LAN
  on. Windows sends their traffic out of the connection that is shared, whatever the
  routes say. But it forwards that traffic, so the `IPFORWARD` rules hold it: they
  let it into the tunnel only, and the answers go to a private address, which takes
  Allow LAN. The filter for these devices names the adapter, so for a hotspot that is
  switched on while the daemon isn't running, those rules alone hold until it is.
- If the tunnel's adapter goes behind the daemon's back, or another VPN takes the
  default route, some of what guests send around that moment gets out: a few dozen
  packets that Windows held back while it changed the routes (up to about 0.1 s), and
  what follows until the daemon has heard of it (1 to 20 ms). When the daemon itself
  takes the tunnel down, or crashes, nothing does.
- Beside a tunnel, guests reach the local network directly even with Allow LAN
  off, because the host's route there isn't through the tunnel. That includes DNS
  if a guest asks a server on that network. WSL2 and the Default Switch ask the
  host, whose own lookups the lock covers; a container with Hyper-V isolation is
  given the network's servers. No filter without a kernel driver can tell this
  traffic apart.

**Guests the lock doesn't cover.** A guest with its own place on the physical
network isn't covered on any platform: everything it sends, DNS included, leaves
in the clear. That is a VM bridged onto the network card and, on Linux, also
macvlan, macvtap (libvirt's "direct") and ipvlan L2 interfaces, the bridged
adapters of VirtualBox and VMware, Open vSwitch ports, and a card moved into
another network namespace. Most of them hand their frames straight to the card.
Frames on a Linux bridge can pass the lock's `forward` chain, which lets them
through on purpose. To keep such a guest behind the VPN, give it a NAT network.
Guests that use this host as their router are covered, also when the card is a
port of a bridge. WSL2 in mirrored mode (`networkingMode=mirrored`) isn't
covered either, as far as we know: it shares the host's addresses instead of
being forwarded, and the lock has never been tested with it.

Two more ways lead past the lock on Linux. If the host's firewall uses an
nftables flowtable (firewalld's `NftablesFlowtable`, off by default), a guest's
connection that is already open can go on until it ends. And a program with root
rights can write raw frames, or redirect them with tc or XDP.

**A packet can be routed twice.** Another program's NAT rule or packet mark can
turn a packet around after the `output` rules let it into the tunnel, so nftables
judges it again by the interface it really leaves by. The iptables fallback
doesn't: there such a rule still leads out.

**At boot**, the lock has to be back before the network is. Windows installs
boot-time twins of the persistent filters to cover the window before the Base
Filtering Engine starts. Linux runs `pangea-killswitch-boot.service` before
`network-pre.target`, but after any firewall service, since those may start by
emptying the kernel's rules; it tries three times before it gives up. macOS
enables pf from a LaunchDaemon whenever a kill switch anchor is on disk. If
`/etc/pf.conf` doesn't load, because another program left a mistake in it, the
lock is loaded with a main ruleset of our own, at boot and by the daemon. The
boot job does the same when a macOS update has put its own file back, without
the lines that call the lock.

**While it's on**, the health loop looks at the live rules every few seconds,
connected or not, and puts them back if another program has flushed, edited,
disabled or overruled them. That program needs root, and until the next look the
traffic it let out is out. Reloading the lock never opens it: nftables keeps its
chains and swaps their contents, iptables fills a second chain and changes over
to it, and pf replaces an anchor's rules in one step. iptables does that in one
transaction through `iptables-restore`, or command by command where that is
missing or refuses a rule the lock can do without. That way takes seconds on a
busy machine.

If `nft` itself is removed while it holds the lock, iptables takes the lock over
and the daemon has the kernel delete the nftables table, which outlives the
program. If nftables refuses the rules, iptables holds the lock, and the log says
why. A kernel that lacks only nftables' `fib` part gets the nftables lock without
the second look at packets the system itself sends, which is logged too.

**When a tunnel goes**, its permit goes first, so nothing is let into an
interface that no longer exists. A daemon that crashes can't do that. macOS deals
out the lowest free `utun` number, so there the tunnel asks for one from 200 on,
and no other program's tunnel gets the name that the lock still lets through. On
Windows the permit names the adapter by its LUID, and for guests by its index. It
stays until the service has started again, some seconds later, and an adapter
added in that time could be given the same index.

**macOS can send around pf.** Apple's own apps and anything on `URLSession` or
Network.framework may use its user-space network stack, whose packets pf never
sees. macOS turns that off, and ends the connections it has, once pf holds an
anchor that isn't Apple's. The daemon therefore hooks its anchor into pf at every
start, long before there is a lock. Only right after the first install can a
connection from before outlive that. It carries nothing new: a program that is
suspended or was already closing it may still repeat the goodbye, or refuse what
the server sends, from the real address, for a minute or two.

The anchor's two block rules are `quick`: macOS adds rules after ours for
Internet Sharing and virtual machines, and the last match would win.

**Blocked IPv6 is diverted, not refused.** When a pf rule blocks an IPv6 packet,
macOS 15 and older give the program that sent it no result, only a senseless
number. Programs written in Go crash over that, Tailscale and our own among them.
A diverted packet counts as sent. So the anchor sends such packets towards the
loopback interface, and its first rule drops them there. Whatever isn't diverted
still meets the block.

**Closed ports stay silent on Windows.** Windows answers a packet for a closed
port, or for a connection that ended before the lock, with a reset or "port
unreachable" from the real address. The layers that hold connections back don't
see those answers, so the lock drops them at the layers that do, everywhere but
on loopback. Windows Firewall does the same, unless it is off. If Windows
refuses these filters, the lock goes on without them.

**Old connections end with the lock on Windows.** A TCP connection from before
the lock carries no more data, but Windows may give it up minutes later and tell
the server so with a reset, from the real address. So when the lock goes on, it
closes each IPv4 connection that it doesn't permit; programs hear at once that
theirs was cut off. For a moment all IPv4 TCP is held back, or closing them would
send those same resets. Windows has no call to close an IPv6 connection. The lock
holds back IPv6 TCP packets for as long as it is on, except Tailscale's.

**Allow LAN** opens the local ranges but not the resolvers on them. DNS and
DNS-over-TLS (ports 53 and 853) to a LAN address stay blocked on every
platform, because a router that forwards lookups upstream is a DNS leak. On
Windows that goes for the machine's own programs, not for guests (see above).
A resolver named in the profile gets a route of its own into the tunnel,
whatever else is carved out, so it doesn't need a permit. On macOS the pf
anchor also blocks unsolicited inbound traffic, letting in only loopback, the
DHCP reply and (under Allow LAN) the LAN. It flushes pf's state table when the
lock first lands, so connections opened earlier can't outlive it.

**During a session**, the local permit endpoint only accepts addresses that a
stored profile already carries (the hub, and the transports the hub handed out).
Any other address is refused, since the hub is reachable through the tunnel at
that point.

**What can get a permit.** An address that is open to every app has to be public
and must not be a resolver of a stored profile, whether a profile, a lookup or
the saved lock named it, and with or without a session. A name opens eight
addresses at most. An answer without a public address, such as a captive portal
gives, counts as a failed lookup.

**Lockdown mode** keeps the kill switch on after disconnect, deliberately, and
records that choice in `killswitch-state.json`. On Linux, a daemon that holds a
lock writes that file again if it is deleted or spoilt. So `--clear-killswitch`
beside a running daemon opens the lock only until the health loop's next look:
stop the daemon first. The retained lock permits the hub, and any node the app
then tries as a way to the hub, which stays permitted until the next connect,
disconnect or daemon restart. The departing server's endpoints and the dead
tunnel's interface permit are both removed, since macOS reuses utun numbers and
Windows can reuse an interface index. On startup the daemon tells an intentional
lock apart from stale firewall state, tries to adopt an existing tunnel, and
cleans up stale platform state when it's safe to.

## Split tunnelling

Two kinds of traffic can skip the tunnel: excluded apps and excluded IPv4
ranges. The settings are machine-wide, kept by the daemon in
`split-tunnel.json`, and every account on the machine follows them. They travel
over `GET` and `POST /split-tunnel`. A save never waits on a connect: app rules
apply at once, and a background reconciler moves the ranges onto the live
session as soon as it can take the session lock.

**Excluded ranges** are carved out of the peer's `AllowedIPs`, the way Allow LAN
carves out local ranges, and the kill switch permits them. The tunnel address
and the session's resolvers stay routed through the tunnel, and ports 53 and 853
stay blocked off it. On a live session the reconciler first permits the old and
new ranges together, then moves the device's `AllowedIPs` and routes in place
(no reconnect, no new handshake), then drops the old permits. A failed move
keeps both sets permitted and retries; it never touches the connection state.
Ranges must be IPv4, `/8` or narrower, at most 64 of them, and cost at most 1024
tunnel routes. A server whose own `AllowedIPs` leave no room for them keeps them
all in the tunnel and says so in `/status`.

**Excluded apps** need no kernel driver. The daemon already reads every packet
bound for the tunnel, so [`daemon/internal/splittunnel`](../daemon/internal/splittunnel)
wraps wireguard-go's TUN device. The first packets of a new flow wait while the
classifier finds the socket that owns it (IP Helper tables on Windows,
`sock_diag` on Linux, the `pcblist` sysctls on macOS), then that process and the
ancestors it was seen starting under. If the owner or a recorded ancestor
matches an excluded app, the flow ends in userspace (TCP in a gVisor stack, UDP
in a small NAT) and the daemon re-sends it from its own socket, pinned to the
physical interface. Everything else goes into the tunnel unchanged, and so does
a flow whose owner the engine can't name. The daemon's own process tree and the
desktop app never bypass.

What the engine names is a socket, not the program behind each packet. TCP is
looked up by both ends of the connection, UDP by its source port alone, and a
port keeps its verdict for as long as its socket stays the same. Linux checks
that before every send, Windows and macOS four times a second. The limits below
say what can still get past.

| Platform | Off-tunnel sockets | What the kill switch permits |
| --- | --- | --- |
| Windows | `IP_UNICAST_IF` on the physical interface | The daemon image (`ALE_APP_ID`), on any interface but the tunnel |
| macOS | Opened by a root broker (`--split-egress-broker`) running under the `_pangeasplit` group, with `IP_BOUND_IF` | Traffic of that group, which has no members |
| Linux | `SO_MARK 0x100ca6c`, which skips the tunnel's policy-routing rule | Packets carrying that mark |

On macOS, a socket pinned with `IP_BOUND_IF` has no route once the tunnel's
`0.0.0.0/1` is installed: XNU's last-resort lookup of the unscoped default
matches that `/1`, and configd never scopes the primary interface's own default.
So while apps are excluded and a tunnel is up (the egress permit's condition),
or while the lock steers [Tailscale's packets](#beside-tailscale), the daemon
keeps a scoped copy of the primary default (`route add -ifscope <if> -proto2
default <gw>`). The two share one copy, which goes when neither wants it. It
follows the gateway and the primary interface, and it is removed when it stops
being wanted, on shutdown, and after a crash at the next start or by the
uninstaller. On the primary interface the kernel prefers it to configd's default
even for unscoped lookups, which is why it must track configd; it lags by at
most one refresh. A copy left on an interface that lost primary status is only
removed on a later refresh, because configd may have just taken that key over.
`RTF_PROTO2` lets the daemon's routing-table readers tell it apart.

The split permits live only in the kill switch's memory. A restarted daemon
never re-arms them from disk; each bring-up applies them again from
`split-tunnel.json`, and the routes only ever follow what the lock actually
permits. A Lockdown disconnect drops the range permits before it narrows the
lock to the hub. The app egress permit is withdrawn once the last tunnel device
closes. The engine logs no per-flow data, and `/status` carries counts, never
paths or ranges.

Limits of this version:

- Lookups through the system resolver, and all traffic to ports 53 and 853, stay
  in the tunnel, except where a Tailscale network overrides DNS servers or has a
  subnet router in front of the resolver (see Beside Tailscale). Geo-DNS may therefore pick servers near the VPN exit, and a
  captive-portal login through an excluded browser fails while the tunnel is
  down.
- Excluded apps get no IPv6 and no relayed ICMP errors, and they only bypass
  while a tunnel device exists. With the kill switch armed and no device they're
  blocked like everything else.
- For two minutes after the app rules change (or the engine starts), each
  established tunnel TCP connection that sends a segment is looked up once more.
  One whose app is now excluded gets a RST at the sequence number its last ACK
  promised, repeated on a newer ACK such as an RFC 5961 challenge, so the app
  reconnects outside the VPN. A connection silent for the whole window stays in
  the tunnel until it closes. Tunnelled UDP ports are dropped from the table and
  reclassified on their next datagram. Removing an app resets its bypassed TCP
  connections, which reconnect through the VPN.
- On Windows and macOS, a program that opens a UDP port right after an excluded
  app gave it up can send beside the VPN until the next check, up to about a
  third of a second. Linux looks before it sends, so there it takes a port both
  hold open at once (`SO_REUSEPORT`). In return, what an app sends just before it
  closes its socket goes through the tunnel on Linux.
- UDP from a container, a VM or a hotspot guest keeps its source port, which may
  be one an excluded app has open. Linux tells the two apart by the TTL, which
  the way through the host lowers by one. A guest that raises its own TTL gets
  past that, and so does any guest of a machine whose firewall rewrites it. An
  excluded app that sets a TTL of its own keeps that UDP in the tunnel. Windows
  and macOS have no such check, and guests are untested there.
- On Linux, a socket that an ordinary program of the same user holds too, by
  inheriting it or by being handed a copy, goes through the tunnel. The engine
  looks for that once, when the socket first sends, so it misses a copy made
  later, and any held by another user's program. Windows and macOS name one
  process per socket, so sharing goes unnoticed there.
- Exclusion passes to child processes only if the daemon saw the parent alive.
  Launchers that exit at once don't pass it on; the app picker uses folder rules
  for those.
- Bypassed traffic is proxied: the app sees the tunnel address as its own, gets
  no unsolicited inbound traffic, and loses TOS/ECN marks.
- Tailscale can't be excluded, nor does a folder rule cover it. It works through
  the tunnel, and it may answer the lookups of every app.
- On Linux every server switch recreates the device, which resets excluded
  connections, and strict reverse-path filtering (`rp_filter=1`) drops bypass
  replies; the daemon reports it as `strictReversePath` and changes nothing.
- On macOS, Safari, WebKit views and system daemons may not be excludable. The
  macOS code is tested on synthetic data only.
- Exclusion isn't a security boundary against software already running as the
  user. Anyone who can write to an excluded path or inject into an excluded
  process gets traffic off the tunnel. On Windows any program can name an
  excluded app as the parent of a process it starts
  (`PROC_THREAD_ATTRIBUTE_PARENT_PROCESS`), and that child inherits the
  exclusion; telling a faked parent from a real one would need a kernel-process
  ETW consumer or a driver. Lookalikes are refused where the OS makes that
  possible: a translocated macOS bundle only counts on Gatekeeper's own
  read-only mount, and on Linux a process in another mount namespace only
  matches when its image is the excluded file itself, by inode.

## Beside Tailscale

A user's own Tailscale app keeps working while the VPN is up, with nothing to
set. It has two halves, and both need help. Apps reach the tailnet through
Tailscale's interface, which the lock would drop. Tailscale's own encrypted
packets avoid every other tunnel on purpose, so they'd leave by the physical
interface, where the lock drops them too.

- **Into Tailscale's interface** the lock permits only tailnet addresses
  (`100.64.0.0/10`, `fd7a:115c:a1e0::/48`) and the private ranges its subnet
  routers offer. The MagicDNS resolver is one of those addresses, so port 53 is
  open there, also to a resolver behind a subnet router. On Windows the permit
  comes and goes with the tunnel's.
- **Out of Tailscale** everything goes through our tunnel, except to what you
  opened yourself: with Allow LAN or an excluded range, a peer there is reached
  directly. No permit is opened on the physical interface for Tailscale.

Tailscale's servers and peers see its packets come from the VPN's address. It also
tells them the addresses the machine has, though, and that includes a global IPv6
address of the network card. If the router gave Tailscale a port mapping before the
VPN came up, they keep hearing the home's public IPv4 address, and what peers send
there arrives beside the VPN, encrypted: on Linux for two hours at most. On macOS
Tailscale can also get or renew one while Allow LAN is on.

| Platform | Finding the interface | Carrying Tailscale's own packets |
| --- | --- | --- |
| Linux | By name, `tailscale0`, for the host and its guests | An ip rule at 1290, ahead of Tailscale's, sends its mark (`0x80000/0xff0000`) to table `51820` |
| Windows | By its fixed adapter GUID, looked up on each health tick because the LUID changes when Tailscale restarts | Tailscale binds to whichever interface has the cheapest `0.0.0.0/0`, so the tunnel gets that route |
| macOS | By its `fd7a:115c:a1e0::/48` address, as interface numbers change | Tailscale ties its sockets to the physical interface and refuses tunnels, so pf steers what they send into the tunnel |

On Linux three more things keep Tailscale from opening a way round:

- Its subnet routes come before our table. One that covers the address of a VPN
  resolver would take every lookup to that network, so each resolver at a private
  address has an ip rule at 1291 into table `51820`.
- Where programs don't ask systemd-resolved, whether it runs or not, Tailscale
  writes `/etc/resolv.conf` itself, and so do we. It sets the file it finds aside
  and forwards public names to the resolvers in there. It does so with ours too,
  and takes the VPN's resolvers from it. A disconnect puts back the file that was
  there before either of us, and the health tick writes ours again when another
  program, such as NetworkManager, has written a new one. It also writes ours once
  more after Tailscale has set it aside, since Tailscale may have read the old one
  just before and would go on asking the network's resolvers.
- Where the LAN is open, the lock drops what Tailscale would ask the router for a
  port mapping with: UDP 1900 and 5351, and all its own TCP to LAN addresses. A
  Tailscale control server at such an address is therefore out of reach.

On Windows the tunnel already has that route when nothing is carved out of
`AllowedIPs`. With Allow LAN (the default) or excluded ranges it doesn't, so while
Tailscale runs the daemon adds one, the anchor. A carved-out range that only the
default route served until then first gets a side route to the gateway. One that
another route serves (the LAN's own, a Tailscale subnet route, another VPN) is left
to it. If another VPN holds the default route itself, it serves all of them: there
is no anchor then, and Tailscale stays blocked until that VPN is off. Side routes
carry route metric 51820, which loses to any other route for the same range and
lets a restarted daemon find and remove them. They go in before the anchor and
come out after it, and if one can't be added there is no anchor either.

On macOS no route can bring Tailscale's sockets into the tunnel, so the lock does.
While a Tailscale process runs, a `route-to` rule in the anchor's last child
(`steer`) catches TCP and UDP that a local socket sends to a public address out of
any interface but the tunnel, and that every earlier rule refused. A `nat` rule
gives those packets the tunnel's address and keeps their port. It has to sit in a
nat anchor, so it is under `com.apple/pangeavpn.tailscale`, which every Mac's
`pf.conf` evaluates. The state it makes is bound to the tunnel, or pf would match
it on the physical interface and let the flow's next packet out there. Steering
waits for the process and not for Tailscale's address, because Tailscale signs in
through us. The rules live in kernel memory only: the boot job never loads them.

Two more things go with steering, and end with it. The tunnel can't cut up the
large TCP segments macOS leaves to the network card, so the daemon turns that
offload off for the whole Mac (`net.inet.tcp.tso`) and notes it in
`tcp-offload-off`, for the next start to undo after a crash. And replies larger
than the tunnel's MTU arrive in fragments, which match no state on their own, so a
`scrub` rule puts them together first (`no-df`, as some senders forbid
fragmenting even what they fragmented).

Limits:

- A Tailscale exit node can't be used beside the VPN. No public address may enter
  Tailscale's interface, so choosing one can block the internet until it is turned
  off, but never takes the VPN's place. On Windows the addresses the lock permits
  everywhere are the exception: excluded ranges, the VPN server and the hub. Name
  lookups are one everywhere: with MagicDNS on, the exit node answers them.
- With the lock on and no tunnel up, the tailnet is unreachable, except that with
  Allow LAN on, peers on the same network can still be reached, but not for DNS
  (ports 53 and 853).
- With "Override DNS servers" on in the tailnet, Tailscale makes MagicDNS the
  resolver for every name, not only the tailnet's. While the tunnel is up, the
  tailnet's nameservers then see the public names too, and look them up over their
  own connection: on Windows and macOS instead of the VPN's resolver or your
  Custom DNS, on Linux with systemd-resolved beside it. The apps show a notice
  while that is so
  (`tailscaleDns` in `/status`). They can't with Tailscale's own Mac app, nor on
  Linux without systemd-resolved where the local network sets no search domain:
  there the system looks the same with and without the override.
- With Allow LAN on, what apps send to an address in `100.64.0.0/10` that Tailscale
  has no route for goes to the router in the clear. While Tailscale is off, that is
  every tailnet address; otherwise it is one that belongs to no peer any more.
- Guests (WSL2, Docker) and serving as a subnet router or exit node:
  - Linux: both work. A subnet router needs Allow LAN, as guests do under iptables,
    and what an exit node's users send leaves through the VPN.
  - Windows: guests reach the tailnet while there is a tunnel, and nothing without
    one. Serving works, because Tailscale does it with ordinary sockets: what it
    serves leaves through our tunnel, or for the LAN with Allow LAN on.
  - macOS: neither works while the lock is on.
- On Linux, uploads to the tailnet crawl with a tunnel MTU below 1340, which is what
  Shadowsocks gives: Tailscale sends in batches that don't fit then.
- On macOS, steering applies to any program that ties a socket to the physical
  interface, not only Tailscale: while Tailscale runs, such traffic goes through
  the tunnel instead of being dropped.
- On macOS, a tailnet with IPv6 switched off isn't recognised, as only the
  address in `fd7a:115c:a1e0::/48` tells Tailscale's interface from another
  VPN's. Tailscale signs in, but apps can't reach the tailnet.

## State machine and health

```mermaid
stateDiagram-v2
    [*] --> DISCONNECTED
    DISCONNECTED --> CONNECTING: connect
    ERROR --> CONNECTING: retry
    CONNECTING --> CONNECTED: WireGuard handshake
    CONNECTING --> ERROR: terminal failure
    CONNECTING --> DISCONNECTING: cancel / disconnect
    CONNECTED --> DISCONNECTING: disconnect
    CONNECTED --> CONNECTING: switch / rebuild
    DISCONNECTING --> DISCONNECTED: cleanup complete
    ERROR --> CONNECTING: automatic reconnect
    ERROR --> DISCONNECTING: disconnect / recovery
```

The daemon reports five states: `DISCONNECTED`, `CONNECTING`, `CONNECTED`,
`DISCONNECTING` and `ERROR`.

`CONNECTED` is only set once WireGuard reports a non-zero handshake. While
connected, a health loop checks the active transport, WireGuard and the kill
switch every three seconds. It can restart a stopped transport, mark the session
errored when a critical component disappears, or rebuild the session after a
stale handshake.

Two more checks catch sessions that look healthy but don't work.

### Host DNS

Windows hands an interface's resolvers to whoever wrote them last, and tells no
one. Another VPN client's DNS enforcement, or a Windows component re-profiling
the adapter, can take them over mid-session. Every name lookup on the machine
then fails while the tunnel itself is fine.

Setting DNS once at bring-up isn't enough, so every health tick reads the tunnel
interface's resolvers back and re-applies them if they've changed. Each
correction is logged and then held off for 30 seconds. That stops two writers
from trading writes every three seconds, and if they do fight, it leaves a
readable trail.

### Data path

A live handshake doesn't prove the tunnel works. Handshake packets are around
150 bytes and the node answers them itself, so a relay that has stopped
forwarding, or a path that no longer passes full-sized packets, leaves the
session rekeying every two minutes while nothing the user does gets through. A
browser reports that as a DNS probe error, on a connection the app still calls
connected.

So every 8 to 22 seconds, at random, the loop also resolves something over the
tunnel, asking the session's own resolvers for the root NS set. The query is raw
UDP and bypasses the OS resolver, so it tests the tunnel rather than host name
resolution (the check above covers that). Any well-formed reply counts, even an
error RCODE: the probe only asks whether the round trip happens, not whether the
resolver liked the question.

Two failed rounds in a row rebuild the session, or one right after a resume. A
five-minute cooldown between probe-driven rebuilds stops a node that answers
handshakes but never carries traffic from being rebuilt in a loop.

### Recovery

A failed rebuild doesn't end the session. The health loop keeps retrying from
`ERROR`, backing off from 2 seconds to 60, for as long as the profile is still
the user's. Only a disconnect clears it. The kill switch stays armed the whole
time, so giving up on the session would leave the device with no network at
all.

Two rules shape the retries:

- If the host has no off-tunnel address, the daemon waits instead of dialing. A
  resume that's still in progress isn't a failed attempt.
- If the session turns out to be still handshaking behind the armed kill switch,
  it goes back to `CONNECTED` instead of being rebuilt.

A health tick that lands more than 30 seconds late is treated as a resume from
sleep. Checks then pause for 15 seconds, so the tunnel isn't torn down and
redialed into a network that hasn't come back yet.

A Tectonic session outlives its connections, so it needs no rebuild: the daemon
tells it when the host changes network, and when the same one comes back after a
drop or a sleep, and it moves onto new connections at once. A link that flaps
moves it every 5 seconds at most.

## Process models

| Mode | Daemon behavior |
| --- | --- |
| Windows development | The app starts the daemon `npm run build` made and requests UAC elevation |
| Windows installed | NSIS installs and starts `PangeaDaemon`. The packaged app expects that service and has no bundled fallback |
| macOS development | The daemon runs as root and keeps the user's support directory |
| macOS install | The `.pkg` installs and starts a root `launchd` service |
| Linux development | The daemon runs as root, since TUN and network changes need privilege |
| Linux source install | `scripts/install-linux.sh` installs and enables `pangea-daemon.service` and `pangea-killswitch-boot.service`, which re-applies a held kill switch before `network-pre.target` |
| Linux `.deb` | The package installs and enables the same two services, with the daemon where the package puts it |
| Linux AppImage | It contains a daemon but can install no systemd unit. Without the unit the app starts the bundled daemon itself, as the user it runs as, and answers a request to restart the service by pointing at `scripts/install-linux.sh` |

See [Binaries and packaging](binaries-and-packaging.md) for exactly what each
installer contains and does.

## Runtime data

| Platform and mode | Daemon state directory |
| --- | --- |
| Windows service | `%ProgramData%\PangeaVPN\` |
| macOS managed service | `/Library/Application Support/PangeaVPN/` |
| macOS user/development | `~/Library/Application Support/pangeavpn-desktop/` |
| Linux systemd install | `/etc/pangeavpn/` |
| Linux user/development | `~/.config/pangeavpn-desktop/` or `PANGEA_APP_SUPPORT_DIR` |

Depending on the mode, the directory holds:

| File | Purpose |
| --- | --- |
| `daemon-token.txt` | Local API Bearer token |
| `config.json` | VPN profiles, including WireGuard and transport credentials |
| `killswitch-state.json` | Persistent Lockdown intent |
| `transport-memory.json` | Last-good transport per network fingerprint |
| `split-tunnel.json` | Split-tunnel settings: excluded app paths and IPv4 ranges. The uninstaller removes it |
| `settings.json` | Desktop settings, plus what a blocked client falls back on: the last server and hub IP, the node list, the CDN edges' last addresses, edge relays, control-plane REALITY and Shadowsocks credentials, and the dead-drop sequence number |
| `logs/daemon.log` | Persistent daemon log |
| `logs/daemon-crash.log` | Crash diagnostics |

The core stores the hub session, license and device identity in the user's
state directory, encrypted with AES-256-GCM under a random key it keeps beside
them in `storage-key.bin` (written with mode `0600`). The OS keychain is not
used; it is only read, on Windows and Linux, to migrate files an older build
wrote with Electron's `safeStorage`
([`securestore.go`](../daemon/desktopcore/store/securestore.go)). File formats
and locations are the ones the Electron app used, so an existing install's
files keep working. Auth data stays per-user even when daemon state is
machine-scoped. `settings.json` follows the app-support directory, which can be
machine-scoped in managed Windows and macOS installs.

## Source map

| Concern | Source of truth |
| --- | --- |
| App startup and channel handlers | [`daemon/desktopcore/mainproc`](../daemon/desktopcore/mainproc) |
| Channels between the UI and the core | [`daemon/desktopcore/bridge/channels.go`](../daemon/desktopcore/bridge/channels.go) |
| UI logic | [`daemon/desktopcore/ui`](../daemon/desktopcore/ui) |
| OS calls the shells carry out | [`daemon/desktopcore/host/host.go`](../daemon/desktopcore/host/host.go) |
| Hub client and profile generation | [`daemon/desktopcore/api`](../daemon/desktopcore/api) |
| Hub methods and their order | [`daemon/internal/clientkit/hub/methods.go`](../daemon/internal/clientkit/hub/methods.go) |
| Secure envelope | [`daemon/desktopcore/hub/securechannel.go`](../daemon/desktopcore/hub/securechannel.go) |
| Dead drop | [`daemon/desktopcore/deaddrop`](../daemon/desktopcore/deaddrop), [Dead-drop bootstrap](deaddrop-bootstrap-design.md) |
| Multihop entry selection | [`daemon/internal/clientkit/profile/multihop.go`](../daemon/internal/clientkit/profile/multihop.go) |
| Daemon process recovery | [`daemon/desktopcore/daemonproc`](../daemon/desktopcore/daemonproc) |
| Runtime paths | [`daemon/desktopcore/platform/paths.go`](../daemon/desktopcore/platform/paths.go), [`daemon/internal/platform/paths.go`](../daemon/internal/platform/paths.go) |
| The reference page the screens are measured against | [`apps/desktop`](../apps/desktop), [Native desktop apps](native-desktop.md) |
| Daemon HTTP routes | [`daemon/internal/api/server.go`](../daemon/internal/api/server.go) |
| Connection state machine | [`daemon/internal/api/service.go`](../daemon/internal/api/service.go) |
| State and profile structures | [`daemon/internal/state/types.go`](../daemon/internal/state/types.go) |
| WireGuard backends | [`daemon/internal/wg`](../daemon/internal/wg) |
| Post-quantum key exchange | [`daemon/internal/pq`](../daemon/internal/pq), [Post-quantum protection](post-quantum.md) |
| Kill switch backends | [`daemon/internal/platform`](../daemon/internal/platform) |
| Split tunnelling | [`daemon/internal/splittunnel`](../daemon/internal/splittunnel), [`daemon/internal/api/split_tunnel.go`](../daemon/internal/api/split_tunnel.go) |
| Build and installer model | [Binaries and packaging](binaries-and-packaging.md) |
