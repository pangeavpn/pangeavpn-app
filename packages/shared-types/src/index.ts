import { z } from "zod";

export const DaemonStateSchema = z.enum([
  "DISCONNECTED",
  "CONNECTING",
  "CONNECTED",
  "DISCONNECTING",
  "ERROR"
]);

export const LogLevelSchema = z.enum(["info", "warn", "error", "debug"]);
export const LogSourceSchema = z.enum([
  "daemon",
  "tectonic",
  "cloak",
  "naive",
  "shadowsocks",
  "anytls",
  "tuic",
  "wss",
  "cdn",
  "cdnws",
  "snowflake",
  "wireguard"
]);

export const CloakProfileSchema = z.object({
  localPort: z.number().int().positive(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  uid: z.string().min(1),
  publicKey: z.string().min(1),
  encryptionMethod: z.string().min(1),
  password: z.string(),
  // Optional cover SNI advertised by the hub (daemon defaults to www.microsoft.com when absent).
  serverName: z.string().optional()
});

export const NaiveProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  username: z.string().min(1),
  password: z.string(),
  serverName: z.string().optional()
});

export const RealityProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  uuid: z.string().min(1),
  publicKey: z.string().min(1),
  shortId: z.string().min(1),
  flow: z.string().optional(),
  serverName: z.string().optional(),
  targetPort: z.number().int().positive().optional()
});

export const Hysteria2ProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  serverName: z.string().optional(),
  password: z.string(),
  obfsPassword: z.string(),
  upMbps: z.number().int().nonnegative().optional(),
  downMbps: z.number().int().nonnegative().optional(),
  insecure: z.boolean().optional(),
  pinSha256: z.string().optional(),
  remotePorts: z.array(z.string()).optional()
});

export const ShadowsocksProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  method: z.string().min(1),
  password: z.string().min(1),
  // Where the SS server relays decoded packets (the node's WireGuard
  // listener); hub-configurable because the node's ACL scopes it.
  targetHost: z.string().optional(),
  targetPort: z.number().int().positive().optional(),
  udpOverTcp: z.boolean().optional()
});

export const AnyTLSProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  password: z.string().min(1),
  // SNI presented during the handshake and the name the certificate is
  // verified against; the daemon falls back to remoteHost when absent.
  serverName: z.string().optional(),
  insecure: z.boolean().optional(),
  // Base64 SPKI SHA-256 pin; required by the daemon whenever insecure is set.
  pinSha256: z.string().optional(),
  // Where the AnyTLS server relays decoded packets (the node's WireGuard
  // listener); hub-configurable because the node's ACL scopes it.
  targetHost: z.string().optional(),
  targetPort: z.number().int().positive().optional()
});

export const TUICProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  uuid: z.string().min(1),
  password: z.string().min(1),
  serverName: z.string().optional(),
  insecure: z.boolean().optional(),
  pinSha256: z.string().optional(),
  targetHost: z.string().optional(),
  targetPort: z.number().int().positive().optional()
});

// node is always "ip:port"; keyId/deviceKey are the hub's per-device credential, base64.
export const TectonicProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  node: z.string().min(1),
  // More addresses of the same node; lanes spread one per address.
  nodes: z.array(z.string()).optional(),
  coverDomain: z.string().optional(),
  keyId: z.string().min(1),
  deviceKey: z.string().min(1),
  pins: z.array(z.string()).optional(),
  borrowedSni: z.array(z.string()).optional(),
  cdn: z
    .object({ host: z.string().min(1), path: z.string(), edge: z.string().optional() })
    .optional(),
  // Hub shaping profiles, passed through untouched.
  shaping: z.array(z.unknown()).optional(),
  sniMode: z.string().optional(),
  sni: z.string().optional()
});

// VMess over a WebSocket over TLS straight to the node: remoteHost is the node's address
// literal, so the dial needs no lookup, and serverName its own hostname. userAgent absent
// sends the WebSocket client's own (Go-http-client/1.1), "chrome" a browser's upgrade
// headers, anything else verbatim. The daemon sets targetHost/targetPort under a hop.
export const WSSProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  uuid: z.string().min(1),
  serverName: z.string().min(1),
  path: z.string().optional(),
  userAgent: z.string().optional(),
  targetHost: z.string().optional(),
  targetPort: z.number().int().positive().optional()
});

// remoteHost is a CDN edge, never the node; serverName is the CDN-proxied hostname. The
// same shape carries both CDN transports: VLESS as `cdn`, VMess over a WebSocket as `cdnws`.
export const CDNProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  remoteHost: z.string().min(1),
  remotePort: z.number().int().positive(),
  uuid: z.string().min(1),
  serverName: z.string().min(1),
  path: z.string().optional(),
  targetHost: z.string().optional(),
  targetPort: z.number().int().positive().optional(),
  echConfig: z.string().optional()
});

