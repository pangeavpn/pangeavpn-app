// Go-backed stand-in for src/main/macUpdatePackage.ts (daemon/desktopcore/app/macupdatepackage.go).
import type { MacPackageAsset } from "../../../src/main/macUpdatePackage.ts";
import { goPure } from "../../goBridge.ts";

export type { MacPackageAsset } from "../../../src/main/macUpdatePackage.ts";

export function macPackageAsset(version: string, arch: string): MacPackageAsset | null {
  return goPure("main/macUpdatePackage.macPackageAsset", version, arch);
}

export function expectedDigest(checksums: string, name: string): string | null {
  return goPure("main/macUpdatePackage.expectedDigest", checksums, name);
}
