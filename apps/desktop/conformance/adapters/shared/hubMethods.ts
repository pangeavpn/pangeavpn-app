// Go-backed stand-in for src/shared/hubMethods.ts (daemon/internal/clientkit/hub/methods.go).
// The types are the original module's; only the functions and constants move to Go.
import { goPure } from "../../goBridge.ts";
import type { HubMethod, HubMethods } from "../../../src/shared/hubMethods.ts";

export type {
  HubMethod,
  HubMethods,
  HubMethodUnavailable,
  HubMethodTestResult,
  HubStatus
} from "../../../src/shared/hubMethods.ts";

const constants = goPure<{
  HUB_METHOD_ORDER: HubMethod[];
  DEFAULT_HUB_METHODS: HubMethods;
  HUB_METHODS_REV: number;
}>("shared/hubMethods.constants");

export const HUB_METHOD_ORDER: readonly HubMethod[] = constants.HUB_METHOD_ORDER;

export const DEFAULT_HUB_METHODS: HubMethods = constants.DEFAULT_HUB_METHODS;

export const HUB_METHODS_REV = constants.HUB_METHODS_REV;

export function isHubMethod(value: unknown): value is HubMethod {
  return goPure("shared/hubMethods.isHubMethod", value);
}

export function enabledHubMethods(methods: HubMethods): HubMethod[] {
  return goPure("shared/hubMethods.enabledHubMethods", methods);
}

export function applyHubMethod(
  current: HubMethods,
  method: HubMethod,
  enabled: boolean
): { methods: HubMethods; applied: boolean } {
  return goPure("shared/hubMethods.applyHubMethod", current, method, enabled);
}

export function normalizeHubMethods(raw: unknown): HubMethods {
  return goPure("shared/hubMethods.normalizeHubMethods", raw);
}

export function persistableHubMethods(methods: HubMethods): Record<string, unknown> {
  return goPure("shared/hubMethods.persistableHubMethods", methods);
}
