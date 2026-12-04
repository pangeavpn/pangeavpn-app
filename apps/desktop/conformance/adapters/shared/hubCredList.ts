// Go-backed stand-in for src/shared/hubCredList.ts (daemon/internal/clientkit/hub/credlist.go).
//
// The generic functions take a CredKind. Go cannot call a TS CredKind, so only
// the kinds a ported module exports can cross: their adapters tag them with
// the Go kind's name under GO_CRED_KIND.
//
// firstWorking and fastestWorking take callbacks. Each runs as a Go "callback
// run": Go decides when to call `attempt` (and `onError`), the call arrives
// here as an event, runs in JavaScript, and its outcome goes back to Go. The
// values themselves stay here; Go only learns whether there was one.
import type { CredKind } from "../../../src/shared/hubCredList.ts";
import { goCall, goPure } from "../../goBridge.ts";

export type { CredKind } from "../../../src/shared/hubCredList.ts";

const GO_CRED_KIND = Symbol.for("pangea.conformance.goCredKind");

function goKind(kind: CredKind<unknown>): string {
  const name = (kind as unknown as Record<symbol, unknown>)[GO_CRED_KIND];
  if (typeof name !== "string") {
    throw new Error("hubCredList: only a CredKind exported by a ported module can reach the Go port");
  }
  return name;
}

export function mergeAdvertised<C>(kind: CredKind<C>, current: readonly C[], advertised: unknown[]): C[] | null {
  return goPure("shared/hubCredList.mergeAdvertised", goKind(kind as CredKind<unknown>), current, advertised);
}

export function promoteEntry<C>(list: readonly C[], index: number): C[] | null {
  return goPure("shared/hubCredList.promoteEntry", list, index);
}

type Event = { call?: number; fn?: string; index?: number; done?: boolean; idle?: boolean; result?: unknown };

let nextRun = 1;

/** Starts a callback run and serves its events until Go reports the result.
 *  With lingerMs, it keeps serving them that long after the start, so a
 *  callback Go makes after settling still runs here and an old test that
 *  forbids one sees it. */
async function callbackRun(
  start: string,
  args: Record<string, unknown>,
  handle: (event: Event, reply: (body: Record<string, unknown>) => void) => void,
  lingerMs = 0
): Promise<unknown> {
  const run = `hubCredList-${nextRun++}`;
  const startedAt = Date.now();
  const serve = (event: Event) => {
    const reply = (body: Record<string, unknown>) =>
      void goCall("shared/hubCredList.callbacks", { run, step: "reply", call: event.call, ...body }).catch(() => undefined);
    handle(event, reply);
  };
  await goCall(start, { ...args, run });
  for (;;) {
    const event = await goCall<Event>("shared/hubCredList.callbacks", { run, step: "next" });
    if (event.done) {
      void (async () => {
        for (let left = startedAt + lingerMs - Date.now(); left > 0; left = startedAt + lingerMs - Date.now()) {
          const late = await goCall<Event>("shared/hubCredList.callbacks", { run, step: "next", timeoutMs: left });
          if (!late.idle) serve(late);
        }
      })().catch(() => undefined);
      return event.result;
    }
    serve(event);
  }
}

function describe(err: unknown): string {
  try {
    return String(err);
  } catch {
    return "error";
  }
}

/** Runs attempt(list[i], i) as the TS did, keeping the value and reporting the outcome. */
function runAttempt<C, T>(
  list: readonly C[],
  attempt: (creds: C, index: number) => Promise<T | null>,
  index: number,
  values: Map<number, T>,
  errors: Map<number, unknown>,
  reply: (body: Record<string, unknown>) => void
): void {
  Promise.resolve()
    .then(() => attempt(list[index], index))
    .then(
      (value) => {
        if (value !== null && value !== undefined) values.set(index, value);
        reply({ ok: value !== null && value !== undefined });
      },
      (err: unknown) => {
        errors.set(index, err);
        reply({ threw: true, message: describe(err) });
      }
    );
}

export async function firstWorking<C, T>(
  list: readonly C[],
  attempt: (creds: C, index: number) => Promise<T | null>,
  onError?: (err: unknown, index: number) => void
): Promise<{ value: T; index: number } | null> {
  const values = new Map<number, T>();
  const errors = new Map<number, unknown>();
  const index = await callbackRun(
    "shared/hubCredList.firstWorking",
    { count: list.length, hasOnError: onError !== undefined },
    (event, reply) => {
      if (event.fn === "attempt") runAttempt(list, attempt, event.index!, values, errors, reply);
      else if (event.fn === "onError") onError?.(errors.get(event.index!), event.index!);
    }
  );
  return index === null ? null : { value: values.get(index as number) as T, index: index as number };
}

export function fastestWorking<C, T>(
  list: readonly C[],
  attempt: (creds: C, index: number) => Promise<T | null>,
  staggerMs = 0
): Promise<{ value: T; index: number } | null> {
  const values = new Map<number, T>();
  const errors = new Map<number, unknown>();
  // Linger through the last stagger slot (plus slack), the window in which a
  // launch after settling could still happen.
  const lingerMs = Math.max(0, (list.length - 1) * staggerMs) + 100;
  return callbackRun(
    "shared/hubCredList.fastestWorking",
    { count: list.length, staggerMs },
    (event, reply) => {
      if (event.fn === "attempt") runAttempt(list, attempt, event.index!, values, errors, reply);
    },
    lingerMs
  ).then((index) => (index === null ? null : { value: values.get(index as number) as T, index: index as number }));
}

export function restoreCached<C>(kind: CredKind<C>, stored: unknown): C[] {
  return goPure("shared/hubCredList.restoreCached", goKind(kind as CredKind<unknown>), stored);
}

export function seedCached<C extends object>(kind: CredKind<C>, stored: unknown, defaults: readonly Readonly<C>[]): C[] {
  return goPure("shared/hubCredList.seedCached", goKind(kind as CredKind<unknown>), stored, defaults);
}
