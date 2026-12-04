// Go-backed stand-in for src/main/daemonClient.ts. The methods ported to
// daemon/desktopcore/daemonclient.go go to Go; the rest are inherited from the
// original class until they are ported. Errors come back as the original
// module's classes, so the old test's instanceof checks see the real thing.
import type { OkResponse, StatusResponse } from "@pangeavpn/shared-types";

import {
  DaemonClient as TypeScriptDaemonClient,
  DaemonHttpError,
  HostOfflineError,
  TransportExhaustedError
} from "../../../src/main/daemonClient.ts";
import { userTrustedRootsPem } from "../../../src/main/userTrustedRoots.ts";
import { GoCallError, goCall } from "../../goBridge.ts";

export * from "../../../src/main/daemonClient.ts";

type Options = ConstructorParameters<typeof TypeScriptDaemonClient>[2];
type ConnectOpts = Parameters<TypeScriptDaemonClient["connect"]>[1];
type DisconnectOpts = Parameters<TypeScriptDaemonClient["disconnect"]>[0];

let nextClientId = 1;

export class DaemonClient extends TypeScriptDaemonClient {
  readonly #clientId = nextClientId++;
  readonly #baseUrl: string;
  readonly #tokens: () => Promise<string | string[]>;
  readonly #options: Options;

  constructor(baseUrl: string, tokenProvider: () => Promise<string | string[]>, options?: Options) {
    super(baseUrl, tokenProvider, options);
    this.#baseUrl = baseUrl;
    this.#tokens = tokenProvider;
    this.#options = options;
  }

  override async getStatus(): Promise<StatusResponse> {
    return this.#go("getStatus", {});
  }

  override async connect(profileId: string, opts?: ConnectOpts, signal?: AbortSignal): Promise<OkResponse> {
    return this.#go("connect", { profileId, ...(opts ?? {}) }, signal);
  }

  override async switch(profileId: string, opts?: ConnectOpts, signal?: AbortSignal): Promise<OkResponse> {
    return this.#go("switch", { profileId, ...(opts ?? {}) }, signal);
  }

  override async disconnect(opts?: DisconnectOpts, signal?: AbortSignal): Promise<OkResponse> {
    return this.#go("disconnect", { ...(opts ?? {}) }, signal);
  }

  override async ping(): Promise<boolean> {
    return this.#go("ping", {});
  }

  async #go<T>(method: string, params: Record<string, unknown>, signal?: AbortSignal): Promise<T> {
    const raw = await this.#tokens();
    const tokens = Array.isArray(raw) ? raw : [raw];
    // userTrustedRoots.ts is not ported yet, so the PEM is read here and handed over.
    const userRoots = (this.#options?.userRoots ?? userTrustedRootsPem)();
    try {
      return await goCall<T>(
        "main/daemonClient",
        {
          clientId: this.#clientId,
          baseUrl: this.#baseUrl,
          tokens,
          signRequests: this.#options?.signRequests,
          defaultRequestTimeoutMs: this.#options?.defaultRequestTimeoutMs ?? 0,
          userRoots,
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
