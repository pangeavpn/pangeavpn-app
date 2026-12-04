// Go-backed stand-in for src/shared/deadDropBlob.ts (daemon/internal/clientkit/hub/deaddropblob.go).
import { goPure } from "../../goBridge.ts";

export type {
  DeadDropKeys,
  DeadDropPayload,
  VerifyDeadDropOptions
} from "../../../src/shared/deadDropBlob.ts";
import type { DeadDropPayload, VerifyDeadDropOptions } from "../../../src/shared/deadDropBlob.ts";

export function verifyDeadDropBlob(
  raw: string | Buffer,
  options: VerifyDeadDropOptions
): DeadDropPayload | null {
  // Bytes cross as base64 so the Go, not node, decodes them as utf8.
  const blob = typeof raw === "string" ? { text: raw } : { bytes: Buffer.from(raw).toString("base64") };
  return goPure("shared/deadDropBlob.verifyDeadDropBlob", blob, options);
}
