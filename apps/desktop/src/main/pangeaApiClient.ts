import { generateKeyPairSync } from "node:crypto";
import https from "node:https";
import { networkInterfaces } from "node:os";
import { app, net } from "electron";
import type { Profile } from "@pangeavpn/shared-types";
import type { ServerInfo, SubscriptionInfo } from "../shared/ipc";
import { normalizeCustomDns, resolveWireGuardDns } from "../shared/dns";
import { MTU_DEFAULT, normalizeMtu, normalizeMtuOrDefault } from "../shared/mtu";
import { resolveNaiveEndpoint } from "../shared/naiveEndpoint";
import { directWireGuardEndpoint } from "../shared/wireguardEndpoint";
import { buildShadowsocksProfile, isShadowsocksServerInfo } from "../shared/shadowsocksProfile";
import { buildAnyTLSProfile } from "../shared/anytlsProfile";
import { buildTUICProfile } from "../shared/tuicProfile";
import { buildCDNProfile, buildCDNWSProfile } from "../shared/cdnProfile";
import { buildWSSProfile } from "../shared/wssProfile";
import {
  buildTectonicProfile,
  tectonicNodeHosts,
  type TectonicHubBlock
} from "../shared/tectonicProfile";
import {
  DEFAULT_HUB_METHODS,
  type HubMethod,
  type HubMethods,
  type HubMethodTestResult,
  type HubStatus
} from "../shared/hubMethods";
import { fastestWorking, firstWorking, mergeAdvertised, promoteEntry } from "../shared/hubCredList";
import { REALITY_CREDS, seedRealityCreds, type HubRealityCreds } from "../shared/hubRealityCreds";
import {
  mergeAdvertisedCreds,
  seedCachedCreds,
  type HubShadowsocksCreds
} from "../shared/hubShadowsocksCreds";
import {
  mergeFrontedEndpoints,
  promoteFrontedEndpoint,
  seedFrontedEndpoints
} from "../shared/frontedEndpoints";
import { HUB_HOSTNAME, normalHubHosts } from "../shared/hubHosts";
import { isCachedServer, restoreCachedServers } from "../shared/cachedServers";
import { isIPv4Literal } from "../shared/ipLiteral";
import {
  hubMethodAttemptOrder,
  networkKeyOf,
  recordHubRoute,
  rememberedHubRoute,
  restoreHubRoutes,
  type HubRoutes
} from "./hubRouteMemory";
import { DEAD_DROP_KEYS } from "./deadDropKeys";
import { deadDropDue, fetchDeadDropPayload } from "./deadDrop";
import {
  cachedEntitlement,
  restoreCachedSubscription,
  type CachedSubscription
} from "../shared/cachedSubscription";
import {
  sealRequest,
  SecureChannelUnavailableError,
  type EncryptedResponse,
  type SealedRequest
} from "./secureChannel";
import { sanitizeLog } from "./logSanitize";
import { DESKTOP_LINK_REDEEM_ROUTE, DesktopLinkCodeError } from "./desktopLink";
import {
  parsePostQuantumAnswer,
  type PostQuantumOffer,
  type PostQuantumProvider
} from "../shared/postQuantum";
import { DOH_TLS_OPTIONS, fetchViaConnectProxy } from "./hubTransport";
import { describeHubProbePath, type HubProbePath, type ProxyHubMethod } from "./hubProbePath";
import { renameDevice as renameDeviceOnHub, shownDevices, type HubDeviceList } from "./deviceName";

export class AuthError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.name = "AuthError";
    this.status = status;
  }
}

/** The hub answered a sign-in attempt and refused it. Separate from AuthError,
 *  whose handlers log the user out — there is no session to end yet. */
export class LoginRejectedError extends Error {
  status: number;
  constructor(message: string, status: number) {
    super(message);
    this.name = "LoginRejectedError";
    this.status = status;
  }
}

/** The account is fine, the subscription ran out. Deliberately not an AuthError:
 *  that logs the user out and burns a device slot on every lapsed crypto account. */
export class SubscriptionExpiredError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "SubscriptionExpiredError";
  }
}

/** The user pressed Stop while this request was in flight. Not a failure — the
 *  caller unwinds to an idle UI with no error toast. */
export class ConnectCancelledError extends Error {
  constructor() {
    super("Connect cancelled");
    this.name = "ConnectCancelledError";
  }
}

/** Every path to the hub failed. Thrown fast during the cooldown that follows,
 *  instead of making each caller re-run the whole probe cascade. */
export class HubUnreachableError extends Error {
  constructor(retryInMs: number, detail?: string) {
    super(detail ?? `Hub unreachable; retrying in ${Math.ceil(retryInMs / 1000)}s`);
    this.name = "HubUnreachableError";
  }
}

/** A route was found and the request went out on it, but no answer came back:
 *  the hub may have acted on it all the same. */
export class HubRequestUnansweredError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "HubRequestUnansweredError";
  }
}

// How long a fully failed cascade is believed before it is attempted again.
const HUB_RETRY_COOLDOWN_MS = 20000;
// A path is re-probed on a network change before the ladder is re-walked: long
// enough to keep a live route, short enough not to pay a timeout for a dead one.
const HUB_NETWORK_CHANGE_PROBE_MS = 4000;
// An unanswered register may still have replaced this device's peer, so it is
// asked again on the same route this many times before the connect gives up.
const REGISTER_RETRIES = 1;
// A daemon that is restarting cannot encapsulate for a moment; sealing is
// retried this many times, this far apart, before the request is refused.
const SEAL_RETRIES = 2;
const SEAL_RETRY_DELAY_MS = 1000;
// Consecutive hubFetch failures tolerated on a resolved path before it is
// invalidated and the connection cascade is forced to re-run.
const HUB_FAILURE_LIMIT = 2;

/** Settles as soon as `signal` aborts, however long `work` still has to run. */
function raceAbort<T>(
  work: Promise<T>,
  signal?: AbortSignal,
  abortError: () => Error = () => new ConnectCancelledError()
): Promise<T> {
  if (!signal) return work;
  if (signal.aborted) return Promise.reject(abortError());
  return new Promise<T>((resolve, reject) => {
    const onAbort = (): void => reject(abortError());
    signal.addEventListener("abort", onAbort, { once: true });
    work.then(resolve, reject).finally(() => signal.removeEventListener("abort", onAbort));
  });
}

/** A deadline of its own that the caller's cancel can also end. */
function deadlineSignal(timeoutMs: number, cancel?: AbortSignal): AbortSignal {
  const deadline = AbortSignal.timeout(timeoutMs);
  return cancel ? AbortSignal.any([deadline, cancel]) : deadline;
}

// DoH providers — all accessed by IP to avoid SNI-based blocking
const DOH_PROVIDERS = [
  { url: "https://1.1.1.1/dns-query", accept: "application/dns-json" },           // Cloudflare
  { url: "https://8.8.8.8/resolve", accept: "application/dns-json" },              // Google
  { url: "https://9.9.9.9:5053/dns-query", accept: "application/dns-json" },       // Quad9
  { url: "https://94.140.14.14/dns-query", accept: "application/dns-json" },       // AdGuard
];
// A healthy network still asks only the first provider; a blocked one gives up in ~6s, not 12s.
const DOH_STAGGER_MS = 1000;

interface TokenLoginResponse {
  vpnAccessToken: string;
  user: { email: string; name: string };
  servers: ServerInfo[];
  frontedEndpoints?: string[];
}

interface RegisterResponse {
  serverPubkey: string;
  /** The node's own WireGuard listener, host:port. */
  serverEndpoint: string;
  assignedIP: string;
  dns: string;
  existingConfig?: boolean;
  /** The node's answer to a post-quantum offer; absent from a server without one. */
  pq?: unknown;
  /** Present only when the request named an entryRegion. See HopProfileSchema. */
  hop?: {
    singBoxPort: number;
    cloakProxyMethod: string;
    naiveBridgePort?: number;
    wireguardPort?: number;
    entryRegion: string;
    exitRegion: string;
  };
  /** Per-device, expiring Tectonic credential for this node; absent when not issued. */
  tectonic?: TectonicHubBlock;
  /** The dialled node's Shadowsocks settings as the hub holds them now; absent from older hubs. */
  shadowsocks?: unknown;
}

interface DohAnswer {
  type: number;
  data: string;
}

interface DohResponse {
  Answer?: DohAnswer[];
}

// DNS record types this client trusts as a resolved address, not a further
// name to chase (A, AAAA) — a CNAME in the same array must never be used.
const DOH_ADDRESS_RECORD_TYPES = new Set([1, 28]);

/** Try a single DoH provider; `raceDone` aborts it once another provider has answered. */
async function tryDoHProvider(
  providerUrl: string,
  accept: string,
  hostname: string,
  raceDone?: AbortSignal
): Promise<string | null> {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), 3000);
  const onRaceDone = (): void => controller.abort();
  raceDone?.addEventListener("abort", onRaceDone, { once: true });
  try {
    const sep = providerUrl.includes("?") ? "&" : "?";
    const response = await fetch(`${providerUrl}${sep}name=${hostname}&type=A`, {
      headers: { accept },
      signal: controller.signal
    });
    if (!response.ok) {
      console.log(`[DoH] ${providerUrl} returned ${response.status}`);
      return null;
    }
    const data = (await response.json()) as DohResponse;
    const answers = data.Answer?.filter((a) => a.data && DOH_ADDRESS_RECORD_TYPES.has(a.type) && isIPv4Literal(a.data)) ?? [];
    if (answers.length > 0) {
      console.log(`[DoH] ${providerUrl} resolved ${hostname} → ${sanitizeLog(answers[0].data)}`);
      return answers[0].data;
    }
    console.log(`[DoH] ${providerUrl} returned no usable A/AAAA answers for ${hostname}`);
    return null;
  } catch (err) {
    if (!raceDone?.aborted) console.log(`[DoH] ${providerUrl} failed: ${sanitizeLog(err)}`);
    return null;
  } finally {
    clearTimeout(timer);
    raceDone?.removeEventListener("abort", onRaceDone);
  }
}

/** Resolve hostname via DNS-over-HTTPS, racing every provider */
async function resolveViaDoH(hostname: string): Promise<string | null> {
  console.log(`[DoH] Resolving ${hostname} via ${DOH_PROVIDERS.length} providers...`);
  // Overlapped, not taken in turn: on a network that drops DoH, four 3s timeouts in
  // a row held the hub's relay paths back by 12s and timed out the user's connect.
  const raceDone = new AbortController();
  const won = await fastestWorking(
    DOH_PROVIDERS,
    (provider) => tryDoHProvider(provider.url, provider.accept, hostname, raceDone.signal),
    DOH_STAGGER_MS
  );
  raceDone.abort();
  if (won) return won.value;
  console.log(`[DoH] All providers failed for ${hostname}`);
  return null;
}

