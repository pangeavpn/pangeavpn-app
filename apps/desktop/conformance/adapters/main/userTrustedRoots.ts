// Go-backed stand-in for src/main/userTrustedRoots.ts
// (daemon/desktopcore/store/usertrustedroots.go). A test's read callback
// cannot cross the bridge: it is called here, in the order the TS module
// calls it, and its lists (or the fact that it threw) go to Go, which does
// the comparison. With no callback Go reads the OS stores itself.
import { goPure } from "../../goBridge.ts";

type ReadRoots = (store: "bundled" | "system") => string[];

export function userTrustedRootsPem(read?: ReadRoots): string {
  if (!read) {
    return goPure<string>("main/userTrustedRoots.userTrustedRootsPem");
  }
  let stores: { bundled: unknown; system: unknown } | null;
  try {
    const bundled: unknown = read("bundled");
    // The TS module maps over the bundled list before it reads the system one.
    stores = { bundled, system: Array.isArray(bundled) ? read("system") : undefined };
  } catch {
    stores = null;
  }
  return goPure<string>("main/userTrustedRoots.userTrustedRootsPem", stores);
}
