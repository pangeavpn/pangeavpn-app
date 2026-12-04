// Go-backed stand-in for src/main/runtimeFiles.ts
// (daemon/desktopcore/store/runtimefiles.go). DaemonNotReadyError is the
// original class, so the old test's instanceof checks see the real thing.
import { DaemonNotReadyError, type RuntimeFileOptions } from "../../../src/main/runtimeFiles.ts";
import { GoCallError, goCall, goPure } from "../../goBridge.ts";

export { DaemonNotReadyError };
export type { RuntimeFileOptions };

export const TOKEN_SHAPE_PATTERN = new RegExp(goPure<string>("main/runtimeFiles.TOKEN_SHAPE_PATTERN"));

export function tokenPermissionMessage(): string {
  return goPure<string>("main/runtimeFiles.tokenPermissionMessage");
}

export async function ensureRuntimeFiles(appDir: string, options: RuntimeFileOptions): Promise<void> {
  try {
    await goCall("main/runtimeFiles", { method: "ensureRuntimeFiles", appDir, options });
  } catch (error) {
    if (!(error instanceof GoCallError)) throw error;
    const e = error.goError;
    if (e.kind === "daemon_not_ready") throw new DaemonNotReadyError(e.message);
    if (e.kind === "fs") throw Object.assign(new Error(e.message), { code: e.fields?.code || undefined });
    throw new Error(e.message);
  }
}