/** Deduplicated, non-empty entries, order preserved — node endpoint addresses
 *  from the hub can repeat when several transports share the node's IP. */
function uniqueNonEmpty(values: (string | undefined | null)[]): string[] {
  const out: string[] = [];
  for (const value of values) {
    const trimmed = value?.trim();
    if (trimmed && !out.includes(trimmed)) out.push(trimmed);
  }
  return out;
}

// Bounds how much an unauthenticated-until-decrypted peer can stream into the
// main process before this client gives up on it.
const MAX_RESPONSE_BYTES = 8 * 1024 * 1024;

// Every sealed envelope goes out as JSON; shared so the fetch calls below don't repeat it.
const SEALED_ENVELOPE_HEADERS = { "Content-Type": "application/json" } as const;

// No SNI, no cert check and the bare IP as Host are deliberate: the envelope is sealed, so TLS
// is only a carrier, and a filter that decrypts it reads no hostname. Do not "harden" this.
function fetchDohResolved(
  ip: string,
  requestPath: string,
  options: {
    method?: string;
    headers?: Record<string, string>;
    body?: string;
    timeoutMs?: number;
    signal?: AbortSignal;
  }
): Promise<Response> {
  const deadline = options.timeoutMs ?? 15000;
  return new Promise<Response>((resolve, reject) => {
    let settled = false;
    const fail = (err: Error): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      options.signal?.removeEventListener("abort", onAbort);
      req.destroy();
      reject(err);
    };
    const timer = setTimeout(() => fail(new Error("Request timeout")), deadline);
    const onAbort = (): void => fail(new Error("Request aborted"));
    if (options.signal) {
      if (options.signal.aborted) {
        // req isn't defined yet; queue the abort for right after construction.
        queueMicrotask(() => fail(new Error("Request aborted")));
      } else {
        options.signal.addEventListener("abort", onAbort, { once: true });
      }
    }

    const req = https.request(
      {
        hostname: ip,
        port: 443,
        path: requestPath,
        method: options.method ?? "GET",
        headers: {
          ...options.headers,
          Host: ip.includes(":") ? `[${ip}]` : ip
        },
        ...DOH_TLS_OPTIONS
      },
      (res) => {
        const chunks: Buffer[] = [];
        let received = 0;
        res.on("data", (chunk: Buffer) => {
          received += chunk.length;
          if (received > MAX_RESPONSE_BYTES) {
            fail(new Error("Response too large"));
            return;
          }
          chunks.push(chunk);
        });
        res.on("end", () => {
          if (settled) return;
          settled = true;
          clearTimeout(timer);
          options.signal?.removeEventListener("abort", onAbort);
          const body = Buffer.concat(chunks).toString("utf8");
          const headers = new Headers();
          for (const [key, value] of Object.entries(res.headers)) {
            if (value) {
              headers.set(key, Array.isArray(value) ? value.join(", ") : value);
            }
          }
          resolve(new Response(body, { status: res.statusCode ?? 500, headers }));
        });
      }
    );

    req.on("error", fail);

    if (options.body) {
      req.write(options.body);
    }
    req.end();
  });
}

/** POST the envelope to an edge relay, which forwards it to the hub. Unlike
 *  fetchDohResolved this validates the cert normally: the relay's name is real. */
function fetchFronted(
  host: string,
  requestPath: string,
  options: {
    method?: string;
    headers?: Record<string, string>;
    body?: string;
    timeoutMs?: number;
    signal?: AbortSignal;
  }
): Promise<Response> {
  if (options.signal?.aborted) {
    return Promise.reject(new Error("Request aborted"));
  }
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), options.timeoutMs ?? 15000);
  const onExternalAbort = () => controller.abort();
  options.signal?.addEventListener("abort", onExternalAbort, { once: true });

  return net
    .fetch(`https://${host}${requestPath}`, {
      method: options.method ?? "GET",
      headers: options.headers,
      body: options.body,
      signal: controller.signal
    })
    .finally(() => {
      clearTimeout(timer);
      options.signal?.removeEventListener("abort", onExternalAbort);
    });
}

function generateWireGuardKeyPair(): { privateKey: string; publicKey: string } {
  const { publicKey, privateKey } = generateKeyPairSync("x25519");
  const privDer = privateKey.export({ type: "pkcs8", format: "der" }) as Buffer;
  const pubDer = publicKey.export({ type: "spki", format: "der" }) as Buffer;
  return {
    privateKey: privDer.subarray(16).toString("base64"),
    publicKey: pubDer.subarray(12).toString("base64")
  };
}

interface CidrBlock {
  /** Network address as a 32-bit unsigned integer. */
  base: number;
  /** Prefix length, 0-32. */
  prefixLen: number;
}

function ipToInt(ip: string): number {
  const parts = ip.split(".").map(Number);
  return ((parts[0] << 24) | (parts[1] << 16) | (parts[2] << 8) | parts[3]) >>> 0;
}

function intToIp(n: number): string {
  return [(n >>> 24) & 0xff, (n >>> 16) & 0xff, (n >>> 8) & 0xff, n & 0xff].join(".");
}

/** True if `ip` (as a 32-bit uint) falls inside `block`. */
function cidrContains(block: CidrBlock, ip: number): boolean {
  if (block.prefixLen === 0) return true;
  const maskBits = 32 - block.prefixLen;
  const mask = (0xffffffff << maskBits) >>> 0;
  return (ip & mask) >>> 0 === (block.base & mask) >>> 0;
}

/** Splits `block` into sibling sub-blocks covering it minus host `ip`. Generalized
 *  from 0.0.0.0/0 so allowedIPsExcludingAll can recurse into an already-split range. */
function splitBlockExcluding(block: CidrBlock, ip: number): CidrBlock[] {
  const ranges: CidrBlock[] = [];
  let base = block.base;

  for (let prefixLen = block.prefixLen + 1; prefixLen <= 32; prefixLen++) {
    const bit = 32 - prefixLen;
    const mask = (1 << bit) >>> 0;
    const ipBitSet = (ip & mask) !== 0;

    // Sibling subnet: the half that does NOT contain the excluded IP
    const sibling = ipBitSet ? base : (base | mask) >>> 0;
    ranges.push({ base: sibling, prefixLen });

    if (ipBitSet) {
      base = (base | mask) >>> 0;
    }
  }

  return ranges;
}

/** AllowedIPs CIDRs covering 0.0.0.0/0 minus every IP in `excludeIPs` — each
 *  transport's own outbound connection must stay off the tunnel or routing loops. */
function allowedIPsExcludingAll(excludeIPs: string[]): string[] {
  let blocks: CidrBlock[] = [{ base: 0, prefixLen: 0 }];

  for (const excludeIP of excludeIPs) {
    const ip = ipToInt(excludeIP);
    const nextBlocks: CidrBlock[] = [];
    for (const block of blocks) {
      if (cidrContains(block, ip)) {
        nextBlocks.push(...splitBlockExcluding(block, ip));
      } else {
        nextBlocks.push(block);
      }
    }
    blocks = nextBlocks;
  }

  return blocks.map((b) => `${intToIp(b.base)}/${b.prefixLen}`);
}

function buildWireGuardConfig(
  privateKey: string,
  assignedIP: string,
  dns: string,
  serverPubkey: string,
  cloakLocalPort: number,
  excludeIPs: string[],
  mtu: number,
  presharedKey: string | null
): string {
  const allowedIPs = allowedIPsExcludingAll(excludeIPs).join(", ");

  return [
    "[Interface]",
    `PrivateKey = ${privateKey}`,
    `Address = ${assignedIP}/32`,
    `DNS = ${dns}`,
    `MTU = ${normalizeMtuOrDefault(mtu)}`,
    "",
    "[Peer]",
    `PublicKey = ${serverPubkey}`,
    ...(presharedKey ? [`PresharedKey = ${presharedKey}`] : []),
    `Endpoint = 127.0.0.1:${cloakLocalPort}`,
    `AllowedIPs = ${allowedIPs}`,
    "PersistentKeepalive = 25"
  ].join("\n");
}

interface DeviceRegisterResponse {
  deviceId: string;
  assignedIp: string;
  friendlyName?: string | null;
  label?: string | null;
  sealedName?: string | null;
}

export interface DeviceInfo {
  id: string;
  /** Absent on hubs older than the rename feature. */
  identityPubkey?: string | null;
  friendlyName: string | null;
  createdAt: string;
  status: string;
}

/** A test result before the method name and elapsed time are stamped on. */
type HubMethodOutcome = Omit<HubMethodTestResult, "method" | "ms">;

/** A daemon-side CONNECT proxy ensureHub routes the secure envelope through.
 *  Injected so the client keeps no daemon dependency of its own. */
export interface HubProxy<C> {
  /** Resolves to the proxy's loopback port and CONNECT auth, or null when unavailable. */
  start(creds: C): Promise<HubProxyEndpoint | null>;
  stop(): Promise<void>;
}

export interface HubProxyEndpoint {
  port: number;
  proxyUsername: string;
  proxyPassword: string;
}

export type ShadowsocksHubProxy = HubProxy<HubShadowsocksCreds>;
export type RealityHubProxy = HubProxy<HubRealityCreds>;

export class PangeaApiClient {
  private readonly timeoutMs: number;
  // The last node list the hub gave us, restored from settings.json at startup —
  // persisted so a client that cannot reach the hub still has somewhere to connect.
  private cachedServers: ServerInfo[] = [];
  private onServers: ((servers: ServerInfo[]) => void) | null = null;
  private licenseKey: string | null = null;
  private dohEnabled = true;
  // Which paths to the hub are permitted, in ensureHub's attempt order.
  private hubMethods: HubMethods = { ...DEFAULT_HUB_METHODS };
  private normalHost: string = HUB_HOSTNAME;
  private wireguardMtu = MTU_DEFAULT;
  private customDnsServers: string[] | null = null;
  private hubInTunnel = false;
  identityPubkey: string | null = null;

  // When DoH resolves an IP, we store it here and use fetchDohResolved()
  // to connect directly with no SNI (invisible to DPI).
  private dohResolvedIp: string | null = null;
  private hubReady = false;

  // Last hub IP that worked, restored at startup — the only path in while a
  // Lockdown lock permits it but blocks DNS/DoH. Survives resetHubResolution().
  private cachedHubIp: string | null = null;
  private onHubIpResolved: ((ip: string) => void) | null = null;

