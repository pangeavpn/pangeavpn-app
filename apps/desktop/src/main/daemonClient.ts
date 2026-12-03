import { createHash, createHmac, randomBytes } from "node:crypto";
import http from "node:http";
import type { SurveyTarget } from "../shared/surveyTargets.ts";

import type {
  ConfigResponse,
  LogEntry,
  OkResponse,
  Profile,
  StatusResponse
} from "@pangeavpn/shared-types";

import type {
  Encapsulation,
  PostQuantumAnswer,
  PostQuantumOffer,
  PostQuantumProvider
} from "../shared/postQuantum.ts";
import {
  normalizeSplitTunnelConfig,
  parseSplitTunnelInvalid,
  type SplitTunnelConfig,
  type SplitTunnelResult,
  type SplitTunnelWriteBody
} from "../shared/splitTunnel.ts";
import { userTrustedRootsPem } from "./userTrustedRoots.ts";

export class TransportExhaustedError extends Error {
  constructor() {
    super("All configured transports failed");
    this.name = "TransportExhaustedError";
  }
}

/** The daemon found no route out and is holding the session until one returns. */
export class HostOfflineError extends Error {
  constructor() {
    super("No internet connection");
    this.name = "HostOfflineError";
  }
}

// A hub-proxy start dials a node before it can answer: on a filtered network
// that outlasts the 5 s default, which aborted starts that were still working.
const HUB_PROXY_START_TIMEOUT_MS = 15_000;

/** Any non-2xx daemon reply; the status tells an old daemon from a broken one. */
export class DaemonHttpError extends Error {
  readonly status: number;
  readonly body: string;

  constructor(status: number, text: string) {
    super(`daemon request failed (${status}): ${text}`);
    this.name = "DaemonHttpError";
    this.status = status;
    this.body = text;
  }
}

export class DaemonClient implements PostQuantumProvider {
  private readonly baseUrl: string;
  private readonly tokenProvider: () => Promise<string | string[]>;
  private readonly defaultRequestTimeoutMs: number;
  private readonly connectTimeoutMs: number;
  private readonly disconnectTimeoutMs: number;
  private readonly signRequests: boolean;
  private readonly userRoots: () => string;

  constructor(
    baseUrl: string,
    tokenProvider: () => Promise<string | string[]>,
    options?: { defaultRequestTimeoutMs?: number; signRequests?: boolean; userRoots?: () => string }
  ) {
    this.baseUrl = baseUrl;
    this.tokenProvider = tokenProvider;
    this.userRoots = options?.userRoots ?? userTrustedRootsPem;
    this.defaultRequestTimeoutMs = options?.defaultRequestTimeoutMs ?? 5000;
    // Any interactive Windows user can already read the token, so a bearer
    // header leaks nothing there and keeps working against an older daemon.
    this.signRequests = options?.signRequests ?? process.platform !== "win32";
    // Auto mode can spend 10s proving each configured transport end-to-end.
    this.connectTimeoutMs = 120000;
    this.disconnectTimeoutMs = 45000;
  }

  async getStatus(): Promise<StatusResponse> {
    return this.request<StatusResponse>("GET", "/status");
  }

  async connect(
    profileId: string,
    opts?: {
      allowLAN?: boolean;
      lockdown?: boolean;
      preferredTransport?: "tectonic" | "cloak" | "naive" | "reality" | "hysteria2" | "shadowsocks" | "anytls" | "tuic" | "wss" | "cdn" | "cdnws" | "snowflake" | "wireguard";
      disableTransportRace?: boolean;
      gamingMode?: boolean;
    },
    signal?: AbortSignal
  ): Promise<OkResponse> {
    const body: Record<string, unknown> = { profileId };
    if (opts?.allowLAN) {
      body.allowLAN = true;
    }
    if (opts?.lockdown) {
      body.lockdown = true;
    }
    if (opts?.preferredTransport) {
      body.preferredTransport = opts.preferredTransport;
    }
    if (opts?.disableTransportRace) {
      body.disableTransportRace = true;
    }
    if (opts?.gamingMode) {
      body.gamingMode = true;
    }
    await this.shareUserRoots(signal);
    return this.request<OkResponse>("POST", "/connect", body, this.connectTimeoutMs, signal);
  }

  // Best effort: an older daemon answers 404, and its CDN dial keeps the system store alone.
  private async shareUserRoots(signal?: AbortSignal): Promise<void> {
    try {
      await this.request<OkResponse>("POST", "/user-roots", { pem: this.userRoots() }, undefined, signal);
    } catch (error) {
      if (!(error instanceof DaemonHttpError && error.status === 404)) {
        console.warn("could not share the user's trusted roots with the daemon:", (error as Error).message);
      }
    }
  }

