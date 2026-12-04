// Go-backed stand-in for src/shared/cdnProfile.ts
// (daemon/internal/clientkit/profile/cdn.go).
import { goPure } from "../../goBridge.ts";
import type { CDNProfileBlock, CDNServerInfo } from "../../../src/shared/cdnProfile.ts";

export type { CDNProfileBlock, CDNServerInfo };

export function buildCDNProfile(cdn: CDNServerInfo): CDNProfileBlock {
  return goPure("shared/cdnProfile.buildCDNProfile", cdn);
}

export function buildCDNWSProfile(cdn: CDNServerInfo): CDNProfileBlock | undefined {
  return goPure("shared/cdnProfile.buildCDNWSProfile", cdn);
}
