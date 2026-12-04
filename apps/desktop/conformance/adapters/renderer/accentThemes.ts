// Go-backed stand-in for src/renderer/accentThemes.ts (daemon/internal/clientkit/view/accent_themes.go).
import { goPure } from "../../goBridge.ts";

export type { AccentName } from "../../../src/renderer/accentThemes.ts";
import type { AccentName } from "../../../src/renderer/accentThemes.ts";

const constants = goPure<{
  themes: { name: AccentName; rgb: string; hover: string }[];
  ACCENT_NAMES: AccentName[];
  DEFAULT_ACCENT: AccentName;
}>("renderer/accentThemes.constants");

// Go keeps the presets as an ordered list; rebuilt here in that order, so
// Object.keys sees the shipped order.
export const ACCENT_THEMES = Object.fromEntries(
  constants.themes.map(({ name, rgb, hover }) => [name, { rgb, hover }])
) as Record<AccentName, { rgb: string; hover: string }>;

export const ACCENT_NAMES = constants.ACCENT_NAMES;

export const DEFAULT_ACCENT: AccentName = constants.DEFAULT_ACCENT;

export function isAccentName(value: unknown): value is AccentName {
  return goPure("renderer/accentThemes.isAccentName", value);
}

export function resolveAccent(stored: string | null | undefined): AccentName {
  return goPure("renderer/accentThemes.resolveAccent", stored);
}

export function swatchColor(name: AccentName): string {
  return goPure("renderer/accentThemes.swatchColor", name);
}
