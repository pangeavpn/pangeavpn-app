// Go-backed stand-in for src/renderer/loginErrorText.ts (daemon/internal/clientkit/view/login_error_text.go).
import type { LoginErrorCode } from "../../../src/shared/ipc.ts";
import type { Translate } from "../../../src/renderer/hubStatusText.ts";
import { goTranslated } from "./hubStatusText.ts";

export function loginErrorText(code: LoginErrorCode | undefined, t: Translate): string {
  return goTranslated("renderer/loginErrorText.loginErrorText", t, code);
}
