// Go-backed stand-in for src/renderer/regions.ts (daemon/internal/clientkit/view/regions.go).
// Go returns regions and nodes as indices into what was passed in, so these
// functions hand back the caller's own objects, as the TS did.
import { goPure } from "../../goBridge.ts";

export type { Region } from "../../../src/renderer/regions.ts";
import type { Region } from "../../../src/renderer/regions.ts";

export function regionKeyOf(server: { id: string }): string {
  return goPure("renderer/regions.regionKeyOf", server);
}

/** Groups servers into regions, preserving the order they first appear in. */
export function groupRegions(servers: readonly ServerInfo[]): Region[] {
  const regions = goPure<{ key: string; name: string; country: string; nodes: number[] }[]>(
    "renderer/regions.groupRegions",
    servers
  );
  return regions.map(({ key, name, country, nodes }) => ({
    key,
    name,
    country,
    nodes: nodes.map((index) => servers[index])
  }));
}

export function pickNode(region: Region): ServerInfo {
  const index = goPure<number | null>("renderer/regions.pickNode", region);
  return (index === null ? undefined : region.nodes[index]) as ServerInfo;
}

export function loadOf(server: ServerInfo): number {
  return goPure("renderer/regions.loadOf", server);
}

export function regionLoad(region: Region): number | null {
  return goPure("renderer/regions.regionLoad", region);
}

export function findRegion(regions: readonly Region[], key: string): Region | undefined {
  const index = goPure<number | undefined>("renderer/regions.findRegion", regions, key);
  return index === undefined ? undefined : regions[index];
}

export function regionOfServer(regions: readonly Region[], serverId: string): Region | undefined {
  const index = goPure<number | undefined>("renderer/regions.regionOfServer", regions, serverId);
  return index === undefined ? undefined : regions[index];
}

export function buildServerRetryOrder(servers: readonly ServerInfo[], initialServerId: string): string[] {
  return goPure("renderer/regions.buildServerRetryOrder", servers, initialServerId);
}

export function orderByRecent(regions: readonly Region[], recent: readonly string[]): Region[] {
  return goPure<number[]>("renderer/regions.orderByRecent", regions, recent).map((index) => regions[index]);
}

export function promoteRecent(recent: readonly string[], key: string, limit?: number): string[] {
  return goPure("renderer/regions.promoteRecent", recent, key, limit);
}
