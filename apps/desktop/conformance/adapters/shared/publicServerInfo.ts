// Go-backed stand-in for src/shared/publicServerInfo.ts
// (daemon/internal/clientkit/hub/publicserverinfo.go). The server crosses with
// its key order, and the public shape comes back in the order Go built it.
import { goCallSync, toWire } from "../../goBridge.ts";
import type { PublicServerInfo, ServerInfo } from "../../../src/shared/ipc.ts";

export function toPublicServerInfo(server: ServerInfo): PublicServerInfo {
  return goCallSync("shared/publicServerInfo.toPublicServerInfo", [toWire(server)]);
}
