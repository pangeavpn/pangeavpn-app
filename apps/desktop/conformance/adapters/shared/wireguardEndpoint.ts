// Go-backed stand-in for src/shared/wireguardEndpoint.ts
// (daemon/internal/clientkit/profile/wireguard_endpoint.go).
import { goPure } from "../../goBridge.ts";

export interface NodeWireGuardEndpoint {
  endpoint: string;
  host: string;
}

export function parseNodeWireGuardEndpoint(value: unknown): NodeWireGuardEndpoint | null {
  return goPure("shared/wireguardEndpoint.parseNodeWireGuardEndpoint", value);
}

export function directWireGuardEndpoint(
  serverEndpoint: unknown,
  hop: { wireguardPort?: number } | null | undefined,
  entryHost: string
): NodeWireGuardEndpoint | null {
  return goPure("shared/wireguardEndpoint.directWireGuardEndpoint", serverEndpoint, hop, entryHost);
}
