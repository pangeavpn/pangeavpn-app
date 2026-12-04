// Go-backed stand-in for src/main/daemonTokenPaths.ts (daemon/desktopcore/tokenpaths.go).
import { goCallSync } from "../goBridge.ts";

export function daemonTokenCandidatePaths(
  platform: NodeJS.Platform,
  tokenPath: string,
  userAppDataDir: string
): string[] {
  return goCallSync<string[]>("daemonTokenPaths.daemonTokenCandidatePaths", { platform, tokenPath, userAppDataDir });
}
