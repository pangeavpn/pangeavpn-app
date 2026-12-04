// Go-backed stand-in for src/shared/anytlsProfile.ts
// (daemon/internal/clientkit/profile/anytls.go).
import { goPure } from "../../goBridge.ts";
import type { AnyTLSProfileBlock, AnyTLSServerInfo } from "../../../src/shared/anytlsProfile.ts";

export type { AnyTLSProfileBlock, AnyTLSServerInfo };

export function buildAnyTLSProfile(anytls: AnyTLSServerInfo, nodeIp: string): AnyTLSProfileBlock {
  return goPure("shared/anytlsProfile.buildAnyTLSProfile", anytls, nodeIp);
}
