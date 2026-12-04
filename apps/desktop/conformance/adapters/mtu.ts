// Go-backed stand-in for src/shared/mtu.ts (daemon/internal/clientkit/mtu.go).
import { goPure } from "../goBridge.ts";

const constants = goPure<{ MTU_MIN: number; MTU_MAX: number; MTU_DEFAULT: number }>("mtu.constants");

export const MTU_MIN = constants.MTU_MIN;
export const MTU_MAX = constants.MTU_MAX;
export const MTU_DEFAULT = constants.MTU_DEFAULT;

export function normalizeMtu(value: unknown): number | null {
  return goPure("mtu.normalizeMtu", value);
}

export function normalizeMtuOrDefault(value: unknown): number {
  return goPure("mtu.normalizeMtuOrDefault", value);
}
