// Go-backed stand-in for src/shared/hubRealityCreds.ts (daemon/internal/clientkit/hub/reality.go).
import type { CredKind } from "../../../src/shared/hubCredList.ts";
import type { HubRealityCreds } from "../../../src/shared/hubRealityCreds.ts";
import { goPure } from "../../goBridge.ts";

export type { HubRealityCreds } from "../../../src/shared/hubRealityCreds.ts";

export const DEFAULT_HUB_REALITY: readonly Readonly<HubRealityCreds>[] = goPure<{
  DEFAULT_HUB_REALITY: HubRealityCreds[];
}>("shared/hubRealityCreds.constants").DEFAULT_HUB_REALITY;

export function isHubRealityCreds(value: unknown): value is HubRealityCreds {
  return goPure("shared/hubRealityCreds.isHubRealityCreds", value);
}

export function sameHubReality(a: HubRealityCreds, b: HubRealityCreds): boolean {
  return goPure("shared/hubRealityCreds.sameHubReality", a, b);
}

// Tagged with the Go kind's name, so hubCredList's adapter sends it to Go.
export const REALITY_CREDS: CredKind<HubRealityCreds> = Object.assign(
  {
    isValid: isHubRealityCreds,
    normalize: (candidate: HubRealityCreds): HubRealityCreds => goPure("shared/hubRealityCreds.normalize", candidate),
    same: sameHubReality
  },
  { [Symbol.for("pangea.conformance.goCredKind")]: "reality" }
);

export const restoreRealityCreds = (stored: unknown): HubRealityCreds[] =>
  goPure("shared/hubRealityCreds.restoreRealityCreds", stored);

export const seedRealityCreds = (stored: unknown): HubRealityCreds[] =>
  goPure("shared/hubRealityCreds.seedRealityCreds", stored);
