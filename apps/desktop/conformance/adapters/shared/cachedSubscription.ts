// Go-backed stand-in for src/shared/cachedSubscription.ts (daemon/internal/clientkit/hub/cachedsubscription.go).
import type { SubscriptionInfo } from "../../../src/shared/ipc.ts";
import { goPure } from "../../goBridge.ts";

export type { CachedSubscription } from "../../../src/shared/cachedSubscription.ts";
import type { CachedSubscription } from "../../../src/shared/cachedSubscription.ts";

export function isSubscriptionInfo(value: unknown): value is SubscriptionInfo {
  return goPure("shared/cachedSubscription.isSubscriptionInfo", value);
}

export function restoreCachedSubscription(stored: unknown): CachedSubscription | null {
  return goPure("shared/cachedSubscription.restoreCachedSubscription", stored);
}

export function cachedEntitlement(cached: CachedSubscription, nowMs: number): boolean {
  return goPure("shared/cachedSubscription.cachedEntitlement", cached, nowMs);
}