  // The daemon proxy carrying our traffic, the node it runs through and how to
  // stop it; null when no proxy method is the path in use.
  private activeProxy: {
    method: ProxyHubMethod;
    node: string;
    endpoint: HubProxyEndpoint;
    stop: () => Promise<void>;
  } | null = null;
  private shadowsocksHubProxy: ShadowsocksHubProxy | null = null;
  private realityHubProxy: RealityHubProxy | null = null;
  // The daemon's post-quantum key material. Every hub request needs it: without
  // it nothing can be sealed for /v2/secure, so nothing is sent.
  private postQuantum: PostQuantumProvider | null = null;
  // Settles once the daemon's startup has run, so launch-time hub calls wait
  // for it instead of failing to seal before it is up.
  private daemonStarted: Promise<void> = Promise.resolve();
  // Off unless the user asks for it. Gates the tunnel pre-shared key only; the
  // hub channel stays on v2, which is not the user's to weaken.
  private postQuantumEnabled = false;
  // Control-plane credentials from the last good /api/client/regions, else the shipped
  // seed. Every node, not just one — a rotated node's key leaves the others as the way back.
  private hubShadowsocks: HubShadowsocksCreds[] = seedCachedCreds(null);
  private onHubShadowsocks: ((creds: HubShadowsocksCreds[]) => void) | null = null;
  // The same for each node's REALITY user that only reaches the hub.
  private hubReality: HubRealityCreds[] = seedRealityCreds(null);
  private onHubReality: ((creds: HubRealityCreds[]) => void) | null = null;

  // Edge relays that will forward the envelope, refreshed from what the hub advertises.
  // Empty until configured, which makes the fronted method a no-op ensureHub skips over.
  private frontedEndpoints: string[] = seedFrontedEndpoints(null);
  private onFrontedEndpoints: ((endpoints: string[]) => void) | null = null;

  // Signed public file of last resort: addresses to try when every carrier has
  // failed. Inbound only — it re-seeds this cache, it never carries a request.
  private deadDropEnabled = true;
  private deadDropSeq = 0;
  private deadDropLastAttemptMs = 0;
  private onDeadDropState: ((state: { seq: number; lastAttemptMs: number }) => void) | null = null;
  // The relay currently carrying our traffic; null when the method is off or
  // not the path in use.
  private frontedHost: string | null = null;

  // Stands between an unreachable hub and a paying user being told they have
  // no subscription. Restored from settings.json at startup.
  private cachedSubscription: CachedSubscription | null = null;
  private onSubscription: ((cached: CachedSubscription | null) => void) | null = null;

  // The method whose probe last won, and the address it won on — diagnostics
  // for the settings pane, never an input to any decision.
  private activeHubMethod: HubMethod | null = null;
  private activeHubDetail: string | null = null;
  private onHubStatus: ((status: HubStatus) => void) | null = null;
  // Which method last won on each network, and the network the route in use was found on.
  private hubRoutes: HubRoutes = {};
  private onHubRoutes: ((routes: HubRoutes) => void) | null = null;
  private hubNetwork = "";
  // One test at a time: a proxy probe borrows one of the daemon's proxies, so
  // two overlapping tests would fight over it.
  private hubTestInFlight = false;

  // One shared cascade, so concurrent callers don't each pay ensureHub's full
  // probe sequence against a hub that is down.
  private hubResolution: Promise<void> | null = null;
  private hubResolutionFailedAtMs = 0;
  // Consecutive hubFetch failures on the currently-resolved path — once this hits
  // HUB_FAILURE_LIMIT the path is presumed stale and hubReady is cleared to re-run.
  private hubFailureStreak = 0;

  constructor() {
    this.timeoutMs = 15000;
  }

  setDohEnabled(enabled: boolean): void {
    this.dohEnabled = enabled;
    this.resetHubResolution();
  }

  isDohEnabled(): boolean {
    return this.dohEnabled;
  }

  /** Replaces which hub-connection methods ensureHub may attempt. The
   *  at-least-one-enabled invariant is enforced by the caller (shared/hubMethods.ts). */
  setHubMethods(methods: HubMethods): void {
    this.hubMethods = { ...methods };
    this.resetHubResolution();
  }

  getHubMethods(): HubMethods {
    return { ...this.hubMethods };
  }

  /** The switches plus which method is carrying hub traffic right now. */
  getHubStatus(): HubStatus {
    return {
      methods: { ...this.hubMethods },
      active: this.activeHubMethod,
      detail: this.activeHubDetail
    };
  }

  /** Called whenever the path in use changes, so the UI can follow it. */
  onHubStatusChanged(fn: ((status: HubStatus) => void) | null): void {
    this.onHubStatus = fn;
  }

  private setActiveHubMethod(method: HubMethod | null, detail: string | null): void {
    if (this.activeHubMethod === method && this.activeHubDetail === detail) return;
    this.activeHubMethod = method;
    this.activeHubDetail = detail;
    this.onHubStatus?.(this.getHubStatus());
  }

  /** Supplies the Shadowsocks hub proxy. Until one is wired in, the shadowsocks
   *  method is a no-op that ensureHub skips over. */
  setShadowsocksHubProxy(proxy: ShadowsocksHubProxy | null): void {
    this.shadowsocksHubProxy = proxy;
    this.resetHubResolution();
  }

  /** Supplies the REALITY hub proxy, on the same terms as the Shadowsocks one. */
  setRealityHubProxy(proxy: RealityHubProxy | null): void {
    this.realityHubProxy = proxy;
    this.resetHubResolution();
  }

  /** Supplies the daemon's post-quantum routes. */
  setPostQuantum(provider: PostQuantumProvider | null): void {
    this.postQuantum = provider;
  }

  /** Hub requests wait for this before sealing. It must settle, never reject. */
  setDaemonStarted(started: Promise<void>): void {
    this.daemonStarted = started;
  }

  /** Takes effect on the next connect: the key is agreed at registration. */
  setPostQuantumEnabled(enabled: boolean): void {
    this.postQuantumEnabled = enabled;
  }

  isPostQuantumEnabled(): boolean {
    return this.postQuantumEnabled;
  }

  /** A daemon that cannot offer an exchange is no reason not to connect. */
  private async offerPostQuantum(): Promise<PostQuantumOffer | null> {
    if (!this.postQuantumEnabled || !this.postQuantum) return null;
    try {
      return await this.postQuantum.pqOffer();
    } catch (err) {
      console.log(`[PQ] No offer from the daemon; registering without a pre-shared key: ${sanitizeLog(err)}`);
      return null;
    }
  }

  // Null when nobody answered the offer; a broken answer throws, because the
  // node has already keyed its side of the peer.
  private async finishPostQuantum(offer: PostQuantumOffer | null, raw: unknown): Promise<string | null> {
    const answer = parsePostQuantumAnswer(offer, raw);
    if (!offer || !answer || !this.postQuantum) {
      if (offer) console.log("[PQ] Server did not answer the post-quantum offer; peer is not post-quantum keyed");
      return null;
    }
    return this.postQuantum.pqFinish(offer.id, answer);
  }

  /** Seals a hub request for /v2/secure, or throws SecureChannelUnavailableError. */
  private async sealRequest(method: string, route: string, headers: Record<string, string>, body?: unknown): Promise<SealedRequest> {
    await this.daemonStarted;
    const provider = this.postQuantum;
    const encapsulate = provider ? (algorithm: string, key: string) => provider.pqEncapsulate(algorithm, key) : null;
    for (let attempt = 0; ; attempt++) {
      try {
        return await sealRequest(method, route, headers, body, encapsulate);
      } catch (err) {
        if (!(err instanceof SecureChannelUnavailableError) || attempt >= SEAL_RETRIES) throw err;
        await new Promise((resolve) => setTimeout(resolve, SEAL_RETRY_DELAY_MS));
      }
    }
  }

  /** The proxy port currently carrying hub traffic, for diagnostics. */
  getHubProxyPort(): number | null {
    return this.activeProxy?.endpoint.port ?? null;
  }

  /** Restores cached control-plane credentials at startup, or the shipped seed. */
  setCachedHubShadowsocks(stored: unknown): void {
    this.hubShadowsocks = seedCachedCreds(stored);
  }

  getCachedHubShadowsocks(): HubShadowsocksCreds[] {
    return this.hubShadowsocks;
  }

  /** Called when fresh credentials arrive, so the caller can persist them. */
  onHubShadowsocksResolved(fn: (creds: HubShadowsocksCreds[]) => void): void {
    this.onHubShadowsocks = fn;
  }

  /** Restores cached REALITY control-plane credentials at startup, or the shipped seed. */
  setCachedHubReality(stored: unknown): void {
    this.hubReality = seedRealityCreds(stored);
  }

  getCachedHubReality(): HubRealityCreds[] {
    return this.hubReality;
  }

  /** Called when fresh REALITY credentials arrive, so the caller can persist them. */
  onHubRealityResolved(fn: (creds: HubRealityCreds[]) => void): void {
    this.onHubReality = fn;
  }

  /** Restores the per-network route memory at startup. */
  setCachedHubRoutes(stored: unknown): void {
    this.hubRoutes = restoreHubRoutes(stored);
  }

  /** Called when a network's remembered route changes, so the caller can persist it. */
  onHubRoutesChanged(fn: (routes: HubRoutes) => void): void {
    this.onHubRoutes = fn;
  }

  /** Restores the cached node list at startup. */
  setCachedServers(stored: unknown): void {
    this.cachedServers = restoreCachedServers(stored);
  }

  getCachedServers(): ServerInfo[] {
    return [...this.cachedServers];
  }

  /** Called when a fresh node list arrives, so the caller can persist it. */
  onServersResolved(fn: (servers: ServerInfo[]) => void): void {
    this.onServers = fn;
  }

  /** Restores cached edge relays at startup. */
  setCachedFrontedEndpoints(stored: unknown): void {
    this.frontedEndpoints = seedFrontedEndpoints(stored);
    this.resetHubResolution();
  }

  getCachedFrontedEndpoints(): string[] {
    return [...this.frontedEndpoints];
  }

  /** Called when a fresh relay list arrives, so the caller can persist it. */
  onFrontedEndpointsResolved(fn: (endpoints: string[]) => void): void {
    this.onFrontedEndpoints = fn;
  }

  /** Restore the dead-drop switch and replay guard from settings at startup. */
  setDeadDropEnabled(enabled: boolean): void {
    this.deadDropEnabled = enabled;
  }

  getDeadDropEnabled(): boolean {
    return this.deadDropEnabled;
  }

  setDeadDropState(seq: unknown, lastAttemptMs: unknown): void {
    this.deadDropSeq = typeof seq === "number" && Number.isSafeInteger(seq) && seq >= 0 ? seq : 0;
    this.deadDropLastAttemptMs =
      typeof lastAttemptMs === "number" && Number.isFinite(lastAttemptMs) && lastAttemptMs >= 0
        ? lastAttemptMs
        : 0;
  }

