// Talks to daemon/cmd/pangeacore-conformance: one JSON request per line in,
// one reply per line out. The process lives as long as the test file and is
// unref'd while idle, so it never holds the test runner open.
import { spawn, spawnSync, type ChildProcessWithoutNullStreams } from "node:child_process";
import readline from "node:readline";

export interface GoError {
  /** "transport_exhausted", "host_offline", "http", "timeout", "cancelled", "other", or module-defined. */
  kind: string;
  status?: number;
  body?: string;
  message: string;
  fields?: Record<string, unknown>;
}

export class GoCallError extends Error {
  readonly goError: GoError;
  constructor(goError: GoError) {
    super(goError.message);
    this.goError = goError;
  }
}

/** JSON plus tags for what JSON cannot carry, so Go sees the value the test passed. */
export function toWire(value: unknown): unknown {
  if (value === undefined) return { $js: "undefined" };
  if (typeof value === "number") {
    if (Number.isNaN(value)) return { $js: "NaN" };
    if (value === Infinity) return { $js: "Infinity" };
    if (value === -Infinity) return { $js: "-Infinity" };
    return value;
  }
  if (Array.isArray(value)) return value.map(toWire);
  if (value !== null && typeof value === "object") {
    return Object.fromEntries(Object.entries(value).map(([k, v]) => [k, toWire(v)]));
  }
  return value;
}

/** Undoes toWire on a value coming back from Go. */
export function fromWire(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(fromWire);
  if (value !== null && typeof value === "object") {
    const entries = Object.entries(value);
    if (entries.length === 1 && entries[0][0] === "$js") {
      switch (entries[0][1]) {
        case "undefined":
          return undefined;
        case "NaN":
          return Number.NaN;
        case "Infinity":
          return Infinity;
        case "-Infinity":
          return -Infinity;
      }
    }
    return Object.fromEntries(entries.map(([k, v]) => [k, fromWire(v)]));
  }
  return value;
}

/** Calls a ported pure function, "<dir>/<module>.<export>", with positional arguments. */
export function goPure<T>(fn: string, ...args: unknown[]): T {
  return goCallSync<T>(fn, args.map(toWire));
}

type Pending = { resolve: (value: unknown) => void; reject: (error: Error) => void };

function binary(): string {
  const bin = process.env.PANGEA_CONFORMANCE_BIN;
  if (!bin) {
    throw new Error("PANGEA_CONFORMANCE_BIN is not set; run through `npm run test:conformance`");
  }
  return bin;
}

let child: ChildProcessWithoutNullStreams | null = null;
let nextId = 1;
const pending = new Map<number, Pending>();

function setRef(on: boolean): void {
  if (!child) return;
  const streams = [child.stdin, child.stdout, child.stderr] as unknown as { ref(): void; unref(): void }[];
  for (const s of streams) (on ? s.ref() : s.unref());
  on ? child.ref() : child.unref();
}

function ensureChild(): ChildProcessWithoutNullStreams {
  if (child) return child;
  const proc = spawn(binary(), [], { stdio: ["pipe", "pipe", "pipe"] });
  proc.stderr.on("data", (chunk: Buffer) => process.stderr.write(chunk));
  readline.createInterface({ input: proc.stdout }).on("line", (line) => {
    const reply = JSON.parse(line) as { id: number; result?: unknown; error?: GoError };
    const waiter = pending.get(reply.id);
    if (!waiter) return;
    pending.delete(reply.id);
    if (pending.size === 0) setRef(false);
    if (reply.error) waiter.reject(new GoCallError(reply.error));
    else waiter.resolve(fromWire(reply.result));
  });
  proc.on("exit", (code) => {
    for (const waiter of pending.values()) waiter.reject(new Error(`conformance process exited (${code})`));
    pending.clear();
    child = null;
  });
  child = proc;
  return proc;
}

/** Sends one request; `signal` forwards an abort to Go as a cancel. */
export function goCall<T>(op: string, args: unknown, signal?: AbortSignal): Promise<T> {
  const proc = ensureChild();
  const id = nextId++;
  if (pending.size === 0) setRef(true);
  const done = new Promise<T>((resolve, reject) => {
    pending.set(id, { resolve: resolve as (value: unknown) => void, reject });
  });
  proc.stdin.write(`${JSON.stringify({ id, op, args })}\n`);
  if (signal) {
    const onAbort = () => proc.stdin.write(`${JSON.stringify({ id: nextId++, op: "cancel", args: { target: id } })}\n`);
    if (signal.aborted) onAbort();
    else signal.addEventListener("abort", onAbort, { once: true });
    void done.finally(() => signal.removeEventListener("abort", onAbort)).catch(() => {});
  }
  return done;
}

/** One request in a throwaway process, for ported functions that are synchronous in TS. */
export function goCallSync<T>(op: string, args: unknown): T {
  const run = spawnSync(binary(), [], { input: `${JSON.stringify({ id: 1, op, args })}\n`, encoding: "utf8" });
  if (run.error) throw run.error;
  if (run.status !== 0) throw new Error(`conformance process failed: ${run.stderr}`);
  const reply = JSON.parse(run.stdout.trim()) as { result?: T; error?: GoError };
  if (reply.error) throw new GoCallError(reply.error);
  return fromWire(reply.result) as T;
}
