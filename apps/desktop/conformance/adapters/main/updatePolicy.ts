// Go-backed stand-in for src/main/updatePolicy.ts (daemon/desktopcore/app/updatepolicy.go).
import { goPure } from "../../goBridge.ts";

export function compareVersions(a: string, b: string): number {
  return goPure("main/updatePolicy.compareVersions", a, b);
}

export function isPrerelease(version: string): boolean {
  return goPure("main/updatePolicy.isPrerelease", version);
}

export function shouldOfferUpdate(latest: { version: string; prerelease?: boolean }, current: string): boolean {
  return goPure("main/updatePolicy.shouldOfferUpdate", latest, current);
}

export function latestReleaseRoute(baseRoute: string, current: string): string {
  return goPure("main/updatePolicy.latestReleaseRoute", baseRoute, current);
}
