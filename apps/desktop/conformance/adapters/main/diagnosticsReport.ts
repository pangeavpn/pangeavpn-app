// Go-backed stand-in for src/main/diagnosticsReport.ts (daemon/desktopcore/diag/report.go).
//
// collectDiagnostics runs in Go. Its callbacks (daemonRing, daemonStatus, ...)
// are the test's own functions: Go calls them through runWithCallbacks below,
// which other adapters with callbacks reuse.
import type {
  DaemonRingEntry,
  DiagnosticsPayload,
  DiagnosticsSources
} from "../../../src/main/diagnosticsReport.ts";
import { goCall, goPure, toWire, type GoError } from "../../goBridge.ts";

export type {
  DaemonRingEntry,
  DiagnosticsPayload,
  DiagnosticsSection,
  DiagnosticsSources
} from "../../../src/main/diagnosticsReport.ts";

const constants = goPure<{ SECTION_MAX_BYTES: number; TOTAL_MAX_BYTES: number }>("main/diagnosticsReport.constants");

export const SECTION_MAX_BYTES = constants.SECTION_MAX_BYTES;
export const TOTAL_MAX_BYTES = constants.TOTAL_MAX_BYTES;

/** Rebuilds the JS error class a Go error stands for. */
export function jsErrorFromGo(e: GoError): Error {
  if (e.kind === "range") return new RangeError(e.message);
  if (e.kind === "type") return new TypeError(e.message);
  return new Error(e.message);
}

export function formatDaemonRing(entries: readonly DaemonRingEntry[]): string {
  return goPure("main/diagnosticsReport.formatDaemonRing", entries);
}

export function normalizeNote(note: string | undefined): string | undefined {
  return goPure("main/diagnosticsReport.normalizeNote", note);
}

export async function collectDiagnostics(sources: DiagnosticsSources): Promise<DiagnosticsPayload> {
  const callbacks = {
    daemonRing: sources.daemonRing,
    daemonFileLog: sources.daemonFileLog,
    daemonCrashLog: sources.daemonCrashLog,
    daemonStatus: sources.daemonStatus,
    hostSnapshot: sources.hostSnapshot,
    networkSurvey: sources.networkSurvey
  };
  const has = Object.fromEntries(Object.entries(callbacks).map(([name, fn]) => [name, fn !== undefined]));
  return runWithCallbacks<DiagnosticsPayload>(
    "main/diagnosticsReport.collectDiagnostics",
    {
      appVersion: sources.appVersion,
      platform: sources.platform,
      arch: sources.arch,
      osRelease: sources.osRelease,
      logDir: sources.logDir,
      appSupportDir: sources.appSupportDir,
      crashDumpsDir: sources.crashDumpsDir,
      logFileName: sources.logFileName,
      note: sources.note,
      // toWire keeps an invalid Date's NaN, which Go must reject as toISOString does.
      nowMs: sources.now === undefined ? undefined : toWire(sources.now.getTime()),
      has
    },
    Object.fromEntries(
      Object.entries(callbacks).filter(([, fn]) => fn !== undefined).map(([name, fn]) => [name, () => fn!()])
    )
  );
}

// ---------------------------------------------------------------------------
// Callback runs (see m_main_diagnosticsReport.go): Go runs the ported
// function; each callback it calls arrives here as an event, runs the test's
// JS function, and its result or throw goes back. A thrown value keeps its
// identity: Go only sees a description and a ref, and a failure Go passes
// through is rethrown as the original object.

type CallbackEvent = {
  type: "call" | "abort" | "done" | "error";
  call?: number;
  name?: string;
  args?: unknown;
  result?: unknown;
  error?: GoError;
};

export type Callback = (args: any, signal: AbortSignal) => unknown;

let nextRun = 1;

function describeThrown(ref: number, error: unknown): Record<string, unknown> {
  let text: string;
  try {
    text = String(error);
  } catch {
    text = "[unstringifiable value]";
  }
  const isObject = typeof error === "object" && error !== null;
  const hasCode = isObject && "code" in error;
  return {
    ref,
    isError: error instanceof Error,
    message: error instanceof Error ? String(error.message) : "",
    text,
    name: isObject && "name" in error ? String((error as { name: unknown }).name) : "",
    hasCode,
    code: hasCode ? String((error as { code: unknown }).code) : ""
  };
}

export async function runWithCallbacks<T>(
  op: string,
  start: Record<string, unknown>,
  callbacks: Record<string, Callback>,
  asError: (e: GoError) => unknown = jsErrorFromGo
): Promise<T> {
  const run = nextRun++;
  const thrown = new Map<number, unknown>();
  let nextRef = 1;
  const controllers = new Map<number, AbortController>();
  await goCall(op, { ...start, run, cmd: "start" });
  for (;;) {
    const ev = await goCall<CallbackEvent>(op, { run, cmd: "next" });
    switch (ev.type) {
      case "call": {
        const call = ev.call!;
        const controller = new AbortController();
        controllers.set(call, controller);
        const reply = (body: Record<string, unknown>) => goCall(op, { run, cmd: "reply", call, ...body });
        new Promise((resolve) => resolve(callbacks[ev.name!](ev.args, controller.signal)))
          .then(
            (value) => reply({ ok: true, value: toWire(value) }),
            (error: unknown) => {
              const ref = nextRef++;
              thrown.set(ref, error);
              return reply({ ok: false, error: describeThrown(ref, error) });
            }
          )
          .finally(() => controllers.delete(call))
          .catch(() => {});
        break;
      }
      case "abort":
        controllers.get(ev.call!)?.abort();
        break;
      case "done":
        return ev.result as T;
      case "error": {
        const ref = ev.error?.fields?.ref;
        if (ev.error?.kind === "thrown" && typeof ref === "number" && thrown.has(ref)) throw thrown.get(ref);
        throw asError(ev.error!);
      }
    }
  }
}
