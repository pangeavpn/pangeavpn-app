// Go-backed stand-in for src/shared/tectonicProfile.ts
// (daemon/internal/clientkit/profile/tectonic.go).
import { isDeepStrictEqual } from "node:util";
import { goPure } from "../../goBridge.ts";
import type { TectonicHubBlock, TectonicProfileBlock } from "../../../src/shared/tectonicProfile.ts";

export type { TectonicHubBlock, TectonicProfileBlock };

export function splitNode(node: string): { host: string; port?: number } {
  return goPure("shared/tectonicProfile.splitNode", node);
}

export function buildTectonicProfile(
  tectonic: TectonicHubBlock,
  nodeIp: string
): TectonicProfileBlock | undefined {
  const block = goPure<TectonicProfileBlock | undefined>("shared/tectonicProfile.buildTectonicProfile", tectonic, nodeIp);
  if (!block) return block;
  // The TS passes pins, borrowed_sni and shaping through by reference, which
  // JSON cannot carry. Where Go handed back the same contents, hand back the
  // caller's array itself; anything Go changed stays as Go returned it.
  const passedThrough: [keyof TectonicProfileBlock, unknown][] = [
    ["pins", tectonic.pins],
    ["borrowedSni", tectonic.borrowed_sni],
    ["shaping", tectonic.shaping]
  ];
  const restored = block as unknown as Record<string, unknown>;
  for (const [key, original] of passedThrough) {
    if (key in block && isDeepStrictEqual(block[key], original)) restored[key] = original;
  }
  return block;
}

export function tectonicNodeHost(block: TectonicProfileBlock | undefined): string | undefined {
  return goPure("shared/tectonicProfile.tectonicNodeHost", block);
}

export function tectonicNodeHosts(block: TectonicProfileBlock | undefined): string[] {
  return goPure("shared/tectonicProfile.tectonicNodeHosts", block);
}
