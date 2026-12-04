// Go-backed stand-in for src/renderer/multihop.ts (daemon/internal/clientkit/view/multihop.go).
// Go returns indices into `servers`, so these hand back the caller's own objects.
import { goPure } from "../../goBridge.ts";

export function entryCandidates(servers: readonly ServerInfo[], exitServerId: string): ServerInfo[] {
  return goPure<number[]>("renderer/multihop.entryCandidates", servers, exitServerId).map((index) => servers[index]);
}

export function resolveEntry(
  servers: readonly ServerInfo[],
  exitServerId: string,
  chosenEntryId: string | null
): ServerInfo | null {
  const index = goPure<number | null>("renderer/multihop.resolveEntry", servers, exitServerId, chosenEntryId);
  return index === null ? null : servers[index];
}
