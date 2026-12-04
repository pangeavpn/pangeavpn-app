// Go-backed stand-in for src/shared/cachedServers.ts (daemon/internal/clientkit/hub/cachedservers.go).
import type { ServerInfo } from "../../../src/shared/ipc.ts";
import { goPure } from "../../goBridge.ts";

export function isCachedServer(value: unknown): value is ServerInfo {
  return goPure("shared/cachedServers.isCachedServer", value);
}

export function restoreCachedServers(stored: unknown): ServerInfo[] {
  return goPure("shared/cachedServers.restoreCachedServers", stored);
}
