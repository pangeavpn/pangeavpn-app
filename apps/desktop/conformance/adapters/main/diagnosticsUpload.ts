// Go-backed stand-in for src/main/diagnosticsUpload.ts (daemon/desktopcore/diag/upload.go).
// uploadDiagnostics runs in Go; the caller's send runs here through the
// callback bridge, and Go's timeout aborts the signal it was handed.
import type { DiagnosticsPayload } from "../../../src/main/diagnosticsReport.ts";
import type { DiagnosticsUploadOptions, DiagnosticsUploadResult } from "../../../src/main/diagnosticsUpload.ts";
import { goPure, toWire } from "../../goBridge.ts";
import { runWithCallbacks } from "./diagnosticsReport.ts";

export type { DiagnosticsUploadOptions, DiagnosticsUploadResult } from "../../../src/main/diagnosticsUpload.ts";

export const DIAGNOSTICS_ROUTE = goPure<{ DIAGNOSTICS_ROUTE: string }>("main/diagnosticsUpload.constants").DIAGNOSTICS_ROUTE;

export async function uploadDiagnostics(
  payload: DiagnosticsPayload,
  options: DiagnosticsUploadOptions
): Promise<DiagnosticsUploadResult> {
  return runWithCallbacks<DiagnosticsUploadResult>(
    "main/diagnosticsUpload.uploadDiagnostics",
    { payload, timeoutMs: toWire(options.timeoutMs) },
    {
      send: (args: { route: string; payload: DiagnosticsPayload }, signal: AbortSignal) =>
        options.send(args.route, args.payload, signal)
    }
  );
}