  onDeadDropStateChanged(fn: (state: { seq: number; lastAttemptMs: number }) => void): void {
    this.onDeadDropState = fn;
  }

  /** The relay currently carrying hub traffic, for diagnostics. */
  getFrontedHost(): string | null {
    return this.frontedHost;
  }

  /** Returns the value actually stored, which differs from the requested one when
   *  rejected — invalid input leaves the current value alone, not the default. */
  setWireguardMtu(mtu: unknown): number {
    const normalized = normalizeMtu(mtu);
    if (normalized !== null) this.wireguardMtu = normalized;
    return this.wireguardMtu;
  }

  getWireguardMtu(): number {
    return this.wireguardMtu;
  }

  /** Developer option: route hub traffic through the tunnel, not around it. */
  setHubInTunnel(enabled: unknown): void {
    this.hubInTunnel = enabled === true;
  }

  getHubInTunnel(): boolean {
    return this.hubInTunnel;
  }

  setCustomDns(value: unknown): string[] {
    const normalized = normalizeCustomDns(value);
    if (normalized === null) {
      throw new TypeError("Custom DNS must contain only IPv4 addresses reachable through the tunnel");
    }
    this.customDnsServers = normalized.length > 0 ? normalized : null;
    return this.getCustomDns();
  }

  getCustomDns(): string[] {
    return this.customDnsServers ? [...this.customDnsServers] : [];
  }

  /** Seed the last known good hub IP (from settings) at startup. */
  setCachedHubIp(ip: unknown): void {
    this.cachedHubIp = typeof ip === "string" && isIPv4Literal(ip.trim()) ? ip.trim() : null;
  }

  /** The hub's IP on the current path, or the last known good one. The daemon
   *  needs it to punch a control-plane hole in an engaged Lockdown lock. */
  getHubIp(): string | null {
    return this.dohResolvedIp ?? this.cachedHubIp;
  }

  /** Called whenever a new hub IP proves to work, so it can be persisted. */
  onHubIp(listener: (ip: string) => void): void {
    this.onHubIpResolved = listener;
  }

  private rememberHubIp(ip: string): void {
    if (this.cachedHubIp === ip) return;
    this.cachedHubIp = ip;
    this.onHubIpResolved?.(ip);
  }

  setLicenseKey(key: string): void {
    this.licenseKey = key.trim();
  }

  /** Rejects a hub response that reports success but omits a usable token,
   *  rather than silently downgrading every later call to unauthenticated. */
  private acceptLicenseKey(vpnAccessToken: unknown, context: string): string {
    if (typeof vpnAccessToken !== "string" || vpnAccessToken.trim().length === 0) {
      throw new Error(`${context} returned no usable access token`);
    }
    this.licenseKey = vpnAccessToken;
    return vpnAccessToken;
  }

  getLicenseKey(): string | null {
    return this.licenseKey;
  }

  private namesWrapKey: Buffer | null = null;

  private resetHubResolution(): void {
    this.dohResolvedIp = null;
    this.frontedHost = null;
    this.hubReady = false;
    this.setActiveHubMethod(null, null);
    // Every caller of this is a deliberate change of plan, so the cooldown from
    // the last failure must not hold the new one back.
    this.hubResolutionFailedAtMs = 0;
    // Drop the proxy too: the next ensureHub re-decides whether to use it, and
    // leaving it running would keep a listener open for a path we abandoned.
    this.stopHubProxy();
  }

  /** Best-effort: stops the proxy if one is running, ignoring failure. */
  private stopHubProxy(): void {
    const active = this.activeProxy;
    if (!active) return;
    this.activeProxy = null;
    active.stop().catch(() => {});
  }

  /** Verify the secure route is reachable and decryptable on the current transport
   *  path; uses /api/client/regions since the hub rejects unauthenticated /health with 403. */
  private async trySecureProbeCurrentPath(timeoutMs?: number): Promise<boolean> {
    return this.probeSecurePath(this.currentProbePath(), timeoutMs);
  }

  /** The path the next hub request would take, as an explicit value. */
  private currentProbePath(): HubProbePath {
    if (this.activeProxy) {
      const { method, node } = this.activeProxy;
      const { port, proxyUsername, proxyPassword } = this.activeProxy.endpoint;
      return {
        kind: "proxy",
        method,
        node,
        port,
        username: proxyUsername || undefined,
        password: proxyPassword || undefined
      };
    }
    if (this.frontedHost) return { kind: "fronted", host: this.frontedHost };
    if (this.dohResolvedIp) return { kind: "ip", ip: this.dohResolvedIp };
    return { kind: "domain", host: this.normalHost };
  }

  private async probeSecurePath(path: HubProbePath, timeoutMs?: number): Promise<boolean> {
    const sealed = await this.sealRequest("GET", "/api/client/regions", {}, undefined);
    const envelopeJson = JSON.stringify(sealed.envelope);

    try {
      let rawResponse: Response;
      if (path.kind === "proxy") {
        rawResponse = await fetchViaConnectProxy(path.port, HUB_HOSTNAME, HUB_HOSTNAME, sealed.route, {
          method: "POST",
          headers: SEALED_ENVELOPE_HEADERS,
          body: envelopeJson,
          timeoutMs: timeoutMs ?? 8000,
          proxyUsername: path.username,
          proxyPassword: path.password
        });
      } else if (path.kind === "fronted") {
        rawResponse = await fetchFronted(path.host, sealed.route, {
          method: "POST",
          headers: SEALED_ENVELOPE_HEADERS,
          body: envelopeJson,
          timeoutMs: timeoutMs ?? 8000
        });
      } else if (path.kind === "ip") {
        rawResponse = await fetchDohResolved(path.ip, sealed.route, {
          method: "POST",
          headers: SEALED_ENVELOPE_HEADERS,
          body: envelopeJson,
          timeoutMs: timeoutMs ?? 5000
        });
      } else {
        const controller = new AbortController();
        const timer = setTimeout(() => controller.abort(), timeoutMs ?? 5000);
        try {
          rawResponse = await net.fetch(`https://${path.host}${sealed.route}`, {
            method: "POST",
            headers: SEALED_ENVELOPE_HEADERS,
            body: envelopeJson,
            signal: controller.signal,
          });
        } finally {
          clearTimeout(timer);
        }
      }

      // An answer that is not the hub's (a filter's block page, say) fails as surely
      // as a timeout, so it gets a line too.
      if (!rawResponse.ok) {
        console.log(`[HubURL] Secure probe failed: HTTP ${rawResponse.status} (${describeHubProbePath(path)})`);
        return false;
      }

      const responseText = await rawResponse.text();
      if (responseText.trimStart().startsWith("<")) {
        console.log(`[HubURL] Secure probe failed: an HTML page, not the hub (${describeHubProbePath(path)})`);
        return false;
      }

      const encryptedResponse = JSON.parse(responseText) as EncryptedResponse;
      sealed.open(encryptedResponse);
      return true;
    } catch (err) {
      console.log(`[HubURL] Secure probe failed: ${sanitizeLog(err)} (${describeHubProbePath(path)})`);
      return false;
    }
  }

  /** Ensures a working connection strategy to the hub API, trying enabled methods in
   *  order: cached/DoH IP, shadowsocks, fronted relay, then cleartext domain last. */
  private async ensureHub(): Promise<void> {
    // A route found on another network says nothing about this one, but a path
    // that still answers has survived the move — cheaper than re-walking the ladder.
    const network = this.hubReady && this.hubNetwork ? networkKeyOf(networkInterfaces()) : "";
    if (network && network !== this.hubNetwork) {
      if (await this.trySecureProbeCurrentPath(HUB_NETWORK_CHANGE_PROBE_MS)) {
        console.log(`[HubURL] The hub path survived the network change`);
        this.hubNetwork = network;
      } else {
        console.log(`[HubURL] The network changed, finding the hub again`);
        this.resetHubResolution();
      }
    }
    if (this.hubReady) {
      return;
    }
    // Join the cascade already running instead of starting a second one.
    if (this.hubResolution) {
      return this.hubResolution;
    }
    const sinceFailure = Date.now() - this.hubResolutionFailedAtMs;
    if (this.hubResolutionFailedAtMs > 0 && sinceFailure < HUB_RETRY_COOLDOWN_MS) {
      throw new HubUnreachableError(HUB_RETRY_COOLDOWN_MS - sinceFailure);
    }

    // Seal once before searching: if the daemon cannot encapsulate, every probe
    // would fail and the search would fall through to DoH and the dead drop
    // for a fault that is local.
    this.hubResolution = this.sealRequest("GET", "/api/client/regions", {}, undefined)
      .then(() => this.resolveHubPath())
      .then((confirmed) => {
        // An unconfirmed path still gets this call's real request, but it opens
        // the cooldown so the next caller fails fast instead of hanging again.
        this.hubResolutionFailedAtMs = confirmed ? 0 : Date.now();
      })
      .catch((err: unknown) => {
        // Nothing could be sealed, which says nothing about the hub, so it
        // must not hold every caller off for the cooldown.
        if (!(err instanceof SecureChannelUnavailableError)) this.hubResolutionFailedAtMs = Date.now();
        throw err;
      })
      .finally(() => {
        this.hubResolution = null;
      });
    return this.hubResolution;
  }

  private async resolveHubPath(reseeded = false): Promise<boolean> {
    console.log(`[HubURL] Finding working API connection...`);

    // The route that last worked on this network goes first: the ladder's order
    // costs a blocked network a timeout per rung, every time it is walked.
    const network = networkKeyOf(networkInterfaces());
    const remembered = rememberedHubRoute(this.hubRoutes, network, Date.now());
    if (remembered) console.log(`[HubURL] ${remembered} worked on this network before, trying it first`);

    for (const method of hubMethodAttemptOrder(this.hubMethods, remembered)) {
      this.dohResolvedIp = null;
      if (!(await this.tryHubMethod(method))) continue;
      this.hubReady = true;
      this.hubNetwork = network;
      // A remembered route keeps its date, so the ladder is walked again once it lapses.
      if (method !== remembered && network) {
        this.hubRoutes = recordHubRoute(this.hubRoutes, network, method, Date.now());
        this.onHubRoutes?.(this.hubRoutes);
      }
      return true;
    }

    this.dohResolvedIp = null;

    // Every carrier is out of addresses that work. The dead drop is the only
    // remaining source of new ones, so spend it before giving up.
    if (!reseeded && (await this.reseedFromDeadDrop())) {
      return this.resolveHubPath(true);
    }

    if (!this.hubMethods.normal) {
      // Fail closed: falling back to the domain here would leak the SNI the
      // user switched that method off to avoid.
      throw new HubUnreachableError(
        HUB_RETRY_COOLDOWN_MS,
        "Hub unreachable: every enabled connection method failed, and the normal (cleartext domain) method is switched off"
      );
    }

    // The probe is stricter than a real request (shorter timeout), so give the
    // domain one genuine attempt — but do not record the path as confirmed.
    console.log(`[HubURL] All strategies failed, falling back to direct domain`);
    return false;
  }

