// Go-backed stand-in for src/main/networkRecovery.ts (daemon/desktopcore/app/networkrecovery.go).
import type { NetworkRecoveryDecision } from "../../../src/main/networkRecovery.ts";
import { goPure } from "../../goBridge.ts";

export type { NetworkRecoveryDecision } from "../../../src/main/networkRecovery.ts";

export const NETWORK_RECOVER_COOLDOWN_MS = goPure<{ NETWORK_RECOVER_COOLDOWN_MS: number }>("main/networkRecovery.constants")
  .NETWORK_RECOVER_COOLDOWN_MS;

export function shouldRecoverFromNetworkChange(d: NetworkRecoveryDecision): boolean {
  return goPure("main/networkRecovery.shouldRecoverFromNetworkChange", d);
}
