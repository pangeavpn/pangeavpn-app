// Go-backed stand-in for src/renderer/dnsPresets.ts (daemon/internal/clientkit/view/dns_presets.go).
import { GoCallError, goPure } from "../../goBridge.ts";

export type { DnsChoice, DnsPreset } from "../../../src/renderer/dnsPresets.ts";
import type { DnsChoice, DnsPreset } from "../../../src/renderer/dnsPresets.ts";

// Go keeps the presets as an ordered list; rebuilt here in that order.
export const DNS_PRESETS = Object.fromEntries(
  goPure<[DnsPreset, string[]][]>("renderer/dnsPresets.constants")
) as Record<DnsPreset, readonly string[]>;

export function dnsChoiceFor(servers: readonly string[]): DnsChoice {
  return goPure("renderer/dnsPresets.dnsChoiceFor", servers);
}

export function dnsServersFor(choice: DnsChoice): string[] | null {
  try {
    return goPure("renderer/dnsPresets.dnsServersFor", choice);
  } catch (error) {
    if (error instanceof GoCallError && error.goError.kind === "TypeError") throw new TypeError(error.message);
    throw error;
  }
}