  async pqOffer(): Promise<PostQuantumOffer | null> {
    return this.orNullOnMissingRoute(this.request<PostQuantumOffer>("POST", "/pq/offer"));
  }

  async pqFinish(id: string, answer: PostQuantumAnswer): Promise<string> {
    const reply = await this.request<{ presharedKey: string }>("POST", "/pq/finish", { id, ...answer });
    if (typeof reply.presharedKey !== "string" || reply.presharedKey === "") {
      throw new Error("daemon returned no pre-shared key");
    }
    return reply.presharedKey;
  }

  async pqEncapsulate(algorithm: string, kemPublicKey: string): Promise<Encapsulation | null> {
    return this.orNullOnMissingRoute(
      this.request<Encapsulation>("POST", "/pq/encapsulate", { algorithm, kemPublicKey })
    );
  }

  /** Null on a daemon from before split tunnelling. */
  async getSplitTunnel(): Promise<SplitTunnelConfig | null> {
    const raw = await this.orNullOnMissingRoute(this.request<unknown>("GET", "/split-tunnel"));
    return raw === null ? null : normalizeSplitTunnelConfig(raw);
  }

  /** Rejected entries come back as `ok:false`; any other failure throws. */
  async setSplitTunnel(
    body: SplitTunnelWriteBody,
    current?: SplitTunnelConfig
  ): Promise<SplitTunnelResult | null> {
    try {
      const raw = await this.orNullOnMissingRoute(this.request<unknown>("POST", "/split-tunnel", body));
      return raw === null ? null : { ok: true, config: normalizeSplitTunnelConfig(raw, current) };
    } catch (error) {
      const invalid = error instanceof DaemonHttpError && error.status === 400 ? parseSplitTunnelInvalid(error.body) : null;
      if (invalid) return { ok: false, invalid };
      throw error;
    }
  }

  /** A daemon from before a route answers 404; callers treat that as "not offered". */
  private async orNullOnMissingRoute<T>(pending: Promise<T>): Promise<T | null> {
    try {
      return await pending;
    } catch (error) {
      if (error instanceof DaemonHttpError && error.status === 404) return null;
      throw error;
    }
  }

  /** Starts the hub Shadowsocks proxy; resolves to its loopback port and CONNECT auth. */
  async startSsProxy(profile: {
    remoteHost: string;
    remotePort: number;
    method: string;
    password: string;
  }): Promise<{ port: number; proxyUsername: string; proxyPassword: string }> {
    const res = await this.request<{
      ok: boolean;
      port?: number;
      proxyUsername?: string;
      proxyPassword?: string;
      error?: string;
    }>("POST", "/ssproxy/start", profile, HUB_PROXY_START_TIMEOUT_MS);
    if (!res.ok || !res.port) {
      throw new Error(res.error || "shadowsocks proxy failed to start");
    }
    // A daemon older than the proxy credentials answers with the port alone,
    // and its inbound wants no Proxy-Authorization.
    return {
      port: res.port,
      proxyUsername: res.proxyUsername ?? "",
      proxyPassword: res.proxyPassword ?? ""
    };
  }

  async stopSsProxy(): Promise<OkResponse> {
    return this.request<OkResponse>("POST", "/ssproxy/stop");
  }

  /** Starts the hub REALITY proxy; resolves to its loopback port and CONNECT auth. */
  async startRealityProxy(profile: {
    remoteHost: string;
    remotePort: number;
    uuid: string;
    publicKey: string;
    shortId: string;
    serverName: string;
  }): Promise<{ port: number; proxyUsername: string; proxyPassword: string }> {
    const res = await this.request<{
      ok: boolean;
      port?: number;
      proxyUsername?: string;
      proxyPassword?: string;
      error?: string;
    }>("POST", "/realityproxy/start", profile, HUB_PROXY_START_TIMEOUT_MS);
    if (!res.ok || !res.port || !res.proxyUsername || !res.proxyPassword) {
      throw new Error(res.error || "reality proxy failed to start");
    }
    return { port: res.port, proxyUsername: res.proxyUsername, proxyPassword: res.proxyPassword };
  }

  async stopRealityProxy(): Promise<OkResponse> {
    return this.request<OkResponse>("POST", "/realityproxy/stop");
  }

  async disconnect(
    opts?: { keepKillSwitch?: boolean; reason?: string },
    signal?: AbortSignal
  ): Promise<OkResponse> {
    // reason names the teardown path for the daemon log, so a diagnostics
    // report can attribute a disconnect even after the app log has rolled.
    const body =
      opts?.keepKillSwitch || opts?.reason
        ? {
            ...(opts?.keepKillSwitch ? { keepKillSwitch: true } : {}),
            ...(opts?.reason ? { reason: opts.reason } : {})
          }
        : undefined;
    return this.request<OkResponse>("POST", "/disconnect", body, this.disconnectTimeoutMs, signal);
  }