  /** One rung of the ladder: true when the method now carries hub traffic. */
  private async tryHubMethod(method: HubMethod): Promise<boolean> {
    switch (method) {
      case "directIp":
        return this.tryDirectIpPath();
      case "reality":
        // The daemon proxies the envelope to a node user pinned to the hub.
        if (!(await this.tryRealityHubPath())) return false;
        console.log(`[HubURL] REALITY hub path works`);
        this.setActiveHubMethod("reality", this.hubReality[0]?.remoteHost ?? null);
        return true;
      case "shadowsocks":
        if (!(await this.tryShadowsocksHubPath())) return false;
        console.log(`[HubURL] Shadowsocks hub path works`);
        this.setActiveHubMethod("shadowsocks", this.hubShadowsocks[0]?.remoteHost ?? null);
        return true;
      case "fronted":
        // The CDN forwards the envelope to the hub for us.
        if (!(await this.tryFrontedPath())) return false;
        console.log(`[HubURL] Fronted relay works`);
        this.setActiveHubMethod("fronted", this.frontedHost);
        return true;
      case "normal":
        return this.tryNormalPath();
    }
  }

  private async tryDirectIpPath(): Promise<boolean> {
    // Last known good IP — no lookup, so it works under a lockdown lock.
    if (this.cachedHubIp) {
      console.log(`[HubURL] Trying cached hub IP ${this.cachedHubIp}`);
      this.dohResolvedIp = this.cachedHubIp;
      if (await this.trySecureProbeCurrentPath()) {
        console.log(`[HubURL] Cached hub IP works`);
        this.setActiveHubMethod("directIp", this.cachedHubIp);
        return true;
      }
      console.log(`[HubURL] Cached hub IP failed`);
      this.dohResolvedIp = null;
    }

    // DoH — resolve via encrypted DNS, connect to the IP with no SNI.
    const resolvedIp = this.dohEnabled ? await resolveViaDoH(HUB_HOSTNAME) : null;
    if (!resolvedIp) return false;
    console.log(`[HubURL] Trying DoH-resolved IP ${resolvedIp}`);
    this.dohResolvedIp = resolvedIp;
    if (await this.trySecureProbeCurrentPath()) {
      console.log(`[HubURL] DoH secure probe works`);
      this.rememberHubIp(resolvedIp);
      this.setActiveHubMethod("directIp", resolvedIp);
      return true;
    }
    console.log(`[HubURL] DoH secure probe failed`);
    this.dohResolvedIp = null;
    return false;
  }

  /** Plain HTTPS to the domain: the only rung whose SNI names the hub in cleartext. */
  private async tryNormalPath(): Promise<boolean> {
    for (const host of normalHubHosts()) {
      console.log(`[HubURL] Trying direct domain: https://${host}`);
      this.normalHost = host;
      if (await this.trySecureProbeCurrentPath()) {
        console.log(`[HubURL] Direct domain secure probe works`);
        this.setActiveHubMethod("normal", host);
        return true;
      }
      console.log(`[HubURL] Direct domain failed: ${host}`);
    }
    // Nothing answered; do not strand later requests on the mirror.
    this.normalHost = HUB_HOSTNAME;
    return false;
  }

  /** Pulls the signed public bootstrap file and folds it into the caches the ladder
   *  reads; returns whether anything changed. Never throws — an unreachable drop is a no-op. */
  private async reseedFromDeadDrop(): Promise<boolean> {
    if (!this.deadDropEnabled) return false;
    const now = Date.now();
    if (!deadDropDue(this.deadDropLastAttemptMs, now)) {
      console.log(`[HubURL] Dead drop rate limited, skipping`);
      return false;
    }
    this.deadDropLastAttemptMs = now;
    this.onDeadDropState?.({ seq: this.deadDropSeq, lastAttemptMs: now });

    let result: Awaited<ReturnType<typeof fetchDeadDropPayload>> = null;
    try {
      result = await fetchDeadDropPayload({
        keys: DEAD_DROP_KEYS,
        minSeq: this.deadDropSeq,
        nowMs: now
      });
    } catch (err) {
      console.warn(`[HubURL] Dead drop fetch failed:`, sanitizeLog(err));
      return false;
    }
    if (!result) {
      console.log(`[HubURL] Dead drop had nothing usable`);
      return false;
    }

    console.log(`[HubURL] Dead drop seq ${result.payload.seq} from ${result.url}`);
    this.deadDropSeq = result.payload.seq;
    this.onDeadDropState?.({ seq: this.deadDropSeq, lastAttemptMs: now });

    const before = this.frontedEndpoints;
    this.rememberFrontedEndpoints(result.payload.frontedEndpoints);
    let changed = this.frontedEndpoints !== before;

    // Only one hub IP is cached at a time, so take the first the blob names and
    // leave the rest for the next pass if this one does not work out.
    const [hubIp] = result.payload.hubIps;
    if (hubIp && hubIp !== this.cachedHubIp) {
      this.rememberHubIp(hubIp);
      changed = true;
    }
    return changed;
  }

  /** Attempt the hub through the daemon's Shadowsocks proxy. Returns false —
   *  never throws — so ensureHub can fall through to the remaining methods. */
  private async tryShadowsocksHubPath(): Promise<boolean> {
    const won = await this.tryProxyHubPath("shadowsocks", this.shadowsocksHubProxy, this.hubShadowsocks);
    if (won === null) return false;
    this.promoteHubShadowsocks(won);
    return true;
  }

  /** The same through the daemon's REALITY proxy. */
  private async tryRealityHubPath(): Promise<boolean> {
    const won = await this.tryProxyHubPath("reality", this.realityHubProxy, this.hubReality);
    if (won === null) return false;
    this.promoteHubReality(won);
    return true;
  }

  /** Tries each cached node on one daemon proxy, leaving the winner running as
   *  the active path. Resolves to the winning index, or null — never throws. */
  private async tryProxyHubPath<C extends { remoteHost: string }>(
    method: ProxyHubMethod,
    proxy: HubProxy<C> | null,
    list: readonly C[]
  ): Promise<number | null> {
    if (!proxy || list.length === 0) {
      console.log(`[HubURL] ${method} hub path unavailable (no proxy or no cached credentials)`);
      return null;
    }
    const won = await firstWorking(
      list,
      async (creds) => {
        const endpoint = await proxy.start(creds);
        if (!endpoint) return null;
        this.activeProxy = { method, node: creds.remoteHost, endpoint, stop: () => proxy.stop() };
        if (await this.trySecureProbeCurrentPath()) return endpoint.port;
        this.activeProxy = null;
        await proxy.stop();
        return null;
      },
      (err, index) => {
        console.warn(`[HubURL] ${method} hub node ${index + 1} failed:`, sanitizeLog(err));
        this.activeProxy = null;
      }
    );
    return won ? won.index : null;
  }

  /** Attempt the hub through each cached edge relay in turn. Returns false —
   *  never throws — so ensureHub can fall through to the remaining methods. */
  private async tryFrontedPath(): Promise<boolean> {
    if (this.frontedEndpoints.length === 0) {
      console.log(`[HubURL] Fronted path unavailable (no relay configured)`);
      return false;
    }
    for (const [index, host] of this.frontedEndpoints.entries()) {
      this.frontedHost = host;
      try {
        if (await this.trySecureProbeCurrentPath()) {
          this.promoteFronted(index);
          return true;
        }
      } catch (err) {
        console.warn(`[HubURL] Fronted relay ${index + 1} failed:`, sanitizeLog(err));
      }
    }
    this.frontedHost = null;
    return false;
  }

  private promoteFronted(index: number): void {
    const promoted = promoteFrontedEndpoint(this.frontedEndpoints, index);
    if (!promoted) return;
    this.frontedEndpoints = promoted;
    this.onFrontedEndpoints?.(this.frontedEndpoints);
  }

  private promoteHubShadowsocks(index: number): void {
    const promoted = promoteEntry(this.hubShadowsocks, index);
    if (!promoted) return;
    this.hubShadowsocks = promoted;
    this.onHubShadowsocks?.(this.hubShadowsocks);
  }

  private promoteHubReality(index: number): void {
    const promoted = promoteEntry(this.hubReality, index);
    if (!promoted) return;
    this.hubReality = promoted;
    this.onHubReality?.(this.hubReality);
  }

  /** Probes one method on its own, leaving the path in use untouched. Never
   *  throws — a failure is a result the settings pane renders. */
  async testHubMethod(method: HubMethod): Promise<HubMethodTestResult> {
    if (this.hubTestInFlight) {
      return { method, ok: false, unavailable: "busy", ms: 0 };
    }
    this.hubTestInFlight = true;
    const startedAt = Date.now();
    try {
      const outcome = await this.runHubMethodTest(method);
      return { ...outcome, method, ms: Date.now() - startedAt };
    } catch (err) {
      console.warn(`[HubTest] ${method} failed:`, sanitizeLog(err));
      return { method, ok: false, ms: Date.now() - startedAt };
    } finally {
      this.hubTestInFlight = false;
    }
  }

  private async runHubMethodTest(method: HubMethod): Promise<HubMethodOutcome> {
    switch (method) {
      case "directIp":
        return this.testDirectIpPath();
      case "reality":
        return this.testProxyPath("reality", this.realityHubProxy, this.hubReality);
      case "shadowsocks":
        return this.testProxyPath("shadowsocks", this.shadowsocksHubProxy, this.hubShadowsocks);
      case "fronted":
        return this.testFrontedPath();
      case "normal": {
        for (const host of normalHubHosts()) {
          if (await this.probeSecurePath({ kind: "domain", host })) {
            return { ok: true, detail: host };
          }
        }
        return { ok: false };
      }
    }
  }

  private async testDirectIpPath(): Promise<HubMethodOutcome> {
    const candidates = this.cachedHubIp ? [this.cachedHubIp] : [];
    if (this.dohEnabled) {
      const resolved = await resolveViaDoH(HUB_HOSTNAME);
      if (resolved && !candidates.includes(resolved)) candidates.push(resolved);
    }
    if (candidates.length === 0) {
      return { ok: false, unavailable: "noAddress" };
    }
    for (const ip of candidates) {
      if (await this.probeSecurePath({ kind: "ip", ip })) return { ok: true, detail: ip };
    }
    return { ok: false };
  }

