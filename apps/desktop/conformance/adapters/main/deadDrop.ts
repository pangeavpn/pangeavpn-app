// Go-backed stand-in for src/main/deadDrop.ts (daemon/desktopcore/deaddrop/deaddrop.go).
//
// fetchDeadDropPayload runs as a Go callback run (see adapters/shared/hubCredList.ts):
// Go walks the urls and decides when to call fetchText; each call arrives here
// as an event, runs in JavaScript, and what it resolved to goes back to Go,
// which verifies it.
import { goCall, goPure, toWire } from "../../goBridge.ts";

export type { DeadDropFetchOptions, DeadDropResult } from "../../../src/main/deadDrop.ts";
import type { DeadDropFetchOptions, DeadDropResult } from "../../../src/main/deadDrop.ts";

const constants = goPure<{ DEAD_DROP_URLS: string[]; DEAD_DROP_MIN_INTERVAL_MS: number }>("main/deadDrop.constants");

export const DEAD_DROP_URLS: readonly string[] = constants.DEAD_DROP_URLS;

export const DEAD_DROP_MIN_INTERVAL_MS = constants.DEAD_DROP_MIN_INTERVAL_MS;

export function deadDropDue(lastAttemptMs: number, nowMs: number): boolean {
  return goPure("main/deadDrop.deadDropDue", lastAttemptMs, nowMs);
}

export async function httpsGetText(url: string, timeoutMs?: number): Promise<string | null> {
  return goCall("main/deadDrop.httpsGetText", { url, timeoutMs });
}

type Event = { call?: number; fn?: string; url?: string; timeoutMs?: number; done?: boolean; result?: unknown };

let nextRun = 1;

function describe(err: unknown): string {
  try {
    return String(err);
  } catch {
    return "error";
  }
}

/** What a fetchText result looks like to the Go: verifyDeadDropBlob takes a
 *  string or a Buffer, and anything else the TS would coerce the same way. */
function fetched(text: unknown): unknown {
  if (!text) return null;
  if (typeof text === "string") return { text };
  if (Buffer.isBuffer(text)) return { bytes: text.toString("base64") };
  return { text: String((text as { toString(encoding: string): unknown }).toString("utf8")) };
}

export async function fetchDeadDropPayload(options: DeadDropFetchOptions): Promise<DeadDropResult | null> {
  const run = `deadDrop-${nextRun++}`;
  const { fetchText, ...rest } = options;
  const reply = (call: number | undefined, body: Record<string, unknown>) =>
    void goCall("shared/hubCredList.callbacks", { run, step: "reply", call, ...body }).catch(() => undefined);

  await goCall("main/deadDrop.fetchDeadDropPayload", {
    run,
    options: toWire(rest),
    hasFetchText: fetchText !== undefined && fetchText !== null
  });
  for (;;) {
    const event = await goCall<Event>("shared/hubCredList.callbacks", { run, step: "next" });
    if (event.done) {
      const result = event.result as (DeadDropResult & { typeError?: string }) | null;
      if (result?.typeError !== undefined) throw new TypeError(result.typeError);
      return result;
    }
    if (event.fn !== "fetchText" || !fetchText) continue;
    let value: unknown;
    try {
      value = await fetchText(event.url!, event.timeoutMs!);
    } catch (err) {
      reply(event.call, { threw: true, message: describe(err) });
      continue;
    }
    reply(event.call, { ok: Boolean(value), value: fetched(value) });
  }
}