  // Forgets the daemon's per-network last-good-transport cache. Called at
  // startup so a new app session never inherits the last one's cascade order.
  async clearTransportMemory(): Promise<OkResponse> {
    return this.request<OkResponse>("POST", "/transport-memory/clear");
  }

  async clearKillSwitch(): Promise<OkResponse> {
    // Kill-switch ops hold opMu and touch WFP; allow more than the 5s default
    // so a busy daemon isn't falsely reported unreachable.
    return this.request<OkResponse>("POST", "/killswitch/clear", undefined, 15000);
  }

  // Privileged self-removal: the daemon tears down tunnel/lock, then spawns the
  // detached uninstall under its own token (no OS elevation prompt).
  async selfUninstall(appPid: number): Promise<OkResponse> {
    return this.request<OkResponse>("POST", "/uninstall", { appPid }, 30000);
  }

  /** macOS: the root daemon verifies a downloaded release pkg and installs it.
   *  A refusal throws with the daemon's reason. */
  async installUpdate(pkgPath: string, sha256: string): Promise<void> {
    try {
      await this.request<OkResponse>("POST", "/update/install", { path: pkgPath, sha256 }, 120000);
    } catch (error) {
      if (!(error instanceof DaemonHttpError)) throw error;
      let detail = "";
      try {
        const payload = JSON.parse(error.body) as { detail?: unknown };
        if (typeof payload.detail === "string") detail = payload.detail;
      } catch {
        // not a JSON refusal; the status line says enough
      }
      throw new Error(detail ? `the daemon refused the update: ${detail}` : error.message);
    }
  }

  /** IP literals only: a Lockdown kill switch blocks DNS too, so a hostname
   *  could never resolve. Empty list falls back to the last profile's hub IP. */
  async permitHosts(hosts: string[]): Promise<OkResponse> {
    return this.request<OkResponse>("POST", "/killswitch/permit", { hosts }, 15000);
  }

  async engageKillSwitch(opts?: { profileId?: string; allowLAN?: boolean }): Promise<OkResponse> {
    const body: Record<string, unknown> = {};
    if (opts?.profileId) body.profileId = opts.profileId;
    if (opts?.allowLAN) body.allowLAN = true;
    return this.request<OkResponse>(
      "POST",
      "/killswitch/engage",
      Object.keys(body).length > 0 ? body : undefined,
      15000
    );
  }

  async switch(
    profileId: string,
    opts?: {
      allowLAN?: boolean;
      lockdown?: boolean;
      preferredTransport?: "tectonic" | "cloak" | "naive" | "reality" | "hysteria2" | "shadowsocks" | "anytls" | "tuic" | "wss" | "cdn" | "cdnws" | "snowflake" | "wireguard";
      disableTransportRace?: boolean;
      gamingMode?: boolean;
    },
    signal?: AbortSignal
  ): Promise<OkResponse> {
    const body: Record<string, unknown> = { profileId };
    if (opts?.allowLAN) {
      body.allowLAN = true;
    }
    if (opts?.lockdown) {
      body.lockdown = true;
    }
    if (opts?.preferredTransport) {
      body.preferredTransport = opts.preferredTransport;
    }
    if (opts?.disableTransportRace) {
      body.disableTransportRace = true;
    }
    if (opts?.gamingMode) {
      body.gamingMode = true;
    }
    await this.shareUserRoots(signal);
    return this.request<OkResponse>("POST", "/switch", body, this.connectTimeoutMs, signal);
  }

  async getLogs(since?: number): Promise<LogEntry[]> {
    const query = typeof since === "number" ? `?since=${since}` : "";
    return this.request<LogEntry[]>("GET", `/logs${query}`);
  }

  // The daemon reads its own file log: the service's copy is admin-only here,
  // and only the file remembers the sessions before this boot.
  async getFileLogs(maxBytes?: number): Promise<LogEntry[]> {
    const query = typeof maxBytes === "number" ? `?max=${maxBytes}` : "";
    return this.request<LogEntry[]>("GET", `/logs/file${query}`);
  }

  async getCrashLog(maxBytes?: number): Promise<string> {
    const query = typeof maxBytes === "number" ? `?max=${maxBytes}` : "";
    const reply = await this.request<{ text: string }>("GET", `/logs/crash${query}`);
    return reply.text;
  }

