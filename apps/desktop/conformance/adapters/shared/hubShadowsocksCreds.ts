// Go-backed stand-in for src/shared/hubShadowsocksCreds.ts (daemon/internal/clientkit/hub/shadowsocks.go).
import type { HubShadowsocksCreds } from "../../../src/shared/hubShadowsocksCreds.ts";
import { goPure } from "../../goBridge.ts";
import { firstWorking } from "./hubCredList.ts";

export type { HubShadowsocksCreds } from "../../../src/shared/hubShadowsocksCreds.ts";

export const DEFAULT_HUB_SHADOWSOCKS: readonly Readonly<HubShadowsocksCreds>[] = goPure<{
  DEFAULT_HUB_SHADOWSOCKS: HubShadowsocksCreds[];
}>("shared/hubShadowsocksCreds.constants").DEFAULT_HUB_SHADOWSOCKS;

export function isHubShadowsocksCreds(value: unknown): value is HubShadowsocksCreds {
  return goPure("shared/hubShadowsocksCreds.isHubShadowsocksCreds", value);
}

export function sameHubShadowsocks(a: HubShadowsocksCreds, b: HubShadowsocksCreds): boolean {
  return goPure("shared/hubShadowsocksCreds.sameHubShadowsocks", a, b);
}

export const mergeAdvertisedCreds = (current: readonly HubShadowsocksCreds[], advertised: unknown[]): HubShadowsocksCreds[] | null =>
  goPure("shared/hubShadowsocksCreds.mergeAdvertisedCreds", current, advertised);

export const promoteCreds = (list: readonly HubShadowsocksCreds[], index: number): HubShadowsocksCreds[] | null =>
  goPure("shared/hubShadowsocksCreds.promoteCreds", list, index);

// As in the TS: firstWorking, here the Go-backed one.
export const firstWorkingCreds = <T>(
  list: readonly HubShadowsocksCreds[],
  attempt: (creds: HubShadowsocksCreds, index: number) => Promise<T | null>,
  onError?: (err: unknown, index: number) => void
) => firstWorking(list, attempt, onError);

export const restoreCachedCreds = (stored: unknown): HubShadowsocksCreds[] =>
  goPure("shared/hubShadowsocksCreds.restoreCachedCreds", stored);

export const seedCachedCreds = (stored: unknown): HubShadowsocksCreds[] =>
  goPure("shared/hubShadowsocksCreds.seedCachedCreds", stored);
