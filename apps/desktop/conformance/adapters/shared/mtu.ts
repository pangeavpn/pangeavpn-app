// Go-backed stand-in for src/shared/mtu.ts (daemon/internal/clientkit/mtu.go).
import { goPure } from "../../goBridge.ts";

const constants = goPure<{ MTU_MIN: number; MTU_MAX: number; MTU_DEFAULT: number }>("shared/mtu.constants");

export const MTU_MIN = constants.MTU_MIN;
export const MTU_MAX = constants.MTU_MAX;
export const MTU_DEFAULT = constants.MTU_DEFAULT;

export function normalizeMtu(value: unknown): number | null {
  return goPure("shared/mtu.normalizeMtu", value);
}

export function normalizeMtuOrDefault(value: unknown): number {
  return goPure("shared/mtu.normalizeMtuOrDefault", value);
}
