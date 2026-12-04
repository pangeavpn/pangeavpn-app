// Go-backed stand-in for src/main/windowAnchor.ts (daemon/internal/clientkit/view/window_anchor.go).
import { goPure } from "../../goBridge.ts";

export type {
  AnchorDisplay,
  AnchorInput,
  AnchorPoint,
  AnchorRect,
  PanelEdge
} from "../../../src/main/windowAnchor.ts";
import type {
  AnchorDisplay,
  AnchorInput,
  AnchorPoint,
  AnchorRect,
  PanelEdge
} from "../../../src/main/windowAnchor.ts";

export function hasTrayBounds(rect: AnchorRect | null | undefined): rect is AnchorRect {
  return goPure("main/windowAnchor.hasTrayBounds", rect);
}

/** Go reports which of the caller's displays it picked, so the very object comes back. */
export function pickDisplay(input: AnchorInput): AnchorDisplay {
  const picked = goPure<{ primary?: true; display?: number }>("main/windowAnchor.pickDisplay", input);
  return picked.primary ? input.primary : input.displays[picked.display as number];
}

export function panelEdge(display: AnchorDisplay, platform: NodeJS.Platform): PanelEdge {
  return goPure("main/windowAnchor.panelEdge", display, platform);
}

export function anchorPosition(input: AnchorInput): AnchorPoint {
  return goPure("main/windowAnchor.anchorPosition", input);
}

export function samePoint(a: AnchorPoint, b: AnchorPoint, tolerance?: number): boolean {
  return goPure("main/windowAnchor.samePoint", a, b, tolerance);
}

export function requestedOzonePlatform(env: NodeJS.ProcessEnv, argv: readonly string[]): string | null {
  return goPure("main/windowAnchor.requestedOzonePlatform", env, argv);
}

export function canAnchorWindow(env: NodeJS.ProcessEnv, platform: NodeJS.Platform, argv: readonly string[]): boolean {
  return goPure("main/windowAnchor.canAnchorWindow", env, platform, argv);
}
