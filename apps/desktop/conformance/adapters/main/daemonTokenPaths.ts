// Go-backed stand-in for src/main/daemonTokenPaths.ts (daemon/desktopcore/platform/tokenpaths.go).
import { goPure } from "../../goBridge.ts";

export function daemonTokenCandidatePaths(
  platform: NodeJS.Platform,
  tokenPath: string,
  userAppDataDir: string
): string[] {
  return goPure<string[]>("main/daemonTokenPaths.daemonTokenCandidatePaths", platform, tokenPath, userAppDataDir);
}
