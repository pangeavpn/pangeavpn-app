// Go-backed stand-in for src/main/loginError.ts (daemon/desktopcore/app/loginerror.go).
// Only JS can read a thrown value's shape, so this sends what the TS looked
// at: instanceof Error, String(name ?? ""), and each field that has the
// type the TS checks for. Go does the classifying.
import type { LoginErrorCode } from "../../../src/shared/ipc.ts";
import { goPure } from "../../goBridge.ts";

export function classifyLoginError(err: unknown): LoginErrorCode {
  if (!(err instanceof Error)) return goPure("main/loginError.classifyLoginError", { isError: false, name: "" });
  const e = err as Error & { status?: unknown; code?: unknown };
  return goPure("main/loginError.classifyLoginError", {
    isError: true,
    name: String(e.name ?? ""),
    message: typeof e.message === "string" ? e.message : undefined,
    status: typeof e.status === "number" ? e.status : undefined,
    code: typeof e.code === "string" ? e.code : undefined
  });
}
