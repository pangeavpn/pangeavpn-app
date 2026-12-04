// deadDrop.ts with the fetch answered by the fake network; deadDropDue is real.
import { plainCall } from "./harness.mjs";

export * from "../../../../../apps/desktop/src/main/deadDrop.ts";

export async function fetchDeadDropPayload(options) {
  const reply = plainCall("deaddrop", undefined, { minSeq: options.minSeq, nowMs: options.nowMs, keys: options.keys });
  return reply?.value ?? null;
}
