import type { ServerInfo } from "./ipc.ts";
import { buildCDNProfile, buildCDNWSProfile } from "./cdnProfile.ts";
import { buildWSSProfile } from "./wssProfile.ts";

/** One name for the daemon's POST /diagnostics/survey (survey.Target in Go). */
export interface SurveyTarget {
  label: string;
  dial: string;
  port: number;
  serverName: string;
  /** Where the route sends its upgrade; the daemon never reports it. */
  path?: string;
  /** A real WebSocket key, as the VMess routes send; HTTPUpgrade servers 404 one. */
  websocket?: boolean;
}

/** The daemon refuses more: each name costs up to three TLS handshakes. */
export const SURVEY_MAX_TARGETS = 16;

/** A neutral site on the same CDN edge. Asked beside our own name, it tells a refusal of
 *  our name (a category) from a refusal of the CDN itself. */
export const CDN_CONTROL_NAME = "www.cloudflare.com";

export interface SurveyGroup {
  serverId: string;
  targets: SurveyTarget[];
}

/** Every route of one server that a filter could single out by name, built from the same
 *  blocks the profile is, so the survey asks about exactly what the transports dial. */
export function serverSurveyTargets(server: ServerInfo, withControl = true): SurveyTarget[] {
  const out: SurveyTarget[] = [];
  const wss = buildWSSProfile(server.wss);
  if (wss) {
    const route = { dial: wss.remoteHost, port: wss.remotePort, path: wss.path, websocket: true };
    out.push({ label: "wss", serverName: wss.serverName, ...route });
    altServerNames(server.wss?.altServerNames, wss.serverName).forEach((name, i) => {
      out.push({ label: `wss-alt${i + 1}`, serverName: name, ...route });
    });
  }
  if (server.cdn) {
    const cdn = buildCDNProfile(server.cdn);
    if (cdn.remoteHost && cdn.serverName) {
      out.push({ label: "cdn", dial: cdn.remoteHost, port: cdn.remotePort, serverName: cdn.serverName, path: cdn.path });
      const cdnws = buildCDNWSProfile(server.cdn);
      if (cdnws?.serverName) {
        out.push({ label: "cdnws", dial: cdnws.remoteHost, port: cdnws.remotePort, serverName: cdnws.serverName, path: cdnws.path, websocket: true });
      }
      if (withControl) {
        out.push({ label: "cdn-control", dial: cdn.remoteHost, port: 443, serverName: CDN_CONTROL_NAME, websocket: true });
      }
    }
  }
  return out;
}

const HOSTNAME = /^(?=.{1,253}$)(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$/i;

function altServerNames(names: unknown, primary: string): string[] {
  if (!Array.isArray(names)) return [];
  const out: string[] = [];
  for (const name of names) {
    const host = typeof name === "string" ? name.trim().toLowerCase() : "";
    if (HOSTNAME.test(host) && host !== primary.toLowerCase() && !out.includes(host)) out.push(host);
  }
  return out.slice(0, 3);
}

/** The server the last session dialled ("auto-<exit>-via-<entry>" dials the entry). */
export function dialledServerId(profileId: string | null): string | null {
  const match = profileId ? /^auto-(.+?)(?:-via-(.+))?$/.exec(profileId) : null;
  if (!match) return null;
  return match[2] ?? match[1];
}

/** The last session's server first, then the first other server offering wss when that one
 *  doesn't, so a report asks about a direct name even from a node without one. One CDN
 *  control is enough per survey. */
export function planSurvey(servers: readonly ServerInfo[], lastProfileId: string | null): SurveyGroup[] {
  const chosen: ServerInfo[] = [];
  const lastId = dialledServerId(lastProfileId);
  const last = servers.find((server) => server.id === lastId);
  if (last) chosen.push(last);
  if (!last || !buildWSSProfile(last.wss)) {
    const direct = servers.find((server) => server !== last && buildWSSProfile(server.wss));
    if (direct) chosen.push(direct);
  }
  if (chosen.length === 0 && servers[0]) chosen.push(servers[0]);

  const groups: SurveyGroup[] = [];
  let budget = SURVEY_MAX_TARGETS;
  let control = true;
  for (const server of chosen) {
    const targets = serverSurveyTargets(server, control).slice(0, budget);
    if (targets.some((target) => target.label === "cdn-control")) control = false;
    if (targets.length === 0) continue;
    budget -= targets.length;
    groups.push({ serverId: server.id, targets });
  }
  return groups;
}

/** The report's survey section: one block per server, one line per name, in plan order. */
export function formatSurvey(groups: readonly SurveyGroup[], lines: readonly string[], at: Date): string {
  const out = [`survey at ${at.toISOString()}, asked by the daemon from outside any tunnel`];
  let i = 0;
  for (const group of groups) {
    out.push(`${group.serverId}:`);
    for (const _ of group.targets) {
      out.push(`  ${lines[i] ?? "<no answer>"}`);
      i++;
    }
  }
  return out.join("\n");
}
