// Go-backed stand-in for src/main/logSanitize.ts (daemon/desktopcore/diag/logsanitize.go).
import { goPure } from "../../goBridge.ts";

/** Describes a JS value for Go. Only JavaScript can run an object's own
 *  toString or stringify a Symbol, so those arrive already converted (or
 *  marked as throwing); Go does the rest, the try/catch fallback included. */
export function describeValue(value: unknown): unknown {
  if (value instanceof Error) return { kind: "error", message: value.message };
  if (value === null || ["undefined", "string", "number", "boolean"].includes(typeof value)) {
    return { kind: "value", value };
  }
  try {
    return { kind: "string", text: String(value) };
  } catch {
    return { kind: "throws" };
  }
}

export function sanitizeLog(value: unknown): string {
  return goPure("main/logSanitize.sanitizeLog", describeValue(value));
}
