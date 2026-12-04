// Go-backed stand-in for src/shared/splitTunnel.ts (daemon/internal/clientkit/splittunnel).
import { goCall, goPure } from "../../goBridge.ts";
import { SplitTunnelUnsupportedError } from "../../../src/shared/splitTunnel.ts";
import type {
  ParsedCidrs,
  SplitTunnelBackend,
  SplitTunnelConfig,
  SplitTunnelInvalid,
  SplitTunnelResult,
  SplitTunnelWriter
} from "../../../src/shared/splitTunnel.ts";

export { SplitTunnelUnsupportedError } from "../../../src/shared/splitTunnel.ts";
export type {
  ParsedCidrs,
  SplitTunnelAppEntry,
  SplitTunnelAppErrorCode,
  SplitTunnelAppKind,
  SplitTunnelBackend,
  SplitTunnelBrowseResult,
  SplitTunnelCidrErrorCode,
  SplitTunnelConfig,
  SplitTunnelErrorCode,
  SplitTunnelIcon,
  SplitTunnelInvalid,
  SplitTunnelResult,
  SplitTunnelWriteBody,
  SplitTunnelWriter
} from "../../../src/shared/splitTunnel.ts";

export const DEFAULT_SPLIT_TUNNEL_CONFIG = goPure<{ DEFAULT_SPLIT_TUNNEL_CONFIG: SplitTunnelConfig }>(
  "shared/splitTunnel.constants"
).DEFAULT_SPLIT_TUNNEL_CONFIG;

export function normalizeSplitTunnelConfig(
  raw: unknown,
  fallback: SplitTunnelConfig = DEFAULT_SPLIT_TUNNEL_CONFIG
): SplitTunnelConfig {
  return goPure("shared/splitTunnel.normalizeSplitTunnelConfig", raw, fallback);
}

export function parseSplitTunnelInvalid(body: string): SplitTunnelInvalid[] | null {
  return goPure("shared/splitTunnel.parseSplitTunnelInvalid", body);
}

export function parseCidrText(text: string): ParsedCidrs {
  return goPure("shared/splitTunnel.parseCidrText", text);
}

export function splitRuleKey(rule: string, platform: string): string {
  return goPure("shared/splitTunnel.splitRuleKey", rule, platform);
}

export function sameSplitRule(a: string, b: string, platform: string): boolean {
  return goPure("shared/splitTunnel.sameSplitRule", a, b, platform);
}

export function withAppChange(apps: readonly string[], rule: string, excluded: boolean, platform: string): string[] {
  return goPure("shared/splitTunnel.withAppChange", apps, rule, excluded, platform);
}

export function protectRulesFor(execPath: string, platform: string): string[] {
  return goPure("shared/splitTunnel.protectRulesFor", execPath, platform);
}

type Callback = { id: number; name: "get" | "set" | "protect"; args: unknown[] };
type Done = {
  invocation: number;
  result?: SplitTunnelResult;
  error?: { unsupported?: true; token?: number; message?: string };
};

type Deferred = {
  promise: Promise<SplitTunnelResult>;
  resolve: (r: SplitTunnelResult) => void;
  reject: (e: unknown) => void;
  // Each side (the call reply, the done event) marks its turn; the second forgets it.
  seen: number;
};

let nextWriterId = 1;

/**
 * The writer runs in Go (one splittunnel.Writer per call here), which does
 * the ordering; see m_shared_splitTunnel.go. Each method is sent to Go one at
 * a time, in call order, and a pump hands Go's backend and protect calls to
 * the real ones and settles each method's promise when Go reports it done.
 */
export function createSplitTunnelWriter(
  backend: SplitTunnelBackend,
  options: { platform: string; protect: () => string[] }
): SplitTunnelWriter {
  const op = "shared/splitTunnel.writer";
  const writerId = nextWriterId++;
  const { platform } = options;
  const thrown = new Map<number, unknown>();
  let nextToken = 1;
  const settles = new Map<number, Deferred>();
  let outstanding = 0;
  let calls: Promise<unknown> = Promise.resolve();
  let pumping = false;

  // A method's outcome can arrive before Go's reply naming its invocation.
  function settleOf(invocation: number): Deferred {
    let d = settles.get(invocation);
    if (!d) {
      let resolve!: Deferred["resolve"];
      let reject!: Deferred["reject"];
      const promise = new Promise<SplitTunnelResult>((res, rej) => {
        resolve = res;
        reject = rej;
      });
      promise.catch(() => {});
      d = { promise, resolve, reject, seen: 0 };
      settles.set(invocation, d);
    }
    return d;
  }

  function seen(invocation: number, d: Deferred): void {
    if (++d.seen === 2) settles.delete(invocation);
  }

  async function perform({ name, args }: Callback): Promise<unknown> {
    if (name === "get") return backend.get();
    if (name === "set") return backend.set(args[0] as never, args[1] as never);
    return options.protect();
  }

  async function pump(): Promise<void> {
    if (pumping) return;
    pumping = true;
    try {
      let answer: { id: number; value?: unknown; error?: number } | undefined;
      while (outstanding > 0) {
        const event = await goCall<{ callback?: Callback; done?: Done }>(op, { kind: "next", writerId, platform, answer });
        answer = undefined;
        if (event.callback) {
          const { id } = event.callback;
          try {
            answer = { id, value: await perform(event.callback) };
          } catch (error) {
            const token = nextToken++;
            thrown.set(token, error);
            answer = { id, error: token };
          }
          continue;
        }
        const { invocation, result, error } = event.done as Done;
        outstanding--;
        const d = settleOf(invocation);
        seen(invocation, d);
        if (!error) d.resolve(result as SplitTunnelResult);
        else if (error.unsupported) d.reject(new SplitTunnelUnsupportedError());
        else if (error.token !== undefined) d.reject(thrown.get(error.token));
        else d.reject(new Error(error.message));
      }
    } finally {
      pumping = false;
    }
  }

  function invoke(method: keyof SplitTunnelWriter, args: unknown[]): Promise<SplitTunnelResult> {
    outstanding++;
    const sent = calls.then(() => goCall<{ invocation: number }>(op, { kind: "call", writerId, platform, method, args }));
    calls = sent.catch(() => {});
    void pump();
    return sent.then(({ invocation }) => {
      const d = settleOf(invocation);
      seen(invocation, d);
      return d.promise;
    });
  }

  return {
    setEnabled: (enabled) => invoke("setEnabled", [enabled]),
    setApp: (rule, excluded) => invoke("setApp", [rule, excluded]),
    setCidrs: (text) => invoke("setCidrs", [text])
  };
}
