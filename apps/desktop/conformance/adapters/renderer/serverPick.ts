// Go-backed stand-in for src/renderer/serverPick.ts (daemon/internal/clientkit/view/server_pick.go).
import { goPure } from "../../goBridge.ts";

export const PREFERRED_MAX_LOAD = goPure<{ PREFERRED_MAX_LOAD: number }>("renderer/serverPick.constants")
  .PREFERRED_MAX_LOAD;

type Loadable = { id: string; load?: number | null };

/** Go asks for each roll it needs; `random` is called for it here, then Go runs again. */
export function pickRandomServer<T extends Loadable>(
  servers: readonly T[],
  random: () => number = Math.random
): T | null {
  const rolls: number[] = [];
  for (;;) {
    const step = goPure<{ done?: number | null; need?: "random" }>("renderer/serverPick.pickRandomServer", servers, rolls);
    if (!step.need) return step.done === null || step.done === undefined ? null : servers[step.done];
    rolls.push(random());
  }
}

export function resolveSelection(
  visible: readonly { id: string }[],
  previousValue: string,
  lastServerId: string | null
): string {
  return goPure("renderer/serverPick.resolveSelection", visible, previousValue, lastServerId);
}
