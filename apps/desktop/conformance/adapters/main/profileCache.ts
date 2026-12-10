// Go-backed stand-in for src/main/profileCache.ts
// (daemon/desktopcore/store/profilecache.go). Records keep their key order
// across the bridge (the Go side decodes arguments in order), and
// commitProfileSet comes back as indices so the caller gets its own objects.
import type {
  FingerprintInput,
  ProfileRecord,
  ProfileRecords
} from "../../../src/main/profileCache.ts";
import type { ServerInfo } from "../../../src/shared/ipc.ts";
import { goCallSync, goPure, toWire } from "../../goBridge.ts";

export type { FingerprintInput, ProfileRecord, ProfileRecords };

const constants = goPure<{ PROFILE_TTL_MS: number; MAX_CACHED_PROFILES: number }>("main/profileCache.constants");
export const PROFILE_TTL_MS = constants.PROFILE_TTL_MS;
export const MAX_CACHED_PROFILES = constants.MAX_CACHED_PROFILES;

function ordered<T>(fn: string, ...args: unknown[]): T {
  return goCallSync<T>(`main/profileCache.${fn}`, args.map(toWire));
}

export function profileFingerprint(input: FingerprintInput): string {
  return ordered("profileFingerprint", input);
}

export function fingerprintedServer(server: ServerInfo | null): unknown {
  return ordered("fingerprintedServer", server);
}

export function parseProfileRecords(stored: unknown): ProfileRecords {
  return ordered("parseProfileRecords", stored);
}

export function isReusable(record: ProfileRecord | undefined, fingerprint: string, now: number): boolean {
  return ordered("isReusable", record, fingerprint, now);
}

export function isLatestProvision(records: ProfileRecords, profileId: string): boolean {
  return ordered("isLatestProvision", records, profileId);
}

export function recordProvision(records: ProfileRecords, profileId: string, record: ProfileRecord): ProfileRecords {
  return ordered("recordProvision", records, profileId, record);
}

export function forgetProfile(records: ProfileRecords, profileId: string): ProfileRecords {
  return ordered("forgetProfile", records, profileId);
}

export function dropExpired(records: ProfileRecords, now: number): ProfileRecords {
  return ordered("dropExpired", records, now);
}

export function retainOnly(records: ProfileRecords, profileIds: readonly string[]): ProfileRecords {
  return ordered("retainOnly", records, profileIds);
}

export function commitProfileSet<T extends { id: string }>(
  profiles: readonly T[],
  winner: T,
  reusableIds: readonly string[]
): T[] {
  const kept = ordered<number[]>("commitProfileSet", profiles, winner, reusableIds);
  return kept.map((i) => (i === profiles.length ? winner : profiles[i]));
}

export function profileIdFor(serverId: string, entryServerId: string | null): string {
  return goPure("main/profileCache.profileIdFor", serverId, entryServerId);
}

export function serverIdForProfile(profileId: string): string | null {
  return goPure("main/profileCache.serverIdForProfile", profileId);
}
