// Go-backed stand-in for src/renderer/regionStyles.ts (daemon/internal/clientkit/view/region_styles.go).
import { goPure } from "../../goBridge.ts";

export type { RegionStyle } from "../../../src/renderer/regionStyles.ts";
import type { RegionStyle } from "../../../src/renderer/regionStyles.ts";

const constants = goPure<{ REGION_STYLES: RegionStyle[]; DEFAULT_REGION_STYLE: RegionStyle }>(
  "renderer/regionStyles.constants"
);

export const REGION_STYLES: readonly RegionStyle[] = constants.REGION_STYLES;

export const DEFAULT_REGION_STYLE: RegionStyle = constants.DEFAULT_REGION_STYLE;

export function isRegionStyle(value: unknown): value is RegionStyle {
  return goPure("renderer/regionStyles.isRegionStyle", value);
}

export function resolveRegionStyle(stored: string | null | undefined): RegionStyle {
  return goPure("renderer/regionStyles.resolveRegionStyle", stored);
}

export function pickerAlwaysReachable(style: RegionStyle): boolean {
  return goPure("renderer/regionStyles.pickerAlwaysReachable", style);
}