export const SnowflakeProfileSchema = z.object({
  localPort: z.number().int().nonnegative(),
  brokerURL: z.string().min(1),
  fronts: z.array(z.string()).optional(),
  ampCacheUrl: z.string().optional(),
  iceServers: z.array(z.string()).optional(),
  bridgeFingerprint: z.string().min(1),
  keepLocalAddresses: z.boolean().optional()
});

export const WireGuardProfileSchema = z.object({
  configText: z.string(),
  tunnelName: z.string().min(1),
  dns: z.array(z.string()),
  bypassHosts: z.array(z.string()).optional(),
  /** Routes `bypassHosts` (the hub) through the tunnel instead of around it. */
  hubInTunnel: z.boolean().optional(),
  /**
   * The node's own WireGuard listener as host:port. `configText` always points
   * at a loopback transport bridge instead, so this is what the daemon rewrites
   * the Endpoint line to when the user picks plain WireGuard. Absent means that
   * method is unavailable for this profile.
   */
  directEndpoint: z.string().optional()
});

/**
 * Present only on a multihop profile: the transport terminates on an entry
 * node that relays WireGuard to the exit node holding the peer. The selectors
 * differ because the wire protocols do, and every one is issued by the hub —
 * the client never derives them from a node ordering it should not know.
 */
export const HopProfileSchema = z.object({
  singBoxPort: z.number().int().positive(),
  cloakProxyMethod: z.string().min(1),
  naiveBridgePort: z.number().int().positive().optional(),
  // The entry's public relay port for direct-WireGuard multihop; absent means
  // direct mode isn't offered for this hop, only the obfuscation transports.
  wireguardPort: z.number().int().positive().optional(),
  entryRegion: z.string().min(1),
  exitRegion: z.string().min(1)
});

export const ProfileSchema = z.object({
  id: z.string().min(1),
  name: z.string().min(1),
  cloak: CloakProfileSchema,
  hop: HopProfileSchema.optional(),
  /**
   * Every transport endpoint of this profile's node as a raw IP, straight from
   * the hub. The daemon permits these through the kill switch and routes them
   * outside the tunnel without a DNS lookup — which matters because an engaged
   * Lockdown lock blocks DNS, so a hostname permit can never be resolved behind
   * it and every transport but Cloak would be blocked by our own kill switch.
   */
  transportEndpointIPs: z.array(z.string()).optional(),
  /** Nodes whose hub proxies may carry hub traffic, as raw IPs. The kill switch
   *  lets one out only while a hub proxy to it is running. */
  controlPlaneHosts: z.array(z.string()).optional(),
  naive: NaiveProfileSchema.optional(),
  reality: RealityProfileSchema.optional(),
  hysteria2: Hysteria2ProfileSchema.optional(),
  shadowsocks: ShadowsocksProfileSchema.optional(),
  anytls: AnyTLSProfileSchema.optional(),
  tuic: TUICProfileSchema.optional(),
  tectonic: TectonicProfileSchema.optional(),
  wss: WSSProfileSchema.optional(),
  cdn: CDNProfileSchema.optional(),
  cdnws: CDNProfileSchema.optional(),
  snowflake: SnowflakeProfileSchema.optional(),
  wireguard: WireGuardProfileSchema
});

export const AppConfigSchema = z.object({
  profiles: z.array(ProfileSchema).default([])
});

