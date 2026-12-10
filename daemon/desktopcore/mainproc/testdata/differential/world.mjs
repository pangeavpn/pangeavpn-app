// The fake world main.ts runs in for the recorder (record.mjs). The Go replay
// (../../differential_test.go) builds the same world from the same scenario:
//
//   - Every call main.ts makes outside itself (Electron, the daemon, the hub
//     client, auth, files, the OS modules) is recorded as it is made, in
//     order, with its arguments.
//   - Every asynchronous one settles exactly one macrotask later
//     (setImmediate), with the scenario's next reply for it: a fixed,
//     deterministic stand-in for I/O. The Go fakes settle one loop turn
//     later, the same way (mainproc.Deps.Inline).
//   - Timers are virtual: they fire only when a step advances the clock, in
//     deadline order, each followed by everything it queued.
export const ROOT_EPOCH = 1_700_000_000_000;

export const world = {
  scenario: null,
  events: [],
  counters: new Map(),
  vfs: new Map(),
  handlers: new Map(),
  errorClasses: {},
  pendingImmediates: 0,
  now: ROOT_EPOCH,
  timers: [],
  timerSeq: 0,
  timerIds: 0
};

export function record(event) {
  world.events.push(event);
}

// ── replies ──────────────────────────────────────────────────

/** The scenario's next reply for fn ({value} or {error}); the last repeats. */
export function nextReply(fn) {
  const replies = world.scenario.rules?.[fn];
  if (!replies || replies.length === 0) return { value: undefined };
  const used = world.counters.get(fn) ?? 0;
  world.counters.set(fn, used + 1);
  return replies[Math.min(used, replies.length - 1)];
}

export function makeError(spec) {
  const Cls = world.errorClasses[spec.name];
  let err;
  switch (spec.name) {
    case "DaemonHttpError":
      err = new Cls(spec.status, spec.body ?? "");
      break;
    case "AuthError":
    case "LoginRejectedError":
      err = new Cls(spec.message, spec.status);
      break;
    case "ConnectCancelledError":
      err = new Cls();
      break;
    case "TypeError":
      err = new TypeError(spec.message);
      break;
    default:
      err = Cls ? new Cls(spec.message) : new Error(spec.message);
  }
  if (spec.message !== undefined && spec.name !== "DaemonHttpError" && err.message !== spec.message) {
    Object.defineProperty(err, "message", { value: spec.message });
  }
  if (spec.code) err.code = spec.code;
  return err;
}

/** Records the call now; settles one macrotask later with compute()'s reply
 *  (default: the scenario's next reply for fn). */
export function later(fn, args, compute) {
  record({ e: "call", fn, args: plain(args) });
  return new Promise((resolve, reject) => {
    setImmediate(() => {
      const r = compute ? compute() : nextReply(fn);
      if (r && r.error) reject(makeError(r.error));
      else resolve(r ? r.value : undefined);
    });
  });
}

/** Records a synchronous call. */
export function now(fn, args) {
  record({ e: "call", fn, args: plain(args) });
}

// ── values ──────────────────────────────────────────────────

/** A value as JSON carries it: undefined fields dropped, Buffers as base64. */
export function plain(value) {
  return JSON.parse(
    JSON.stringify(value ?? null, (_key, v) => {
      if (v && v.type === "Buffer" && Array.isArray(v.data)) return Buffer.from(v.data).toString("base64");
      return v;
    })
  );
}

/** Options objects with their false/empty/undefined fields dropped, as the
 *  Go structs' omitempty sends them. */
export function compact(obj) {
  const out = {};
  for (const [k, v] of Object.entries(obj ?? {})) {
    if (v === undefined || v === false || v === "" || v === null) continue;
    out[k] = v;
  }
  return out;
}

// ── console ─────────────────────────────────────────────────

export function formatPart(part) {
  if (typeof part === "string") return part;
  if (part instanceof Error) return `${part.name}: ${part.message}`;
  if (part === undefined) return "undefined";
  return JSON.stringify(part);
}

// ── paths ───────────────────────────────────────────────────

export function normPath(p) {
  return typeof p === "string" ? p.replaceAll("\\", "/") : p;
}

// ── timers and the macrotask queue ──────────────────────────

const realSetImmediate = globalThis.setImmediate;

export function installClock() {
  globalThis.setImmediate = (fn, ...args) => {
    world.pendingImmediates++;
    return realSetImmediate(() => {
      world.pendingImmediates--;
      fn(...args);
    });
  };
  const schedule = (fn, delay, interval, args) => {
    // Node's rule: anything below 1ms, above 2^31-1 or not a number is 1ms.
    let ms = Number(delay);
    if (!(ms >= 1 && ms <= 2147483647)) ms = 1;
    const id = ++world.timerIds;
    world.timers.push({ id, at: world.now - ROOT_EPOCH + ms, seq: ++world.timerSeq, fn: () => fn(...args), interval: interval ? ms : 0 });
    return { id, unref() { return this; }, ref() { return this; }, hasRef: () => true, [Symbol.toPrimitive]: () => id };
  };
  globalThis.setTimeout = (fn, delay, ...args) => schedule(fn, delay, false, args);
  globalThis.setInterval = (fn, delay, ...args) => schedule(fn, delay, true, args);
  const clear = (handle) => {
    const id = typeof handle === "object" && handle ? handle.id : handle;
    world.timers = world.timers.filter((t) => t.id !== id);
  };
  globalThis.clearTimeout = clear;
  globalThis.clearInterval = clear;
  // `new Date()` reads the same clock as Date.now(): the survey stamps its
  // report with one, and a recording must not carry the day it was made.
  const RealDate = Date;
  globalThis.Date = class extends RealDate {
    constructor(...args) {
      if (args.length === 0) super(world.now);
      else super(...args);
    }
    static now() {
      return world.now;
    }
  };
}

/** Runs every queued macrotask (and what they queue) until none is left. */
export async function drain() {
  for (let guard = 0; guard < 100000; guard++) {
    await new Promise((resolve) => realSetImmediate(resolve));
    if (world.pendingImmediates === 0) {
      // One more turn: a settled promise may have queued more.
      await new Promise((resolve) => realSetImmediate(resolve));
      if (world.pendingImmediates === 0) return;
    }
  }
  throw new Error("drain: the app never went quiet");
}

/** Moves the clock forward by ms, firing due timers in deadline order. */
export async function advance(ms) {
  const target = world.now - ROOT_EPOCH + ms;
  await drain();
  for (;;) {
    world.timers.sort((a, b) => a.at - b.at || a.seq - b.seq);
    const t = world.timers[0];
    if (!t || t.at > target) break;
    world.timers.shift();
    if (t.at > world.now - ROOT_EPOCH) world.now = ROOT_EPOCH + t.at;
    if (t.interval) world.timers.push({ ...t, at: t.at + t.interval, seq: ++world.timerSeq });
    t.fn();
    await drain();
  }
  world.now = ROOT_EPOCH + target;
  await drain();
}
