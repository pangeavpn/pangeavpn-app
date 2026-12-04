// Go-backed stand-in for src/main/panicWipe.ts
// (daemon/desktopcore/store/panicwipe.go). performPanicWipe runs in Go; the
// test's action callbacks cannot cross the bridge, so Go hands back one
// callback call at a time, this adapter runs it, and Go resumes with its
// outcome (see callbackPump in m_main_panicWipe.go). Which action runs when
// is decided in Go alone.
import type { PanicPhase, PanicWipeActions, PanicWipeContext } from "../../../src/main/panicWipe.ts";
import { goCall, goPure, toWire } from "../../goBridge.ts";

export type { PanicPhase, PanicWipeActions, PanicWipeContext };

const constants = goPure<{ PANIC_WIPE_ACCELERATOR: string; PANIC_DOUBLE_PRESS_WINDOW_MS: number }>(
  "main/panicWipe.constants"
);
export const PANIC_WIPE_ACCELERATOR = constants.PANIC_WIPE_ACCELERATOR;
export const PANIC_DOUBLE_PRESS_WINDOW_MS = constants.PANIC_DOUBLE_PRESS_WINDOW_MS;

export function userStatePathsToRemove(ctx: PanicWipeContext): string[] {
  return goPure("main/panicWipe.userStatePathsToRemove", ctx);
}

export function deferredUserCleanupCommand(ctx: PanicWipeContext): { file: string; args: string[] } | null {
  return goPure("main/panicWipe.deferredUserCleanupCommand", ctx);
}

// The TS awaits these; the others are called without await, so a promise
// they return is not waited on (and its rejection is not the wipe's).
const ASYNC_ACTIONS = new Set(["lowerLock", "requestDaemonUninstall", "removeLoginItem", "removePath"]);

type Step = { done?: true; call?: { action: keyof PanicWipeActions; args: unknown[] } };

let nextWipeId = 1;

export async function performPanicWipe(ctx: PanicWipeContext, actions: PanicWipeActions): Promise<void> {
  const wipeId = nextWipeId++;
  let step = await goCall<Step>("main/panicWipe", { method: "perform", wipeId, ctx: toWire(ctx) });
  while (step.call) {
    const { action, args } = step.call;
    let error: string | null = null;
    try {
      const fn = actions[action] as (...a: unknown[]) => unknown;
      const result = fn(...args);
      if (ASYNC_ACTIONS.has(action)) await result;
    } catch (e) {
      // describe(error) in the TS module.
      error = e instanceof Error ? e.message : String(e);
    }
    step = await goCall<Step>("main/panicWipe", { method: "resume", wipeId, error });
  }
}
