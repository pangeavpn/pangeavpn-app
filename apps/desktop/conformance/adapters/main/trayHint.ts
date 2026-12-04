// Go-backed stand-in for src/main/trayHint.ts (daemon/internal/clientkit/view/tray_hint.go).
import { goPure } from "../../goBridge.ts";

export type { TrayHintBodyKey, TrayHintConditions } from "../../../src/main/trayHint.ts";
import type { TrayHintBodyKey, TrayHintConditions } from "../../../src/main/trayHint.ts";

export function shouldShowTrayHint(conditions: TrayHintConditions): boolean {
  return goPure("main/trayHint.shouldShowTrayHint", conditions);
}

export function trayHintBodyKey(platform: NodeJS.Platform): TrayHintBodyKey {
  return goPure("main/trayHint.trayHintBodyKey", platform);
}