  /** Asks, from outside any tunnel, how the network treats each name (POST /diagnostics/survey).
   *  The daemon bounds a survey at 40s; up to three handshakes a name, four names at a time. */
  async survey(targets: SurveyTarget[]): Promise<string[]> {
    // Without the user's roots the daemon can't tell a filter's trusted root from no trust at all.
    await this.shareUserRoots();
    const reply = await this.request<{ lines?: unknown }>("POST", "/diagnostics/survey", { targets }, 50000);
    return Array.isArray(reply.lines) ? reply.lines.map(String) : [];
  }

  async getConfig(): Promise<ConfigResponse> {
    return this.request<ConfigResponse>("GET", "/config");
  }

  async setConfig(profiles: Profile[]): Promise<OkResponse> {
    return this.request<OkResponse>("POST", "/config", { profiles });
  }

  async ping(): Promise<boolean> {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 1000);
    try {
      const reply = await this.httpRequest("GET", "/ping", {}, undefined, controller.signal);
      return reply.status === 200;
    } catch {
      return false;
    } finally {
      clearTimeout(timer);
    }
  }

  // One fresh socket per request (agent: false): a pooled keep-alive socket
  // that dies quietly turns every later poll into a timeout on a live daemon.
  private httpRequest(
    method: string,
    route: string,
    headers: Record<string, string>,
    body: string | undefined,
    signal: AbortSignal
  ): Promise<{ status: number; text: string }> {
    return new Promise((resolve, reject) => {
      const req = http.request(
        `${this.baseUrl}${route}`,
        { method, headers, agent: false, signal },
        (res) => {
          const chunks: Buffer[] = [];
          res.on("data", (chunk: Buffer) => chunks.push(chunk));
          res.on("error", reject);
          res.on("end", () =>
            resolve({ status: res.statusCode ?? 0, text: Buffer.concat(chunks).toString("utf8") })
          );
        }
      );
      req.on("error", reject);
      req.end(body);
    });
  }

  private async request<T>(
    method: string,
    route: string,
    body?: unknown,
    timeoutMs?: number,
    signal?: AbortSignal
  ): Promise<T> {
    const rawTokens = await this.tokenProvider();
    const tokens = (Array.isArray(rawTokens) ? rawTokens : [rawTokens])
      .map((token) => token.trim())
      .filter((token, index, values) => token.length > 0 && values.indexOf(token) === index);

    if (tokens.length === 0) {
      throw new Error("daemon token not found");
    }

    const payload = body === undefined ? undefined : JSON.stringify(body);
    for (const token of tokens) {
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), timeoutMs ?? this.defaultRequestTimeoutMs);
      const forwardAbort = () => controller.abort();
      signal?.addEventListener("abort", forwardAbort);

      // Timer stays armed through the whole response read, not just the
      // request itself — a daemon that stalls mid-body must be interruptible.
      try {
        const reply = await this.httpRequest(
          method,
          route,
          {
            "Content-Type": "application/json",
            Authorization: this.signRequests
              ? signedAuthorization(token, method, route, payload ?? "")
              : `Bearer ${token}`
          },
          payload,
          controller.signal
        );

        if (reply.status === 401) {
          continue;
        }

        if (reply.status < 200 || reply.status >= 300) {
          try {
            const payload = JSON.parse(reply.text) as { error?: unknown };
            if (payload.error === "transport_exhausted") {
              throw new TransportExhaustedError();
            }
            if (payload.error === "host_offline") {
              throw new HostOfflineError();
            }
          } catch (error) {
            if (error instanceof TransportExhaustedError || error instanceof HostOfflineError) throw error;
          }
          throw new DaemonHttpError(reply.status, reply.text);
        }

        return JSON.parse(reply.text) as T;
      } catch (error) {
        if (error instanceof Error && error.name === "AbortError") {
          if (signal?.aborted) {
            throw new Error(`daemon request cancelled (${method} ${route})`);
          }
          throw new Error(`daemon request timeout (${method} ${route})`);
        }
        throw error;
      } finally {
        clearTimeout(timer);
        signal?.removeEventListener("abort", forwardAbort);
      }
    }

    throw new Error("daemon unauthorized (token mismatch)");
  }
}

// Must match requestSignature in daemon/internal/auth/middleware.go.
export function signedAuthorization(token: string, method: string, route: string, body: string): string {
  const ts = String(Date.now());
  const nonce = randomBytes(16).toString("hex");
  const bodyHash = createHash("sha256").update(body).digest("hex");
  const sig = createHmac("sha256", token).update(`${method}\n${route}\n${ts}\n${nonce}\n${bodyHash}`).digest("hex");
  return `Pangea-HMAC ts=${ts},nonce=${nonce},sig=${sig}`;
}
