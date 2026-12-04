// Go-backed stand-in for src/main/serverFallback.ts (daemon/desktopcore/app/serverfallback.go).
//
// runServerFallback's loop runs in Go and calls the caller's attempt and
// isRetryable back here (runWithCallbacks). Values stay in this process: an
// attempt's resolved or thrown value is kept under a key, Go passes keys
// only, and isRetryable and the caller see the original objects.
import type { ServerFallbackResult } from "../../../src/main/serverFallback.ts";
import { goPure, type GoError } from "../../goBridge.ts";
import { jsErrorFromGo, runWithCallbacks } from "./diagnosticsReport.ts";

export type { ServerFallbackResult } from "../../../src/main/serverFallback.ts";

type RetryServer = { id: string; load?: number | null };

export function buildServerRetryOrder(servers: readonly RetryServer[], initialServerId: string): string[] {
  return goPure("main/serverFallback.buildServerRetryOrder", servers, initialServerId);
}

export async function runServerFallback<T>(
  serverIds: readonly string[],
  attempt: (serverId: string, index: number) => Promise<T>,
  isRetryable: (error: unknown) => boolean
): Promise<ServerFallbackResult<T>> {
  const held = new Map<number, unknown>();
  let nextKey = 1;
  const hold = (value: unknown): number => {
    const key = nextKey++;
    held.set(key, value);
    return key;
  };
  const result = await runWithCallbacks<{ serverId: string; key: number }>(
    "main/serverFallback.runServerFallback",
    { serverIds },
    {
      attempt: async (args: { serverId: string; index: number }) => {
        try {
          return { ok: true, key: hold(await attempt(args.serverId, args.index)) };
        } catch (error) {
          return { ok: false, key: hold(error) };
        }
      },
      isRetryable: (args: { key: number }) => isRetryable(held.get(args.key))
    },
    (e: GoError) => (e.kind === "attempt" ? held.get(e.fields?.key as number) : jsErrorFromGo(e))
  );
  return { serverId: result.serverId, value: held.get(result.key) as T };
}
