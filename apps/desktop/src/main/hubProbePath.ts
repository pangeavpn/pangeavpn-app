import type { HubMethod } from "../shared/hubMethods.ts";

/** The hub methods that ride a daemon proxy. */
export type ProxyHubMethod = Extract<HubMethod, "reality" | "shadowsocks">;

/** One fully-specified way to reach the hub, holding no instance state, so a
 *  probe can run against a path the client is not currently using. A proxy path
 *  carries the method and node it runs through, for the log line only. */
export type HubProbePath =
  | { kind: "ip"; ip: string }
  | { kind: "proxy"; method: ProxyHubMethod; node?: string; port: number; username?: string; password?: string }
  | { kind: "fronted"; host: string }
  | { kind: "domain"; host: string };

/** The rung a probe ran on and what it dialled, so a failure line says which one
 *  timed out. Addresses go out as they are: the diagnostics redactor blanks public
 *  ones. Never the proxy's port or credentials. */
export function describeHubProbePath(path: HubProbePath): string {
  switch (path.kind) {
    case "ip":
      return `method=directIp host=${path.ip}`;
    case "proxy":
      return path.node ? `method=${path.method} host=${path.node}` : `method=${path.method}`;
    case "fronted":
      return `method=fronted host=${path.host}`;
    case "domain":
      return `method=normal host=${path.host}`;
  }
}
