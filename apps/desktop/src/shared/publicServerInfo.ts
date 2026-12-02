import type { PublicServerInfo, ServerInfo } from "./ipc.ts";
import { buildWSSProfile } from "./wssProfile.ts";

// Out of ipc.ts: the renderer type-checks that file, so it takes no runtime imports.

/** Strips per-node transport credentials before a server list crosses into the renderer. */
export function toPublicServerInfo(server: ServerInfo): PublicServerInfo {
  return {
    id: server.id,
    name: server.name,
    region: server.region,
    country: server.country,
    load: server.load,
    multihop: server.multihop === true,
    naive: Boolean(server.naive),
    reality: Boolean(server.reality),
    hysteria2: Boolean(server.hysteria2),
    shadowsocks: Boolean(server.shadowsocks),
    anytls: Boolean(server.anytls),
    tuic: Boolean(server.tuic),
    // Only a block the profile would carry, so the picker never offers a dead wss.
    wss: buildWSSProfile(server.wss) !== undefined,
    cdn: Boolean(server.cdn),
    cdnws: Boolean(server.cdn?.vmess?.uuid),
    snowflake: Boolean(server.snowflake)
  };
}
