// Go-backed stand-in for src/renderer/splitTunnelView.ts (daemon/internal/clientkit/view/split_tunnel_view.go).
import { goPure } from "../../goBridge.ts";
import type { Translate } from "../../../src/renderer/hubStatusText.ts";
import type {
  SplitGroupInput,
  SplitLoad,
  SplitNoteTone,
  SplitStatusSummary
} from "../../../src/renderer/splitTunnelView.ts";
import { goTranslated } from "./hubStatusText.ts";

export type { SplitGroupInput, SplitLoad, SplitNoteTone, SplitStatusSummary } from "../../../src/renderer/splitTunnelView.ts";

type SplitLists = Pick<SplitTunnelConfig, "enabled" | "apps" | "cidrs">;

const fn = (name: string) => `renderer/splitTunnelView.${name}`;

export function splitRuleKey(rule: string, platform: string): string {
  return goPure(fn("splitRuleKey"), rule, platform);
}

export function splitEntryKey(entry: Pick<SplitTunnelAppEntry, "id" | "rule">, platform: string): string {
  return goPure(fn("splitEntryKey"), { id: entry.id, rule: entry.rule }, platform);
}

export function splitEntryPath(entry: Pick<SplitTunnelAppEntry, "rule" | "exe">): string {
  return goPure(fn("splitEntryPath"), { rule: entry.rule, exe: entry.exe });
}

export function fallbackSplitEntry(rule: string, platform: string): SplitTunnelAppEntry {
  return goPure(fn("fallbackSplitEntry"), rule, platform);
}

export function middleEllipsis(path: string, max: number): string {
  return goPure(fn("middleEllipsis"), path, max);
}

export function foldForSearch(text: string, locale?: string): string {
  return goPure(fn("foldForSearch"), text, locale);
}

export function splitEntryMatches(entry: SplitTunnelAppEntry, foldedQuery: string, locale?: string): boolean {
  return goPure(fn("splitEntryMatches"), entry, foldedQuery, locale);
}

export function groupSplitRows(input: SplitGroupInput): { excluded: string[]; catalog: string[] } {
  return goPure(fn("groupSplitRows"), {
    entries: [...input.entries],
    pinned: input.pinned,
    excluded: [...input.excluded],
    catalog: input.catalog,
    query: input.query,
    locale: input.locale
  });
}

export function splitRailSummary(load: SplitLoad, config: SplitLists | null, t: Translate): string {
  return goTranslated(fn("splitRailSummary"), t, load, config);
}

export function splitPickerSummary(config: SplitLists | null, t: Translate): string {
  return goTranslated(fn("splitPickerSummary"), t, config);
}

export function splitAppErrorText(code: SplitTunnelErrorCode, t: Translate): string {
  return goTranslated(fn("splitAppErrorText"), t, code);
}

export function isolateLtr(text: string): string {
  return goPure(fn("isolateLtr"), text);
}

export function isolateAuto(text: string): string {
  return goPure(fn("isolateAuto"), text);
}

export function splitCidrErrorText(invalid: readonly SplitTunnelInvalid[], t: Translate): string {
  return goTranslated(fn("splitCidrErrorText"), t, invalid);
}

export function splitRangesSaveError(invalid: readonly SplitTunnelInvalid[], platform: string, t: Translate): string {
  return goTranslated(fn("splitRangesSaveError"), t, invalid, platform);
}

export function splitInvalidByRule(invalid: readonly SplitTunnelInvalid[], platform: string): Map<string, SplitTunnelErrorCode> {
  return new Map(goPure<[string, SplitTunnelErrorCode][]>(fn("splitInvalidByRule"), invalid, platform));
}

export function splitAppsUnavailable(
  config: Pick<SplitTunnelConfig, "appsSupported" | "unavailableReason">,
  t: Translate
): { text: string; blocking: boolean } | null {
  return goTranslated(fn("splitAppsUnavailable"), t, {
    appsSupported: config.appsSupported,
    unavailableReason: config.unavailableReason
  });
}

export function splitPaneNote(
  apps: { text: string; blocking: boolean } | null,
  enabled: boolean | null,
  t: Translate
): { text: string; tone: SplitNoteTone; turnOn: boolean } | null {
  return goTranslated(fn("splitPaneNote"), t, apps, enabled);
}

/**
 * Go decides the DOM calls (view.PlaceChildren) on numbers standing for the
 * nodes, the same node always the same number; this makes them on the real
 * nodes.
 */
export function placeChildren(parent: Element, nodes: readonly Node[]): void {
  const known: Node[] = [];
  const number = (node: Node): number => {
    let i = known.indexOf(node);
    if (i < 0) i = known.push(node) - 1;
    return i;
  };
  const current = Array.from(parent.childNodes).map(number);
  const wanted = nodes.map(number);
  const ops = goPure<{ kind: "remove" | "move" | "insert"; node: number; before: number | null }[]>(
    fn("placeChildren"),
    current,
    wanted
  );
  for (const { kind, node, before } of ops) {
    const ref = before === null ? null : known[before];
    if (kind === "remove") parent.removeChild(known[node]);
    else if (kind === "move") parent.moveBefore(known[node], ref);
    else parent.insertBefore(known[node], ref);
  }
}

export function splitRowNote(
  entry: SplitTunnelAppEntry,
  invalid: SplitTunnelErrorCode | undefined,
  t: Translate
): { text: string; tone: SplitNoteTone } | null {
  return goTranslated(fn("splitRowNote"), t, entry, invalid);
}

export function splitCidrsAdjusted(typed: string, stored: readonly string[]): boolean {
  return goPure(fn("splitCidrsAdjusted"), typed, stored);
}

export function splitStatusOf(status: unknown): SplitStatusSummary | null {
  return goPure(fn("splitStatusOf"), status);
}

export function splitChipVisible(connected: boolean, status: unknown): boolean {
  return goPure(fn("splitChipVisible"), connected, status);
}