  private async testFrontedPath(): Promise<HubMethodOutcome> {
    if (this.frontedEndpoints.length === 0) {
      return { ok: false, unavailable: "noRelay" };
    }
    for (const host of this.frontedEndpoints) {
      if (await this.probeSecurePath({ kind: "fronted", host })) return { ok: true, detail: host };
    }
    return { ok: false };
  }

  private async testProxyPath<C extends { remoteHost: string }>(
    method: ProxyHubMethod,
    proxy: HubProxy<C> | null,
    list: readonly C[]
  ): Promise<HubMethodOutcome> {
    if (!proxy || list.length === 0) {
      return { ok: false, unavailable: "noCredentials" };
    }
    // Borrow the running proxy rather than restarting the one carrying traffic.
    if (this.activeProxy?.method === method) {
      const ok = await this.probeSecurePath(this.currentProbePath());
      return ok ? { ok, detail: list[0]?.remoteHost } : { ok };
    }
    for (const creds of list) {
      let started: HubProxyEndpoint | null = null;
      try {
        started = await proxy.start(creds);
      } catch (err) {
        console.warn(`[HubTest] ${method} proxy start failed:`, sanitizeLog(err));
      }
      if (!started) continue;
      const ok = await this.probeSecurePath({
        kind: "proxy",
        method,
        node: creds.remoteHost,
        port: started.port,
        username: started.proxyUsername,
        password: started.proxyPassword
      });
      await proxy.stop();
      if (ok) return { ok: true, detail: creds.remoteHost };
    }
    return { ok: false };
  }

  /** Unified fetch that encrypts all requests through the secure channel: net.fetch
   *  for direct domain (trusts system cert store), fetchDohResolved for a DoH IP. */
  private async hubFetch(
    path: string,
    options: {
      method?: string;
      headers?: Record<string, string>;
      body?: string;
      /** The caller's own cancel; the deadlines are set here. */
      cancelSignal?: AbortSignal;
      /** Allowed for finding a route, and again for the request once one is found. */
      timeoutMs?: number;
    }
  ): Promise<Response> {
    // Race, don't just await: the cascade is shared, so this call abandons it on
    // its own deadline too (a dead tunnel makes the cascade last minutes).
    await raceAbort(
      this.ensureHub(),
      deadlineSignal(options.timeoutMs ?? this.timeoutMs, options.cancelSignal),
      () => new Error(options.cancelSignal?.aborted ? "Hub request aborted" : "Hub API timeout (path resolution)")
    );

    try {
      const response = await this.sendHubFetch(path, options);
      this.hubFailureStreak = 0;
      this.hubResolutionFailedAtMs = 0;
      return response;
    } catch (err) {
      // A user cancel says nothing about the path; the transports surface it
      // as a plain abort, converted to ConnectCancelledError only upstream.
      if (err instanceof ConnectCancelledError || options.cancelSignal?.aborted) throw err;
      // Never sent, so the path is not to blame.
      if (err instanceof SecureChannelUnavailableError) throw err;
      this.hubFailureStreak++;
      if (this.hubFailureStreak >= HUB_FAILURE_LIMIT) {
        console.log("[hubFetch] Path failed repeatedly, forcing hub re-resolution");
        this.hubFailureStreak = 0;
        this.hubReady = false;
        this.dohResolvedIp = null;
        this.frontedHost = null;
        this.stopHubProxy();
      }
      throw err;
    }
  }

  /** Sends the sealed envelope over whichever transport is currently resolved,
   *  falling back from a TLS cert error on the normal path to DoH + direct IP. */
  private async resolveRawResponse(
    route: string,
    body: string,
    signal?: AbortSignal,
    timeoutMs: number = this.timeoutMs
  ): Promise<Response> {
    if (this.activeProxy) {
      // CONNECT names the hub by hostname: the node resolves it (or pins it, for
      // REALITY), so a client with no cached IP still gets through.
      const { port, proxyUsername, proxyPassword } = this.activeProxy.endpoint;
      return fetchViaConnectProxy(port, HUB_HOSTNAME, HUB_HOSTNAME, route, {
        method: "POST",
        headers: SEALED_ENVELOPE_HEADERS,
        body,
        timeoutMs,
        signal,
        proxyUsername: proxyUsername || undefined,
        proxyPassword: proxyPassword || undefined
      });
    }
    if (this.frontedHost) {
      return fetchFronted(this.frontedHost, route, {
        method: "POST",
        headers: SEALED_ENVELOPE_HEADERS,
        body,
        timeoutMs,
        signal
      });
    }
    if (this.dohResolvedIp) {
      return fetchDohResolved(this.dohResolvedIp, route, {
        method: "POST",
        headers: SEALED_ENVELOPE_HEADERS,
        body,
        timeoutMs,
        signal
      });
    }
    if (!this.hubMethods.normal) {
      // Defensive: ensureHub() should already have thrown when the cleartext
      // domain method is off and nothing else resolved a path.
      throw new Error("Hub transport unavailable: the normal (cleartext domain) method is switched off");
    }

    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    const onExternalAbort = () => controller.abort();
    if (signal) {
      if (signal.aborted) controller.abort();
      else signal.addEventListener("abort", onExternalAbort, { once: true });
    }
    try {
      return await net.fetch(`https://${this.normalHost}${route}`, {
        method: "POST",
        headers: SEALED_ENVELOPE_HEADERS,
        body,
        signal: controller.signal,
      });
    } catch (err: unknown) {
      // TLS cert error (MITM proxy / corporate WiFi) — fall back to DoH + direct IP
      const msg = err instanceof Error ? err.message : "";
      if (!(msg.includes("CERT") || msg.includes("certificate") || msg.includes("SSL"))) {
        throw err;
      }
      console.log("[hubFetch] TLS cert error, falling back to DoH + direct IP");
      if (!this.hubMethods.directIp) throw err;
      const resolvedIp = await resolveViaDoH(HUB_HOSTNAME);
      if (!resolvedIp) throw err;
      this.dohResolvedIp = resolvedIp;
      this.rememberHubIp(resolvedIp);
      this.setActiveHubMethod("directIp", resolvedIp);
      return fetchDohResolved(resolvedIp, route, {
        method: "POST",
        headers: SEALED_ENVELOPE_HEADERS,
        body,
        timeoutMs,
      });
    } finally {
      clearTimeout(timer);
      signal?.removeEventListener("abort", onExternalAbort);
    }
  }

  private async sendHubFetch(
    path: string,
    options: {
      method?: string;
      headers?: Record<string, string>;
      body?: string;
      cancelSignal?: AbortSignal;
      /** Transport deadline for one request; a large body needs more than the default. */
      timeoutMs?: number;
    }
  ): Promise<Response> {
    const method = options.method ?? "GET";
    const headers = { ...options.headers, "X-Pangea-App": `desktop/${app.getVersion()}` };
    const bodyObj = options.body ? JSON.parse(options.body) : undefined;

    const sealed = await this.sealRequest(method, path, headers, bodyObj);
    const envelopeJson = JSON.stringify(sealed.envelope);

    // A deadline of its own, started here: the search for a route must not eat it.
    const timeoutMs = options.timeoutMs ?? this.timeoutMs;
    const signal = deadlineSignal(timeoutMs, options.cancelSignal);
    let rawResponse: Response;
    let responseText: string;
    try {
      rawResponse = await this.resolveRawResponse(sealed.route, envelopeJson, signal, timeoutMs);
      responseText = await rawResponse.text();
    } catch (err) {
      // The caller's own cancel is not the hub going quiet.
      if (options.cancelSignal?.aborted) throw err;
      const detail = err instanceof Error ? err.message : String(err);
      throw new HubRequestUnansweredError(signal.aborted ? `Hub API timeout (${method} ${path})` : detail);
    }

    if (!rawResponse.ok) {
      throw new Error(`Secure channel error (${rawResponse.status}): ${responseText}`);
    }

    // If response looks like HTML, the request is being intercepted (DPI / captive portal).
    // Fall back to DoH + direct IP to bypass interception.
    if (responseText.trimStart().startsWith("<")) {
      if (!this.dohResolvedIp && this.dohEnabled && this.hubMethods.directIp) {
        console.log("[hubFetch] Response intercepted (HTML), falling back to DoH");
        const resolvedIp = await resolveViaDoH(HUB_HOSTNAME);
        if (resolvedIp) {
          this.dohResolvedIp = resolvedIp;
          this.setActiveHubMethod("directIp", resolvedIp);
          // A relay or proxy answering with an error page is intercepted too; drop both
          // so the branch order in this method reaches the DoH path just resolved.
          this.frontedHost = null;
          this.stopHubProxy();
          const retryResponse = await fetchDohResolved(resolvedIp, sealed.route, {
            method: "POST",
            headers: SEALED_ENVELOPE_HEADERS,
            body: envelopeJson,
            timeoutMs: this.timeoutMs
          });
          const retryText = await retryResponse.text();
          if (!retryResponse.ok) {
            throw new Error(`Secure channel error via DoH (${retryResponse.status}): ${retryText}`);
          }
          if (retryText.trimStart().startsWith("<")) {
            throw new Error("Response intercepted even via DoH");
          }
          this.rememberHubIp(resolvedIp);
          const retryEncrypted = JSON.parse(retryText) as EncryptedResponse;
          const retryInner = sealed.open(retryEncrypted);
          return new Response(JSON.stringify(retryInner.body), {
            status: retryInner.status,
            headers: SEALED_ENVELOPE_HEADERS,
          });
        }
      }
      throw new Error("Response intercepted (HTML returned instead of JSON)");
    }

    // Decrypt the response
    const encryptedResponse = JSON.parse(responseText) as EncryptedResponse;
    const inner = sealed.open(encryptedResponse);

    return new Response(JSON.stringify(inner.body), {
      status: inner.status,
      headers: SEALED_ENVELOPE_HEADERS,
    });
  }

  async tokenLogin(vpnAccessToken: string): Promise<TokenLoginResponse> {
    const response = await this.hubFetch("/api/client/token-login", {
      method: "POST",
      headers: SEALED_ENVELOPE_HEADERS,
      body: JSON.stringify({
        vpnAccessToken: vpnAccessToken.trim(),
        ...(this.identityPubkey ? { identityPubkey: this.identityPubkey } : {})
      })
    });

    if (!response.ok) {
      const text = await response.text();
      if (text.includes("SUBSCRIPTION_EXPIRED")) {
        throw new SubscriptionExpiredError(
          "This account's subscription has expired. Top up or resubscribe, then sign in again."
        );
      }
      throw new LoginRejectedError(`Token login failed (${response.status}): ${text}`, response.status);
    }

    const data = (await response.json()) as TokenLoginResponse;
    this.acceptLicenseKey(data.vpnAccessToken, "Token login");
    this.rememberServers(data.servers);
    this.rememberHubShadowsocks(data.servers);
    this.rememberHubReality(data.servers);
    this.rememberFrontedEndpoints(data.frontedEndpoints);
    return data;
  }

