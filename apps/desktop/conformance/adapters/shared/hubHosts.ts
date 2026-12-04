// Go-backed stand-in for src/shared/hubHosts.ts (daemon/internal/clientkit/hub/hosts.go).
import { goPure } from "../../goBridge.ts";

const constants = goPure<{ HUB_HOSTNAME: string; HUB_MIRROR_HOSTNAME: string }>("shared/hubHosts.constants");

export const HUB_HOSTNAME = constants.HUB_HOSTNAME;

export const HUB_MIRROR_HOSTNAME = constants.HUB_MIRROR_HOSTNAME;

export function normalHubHosts(): string[] {
  return goPure("shared/hubHosts.normalHubHosts");
}
