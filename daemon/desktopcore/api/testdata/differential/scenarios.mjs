// The differential scenarios: setup and steps for one PangeaApiClient each,
// and the rules the fake network answers by (see harness.mjs nextReply).
//
// A rule is { kind, target?, route?, probe?, replies | reply }. kind is
// https (bare IP), net (Electron net.fetch: relay or domain), proxy (CONNECT
// proxy port), doh, ssStart/ssStop/realityStart/realityStop, pqOffer,
// pqFinish, encapsulate or deaddrop. probe matches the path probe (an inner
// request without X-Pangea-App). A sealed reply is { status, body },
// { innerRaw }, { outerStatus, text }, { html }, { garbage } or { error }.

const KEY = "PANGEA-ACCOUNT-1234";
const CACHED_IP = "203.0.113.10";
const DOH_IP = "198.51.100.7";

const networks = {
  home: {
    "Wi-Fi": [
      { address: "192.168.1.20", netmask: "255.255.255.0", family: "IPv4", mac: "aa:bb:cc:dd:ee:ff", internal: false, cidr: "192.168.1.20/24" }
    ],
    Loopback: [{ address: "127.0.0.1", netmask: "255.0.0.0", family: "IPv4", mac: "00:00:00:00:00:00", internal: true, cidr: "127.0.0.1/8" }]
  },
  cafe: {
    "Wi-Fi": [
      { address: "10.0.5.7", netmask: "255.255.0.0", family: "IPv4", mac: "aa:bb:cc:dd:ee:ff", internal: false, cidr: "10.0.5.7/16" }
    ]
  }
};

const fullServer = {
  id: "de-fra-1",
  name: "Frankfurt",
  region: "eu-central",
  country: "DE",
  load: 12,
  multihop: true,
  cloak: { remoteHost: "45.1.2.3", uid: "uid-A", publicKey: "cloak-pub-A", serverName: "www.example.com" },
  naive: { remoteHost: "fra.node.example", remotePort: 443, username: "nu", password: "np" },
  reality: { remoteHost: "fra.node.example", remoteIp: "45.1.2.4", remotePort: 8443, uuid: "uuid-r", publicKey: "rpk", shortId: "ab", flow: "xtls-rprx-vision", serverName: "www.cover.example" },
  hysteria2: { remoteHost: "fra.node.example", remotePort: 9443, password: "hp", obfsPassword: "ho", pinSha256: "pin==", remotePorts: ["20000:30000"] },
  shadowsocks: { remoteHost: "fra.node.example", remoteIp: "45.1.2.5", remotePort: 8388, method: "2022-blake3-aes-128-gcm", password: "c3M=" },
  anytls: { remoteHost: "45.1.2.6", remotePort: 7443, password: "ap" },
  tuic: { remoteHost: "fra.node.example", remoteIp: "45.1.2.7", remotePort: 6443, uuid: "tu", password: "tp" },
  cdn: { remoteHost: "cdn.example.com", uuid: "cu", path: "/v", vmess: { uuid: "vu", path: "/w" }, ech: "ZWNo" },
  snowflake: { brokerURL: "https://broker.example/", bridgeFingerprint: "FP", frontDomains: ["a.example"], ampCacheURL: "https://amp.example/", iceServers: ["stun:stun.example:3478"] },
  controlPlaneShadowsocks: { remoteHost: "45.1.2.3", remotePort: 8489, method: "2022-blake3-aes-128-gcm", password: "MIASyWggp3VO21RKPCB5cA==" },
  controlPlaneReality: { remoteHost: "45.1.2.3", remotePort: 443, uuid: "99999999-2222-4333-8444-555555555555", publicKey: "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCC", shortId: "cd", serverName: "www.cp.example" },
  frontedEndpoints: ["relay-one.example.com", "relay-two.example.com"]
};

const plainServer = {
  id: "nl-ams-1",
  name: "Amsterdam",
  region: "eu-west",
  country: "NL",
  cloak: { remoteHost: "46.9.8.7", remotePort: 8443, uid: "uid-B", publicKey: "cloak-pub-B" }
};

