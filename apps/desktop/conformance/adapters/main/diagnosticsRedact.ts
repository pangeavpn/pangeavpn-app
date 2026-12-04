// Go-backed stand-in for src/main/diagnosticsRedact.ts (daemon/desktopcore/diag/redact.go).
import { goPure } from "../../goBridge.ts";

export function isKeptIpv4(value: string): boolean {
  return goPure("main/diagnosticsRedact.isKeptIpv4", value);
}

export function isKeptIpv6(value: string): boolean {
  return goPure("main/diagnosticsRedact.isKeptIpv6", value);
}

/** Without homeDir, Go uses the current user's home, as the TS default does. */
export function redactDiagnostics(text: string, homeDir?: string): string {
  return homeDir === undefined
    ? goPure("main/diagnosticsRedact.redactDiagnostics", text)
    : goPure("main/diagnosticsRedact.redactDiagnostics", text, homeDir);
}
