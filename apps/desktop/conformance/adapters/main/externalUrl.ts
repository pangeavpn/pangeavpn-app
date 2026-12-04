// Go-backed stand-in for src/main/externalUrl.ts (daemon/desktopcore/app/externalurl.go).
import { goPure } from "../../goBridge.ts";

export const ALLOWED_EXTERNAL_HOSTS = goPure<{ ALLOWED_EXTERNAL_HOSTS: string[] }>("main/externalUrl.constants")
  .ALLOWED_EXTERNAL_HOSTS;

export function isSafeExternalUrl(url: unknown): url is string {
  return goPure("main/externalUrl.isSafeExternalUrl", url);
}