const entryServer = {
  id: "se-sto-1",
  name: "Stockholm",
  region: "eu-north",
  country: "SE",
  multihop: true,
  cloak: { remoteHost: "47.5.5.5", uid: "uid-C", publicKey: "cloak-pub-C" },
  reality: { remoteHost: "sto.node.example", remotePort: 8443, uuid: "u2", publicKey: "p2", shortId: "s2" }
};

const brokenServer = { id: "xx-bad-1", name: "Broken", region: "x", country: "XX", cloak: { remoteHost: "" } };

const SERVERS = [fullServer, plainServer, entryServer, brokenServer];

const regionsOK = { kind: "https", target: CACHED_IP, route: "/api/client/regions", reply: { status: 200, body: SERVERS } };
const probeOK = (kind, target) => ({ kind, target, probe: true, reply: { status: 200, body: [] } });
const directOnly = { directIp: true, reality: false, shadowsocks: false, fronted: false, normal: false };
const base = { networks, network: "home" };
const signedIn = [["setLicenseKey", `  ${KEY}  `], ["setCachedHubIp", CACHED_IP], ["setHubMethods", directOnly]];

const dohAnswer = (ip) => ({ json: { Status: 0, Answer: [{ name: "api.pangeavpn.org", type: 5, data: "edge.example." }, { name: "edge.example", type: 1, data: ip }] } });

const register = (extra = {}) => ({
  kind: "https",
  target: CACHED_IP,
  route: "/api/register",
  reply: {
    status: 200,
    body: { serverPubkey: "srv-pub", serverEndpoint: "45.1.2.3:51820", assignedIP: "10.64.0.9", dns: "10.64.0.1, 10.64.0.2", ...extra }
  }
});