  /** Trades a browser sign-in code for this app's own sign-in token, sealed
   *  to its ephemeral key, plus the browser's sealed names wrap key when it
   *  had one. Anonymous: the code is the only thing tying it to anyone, and
   *  the hub only ever relays ciphertext. */
  async redeemDesktopLink(code: string): Promise<{ sealed: string; namesWrapSealed: string | null }> {
    const response = await this.hubFetch(DESKTOP_LINK_REDEEM_ROUTE, {
      method: "POST",
      headers: SEALED_ENVELOPE_HEADERS,
      body: JSON.stringify({ code })
    });
    if (response.status === 429 || response.status >= 500) {
      throw new LoginRejectedError(`Browser sign-in redeem failed (${response.status})`, response.status);
    }
    if (!response.ok) {
      // Unknown, used and expired read the same; the body adds nothing worth logging.
      throw new DesktopLinkCodeError(`Browser sign-in code rejected (${response.status})`);
    }
    const data = (await response.json()) as { sealed?: unknown; namesWrapSealed?: unknown };
    if (typeof data.sealed !== "string") {
      throw new DesktopLinkCodeError("Browser sign-in redeem returned no sealed credential");
    }
    return { sealed: data.sealed, namesWrapSealed: typeof data.namesWrapSealed === "string" ? data.namesWrapSealed : null };
  }

  /** Signs this app's own token out on the server. Only meaningful for an
   *  app token: an account number is the account, not a revocable sign-in. */
  async revokeAppToken(): Promise<void> {
    await this.hubRequest<unknown>("POST", "/api/client/app-token/revoke", {});
  }

  /** Revokes a token this client never finished signing in with. */
  async revokeUnusedAppToken(token: string): Promise<void> {
    const response = await this.hubFetch("/api/client/app-token/revoke", {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-License-Key": token },
      body: "{}"
    });
    if (!response.ok) throw new Error(`app token revoke failed: HTTP ${response.status}`);
  }

  /** The wrap key a browser sign-in was handed for the device-names key. */
  setNamesWrapKey(key: Buffer | null): void {
    this.namesWrapKey = key?.length === 32 ? key : null;
  }

  /** The node list, falling back to the cached one when the hub is unreachable.
   *  An AuthError or expired subscription still propagates — that's the hub answering "no". */
  async getServers(): Promise<ServerInfo[]> {
    if (!this.licenseKey) throw new Error("Not authenticated");
    // Send identityPubkey so the hub returns this device's own cloakUid and re-pushes
    // it to every region. Older hubs ignore the param and fall back to LIMIT-1.
    const route = this.identityPubkey
      ? `/api/client/regions?identityPubkey=${encodeURIComponent(this.identityPubkey)}`
      : "/api/client/regions";
    try {
      const data = await this.hubRequest<ServerInfo[]>("GET", route);
      this.rememberServers(data);
      this.rememberHubShadowsocks(data);
      this.rememberHubReality(data);
      this.rememberFrontedEndpoints(data.find((s) => s.frontedEndpoints)?.frontedEndpoints);
      return data;
    } catch (err) {
      if (err instanceof AuthError || err instanceof SubscriptionExpiredError) throw err;
      if (err instanceof ConnectCancelledError) throw err;
      if (this.cachedServers.length === 0) throw err;
      console.warn(
        `[getServers] hub unreachable, using ${this.cachedServers.length} cached node(s):`,
        sanitizeLog(err)
      );
      return [...this.cachedServers];
    }
  }

  /** Sends only the generated label; a names v2 reply's label wins over the hub-opened name. */
  async registerDevice(identityPubkey: string, friendlyName?: string): Promise<DeviceRegisterResponse> {
    const data = await this.hubRequest<DeviceRegisterResponse>("POST", "/api/device/register", {
      licenseKey: this.licenseKey,
      identityPubkey,
      ...(friendlyName ? { friendlyName } : {})
    });
    return { ...data, friendlyName: data.label || data.friendlyName || null };
  }

  async deregisterDevice(identityPubkey: string): Promise<void> {
    await this.hubRequest<unknown>("POST", "/api/device/deregister", {
      licenseKey: this.licenseKey,
      identityPubkey
    });
  }

  async listDevices(): Promise<DeviceInfo[]> {
    const data = await this.hubRequest<HubDeviceList>("GET", "/api/device/list");
    return shownDevices(data, this.licenseKey, this.namesWrapKey);
  }

  async removeDevice(deviceId: string): Promise<void> {
    await this.hubRequest<unknown>("POST", "/api/device/remove", { deviceId });
  }

  async renameDevice(deviceId: string, name: string): Promise<void> {
    const call = (method: string, route: string, body?: unknown) => this.hubRequest<unknown>(method, route, body);
    await renameDeviceOnHub(call, this.licenseKey, deviceId, name, this.namesWrapKey);
  }

  /** Drops the post-failure cooldown. Pressing Connect is the user asking for
   *  the cascade to be tried again, not to be told it failed a minute ago. */
  retryHubNow(): void {
    this.hubResolutionFailedAtMs = 0;
  }

  /** Restores the cached subscription at startup. */
  setCachedSubscription(stored: unknown): void {
    this.cachedSubscription = restoreCachedSubscription(stored);
  }

  getCachedSubscription(): CachedSubscription | null {
    return this.cachedSubscription;
  }

  /** Called when a fresh answer arrives, so the caller can persist it. */
  onSubscriptionResolved(fn: (cached: CachedSubscription | null) => void): void {
    this.onSubscription = fn;
  }

  /** Falls back to the last answer the hub gave: unreachable must not read as
   *  "no subscription" to a user who is paying for one. */
  async getSubscription(): Promise<SubscriptionInfo | null> {
    try {
      const data = await this.hubRequest<{ subscription: SubscriptionInfo | null }>("GET", "/api/client/subscription");
      const subscription = data.subscription ?? null;
      this.rememberSubscription(subscription);
      return subscription;
    } catch (err) {
      // A definitive hub "no" must revoke, not fall through to the cache.
      if (err instanceof AuthError || err instanceof SubscriptionExpiredError) throw err;
      console.warn("[getSubscription]", sanitizeLog(err));
      const cached = this.cachedSubscription;
      if (!cached) return null;
      // Serve the cache with entitlement re-derived from the stored expiry, so
      // a plan that has since lapsed does not read as still valid.
      return { ...cached.subscription, entitled: cachedEntitlement(cached, Date.now()) };
    }
  }

  /** A null answer is cached too: the hub said this account has no plan. */
  private rememberSubscription(subscription: SubscriptionInfo | null): void {
    if (!subscription) {
      this.cachedSubscription = null;
      this.onSubscription?.(null);
      return;
    }
    const cached: CachedSubscription = { subscription, cachedAt: Date.now() };
    this.cachedSubscription = cached;
    this.onSubscription?.(cached);
  }

  /** Records the node list the hub just gave us. An empty list is ignored — more
   *  likely a truncated response or a mid-deploy hub than an instruction to forget servers. */
  private rememberServers(servers: ServerInfo[]): void {
    if (!Array.isArray(servers) || servers.length === 0) return;
    // Same shape check the disk cache enforces, so a malformed hub entry is
    // dropped here instead of reaching provision() as a bad profile.
    const valid = servers.filter(isCachedServer);
    if (valid.length === 0) return;
    this.cachedServers = valid;
    this.onServers?.(valid);
  }

  private rememberFrontedEndpoints(advertised: unknown): void {
    const merged = mergeFrontedEndpoints(this.frontedEndpoints, advertised);
    if (!merged) return;
    this.frontedEndpoints = merged;
    this.onFrontedEndpoints?.(this.frontedEndpoints);
  }

  private rememberHubReality(servers: ServerInfo[]): void {
    if (!Array.isArray(servers)) return;
    const merged = mergeAdvertised(REALITY_CREDS, this.hubReality, servers.map((s) => s.controlPlaneReality));
    if (!merged) return;
    this.hubReality = merged;
    this.onHubReality?.(this.hubReality);
  }

  private rememberHubShadowsocks(servers: ServerInfo[]): void {
    if (!Array.isArray(servers)) return;
    const merged = mergeAdvertisedCreds(
      this.hubShadowsocks,
      servers.map((s) => s.controlPlaneShadowsocks)
    );
    if (!merged) return;
    this.hubShadowsocks = merged;
    this.onHubShadowsocks?.(this.hubShadowsocks);
  }

  /** Asks again when no answer came back. The same keys go out each time, so a
   *  register the hub did act on is simply repeated. */
  private async register(body: unknown, signal?: AbortSignal): Promise<RegisterResponse> {
    for (let attempt = 0; ; attempt++) {
      try {
        return await this.hubRequest<RegisterResponse>("POST", "/api/register", body, signal);
      } catch (err) {
        if (!(err instanceof HubRequestUnansweredError) || attempt >= REGISTER_RETRIES) throw err;
        console.log(`[register] No answer from the hub, asking again: ${sanitizeLog(err)}`);
      }
    }
  }

