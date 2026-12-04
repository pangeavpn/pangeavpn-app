// Go-backed stand-in for src/renderer/daemonHealth.ts (daemon/internal/clientkit/view/daemon_health.go).
import { goPure } from "../../goBridge.ts";

export type { DaemonHealth } from "../../../src/renderer/daemonHealth.ts";
import type { DaemonHealth } from "../../../src/renderer/daemonHealth.ts";

export function initialDaemonHealth(): DaemonHealth {
  return goPure("renderer/daemonHealth.initialDaemonHealth");
}

export function daemonHealthAfterFailure(health: DaemonHealth): DaemonHealth {
  return goPure("renderer/daemonHealth.daemonHealthAfterFailure", health);
}

export function daemonHealthAfterSuccess(_health: DaemonHealth): DaemonHealth {
  return goPure("renderer/daemonHealth.daemonHealthAfterSuccess", _health);
}
