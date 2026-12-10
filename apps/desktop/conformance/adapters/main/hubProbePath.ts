// Go-backed stand-in for src/main/hubProbePath.ts (daemon/desktopcore/api/path.go).
import { goPure } from "../../goBridge.ts";
import type { HubProbePath, ProxyHubMethod } from "../../../src/main/hubProbePath.ts";

export type { HubProbePath, ProxyHubMethod };

export function describeHubProbePath(path: HubProbePath): string {
  return goPure("main/hubProbePath.describeHubProbePath", path);
}
