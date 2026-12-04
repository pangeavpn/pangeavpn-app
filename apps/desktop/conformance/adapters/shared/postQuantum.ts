// Go-backed stand-in for src/shared/postQuantum.ts (daemon/desktopcore/hub/postquantum.go).
// The interfaces are types only and come from the original module.
import { GoCallError, goPure } from "../../goBridge.ts";
import type { PostQuantumAnswer, PostQuantumOffer } from "../../../src/shared/postQuantum.ts";

export type {
  Encapsulation,
  PostQuantumAnswer,
  PostQuantumOffer,
  PostQuantumProvider
} from "../../../src/shared/postQuantum.ts";

const constants = goPure<{ PQ_ALGORITHM: string }>("shared/postQuantum.constants");

export const PQ_ALGORITHM = constants.PQ_ALGORITHM;

export function parsePostQuantumAnswer(offer: PostQuantumOffer | null, raw: unknown): PostQuantumAnswer | null {
  try {
    return goPure("shared/postQuantum.parsePostQuantumAnswer", offer, raw);
  } catch (error) {
    throw error instanceof GoCallError ? new Error(error.message) : error;
  }
}
