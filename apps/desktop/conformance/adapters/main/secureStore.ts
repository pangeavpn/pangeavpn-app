// Go-backed stand-in for src/main/secureStore.ts
// (daemon/desktopcore/store/securestore.go).
import { GoCallError, goCall } from "../../goBridge.ts";

/** Writes `value` encrypted at rest, creating the directory if needed. */
export async function writeSecret(filePath: string, value: string): Promise<void> {
  try {
    await goCall("main/secureStore", { method: "writeSecret", filePath, value });
  } catch (error) {
    if (error instanceof GoCallError && error.goError.kind === "fs") {
      throw Object.assign(new Error(error.goError.message), { code: error.goError.fields?.code || undefined });
    }
    throw error;
  }
}

/** Reads a secret written by `writeSecret`, or null when it is missing or unreadable. */
export async function readSecret(filePath: string): Promise<string | null> {
  return goCall("main/secureStore", { method: "readSecret", filePath });
}
