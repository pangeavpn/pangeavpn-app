// Go-backed stand-in for src/shared/frontedEndpoints.ts (daemon/internal/clientkit/hub/fronted.go).
import { goPure } from "../../goBridge.ts";

const constants = goPure<{ DEFAULT_FRONTED_ENDPOINTS: string[] }>("shared/frontedEndpoints.constants");

export const DEFAULT_FRONTED_ENDPOINTS: readonly string[] = constants.DEFAULT_FRONTED_ENDPOINTS;

export function normalizeFrontedEndpoint(value: unknown): string | null {
  return goPure("shared/frontedEndpoints.normalizeFrontedEndpoint", value);
}

export function isFrontedEndpoint(value: unknown): boolean {
  return goPure("shared/frontedEndpoints.isFrontedEndpoint", value);
}

export function restoreFrontedEndpoints(stored: unknown): string[] {
  return goPure("shared/frontedEndpoints.restoreFrontedEndpoints", stored);
}

export function seedFrontedEndpoints(stored: unknown): string[] {
  return goPure("shared/frontedEndpoints.seedFrontedEndpoints", stored);
}

export function mergeFrontedEndpoints(current: readonly string[], advertised: unknown): string[] | null {
  return goPure("shared/frontedEndpoints.mergeFrontedEndpoints", current, advertised);
}

export function promoteFrontedEndpoint(list: readonly string[], index: number): string[] | null {
  return goPure("shared/frontedEndpoints.promoteFrontedEndpoint", list, index);
}
