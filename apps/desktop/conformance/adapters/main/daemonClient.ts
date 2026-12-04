// Go-backed stand-in for src/main/daemonClient.ts
// (daemon/desktopcore/daemonclient/client.go). Every method goes to Go. Errors come
// back as the original module's classes, so the old test's instanceof
// checks see the real thing.
//
// Seams the TS constructor takes stay JavaScript: the token provider is
// called here once per method and its tokens handed over, and a userRoots
// callback is called before each connect and switch (the only calls that
// share roots) with its result forwarded. Without one, Go reads this user's
// OS trust stores itself, as the TS default does.
import type { ConfigResponse, LogEntry, OkResponse, Profile, StatusResponse } from "@pangeavpn/shared-types";

import {
  DaemonHttpError,
  HostOfflineError,
  TransportExhaustedError
} from "../../../src/main/daemonClient.ts";
import type { DaemonClient as TypeScriptDaemonClient } from "../../../src/main/daemonClient.ts";
import type {
  Encapsulation,
  PostQuantumAnswer,
  PostQuantumOffer,
  PostQuantumProvider
} from "../../../src/shared/postQuantum.ts";
import type {
  SplitTunnelConfig,
  SplitTunnelResult,
  SplitTunnelWriteBody
} from "../../../src/shared/splitTunnel.ts";
import { GoCallError, goCall, goPure, toWire } from "../../goBridge.ts";

export { DaemonHttpError, HostOfflineError, TransportExhaustedError };

type Options = ConstructorParameters<typeof TypeScriptDaemonClient>[2];
type ConnectOpts = Parameters<TypeScriptDaemonClient["connect"]>[1];
type DisconnectOpts = Parameters<TypeScriptDaemonClient["disconnect"]>[0];
type SsProfile = Parameters<TypeScriptDaemonClient["startSsProxy"]>[0];
type RealityProfile = Parameters<TypeScriptDaemonClient["startRealityProxy"]>[0];
type HubProxy = { port: number; proxyUsername: string; proxyPassword: string };

let nextClientId = 1;

export class DaemonClient implements PostQuantumProvider {
  readonly #clientId = nextClientId++;
  readonly #baseUrl: string;
  readonly #tokens: () => Promise<string | string[]>;
  readonly #options: Options;

  constructor(baseUrl: string, tokenProvider: () => Promise<string | string[]>, options?: Options) {
    this.#baseUrl = baseUrl;
    this.#tokens = tokenProvider;
    this.#options = options;
  }

  async getStatus(): Promise<StatusResponse> {
    return this.#go("getStatus", {});
  }

  async connect(profileId: string, opts?: ConnectOpts, signal?: AbortSignal): Promise<OkResponse> {
    return this.#go("connect", { profileId, ...(opts ?? {}) }, signal, true);
  }

  async pqOffer(): Promise<PostQuantumOffer | null> {
    return this.#go("pqOffer", {});
  }

  async pqFinish(id: string, answer: PostQuantumAnswer): Promise<string> {
    return this.#go("pqFinish", { id, answer });
  }

  async pqEncapsulate(algorithm: string, kemPublicKey: string): Promise<Encapsulation | null> {
    return this.#go("pqEncapsulate", { algorithm, kemPublicKey });
  }

  async getSplitTunnel(): Promise<SplitTunnelConfig | null> {
    return this.#go("getSplitTunnel", {});
  }

  async setSplitTunnel(body: SplitTunnelWriteBody, current?: SplitTunnelConfig): Promise<SplitTunnelResult | null> {
    return this.#go("setSplitTunnel", { body, current });
  }

  async startSsProxy(profile: SsProfile): Promise<HubProxy> {
    return this.#go("startSsProxy", { ssProfile: profile });
  }

  async stopSsProxy(): Promise<OkResponse> {
    return this.#go("stopSsProxy", {});
  }

  async startRealityProxy(profile: RealityProfile): Promise<HubProxy> {
    return this.#go("startRealityProxy", { realityProfile: profile });
  }

  async stopRealityProxy(): Promise<OkResponse> {
    return this.#go("stopRealityProxy", {});
  }

  async disconnect(opts?: DisconnectOpts, signal?: AbortSignal): Promise<OkResponse> {
    return this.#go("disconnect", { ...(opts ?? {}) }, signal);
  }

  async clearTransportMemory(): Promise<OkResponse> {
    return this.#go("clearTransportMemory", {});
  }

  async clearKillSwitch(): Promise<OkResponse> {
    return this.#go("clearKillSwitch", {});
  }

  async selfUninstall(appPid: number): Promise<OkResponse> {
    return this.#go("selfUninstall", { appPid: toWire(appPid) });
  }

  async installUpdate(pkgPath: string, sha256: string): Promise<void> {
    await this.#go("installUpdate", { pkgPath, sha256 });
  }

  async permitHosts(hosts: string[]): Promise<OkResponse> {
    return this.#go("permitHosts", { hosts });
  }

  async engageKillSwitch(opts?: { profileId?: string; allowLAN?: boolean }): Promise<OkResponse> {
    return this.#go("engageKillSwitch", { killSwitch: opts ?? {} });
  }

  async switch(profileId: string, opts?: ConnectOpts, signal?: AbortSignal): Promise<OkResponse> {
    return this.#go("switch", { profileId, ...(opts ?? {}) }, signal, true);
  }

  async getLogs(since?: number): Promise<LogEntry[]> {
    return this.#go("getLogs", { since: toWire(since) });
  }

  async getFileLogs(maxBytes?: number): Promise<LogEntry[]> {
    return this.#go("getFileLogs", { maxBytes: toWire(maxBytes) });
  }

  async getCrashLog(maxBytes?: number): Promise<string> {
    return this.#go("getCrashLog", { maxBytes: toWire(maxBytes) });
  }

  async getConfig(): Promise<ConfigResponse> {
    return this.#go("getConfig", {});
  }

  async setConfig(profiles: Profile[]): Promise<OkResponse> {
    return this.#go("setConfig", { profiles });
  }

  async ping(): Promise<boolean> {
    return this.#go("ping", {});
  }

  async #go<T>(method: string, params: Record<string, unknown>, signal?: AbortSignal, sharesRoots = false): Promise<T> {
    const raw = await this.#tokens();
    const tokens = Array.isArray(raw) ? raw : [raw];
    const userRootsOption = this.#options?.userRoots;
    try {
      return await goCall<T>(
        "main/daemonClient",
        {
          clientId: this.#clientId,
          baseUrl: this.#baseUrl,
          tokens,
          signRequests: this.#options?.signRequests,
          defaultRequestTimeoutMs: this.#options?.defaultRequestTimeoutMs ?? 0,
          hasUserRoots: userRootsOption != null,
          userRoots: sharesRoots && userRootsOption ? userRootsOption() : undefined,
          method,
          params
        },
        signal
      );
    } catch (error) {
      throw asTypeScriptError(error);
    }
  }
}

// Must match requestSignature in daemon/internal/auth/middleware.go.
export function signedAuthorization(token: string, method: string, route: string, body: string): string {
  return goPure("main/daemonClient.signedAuthorization", token, method, route, body);
}

function asTypeScriptError(error: unknown): unknown {
  if (!(error instanceof GoCallError)) return error;
  const e = error.goError;
  switch (e.kind) {
    case "transport_exhausted":
      return new TransportExhaustedError();
    case "host_offline":
      return new HostOfflineError();
    case "http":
      return new DaemonHttpError(e.status ?? 0, e.body ?? "");
    default:
      return new Error(e.message);
  }
}
