// Go-backed stand-in for src/main/settingsFile.ts
// (daemon/desktopcore/store/settingsfile.go). isMissingFile classifies a
// JavaScript error object, which never reaches Go, so it stays the TS one;
// Go has its own IsMissingFile for Go errors.
import { GoCallError, goCall } from "../../goBridge.ts";
import type { SettingsPaths } from "../../../src/main/settingsFile.ts";

export * from "../../../src/main/settingsFile.ts";

export async function readSettings(paths: SettingsPaths): Promise<Record<string, unknown>> {
  return call("readSettings", { paths });
}

export async function writeSettings(primary: string, settings: Record<string, unknown>): Promise<void> {
  await call("writeSettings", { primary, settings });
}

async function call<T>(method: string, args: Record<string, unknown>): Promise<T> {
  try {
    return await goCall<T>("main/settingsFile", { method, ...args });
  } catch (error) {
    if (error instanceof GoCallError && error.goError.kind === "fs") {
      throw Object.assign(new Error(error.goError.message), { code: error.goError.fields?.code || undefined });
    }
    throw error;
  }
}
