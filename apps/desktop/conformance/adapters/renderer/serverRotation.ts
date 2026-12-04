// Go-backed stand-in for src/renderer/serverRotation.ts (daemon/internal/clientkit/view/server_rotation.go).
import { goPure } from "../../goBridge.ts";

export type { RotationPlan } from "../../../src/renderer/serverRotation.ts";
import type { RotationPlan } from "../../../src/renderer/serverRotation.ts";

export function planRotation(order: readonly string[], currentId: string, visited: readonly string[]): RotationPlan {
  return goPure("renderer/serverRotation.planRotation", order, currentId, visited);
}

export function recordRotation(
  visited: readonly string[],
  currentId: string,
  plan: readonly string[],
  landedId: string | null
): string[] {
  return goPure("renderer/serverRotation.recordRotation", visited, currentId, plan, landedId);
}