export const StatusResponseSchema = z.object({
  state: DaemonStateSchema,
  detail: z.string(),
  activeTransport: z
    .enum(["tectonic", "cloak", "naive", "reality", "hysteria2", "shadowsocks", "anytls", "tuic", "wss", "cdn", "cdnws", "snowflake", "wireguard", ""])
    .default(""),
  connectingTransport: z
    .enum(["tectonic", "cloak", "naive", "reality", "hysteria2", "shadowsocks", "anytls", "tuic", "wss", "cdn", "cdnws", "snowflake", "wireguard", ""])
    .default(""),
  cloak: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  naive: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  reality: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  hysteria2: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  shadowsocks: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  anytls: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  tuic: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  tectonic: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  // Defaulted: a daemon from before wss sends no wss block.
  // interceptor names the issuer when a TLS-inspecting filter the user trusts carries the
  // session (wss and the CDN routes accept one); the app shows a notice.
  wss: z
    .object({
      running: z.boolean(),
      pid: z.number().nullable(),
      interceptor: z.string().optional()
    })
    .default({ running: false, pid: null }),
  cdn: z.object({
    running: z.boolean(),
    pid: z.number().nullable(),
    interceptor: z.string().optional()
  }),
  // Defaulted: a daemon from before the split sends no cdnws block.
  cdnws: z
    .object({
      running: z.boolean(),
      pid: z.number().nullable(),
      interceptor: z.string().optional()
    })
    .default({ running: false, pid: null }),
  snowflake: z.object({
    running: z.boolean(),
    pid: z.number().nullable()
  }),
  wireguard: z.object({
    running: z.boolean(),
    detail: z.string(),
    bytesIn: z.number().default(0),
    bytesOut: z.number().default(0),
    // Connection readiness gates on this; older daemons omit it.
    lastHandshakeUnix: z.number().optional(),
    // Every peer carries an ML-KEM-derived pre-shared key. Older daemons omit it.
    postQuantum: z.boolean().default(false)
  }),
  killSwitchActive: z.boolean().default(false),
  // An ERROR the daemon is still retrying by itself, after a session dropped
  // on its own. Older daemons omit it.
  reconnecting: z.boolean().default(false),
  // A live session whose every transport stopped getting traffic through this
  // server; the client answers by rotating servers. Older daemons omit it.
  transportsExhausted: z.boolean().default(false),
  // The OS reports no internet (link physically down) while a session is
  // intended; the client shows "no internet" and holds. Older daemons omit it.
  offline: z.boolean().default(false),
  // The profile the session runs on. Older daemons omit it; the desktop's main
  // process derives serverId from it for the renderer.
  profileId: z.string().optional(),
  serverId: z.string().optional(),
  // Split tunnelling, as counts only (GET /split-tunnel has the lists). Absent from
  // daemons without it.
  splitTunnel: z
    .object({
      enabled: z.boolean(),
      appCount: z.number().default(0),
      cidrCount: z.number().default(0),
      appsActive: z.boolean().default(false),
      bypassFlows: z.number().default(0),
      pending: z.boolean().default(false),
      unavailableReason: z.string().default(""),
      cidrsDropped: z.boolean().optional()
    })
    .optional(),
  // Set while the user's own Tailscale network overrides DNS servers, so that website lookups go to
  // the server it chose. Absent otherwise, and where the daemon can't tell.
  tailscaleDns: z.boolean().optional()
});

export const ConnectRequestSchema = z.object({
  profileId: z.string().min(1),
  // "wireguard" is the direct method: no transport, straight to the node. Only
  // ever set when the user asks for it — the daemon's auto cascade never picks it.
  preferredTransport: z
    .enum(["tectonic", "cloak", "naive", "reality", "hysteria2", "shadowsocks", "anytls", "tuic", "wss", "cdn", "cdnws", "snowflake", "wireguard"])
    .optional(),
  allowLAN: z.boolean().optional(),
  lockdown: z.boolean().optional()
});

export const OkResponseSchema = z.object({
  ok: z.boolean()
});

export const LogEntrySchema = z.object({
  ts: z.number().int(),
  level: LogLevelSchema,
  source: LogSourceSchema,
  msg: z.string()
});

export const LogsResponseSchema = z.array(LogEntrySchema);

export const ConfigResponseSchema = z.object({
  profiles: z.array(ProfileSchema)
});

export const ConfigUpdateRequestSchema = z.object({
  profiles: z.array(ProfileSchema)
});

export type DaemonState = z.infer<typeof DaemonStateSchema>;
export type LogLevel = z.infer<typeof LogLevelSchema>;
export type LogSource = z.infer<typeof LogSourceSchema>;

export type CloakProfile = z.infer<typeof CloakProfileSchema>;
export type NaiveProfile = z.infer<typeof NaiveProfileSchema>;
export type RealityProfile = z.infer<typeof RealityProfileSchema>;
export type Hysteria2Profile = z.infer<typeof Hysteria2ProfileSchema>;
export type ShadowsocksProfile = z.infer<typeof ShadowsocksProfileSchema>;
export type AnyTLSProfile = z.infer<typeof AnyTLSProfileSchema>;
export type TUICProfile = z.infer<typeof TUICProfileSchema>;
export type TectonicProfile = z.infer<typeof TectonicProfileSchema>;
export type WSSProfile = z.infer<typeof WSSProfileSchema>;
export type CDNProfile = z.infer<typeof CDNProfileSchema>;
export type SnowflakeProfile = z.infer<typeof SnowflakeProfileSchema>;
export type WireGuardProfile = z.infer<typeof WireGuardProfileSchema>;
export type Profile = z.infer<typeof ProfileSchema>;
export type AppConfig = z.infer<typeof AppConfigSchema>;

export type StatusResponse = z.infer<typeof StatusResponseSchema>;
export type ConnectRequest = z.infer<typeof ConnectRequestSchema>;
export type OkResponse = z.infer<typeof OkResponseSchema>;
export type LogEntry = z.infer<typeof LogEntrySchema>;
export type LogsResponse = z.infer<typeof LogsResponseSchema>;
export type ConfigResponse = z.infer<typeof ConfigResponseSchema>;
export type ConfigUpdateRequest = z.infer<typeof ConfigUpdateRequestSchema>;
