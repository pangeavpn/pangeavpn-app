// Go-backed stand-in for src/main/serverRotation.ts (daemon/desktopcore/app/serverrotation.go).
// Not the renderer's serverRotation, which is a different module.
import type { RotationDecision } from "../../../src/main/serverRotation.ts";
import { goPure } from "../../goBridge.ts";

export type { RotationDecision } from "../../../src/main/serverRotation.ts";

export const SERVER_ROTATION_COOLDOWN_MS = goPure<{ SERVER_ROTATION_COOLDOWN_MS: number }>("main/serverRotation.constants")
  .SERVER_ROTATION_COOLDOWN_MS;

export function shouldRotateServers(decision: RotationDecision): boolean {
  return goPure("main/serverRotation.shouldRotateServers", decision);
}

export function planAfterServerExhausted(retryOrder: readonly string[], failedServerId: string | null): string[] {
  return goPure("main/serverRotation.planAfterServerExhausted", retryOrder, failedServerId);
}
