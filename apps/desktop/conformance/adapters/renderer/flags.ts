// Go-backed stand-in for src/renderer/flags.ts (daemon/internal/clientkit/view/flags.go).
// Go picks the markup; only the DOM element is built here.
import { goPure } from "../../goBridge.ts";

const NS = "http://www.w3.org/2000/svg";

/** True when `country` (ISO-3166 alpha-2) has a drawn flag rather than the globe. */
export const hasFlag = (country: string): boolean => goPure("renderer/flags.hasFlag", country);

/** 30x21 flag for an ISO-3166 alpha-2 code; a globe when unknown or absent. */
export function buildFlag(country: string, className = "region-flag"): SVGSVGElement {
  const { viewBox, markup } = goPure<{ viewBox: string; markup: string }>("renderer/flags.flagMarkup", country);
  const svg = document.createElementNS(NS, "svg");
  svg.setAttribute("viewBox", viewBox);
  svg.setAttribute("class", className);
  svg.setAttribute("aria-hidden", "true");
  svg.innerHTML = markup;
  return svg;
}
