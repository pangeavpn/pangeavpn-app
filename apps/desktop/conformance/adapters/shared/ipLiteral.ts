// Go-backed stand-in for src/shared/ipLiteral.ts (daemon/internal/clientkit/iplit.go).
import { goPure } from "../../goBridge.ts";

export function isIPv4Literal(host: string): boolean {
  return goPure("shared/ipLiteral.isIPv4Literal", host);
}

export function isIPv6Literal(host: string): boolean {
  return goPure("shared/ipLiteral.isIPv6Literal", host);
}

export function isIpLiteral(host: string): boolean {
  return goPure("shared/ipLiteral.isIpLiteral", host);
}
