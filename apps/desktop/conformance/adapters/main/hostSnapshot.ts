// Go-backed stand-in for src/main/hostSnapshot.ts (daemon/desktopcore/diag/hostsnapshot.go).
// The commands run from Go. The macOS TLS SNI probes stay in sniProbe.ts,
// which is not ported: Go calls each back here through runWithCallbacks and
// runs them alongside its shell run, as Promise.all did.
import { collectSniProbe, type SniProbeTarget } from "../../../src/main/sniProbe.ts";
import { goCall, goPure, GoCallError } from "../../goBridge.ts";
import { jsErrorFromGo, runWithCallbacks } from "./diagnosticsReport.ts";

export const DARWIN_SOFTWARE_PATTERN = goPure<{ DARWIN_SOFTWARE_PATTERN: string }>("main/hostSnapshot.constants")
  .DARWIN_SOFTWARE_PATTERN;

export async function collectWindowsHostSnapshot(): Promise<string> {
  try {
    return await goCall<string>("main/hostSnapshot.collectWindowsHostSnapshot", {});
  } catch (error) {
    throw error instanceof GoCallError ? jsErrorFromGo(error.goError) : error;
  }
}

export function collectDarwinHostSnapshot(
  targets: readonly SniProbeTarget[] = [],
  snis: readonly string[] = []
): Promise<string> {
  return runWithCallbacks<string>(
    "main/hostSnapshot.collectDarwinHostSnapshot",
    { probes: targets.length },
    { probe: (args: { index: number }) => collectSniProbe(targets[args.index], snis) }
  );
}
