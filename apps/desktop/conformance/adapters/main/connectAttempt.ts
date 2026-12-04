// Go-backed stand-in for src/main/connectAttempt.ts (daemon/desktopcore/app/connectattempt.go).
//
// The API is synchronous, so each call is a goPure: a fresh Go process that
// rebuilds the tracker by replaying this module's state-changing calls
// since the last reset, then runs the new one. The JS attempt objects (and
// their AbortControllers) stay here, one per id, so callers keep identity.
// After a call, each object's flags are set from Go first, and only then
// are the controllers Go cancelled aborted. An abort listener that asks
// isCancelled therefore sees the attempt already cancelled, as in the TS.
import type { ConnectAttempt } from "../../../src/main/connectAttempt.ts";
import { goPure } from "../../goBridge.ts";

export type { ConnectAttempt } from "../../../src/main/connectAttempt.ts";

type Call = { op: string; id?: number };
type Outcome = { value: unknown; aborted: number[]; attempts: { id: number; cancelled: boolean; committed: boolean }[] };

let history: Call[] = [];
const objects = new Map<number, ConnectAttempt>();

function run(call: Call, changesState: boolean): unknown {
  const out = goPure<Outcome>("main/connectAttempt.run", history, call);
  if (changesState) history.push(call);
  if (call.op === "begin") {
    const id = out.value as number;
    objects.set(id, { id, controller: new AbortController(), cancelled: false, committed: false });
  }
  for (const state of out.attempts) {
    const attempt = objects.get(state.id);
    if (attempt) {
      attempt.cancelled = state.cancelled;
      attempt.committed = state.committed;
    }
  }
  for (const id of out.aborted) objects.get(id)?.controller.abort();
  return out.value;
}

export const beginAttempt = (): ConnectAttempt => objects.get(run({ op: "begin" }, true) as number)!;

export const commitAttempt = (attempt: ConnectAttempt): void => {
  run({ op: "commit", id: attempt.id }, true);
};

export const cancelAttempt = (): ConnectAttempt | null => {
  const id = run({ op: "cancel" }, true) as number | null;
  return id === null ? null : objects.get(id)!;
};

export const isCancelled = (attempt: ConnectAttempt): boolean => run({ op: "isCancelled", id: attempt.id }, false) as boolean;

export const endAttempt = (attempt: ConnectAttempt): void => {
  run({ op: "end", id: attempt.id }, true);
};

export const hasActiveAttempt = (): boolean => run({ op: "hasActive" }, false) as boolean;

export const resetAttemptsForTest = (): void => {
  run({ op: "reset" }, true);
  history = [];
  objects.clear();
};
