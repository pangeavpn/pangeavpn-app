// Go-backed stand-in for src/shared/naiveEndpoint.ts
// (daemon/internal/clientkit/profile/naive_endpoint.go).
import { goPure } from "../../goBridge.ts";
import type { NaiveEndpoint, NaiveEndpointInput } from "../../../src/shared/naiveEndpoint.ts";

export type { NaiveEndpoint, NaiveEndpointInput };

export function resolveNaiveEndpoint(naive: NaiveEndpointInput, nodeIp: string): NaiveEndpoint {
  return goPure("shared/naiveEndpoint.resolveNaiveEndpoint", naive, nodeIp);
}
