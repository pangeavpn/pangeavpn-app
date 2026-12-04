// Go-backed stand-in for src/shared/sniCandidates.ts (daemon/internal/clientkit/hub/snicandidates.go).
import { goPure } from "../../goBridge.ts";

export const SNI_PROBE_CANDIDATES = goPure<{ SNI_PROBE_CANDIDATES: string[] }>("shared/sniCandidates.constants")
  .SNI_PROBE_CANDIDATES;
