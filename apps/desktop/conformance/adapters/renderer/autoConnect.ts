// Go-backed stand-in for src/renderer/autoConnect.ts (daemon/internal/clientkit/view/auto_connect.go).
//
// Each export runs one call of Go's AutoConnect, replayed as
// m_renderer_autoConnect.go describes: Go stops at every deps call it has no
// answer for, this makes that call on the real deps once, and Go runs again
// with the answers so far. The auto-connect state lives in Go's type; this
// file only carries it between those runs.
import { goPure } from "../../goBridge.ts";

export type { AutoConnectDeps } from "../../../src/renderer/autoConnect.ts";
import type { AutoConnectDeps } from "../../../src/renderer/autoConnect.ts";

type State = { userIntent: "connected" | "disconnected"; consecutiveFailures: number; nextAttemptAtMs: number; inFlight: boolean };
type Need = { name: string; args: unknown[] };
type Step = { state: State; need?: Need; awaiting: boolean; done?: true; result?: unknown };
type Settle = { state: State; result?: unknown; error?: true };

let deps: AutoConnectDeps | null = null;
let state = goPure<State>("renderer/autoConnect.initialState");

function depsShape(): { has: Record<string, boolean> } | null {
  if (!deps) return null;
  // `?.` calls an optional dep when it is neither null nor undefined.
  return {
    has: {
      getDaemonReconnecting: deps.getDaemonReconnecting != null,
      setConnectionInFlight: deps.setConnectionInFlight != null,
      getVisibleServers: deps.getVisibleServers != null,
      onConnected: deps.onConnected != null
    }
  };
}

class Run {
  readonly begin = state;
  readonly answers: unknown[][] = [];
  provision: { promise: unknown } | { threw: unknown } | null = null;
  readonly op: string;
  readonly arg: unknown;

  constructor(op: string, arg?: unknown) {
    this.op = op;
    this.arg = arg;
  }

  step(settle?: Settle): Step {
    for (;;) {
      const s = goPure<Step>("renderer/autoConnect.run", {
        op: this.op,
        arg: this.arg,
        state: this.begin,
        deps: depsShape(),
        answers: this.answers,
        settle
      });
      state = s.state;
      if (!s.need) return s;
      const before = state;
      const value = this.perform(s.need);
      // A callback that called back into auto-connect changed the state; Go replays that too.
      this.answers.push(state === before ? [s.need.name, value] : [s.need.name, value, state]);
    }
  }

  perform({ name, args }: Need): unknown {
    const d = deps as AutoConnectDeps;
    if (name === "now") return Date.now();
    if (name === "provisionAndSwitch") {
      try {
        this.provision = { promise: d.provisionAndSwitch(args[0] as string) };
      } catch (error) {
        this.provision = { threw: error };
      }
      return null;
    }
    return (d as unknown as Record<string, (...a: unknown[]) => unknown>)[name](...args);
  }

  /** Runs the call; when it started a connect, the promise settles once Go has seen the outcome. */
  start(): { step: Step; settled: Promise<Step> | null } {
    const step = this.step();
    if (!step.awaiting || !this.provision) return { step, settled: null };
    const provision = this.provision;
    // A synchronous throw reaches the TS catch block at once, before the caller resumes.
    if ("threw" in provision) return { step: this.step({ state, error: true }), settled: null };
    const settled = (async () => {
      let settle: () => Settle;
      try {
        const result = await provision.promise;
        settle = () => ({ state, result });
      } catch {
        settle = () => ({ state, error: true });
      }
      return this.step(settle());
    })();
    return { step, settled };
  }
}

export function initAutoConnect(d: AutoConnectDeps): void {
  deps = d;
}

export function getUserIntent(): "connected" | "disconnected" {
  return new Run("getUserIntent").step().result as "connected" | "disconnected";
}

export function notifyUserConnected(): void {
  new Run("notifyUserConnected").step();
}

export function notifyConnectRequested(): void {
  new Run("notifyConnectRequested").step();
}

export function notifyUserDisconnected(): void {
  new Run("notifyUserDisconnected").step();
}

export function notifyToggleChanged(enabled: boolean): void {
  new Run("notifyToggleChanged", enabled).step();
}

export function notifyStatusTick(): void {
  void new Run("notifyStatusTick").start().settled;
}

export async function attemptInitialAutoConnect(): Promise<void> {
  const { settled } = new Run("attemptInitialAutoConnect").start();
  if (settled) await settled;
}
