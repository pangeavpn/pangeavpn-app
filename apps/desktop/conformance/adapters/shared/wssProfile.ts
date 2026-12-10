// Go-backed stand-in for src/shared/wssProfile.ts
// (daemon/internal/clientkit/profile/wss.go).
import { goPure } from "../../goBridge.ts";
import type { WSSProfileBlock, WSSServerInfo } from "../../../src/shared/wssProfile.ts";

export type { WSSProfileBlock, WSSServerInfo };

export function buildWSSProfile(wss: WSSServerInfo | null | undefined): WSSProfileBlock | undefined {
  return goPure("shared/wssProfile.buildWSSProfile", wss);
}
