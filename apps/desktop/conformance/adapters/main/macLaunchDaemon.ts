// Go-backed stand-in for src/main/macLaunchDaemon.ts (daemon/desktopcore/daemonproc/maclaunchdaemon.go).
import { goPure } from "../../goBridge.ts";

export function macLaunchDaemonRestartCommand(label: string, plistPath: string): string {
  return goPure<string>("main/macLaunchDaemon.macLaunchDaemonRestartCommand", label, plistPath);
}

export function macAccessGroupJoinCommand(user: string): string {
  return goPure<string>("main/macLaunchDaemon.macAccessGroupJoinCommand", user);
}