export const scenarios = [
  {
    ...base,
    name: "cached hub IP carries getServers",
    rules: [probeOK("https", CACHED_IP), regionsOK],
    steps: [
      ...signedIn,
      ["setIdentityPubkey", "id/pub+key="],
      ["getServers"],
      ["getHubStatus"],
      ["getCachedServers"],
      ["hubPathReady"],
      ["getHubIp"],
      ["getCachedFrontedEndpoints"],
      ["getCachedHubShadowsocks"],
      ["getCachedHubReality"],
      ["getServers"]
    ]
  },
  {
    ...base,
    name: "DoH resolves after the cached IP fails",
    rules: [
      { kind: "https", target: CACHED_IP, reply: { error: "connect ETIMEDOUT 203.0.113.10:443" } },
      { kind: "doh", target: "1.1.1.1", reply: dohAnswer(DOH_IP) },
      probeOK("https", DOH_IP),
      { kind: "https", target: DOH_IP, route: "/api/client/regions", reply: { status: 200, body: [plainServer] } }
    ],
    steps: [...signedIn, ["getServers"], ["getHubIp"], ["getHubStatus"], ["getCachedServers"]]
  },
  {
    ...base,
    name: "DoH: first provider fails, the second answers",
    rules: [
      { kind: "doh", target: "1.1.1.1", reply: { status: 503, text: "busy" } },
      { kind: "doh", target: "8.8.8.8", reply: dohAnswer(DOH_IP) },
      probeOK("https", DOH_IP),
      { kind: "https", target: DOH_IP, route: "/api/client/subscription", reply: { status: 200, body: { subscription: null } } }
    ],
    steps: [["setLicenseKey", KEY], ["setHubMethods", directOnly], ["getSubscription"], ["getHubIp"], ["getCachedSubscription"]]
  },
  {
    ...base,
    name: "every path fails: unreachable, cooldown, retry",
    rules: [{ kind: "deaddrop", reply: { value: null } }],
    steps: [
      ["setLicenseKey", KEY],
      ["setDohEnabled", false],
      ["setCachedFrontedEndpoints", ["relay-one.example.com"]],
      ["getServers"],
      ["getServers"],
      ["advance", 5500],
      ["getSubscription"],
      ["retryHubNow"],
      ["getServers"],
      ["advance", 20000],
      ["setCachedServers", [plainServer, brokenServer, plainServer]],
      ["getCachedServers"],
      ["getServers"]
    ]
  },
  {
    ...base,
    name: "fronted relay: second relay works and is promoted",
    rules: [
      { kind: "net", target: "relay-one.example.com", reply: { error: "net::ERR_CONNECTION_RESET" } },
      probeOK("net", "relay-two.example.com"),
      { kind: "net", target: "relay-two.example.com", route: "/api/client/regions", reply: { status: 200, body: [fullServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setHubMethods", { directIp: false, reality: false, shadowsocks: false, fronted: true, normal: false }],
      ["setCachedFrontedEndpoints", ["Relay-One.example.com", "relay-two.example.com", "10.0.0.1", "bad"]],
      ["getCachedFrontedEndpoints"],
      ["getServers"],
      ["getFrontedHost"],
      ["getHubStatus"],
      ["getCachedFrontedEndpoints"],
      ["testHubMethod", "fronted"],
      ["testHubMethod", "directIp"]
    ]
  },
  {
    ...base,
    name: "shadowsocks proxy: second node works",
    proxies: ["shadowsocks", "reality"],
    rules: [
      { kind: "ssStart", target: "192.0.2.1", reply: { value: null } },
      { kind: "ssStart", target: "192.0.2.2", reply: { value: { port: 41000, proxyUsername: "u", proxyPassword: "p" } } },
      probeOK("proxy", "41000"),
      { kind: "proxy", target: "41000", route: "/api/client/regions", reply: { status: 200, body: [plainServer, entryServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setHubMethods", { directIp: false, reality: false, shadowsocks: true, fronted: false, normal: false }],
      ["setCachedHubShadowsocks", [
        { remoteHost: "192.0.2.1", remotePort: 8489, method: "2022-blake3-aes-128-gcm", password: "YWFhYWFhYWFhYWFhYWFhYQ==" },
        { remoteHost: "192.0.2.2", remotePort: 8489, method: "2022-blake3-aes-128-gcm", password: "YmJiYmJiYmJiYmJiYmJiYg==" }
      ]],
      ["getServers"],
      ["getHubProxyPort"],
      ["getHubStatus"],
      ["getCachedHubShadowsocks"],
      ["testHubMethod", "shadowsocks"],
      ["testHubMethod", "reality"],
      ["setHubMethods", { directIp: true, reality: false, shadowsocks: true, fronted: false, normal: false }],
      ["getHubProxyPort"]
    ]
  },
  {
    ...base,
    name: "reality proxy: a failing start is skipped",
    proxies: ["reality"],
    rules: [
      { kind: "realityStart", target: "192.0.2.10", reply: { error: "daemon: reality proxy failed" } },
      { kind: "realityStart", target: "192.0.2.11", reply: { value: { port: 42000, proxyUsername: "", proxyPassword: "" } } },
      { kind: "proxy", target: "42000", probe: true, replies: [{ html: true }, { status: 200, body: [] }] },
      { kind: "proxy", target: "42000", route: "/api/client/regions", reply: { status: 200, body: [plainServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setHubMethods", { directIp: false, reality: true, shadowsocks: false, fronted: false, normal: true }],
      ["setCachedHubReality", [
        { remoteHost: "192.0.2.10", remotePort: 443, uuid: "11111111-2222-4333-8444-555555555555", publicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", shortId: "a1", serverName: "c1.example" },
        { remoteHost: "192.0.2.11", remotePort: 443, uuid: "11111111-2222-4333-8444-666666666666", publicKey: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB", shortId: "a2", serverName: "c2.example" }
      ]],
      ["getServers"],
      ["getServers"],
      ["getHubStatus"],
      ["getCachedHubReality"]
    ]
  },
  {
    ...base,
    name: "normal path: the mirror answers",
    rules: [
      { kind: "net", target: "api.pangeavpn.org", reply: { outerStatus: 502, text: "bad gateway" } },
      probeOK("net", "api.pangeavpn.it"),
      { kind: "net", target: "api.pangeavpn.it", route: "/api/client/regions", reply: { status: 200, body: [plainServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setHubMethods", { directIp: false, reality: false, shadowsocks: false, fronted: false, normal: true }],
      ["getServers"],
      ["getHubStatus"],
      ["testHubMethod", "normal"],
      ["testHubMethod", "fronted"]
    ]
  },
  {
    ...base,
    name: "normal path: certificate error falls back to DoH",
    rules: [
      probeOK("net", "api.pangeavpn.org"),
      { kind: "net", target: "api.pangeavpn.org", probe: false, reply: { error: "net::ERR_CERT_AUTHORITY_INVALID" } },
      { kind: "doh", target: "1.1.1.1", reply: dohAnswer(DOH_IP) },
      { kind: "https", target: DOH_IP, route: "/api/client/regions", reply: { status: 200, body: [plainServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setDohEnabled", false],
      ["setHubMethods", { directIp: true, reality: false, shadowsocks: false, fronted: false, normal: true }],
      ["getServers"],
      ["getHubStatus"],
      ["getHubIp"]
    ]
  },
  {
    ...base,
    name: "HTML interception falls back to DoH",
    rules: [
      { kind: "doh", target: "1.1.1.1", replies: [{ error: "blocked" }, dohAnswer(DOH_IP)] },
      { kind: "doh", reply: { error: "blocked" } },
      probeOK("net", "relay-one.example.com"),
      { kind: "net", target: "relay-one.example.com", probe: false, reply: { html: true } },
      { kind: "https", target: DOH_IP, route: "/api/client/regions", reply: { status: 200, body: [plainServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setHubMethods", { directIp: true, reality: false, shadowsocks: false, fronted: true, normal: false }],
      ["setCachedFrontedEndpoints", ["relay-one.example.com"]],
      ["getServers"],
      ["getHubStatus"],
      ["getFrontedHost"],
      ["getHubIp"]
    ]
  },
  {
    ...base,
    name: "hub answers no: auth, expired subscription, device gone",
    rules: [
      probeOK("https", CACHED_IP),
      { kind: "https", target: CACHED_IP, route: "/api/client/regions", replies: [
        { status: 200, body: [plainServer] },
        { status: 401, body: { error: "invalid key" } },
        { status: 403, body: { error: "SUBSCRIPTION_EXPIRED" } },
        { status: 404, body: { error: "DEVICE_NOT_REGISTERED" } },
        { status: 500, body: { error: "db down" } },
        { status: 500, body: "plain" }
      ] }
    ],
    steps: [...signedIn, ["getServers"], ["getServers"], ["getServers"], ["getServers"], ["getServers"], ["getServers"], ["getServers"], ["hubPathReady"]]
  },
  {
    ...base,
    name: "token login: accepted, then the caches it fills",
    rules: [
      probeOK("https", CACHED_IP),
      { kind: "https", target: CACHED_IP, route: "/api/client/token-login", reply: { status: 200, body: { vpnAccessToken: "TOKEN-2", user: { email: "a@b", name: "A" }, servers: SERVERS, frontedEndpoints: ["edge-a.example.net"] } } }
    ],
    steps: [
      ["setCachedHubIp", ` ${CACHED_IP} `],
      ["setHubMethods", directOnly],
      ["setIdentityPubkey", "IDPUB"],
      ["tokenLogin", "  TOKEN-1  "],
      ["getLicenseKey"],
      ["getCachedServers"],
      ["getCachedFrontedEndpoints"],
      ["getCachedHubShadowsocks"],
      ["getCachedHubReality"]
    ]
  },
  {
    ...base,
    name: "token login: refused, expired, tokenless",
    rules: [
      probeOK("https", CACHED_IP),
      { kind: "https", target: CACHED_IP, route: "/api/client/token-login", replies: [
        { status: 401, body: { error: "unknown account" } },
        { status: 403, body: { code: "SUBSCRIPTION_EXPIRED" } },
        { status: 200, body: { vpnAccessToken: "   ", servers: [] } },
        { status: 200, body: { servers: [null] , vpnAccessToken: "T"} },
        { status: 200 }
      ] }
    ],
    steps: [
      ["setCachedHubIp", CACHED_IP],
      ["setHubMethods", directOnly],
      ["tokenLogin", "A"],
      ["tokenLogin", "B"],
      ["tokenLogin", "C"],
      ["tokenLogin", "D"],
      ["tokenLogin", "E"],
      ["getLicenseKey"]
    ]
  },
  {
    ...base,
    name: "browser sign-in redeem and app tokens",
    rules: [
      probeOK("https", CACHED_IP),
      { kind: "https", target: CACHED_IP, route: "/api/client/desktop-link/redeem", replies: [
        { status: 429, body: { error: "slow down" } },
        { status: 503 },
        { status: 404, body: { error: "unknown" } },
        { status: 200, body: { sealed: 5 } },
        { status: 200, body: { sealed: "SEALED", namesWrapSealed: 7 } },
        { status: 200, body: { sealed: "SEALED", namesWrapSealed: "WRAP" } }
      ] },
      { kind: "https", target: CACHED_IP, route: "/api/client/app-token/revoke", replies: [{ status: 200, body: { ok: true } }, { status: 500, body: { error: "x" } }, { status: 200 }] }
    ],
    steps: [
      ["setCachedHubIp", CACHED_IP],
      ["setHubMethods", directOnly],
      ["redeemDesktopLink", "ABCD-1234"],
      ["redeemDesktopLink", "ABCD-1234"],
      ["redeemDesktopLink", "ABCD-1234"],
      ["redeemDesktopLink", "ABCD-1234"],
      ["redeemDesktopLink", "ABCD-1234"],
      ["redeemDesktopLink", "ABCD-1234"],
      ["setLicenseKey", "pva_apptoken"],
      ["revokeAppToken"],
      ["revokeUnusedAppToken", "pva_other"],
      ["revokeUnusedAppToken", "pva_other"]
    ]
  },
  {
    ...base,
    name: "devices on an old hub",
    rules: [
      probeOK("https", CACHED_IP),
      { kind: "https", target: CACHED_IP, route: "/api/device/register", replies: [
        { status: 200, body: { deviceId: "d1", assignedIp: "10.0.0.2", friendlyName: "Desk", label: "Laptop" } },
        { status: 200, body: { deviceId: "d1", assignedIp: "10.0.0.2", friendlyName: "", label: null } },
        { status: 403, body: { error: "DEVICE_LIMIT" } }
      ] },
      { kind: "https", target: CACHED_IP, route: "/api/device/deregister", reply: { status: 200, body: { ok: true } } },
      { kind: "https", target: CACHED_IP, route: "/api/device/remove", reply: { status: 200 } },
      { kind: "https", target: CACHED_IP, route: "/api/device/list", reply: { status: 200, body: { devices: [
        { id: "d1", identityPubkey: "IDPUB", friendlyName: "Laptop", createdAt: "2026-01-01T00:00:00Z", status: "active", label: "x" },
        { id: "d2", friendlyName: null, createdAt: "2026-02-01T00:00:00Z", status: "active" }
      ] } } },
      { kind: "https", target: CACHED_IP, route: "/api/device/rename", reply: { status: 200, body: { ok: true } } }
    ],
    steps: [
      ...signedIn,
      ["registerDevice", "IDPUB", "Laptop"],
      ["registerDevice", "IDPUB"],
      ["registerDevice", "IDPUB", "Laptop"],
      ["deregisterDevice", "IDPUB"],
      ["removeDevice", "d2"],
      ["listDevices"],
      ["renameDevice", "d2", "  Work PC  "],
      ["renameDevice", "d2", ""]
    ]
  },
  {
    ...base,
    name: "subscription: cached, then served from cache while the hub is down",
    rules: [
      probeOK("https", CACHED_IP),
      { kind: "https", target: CACHED_IP, route: "/api/client/subscription", replies: [
        { status: 200, body: { subscription: { status: "active", renews: true, expiresAt: "2023-11-20T00:00:00.000Z", plan: "monthly" } } },
        { status: 502, body: "upstream" },
        { status: 502, body: "upstream" }
      ] }
    ],
    steps: [
      ...signedIn,
      ["getSubscription"],
      ["getCachedSubscription"],
      ["getSubscription"],
      ["advance", 864000000],
      ["getSubscription"],
      ["clearCache"],
      ["getCachedServers"],
      ["getLicenseKey"],
      ["getHubStatus"],
      ["setCachedSubscription", { subscription: { status: "trialing", renews: false, expiresAt: null }, cachedAt: 1699999999000 }],
      ["getCachedSubscription"],
      ["setCachedSubscription", { subscription: { status: "bogus", renews: false, expiresAt: null }, cachedAt: 1 }],
      ["getCachedSubscription"]
    ]
  },
  {
    ...base,
    name: "provision: single hop with every transport, post-quantum, custom DNS",
    rules: [
      probeOK("https", CACHED_IP),
      regionsOK,
      { kind: "pqOffer", reply: { value: { id: "offer-1", algorithm: "ml-kem-768", kemPublicKey: "KEMPUB" } } },
      { kind: "pqFinish", reply: { value: "PSK-BASE64=" } },
      register({
        pq: { algorithm: "ml-kem-768", kemCiphertext: "CT" },
        tectonic: { node: "45.1.2.3:443", nodes: ["45.1.2.8:443"], key_id: "kid", device_key: "dk", cover_domain: "cover.example", pins: ["p1"] },
        shadowsocks: { remoteHost: "fra.node.example", remoteIp: "45.1.2.9", remotePort: 8389, method: "aes-256-gcm", password: "new" }
      })
    ],
    steps: [
      ...signedIn,
      ["setIdentityPubkey", "IDPUB"],
      ["setPostQuantumEnabled", true],
      ["isPostQuantumEnabled"],
      ["setCustomDns", ["9.9.9.9", "149.112.112.112"]],
      ["getCustomDns"],
      ["setWireguardMtu", 1280],
      ["setWireguardMtu", "abc"],
      ["getWireguardMtu"],
      ["setHubInTunnel", true],
      ["getServers"],
      ["provision", "de-fra-1", null]
    ]
  },
  {
    ...base,
    name: "provision: multihop through an entry, and plain servers",
    rules: [
      probeOK("https", CACHED_IP),
      regionsOK,
      { kind: "https", target: CACHED_IP, route: "/api/register", replies: [
        { status: 200, body: { serverPubkey: "srv-pub", serverEndpoint: "46.9.8.7:51820", assignedIP: "10.64.0.10", dns: "10.64.0.1", existingConfig: true,
          hop: { singBoxPort: 1080, cloakProxyMethod: "socks", wireguardPort: 51821, entryRegion: "se-sto-1", exitRegion: "de-fra-1" },
          tectonic: { node: "47.5.5.5:443", key_id: "k", device_key: "d" } } },
        { status: 200, body: { serverPubkey: "srv-pub", serverEndpoint: "garbage", assignedIP: "10.64.0.11", dns: "10.64.0.1" } },
        { status: 200, body: { serverPubkey: "srv-pub", assignedIP: "", dns: "10.64.0.1" } }
      ] }
    ],
    steps: [
      ...signedIn,
      ["getServers"],
      ["setPostQuantumEnabled", true],
      ["provision", "de-fra-1", "se-sto-1"],
      ["provision", "nl-ams-1", "nl-ams-1"],
      ["provision", "nl-ams-1", null],
      ["provision", "zz-none", null],
      ["provision", "de-fra-1", "zz-none"],
      ["clearCache"],
      ["provision", "de-fra-1", null]
    ]
  },
  {
    // The direct WebSocket block: carried when the hub's block is usable, left out when it
    // is not (a hostname to dial, an address for a name), and its dial address excluded.
    ...base,
    name: "provision: the direct WebSocket block, usable and not",
    rules: [
      probeOK("https", CACHED_IP),
      { kind: "https", target: CACHED_IP, route: "/api/client/regions", reply: { status: 200, body: [
        { ...plainServer, id: "ws-ok-1", wss: { remoteHost: " 198.51.100.20 ", remotePort: 8443, serverName: "ws.node.example", path: "/secret", uuid: "wu", userAgent: " Mozilla/5.0 ", altServerNames: ["alt.node.example"] } },
        { ...plainServer, id: "ws-min-1", wss: { remoteHost: "2001:db8::20", serverName: "ws6.node.example", uuid: "wu6", userAgent: "   " } },
        { ...plainServer, id: "ws-name-1", wss: { remoteHost: "ws.node.example", serverName: "ws.node.example", uuid: "wu" } },
        { ...plainServer, id: "ws-ip-1", wss: { remoteHost: "198.51.100.21", serverName: "198.51.100.21", uuid: "wu" } },
        { ...plainServer, id: "ws-nouuid-1", wss: { remoteHost: "198.51.100.22", serverName: "ws.node.example", uuid: "  " } }
      ] } },
      register()
    ],
    steps: [
      ...signedIn,
      ["getServers"],
      ["provision", "ws-ok-1", null],
      ["provision", "ws-min-1", null],
      ["provision", "ws-name-1", null],
      ["provision", "ws-ip-1", null],
      ["provision", "ws-nouuid-1", null]
    ]
  },
  {
    ...base,
    name: "provision: an unanswered register is asked again; a cancel unwinds",
    rules: [
      probeOK("https", CACHED_IP),
      regionsOK,
      { kind: "https", target: CACHED_IP, route: "/api/register", replies: [
        { error: "socket hang up" },
        { status: 200, body: { serverPubkey: "srv-pub", serverEndpoint: "46.9.8.7:51820", assignedIP: "10.64.0.12", dns: "10.64.0.1" } },
        { error: "socket hang up" },
        { error: "socket hang up" }
      ] }
    ],
    steps: [
      ...signedIn,
      ["getServers"],
      ["provision", "nl-ams-1", null],
      ["provisionCancelled", "nl-ams-1", null],
      ["provision", "nl-ams-1", null],
      ["hubPathReady"]
    ]
  },
  {
    ...base,
    name: "network change: the path is re-probed, then the ladder re-walked with route memory",
    rules: [
      { kind: "https", target: CACHED_IP, replies: [{ status: 200, body: [] }, { status: 200, body: [plainServer] }, { error: "unreachable" }] },
      probeOK("net", "relay-one.example.com"),
      { kind: "net", target: "relay-one.example.com", route: "/api/client/regions", reply: { status: 200, body: [entryServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setCachedHubIp", CACHED_IP],
      ["setHubMethods", { directIp: true, reality: false, shadowsocks: false, fronted: true, normal: false }],
      ["setDohEnabled", false],
      ["setCachedFrontedEndpoints", ["relay-one.example.com"]],
      ["getServers"],
      ["setNetwork", "cafe"],
      ["getServers"],
      ["getHubStatus"],
      ["setHubMethods", { directIp: true, reality: false, shadowsocks: false, fronted: true, normal: false }],
      ["getServers"]
    ]
  },
  {
    ...base,
    name: "remembered routes restored from settings",
    rules: [
      probeOK("net", "relay-one.example.com"),
      { kind: "net", target: "relay-one.example.com", route: "/api/client/regions", reply: { status: 200, body: [plainServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setCachedHubIp", CACHED_IP],
      ["setCachedHubRoutes", { "8a6b0c3f2e1d4c5b": { method: "directIp", at: 1 }, junk: 5 }],
      ["setHubMethods", { directIp: true, reality: false, shadowsocks: false, fronted: true, normal: false }],
      ["setDohEnabled", false],
      ["setCachedFrontedEndpoints", ["relay-one.example.com"]],
      ["getServers"]
    ]
  },
  {
    ...base,
    name: "the dead drop reseeds the hub IP",
    rules: [
      { kind: "deaddrop", reply: { value: { payload: { seq: 7, hubIps: ["192.0.2.55", "192.0.2.56"], frontedEndpoints: ["drop-relay.example.org"] }, url: "https://raw.githubusercontent.com/x" } } },
      probeOK("https", "192.0.2.55"),
      { kind: "https", target: "192.0.2.55", route: "/api/client/regions", reply: { status: 200, body: [plainServer] } }
    ],
    steps: [
      ["setLicenseKey", KEY],
      ["setDohEnabled", false],
      ["setHubMethods", { directIp: true, reality: false, shadowsocks: false, fronted: true, normal: false }],
      ["setCachedFrontedEndpoints", []],
      ["setDeadDropState", 3, 1000],
      ["getServers"],
      ["getHubIp"],
      ["getCachedFrontedEndpoints"]
    ]
  },
  {
    ...base,
    name: "dead drop off and rate limited",
    rules: [],
    steps: [
      ["setLicenseKey", KEY],
      ["setDohEnabled", false],
      ["setHubMethods", { directIp: true, reality: false, shadowsocks: false, fronted: false, normal: false }],
      ["setDeadDropState", 1.5, -4],
      ["setDeadDropEnabled", false],
      ["getDeadDropEnabled"],
      ["getServers"],
      ["setDeadDropEnabled", true],
      ["setDeadDropState", 2, 1699999990000],
      ["retryHubNow"],
      ["getServers"]
    ]
  },
  {
    ...base,
    name: "sealing fails: no daemon, then a daemon that cannot encapsulate",
    postQuantum: false,
    rules: [],
    steps: [...signedIn, ["getServers"], ["getHubStatus"], ["testHubMethod", "directIp"]]
  },
  {
    ...base,
    name: "sealing fails twice then recovers",
    rules: [
      { kind: "encapsulate", replies: [{ error: "daemon restarting" }, { value: null }, { value: { kemCiphertext: "AAAA", sharedSecret: "AAAA" } }] },
      probeOK("https", CACHED_IP),
      regionsOK
    ],
    steps: [...signedIn, ["getServers"], ["getServers"]]
  },
  {
    ...base,
    name: "anonymous requests and odd replies",
    rules: [
      probeOK("https", CACHED_IP),
      { kind: "https", target: CACHED_IP, route: "/api/desktop/latest", replies: [
        { status: 200, body: { version: "1.2.3" } },
        { status: 404 },
        { innerRaw: { body: { odd: true } } },
        { innerRaw: { status: 100, body: 1 } },
        { garbage: true },
        { outerStatus: 500, text: "oops" },
        { html: true }
      ] }
    ],
    steps: [
      ["setCachedHubIp", CACHED_IP],
      ["setHubMethods", directOnly],
      ["setDohEnabled", false],
      ["anonymousRequest", "GET", "/api/desktop/latest", undefined, 8000],
      ["anonymousRequest", "GET", "/api/desktop/latest", undefined, 8000],
      ["anonymousRequest", "POST", "/api/desktop/latest", { a: [1, 2.5, "x"], b: null }, 30000],
      ["anonymousRequest", "GET", "/api/desktop/latest", undefined, 8000],
      ["anonymousRequest", "GET", "/api/desktop/latest", undefined, 8000],
      ["anonymousRequest", "GET", "/api/desktop/latest", undefined, 8000],
      ["anonymousRequest", "GET", "/api/desktop/latest", undefined, 8000],
      ["hubPathReady"]
    ]
  },
  {
    ...base,
    name: "settings setters and getters",
    rules: [],
    steps: [
      ["isDohEnabled"],
      ["getHubMethods"],
      ["getHubStatus"],
      ["setCachedHubIp", "not-an-ip"],
      ["getHubIp"],
      ["setCachedHubIp", 5],
      ["setCachedHubIp", " 192.0.2.9 "],
      ["getHubIp"],
      ["setWireguardMtu", 99999],
      ["setWireguardMtu", 1420],
      ["getWireguardMtu"],
      ["setCustomDns", "1.1.1.1, 8.8.8.8"],
      ["setCustomDns", ["10.0.0.1"]],
      ["setCustomDns", ["not dns"]],
      ["setCustomDns", []],
      ["getCustomDns"],
      ["setHubInTunnel", "yes"],
      ["getHubInTunnel"],
      ["getLicenseKey"],
      ["getCachedServers"],
      ["getCachedSubscription"],
      ["hubPathReady"],
      ["getHubProxyPort"],
      ["getFrontedHost"],
      ["setNamesWrapKey", "c2hvcnQ="],
      ["getServers"],
      ["provision", "x", null],
      ["setCachedServers", "garbage"],
      ["getCachedServers"],
      ["testHubMethod", "shadowsocks"],
      ["testHubMethod", "reality"]
    ]
  }
];
