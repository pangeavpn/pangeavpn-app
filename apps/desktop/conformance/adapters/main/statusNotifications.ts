// Go-backed stand-in for src/main/statusNotifications.ts (daemon/desktopcore/app/statusnotifications.go).
import type { StatusNotificationKind, StatusSnapshot } from "../../../src/main/statusNotifications.ts";
import { goPure } from "../../goBridge.ts";

export type { StatusNotificationKind, StatusSnapshot } from "../../../src/main/statusNotifications.ts";

export function statusNotificationKind(prev: StatusSnapshot | null, next: StatusSnapshot): StatusNotificationKind | null {
  return goPure("main/statusNotifications.statusNotificationKind", prev, next);
}
