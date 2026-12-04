// Go-backed stand-in for src/main/loopbackCallback.ts (daemon/desktopcore/app/loopbackcallback.go).
// The HTTP server runs in Go; callers talk to it over real TCP. Each wait is
// a Go session object: start listens, code waits, close cancels.
import type { LoopbackCallback, LoopbackCallbackOptions, LoopbackPageText } from "../../../src/main/loopbackCallback.ts";
import { GoCallError, goCall, goPure, toWire } from "../../goBridge.ts";

export type { LoopbackCallback, LoopbackCallbackOptions, LoopbackPageText } from "../../../src/main/loopbackCallback.ts";

export const DEFAULT_LOOPBACK_TEXT: LoopbackPageText = goPure<{ DEFAULT_LOOPBACK_TEXT: LoopbackPageText }>(
  "main/loopbackCallback.constants"
).DEFAULT_LOOPBACK_TEXT;

export class LoopbackClosedError extends Error {
  readonly reason: "timeout" | "closed";
  constructor(reason: "timeout" | "closed") {
    super(reason === "timeout" ? "browser sign-in timed out" : "browser sign-in was cancelled");
    this.name = "LoopbackClosedError";
    this.reason = reason;
  }
}

let nextWait = 1;

export async function startLoopbackCallback(options: LoopbackCallbackOptions): Promise<LoopbackCallback> {
  const id = nextWait++;
  const { port } = await goCall<{ port: number }>("main/loopbackCallback.start", {
    id,
    state: options.state,
    timeoutMs: toWire(options.timeoutMs),
    text: options.text
  });
  const code = goCall<string>("main/loopbackCallback.code", { id }).catch((error: unknown) => {
    if (error instanceof GoCallError && error.goError.kind === "LoopbackClosedError") {
      throw new LoopbackClosedError(error.goError.fields?.reason as "timeout" | "closed");
    }
    throw error;
  });
  // The caller may only ever look at the success path; never leak an unhandled rejection.
  code.catch(() => {});
  return {
    port,
    code,
    close: () => {
      void goCall("main/loopbackCallback.close", { id }).catch(() => {});
    }
  };
}
