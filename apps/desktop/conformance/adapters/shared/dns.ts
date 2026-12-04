// Go-backed stand-in for src/shared/dns.ts (daemon/internal/clientkit/dns.go).
import { goPure } from "../../goBridge.ts";

export function normalizeCustomDns(value: unknown): string[] | null {
  return goPure("shared/dns.normalizeCustomDns", value);
}

export function resolveWireGuardDns(
  serverDns: string,
  customDns: readonly string[] | null
): { servers: string[]; configValue: string } {
  return goPure("shared/dns.resolveWireGuardDns", serverDns, customDns);
}
