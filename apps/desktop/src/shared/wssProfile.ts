import { isIpLiteral } from "./ipLiteral.ts";

/** The hub's wss block: VMess over a WebSocket over TLS straight to the node, no CDN.
 *  remoteHost is the node's address; serverName its own hostname, whose public
 *  certificate carries the session through networks that inspect TLS. */
export interface WSSServerInfo {
  remoteHost: string;
  remotePort?: number;
  serverName: string;
  path: string;
  uuid: string;
  /** Absent or "" sends the WebSocket client's own, Go-http-client/1.1; "chrome" a browser's upgrade headers; else verbatim. */
  userAgent?: string;
  /** Other names the node holds a certificate for; only the survey asks about them. */
  altServerNames?: string[];
}

/** Daemon-facing block, state.WSSProfile on the Go side. targetHost/targetPort are the
 *  daemon's to set under a hop; the hub never names them. */
export interface WSSProfileBlock {
  localPort: number;
  remoteHost: string;
  remotePort: number;
  uuid: string;
  serverName: string;
  path: string;
  userAgent?: string;
  targetHost?: string;
  targetPort?: number;
}

/** Undefined unless the block can be dialled as given, so the picker and the
 *  profile agree on which nodes offer wss. */
export function buildWSSProfile(wss: WSSServerInfo | null | undefined): WSSProfileBlock | undefined {
  if (!wss || typeof wss !== "object") return undefined;
  // An address only: resolving the node's name outside the tunnel tells the network
  // which server this is, and an engaged Lockdown lock blocks the lookup anyway.
  const remoteHost = typeof wss.remoteHost === "string" ? wss.remoteHost.trim() : "";
  if (!isIpLiteral(remoteHost)) return undefined;
  // The node's certificate is issued to its name; an address here fails verification.
  const serverName = typeof wss.serverName === "string" ? wss.serverName.trim() : "";
  if (!serverName || isIpLiteral(serverName)) return undefined;
  const uuid = typeof wss.uuid === "string" ? wss.uuid.trim() : "";
  if (!uuid) return undefined;
  const path = typeof wss.path === "string" ? wss.path.trim() : "";
  const userAgent = typeof wss.userAgent === "string" && wss.userAgent.trim() ? wss.userAgent : undefined;
  return {
    localPort: 0,
    remoteHost,
    remotePort: wss.remotePort || 443,
    uuid,
    serverName,
    path: path || "/",
    ...(userAgent ? { userAgent } : {})
  };
}
