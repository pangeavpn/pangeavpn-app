// Go-backed stand-in for src/main/authFiles.ts
// (daemon/desktopcore/store/authfiles.go), in the same key order.
import { goPure } from "../../goBridge.ts";

export const AUTH_FILE_NAMES = goPure<{
  readonly session: "auth-session.dat";
  readonly licenseKey: "license-key.dat";
  readonly identityKey: "identity-key.dat";
  readonly legacyWgKey: "wg-device-key.dat";
  /** The device-names wrap key a browser sign-in was handed (app tokens only). */
  readonly namesWrap: "names-wrap.dat";
}>("main/authFiles.AUTH_FILE_NAMES");