  async provision(
    serverId: string,
    signal?: AbortSignal,
    entryServerId?: string
  ): Promise<Profile> {
    if (!this.licenseKey) throw new Error("Not authenticated");

    const exitServer = this.cachedServers.find((s) => s.id === serverId);
    if (!exitServer) throw new Error(`Unknown server: ${serverId}`);

    // Transports terminate on the entry node; `server` stays the entry below,
    // since every credential block describes where a transport dials.
    const isMultihop = Boolean(entryServerId && entryServerId !== serverId);
    const server = isMultihop
      ? this.cachedServers.find((s) => s.id === entryServerId)
      : exitServer;
    if (!server) throw new Error(`Unknown entry server: ${entryServerId}`);

    // Ephemeral WG keypair — generated fresh per connection, never stored
    const keyPair = generateWireGuardKeyPair();
    // The daemon keeps the secret half; only the public key travels.
    const pqOffer = await this.offerPostQuantum();

    const reg = await this.register(
      {
        licenseKey: this.licenseKey,
        identityPubkey: this.identityPubkey,
        wgPubkey: keyPair.publicKey,
        region: serverId,
        ...(isMultihop ? { entryRegion: entryServerId } : {}),
        ...(pqOffer ? { pq: { algorithm: pqOffer.algorithm, kemPublicKey: pqOffer.kemPublicKey } } : {})
      },
      signal
    );

    if (!reg.serverPubkey || !reg.assignedIP || !reg.dns) {
      throw new AuthError(
        "Server returned an incomplete response. Your device may have been removed.",
        403
      );
    }

    const { servers: dnsServers, configValue: dnsText } = resolveWireGuardDns(
      reg.dns,
      this.customDnsServers
    );

    // Transport endpoints must be excluded from AllowedIPs and permitted through the kill
    // switch — all from the hub (IPv4 literals only; the split does integer arithmetic).
    const nodeIp = server.cloak.remoteHost;
    // Under a hop this is the ENTRY's public relay port (nodeIp is the entry);
    // the exit is never dialed directly, keeping it out of the permits.
    const wireguardEndpoint = directWireGuardEndpoint(reg.serverEndpoint, reg.hop, nodeIp);
    const anytls = server.anytls ? buildAnyTLSProfile(server.anytls, nodeIp) : undefined;
    const tuic = server.tuic ? buildTUICProfile(server.tuic, nodeIp) : undefined;
    const cdn = server.cdn ? buildCDNProfile(server.cdn) : undefined;
    const cdnws = server.cdn ? buildCDNWSProfile(server.cdn) : undefined;
    const wss = buildWSSProfile(server.wss);
    // Never under a hop: the node relays only to its own WireGuard, so it would egress at the entry.
    const tectonic = reg.tectonic && !isMultihop ? buildTectonicProfile(reg.tectonic, nodeIp) : undefined;
    // The reply's copy is current; the cached list may be one this client cannot refresh.
    const shadowsocks = isShadowsocksServerInfo(reg.shadowsocks) ? reg.shadowsocks : server.shadowsocks;
    const excludeIPs = uniqueNonEmpty([
      nodeIp,
      wireguardEndpoint?.host,
      // resolveNaiveEndpoint dials remoteHost when remoteIp is absent, so
      // that address needs excluding too whenever it happens to be a literal.
      server.naive?.remoteIp ?? server.naive?.remoteHost,
      server.reality?.remoteIp,
      server.hysteria2?.remoteIp,
      shadowsocks?.remoteIp,
      anytls?.remoteHost,
      tuic?.remoteHost,
      // Unlike the CDN pair, wss dials the node itself.
      wss?.remoteHost,
      // Every address its lanes may use, or the lanes taking the ones left
      // out would be blocked by the killswitch.
      ...tectonicNodeHosts(tectonic)
    ]).filter(isIPv4Literal);
    // CDN edges (and Snowflake) stay in the tunnel: an edge serves other sites too, so the
    // daemon pins its own sockets to the NIC instead of carving the address out for every app.

    const presharedKey = await this.finishPostQuantum(pqOffer, reg.pq);

    const cloakLocalPort = 51820;
    const configText = buildWireGuardConfig(
      keyPair.privateKey,
      reg.assignedIP,
      dnsText,
      reg.serverPubkey,
      cloakLocalPort,
      excludeIPs,
      this.wireguardMtu,
      presharedKey
    );

    return {
      // The entry is part of the id so a cached single-hop peer is never reused for a hop.
      id: isMultihop ? `auto-${serverId}-via-${entryServerId}` : `auto-${serverId}`,
      name: isMultihop ? `${exitServer.name} via ${server.name} (auto)` : `${exitServer.name} (auto)`,
      ...(reg.hop ? { hop: reg.hop } : {}),
      cloak: {
        localPort: 51820,
        remoteHost: server.cloak.remoteHost,
        remotePort: server.cloak.remotePort ?? 443,
        uid: server.cloak.uid,
        publicKey: server.cloak.publicKey,
        encryptionMethod: "plain",
        password: "",
        ...(server.cloak.serverName ? { serverName: server.cloak.serverName } : {})
      },
      // Naive dials the node, not its domain — the engine validates against
      // serverName and maps it onto remoteHost. See resolveNaiveEndpoint.
      ...(server.naive ? {
        naive: {
          localPort: 0,
          ...resolveNaiveEndpoint(server.naive, nodeIp),
          remotePort: server.naive.remotePort,
          username: server.naive.username,
          password: server.naive.password
        }
      } : {}),
      // Reality and Hysteria2 dial the node's IP rather than its domain, so no lookup
      // stands between them and the node — the difference behind a Lockdown lock.
      ...(server.reality ? {
        reality: {
          localPort: 0,
          remoteHost: server.reality.remoteIp ?? nodeIp,
          remotePort: server.reality.remotePort,
          uuid: server.reality.uuid,
          publicKey: server.reality.publicKey,
          shortId: server.reality.shortId,
          ...(server.reality.flow ? { flow: server.reality.flow } : {}),
          // Reality falls back to its own cover SNI when this is absent, so the
          // domain is only passed through when the hub named one.
          ...(server.reality.serverName ? { serverName: server.reality.serverName } : {})
        }
      } : {}),
      ...(server.hysteria2 ? {
        hysteria2: {
          localPort: 0,
          remoteHost: server.hysteria2.remoteIp ?? nodeIp,
          remotePort: server.hysteria2.remotePort,
          password: server.hysteria2.password,
          obfsPassword: server.hysteria2.obfsPassword,
          serverName: server.hysteria2.serverName ?? server.hysteria2.remoteHost,
          ...(server.hysteria2.pinSha256 ? { pinSha256: server.hysteria2.pinSha256 } : {}),
          ...(server.hysteria2.remotePorts?.length ? { remotePorts: server.hysteria2.remotePorts } : {})
        }
      } : {}),
      ...(shadowsocks ? { shadowsocks: buildShadowsocksProfile(shadowsocks, nodeIp) } : {}),
      ...(anytls ? { anytls } : {}),
      ...(tuic ? { tuic } : {}),
      ...(tectonic ? { tectonic } : {}),
      ...(wss ? { wss } : {}),
      ...(cdn ? { cdn } : {}),
      ...(cdnws ? { cdnws } : {}),
      ...(server.snowflake ? {
        snowflake: {
          localPort: 0,
          brokerURL: server.snowflake.brokerURL,
          bridgeFingerprint: server.snowflake.bridgeFingerprint,
          ...(server.snowflake.frontDomains ? { fronts: server.snowflake.frontDomains } : {}),
          ...(server.snowflake.ampCacheURL ? { ampCacheUrl: server.snowflake.ampCacheURL } : {}),
          ...(server.snowflake.iceServers ? { iceServers: server.snowflake.iceServers } : {})
        }
      } : {}),
      // What the daemon permits through the kill switch without a lookup.
      transportEndpointIPs: excludeIPs,
      // Every node a hub proxy may dial, or the kill switch refuses a hub route
      // through any node but this session's own.
      controlPlaneHosts: uniqueNonEmpty(
        [...this.hubShadowsocks, ...this.hubReality].map((creds) => creds.remoteHost)
      ).filter(isIPv4Literal),
      wireguard: {
        configText,
        tunnelName: "pangeavpn",
        dns: dnsServers,
        // Where the tunnel goes when the user picks plain WireGuard; configText
        // itself always points at the loopback transport bridge.
        ...(wireguardEndpoint ? { directEndpoint: wireguardEndpoint.endpoint } : {}),
        // The hub's IP, so the daemon keeps it reachable outside the tunnel and through
        // the kill switch; falls back to the last known good IP if reached by domain.
        bypassHosts: (() => {
          const hubIp = this.getHubIp();
          return hubIp ? [hubIp] : [];
        })(),
        // The daemon keeps the kill-switch permit either way; this only drops
        // the hub's bypass route, so its traffic rides the tunnel.
        ...(this.hubInTunnel ? { hubInTunnel: true } : {})
      }
    };
  }

  clearCache(): void {
    this.licenseKey = null;
    this.namesWrapKey = null;
    this.cachedServers = [];
    // The node list is account-scoped, so it goes when the account does. The hub IP,
    // relays and control-plane credentials survive: they let a signed-out client sign in again.
    this.onServers?.([]);
    // Account-scoped like the node list: the next user of this machine must not
    // inherit the last one's renewal date.
    this.cachedSubscription = null;
    this.onSubscription?.(null);
    this.resetHubResolution();
    this.identityPubkey = null;
  }

  /** Whether a hub path has already been found by ordinary app traffic, so a
   *  background caller can wait for one rather than start the cascade itself. */
  hubPathReady(): boolean {
    return this.hubReady;
  }

  /** A sealed request with no license key on it: same channel and path as
   *  everything else, but the hub cannot tie it to an account. */
  async anonymousRequest<T>(
    method: string,
    route: string,
    body?: unknown,
    options: { timeoutMs?: number; signal?: AbortSignal } = {}
  ): Promise<{ status: number; body: T | undefined }> {
    const response = await this.hubFetch(route, {
      method,
      headers: { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
      cancelSignal: options.signal,
      timeoutMs: options.timeoutMs
    });
    const text = await response.text();
    return { status: response.status, body: (text ? JSON.parse(text) : undefined) as T | undefined };
  }

  /** @param externalSignal Aborts this request when the caller's work is cancelled
   *   (e.g. Stop mid-connect). */
  private async hubRequest<T>(
    method: string,
    route: string,
    body?: unknown,
    externalSignal?: AbortSignal
  ): Promise<T> {
    try {
      const headers: Record<string, string> = {
        "Content-Type": "application/json"
      };
      if (this.licenseKey) {
        headers["X-License-Key"] = this.licenseKey;
      }

      const response = await this.hubFetch(route, {
        method,
        headers,
        body: body ? JSON.stringify(body) : undefined,
        cancelSignal: externalSignal
      });

      if (!response.ok) {
        const text = await response.text();
        // Check this before the auth branch: an expired subscription is a 403,
        // but it must not log the user out (see SubscriptionExpiredError).
        if (text.includes("SUBSCRIPTION_EXPIRED")) {
          throw new SubscriptionExpiredError(
            "Your subscription has expired. Top up or resubscribe to reconnect."
          );
        }
        if (response.status === 401 || response.status === 403 || text.includes("DEVICE_NOT_REGISTERED")) {
          throw new AuthError(`Hub API auth error (${response.status}): ${text}`, response.status);
        }
        throw new Error(`Hub API error (${response.status}): ${text}`);
      }

      const text = await response.text();
      return (text ? JSON.parse(text) : undefined) as T;
    } catch (error) {
      // "The user stopped this", not "the hub is slow": the caller turns a
      // cancellation into an idle UI, not an error toast.
      if (externalSignal?.aborted) throw new ConnectCancelledError();
      throw error;
    }
  }
}
