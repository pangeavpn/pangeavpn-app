// Go-backed stand-in for src/shared/multihop.ts
// (daemon/internal/clientkit/profile/multihop.go).
import { GoCallError, goPure } from "../../goBridge.ts";
import type { HopServer, MultihopPrefs } from "../../../src/shared/multihop.ts";

export type { HopServer, MultihopPrefs };

export const regionKeyOf = (serverId: string): string => goPure("shared/multihop.regionKeyOf", serverId);

export function normalizeMultihopPrefs(value: unknown): MultihopPrefs {
  return goPure("shared/multihop.normalizeMultihopPrefs", value);
}

export function normalizeEntryServer(value: unknown): string | null {
  try {
    return goPure("shared/multihop.normalizeEntryServer", value);
  } catch (error) {
    // The TS throws a plain Error; Go's message is the same text.
    if (error instanceof GoCallError) throw new Error(error.message);
    throw error;
  }
}

// Go picks indices into `servers`, so these return the caller's own objects.
export function entryCandidates<T extends HopServer>(servers: readonly T[], exitServerId: string): T[] {
  return goPure<number[]>("shared/multihop.entryCandidates", servers, exitServerId).map((i) => servers[i]);
}

export function resolveEntry<T extends HopServer>(
  servers: readonly T[],
  exitServerId: string,
  chosenEntryId: string | null
): T | null {
  const index = goPure<number | null>("shared/multihop.resolveEntry", servers, exitServerId, chosenEntryId);
  return index === null ? null : servers[index];
}
