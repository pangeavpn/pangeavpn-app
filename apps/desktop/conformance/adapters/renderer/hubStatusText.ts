// Go-backed stand-in for src/renderer/hubStatusText.ts (daemon/internal/clientkit/view/hub_status_text.go).
import { goPure } from "../../goBridge.ts";

import type { MessageKey } from "../../../src/renderer/i18n/messages.ts";
export type { Translate } from "../../../src/renderer/hubStatusText.ts";
import type { Translate } from "../../../src/renderer/hubStatusText.ts";

const constants = goPure<{ HUB_METHOD_TITLE_KEYS: [HubMethodName, MessageKey][] }>("renderer/hubStatusText.constants");

export const HUB_METHOD_TITLE_KEYS = Object.fromEntries(constants.HUB_METHOD_TITLE_KEYS) as Record<
  HubMethodName,
  MessageKey
>;

/**
 * Calls a Go presenter that takes the renderer's `t` (see rvTranslated in
 * m_renderer_hubStatusText.go). Go stops at each `t` call it has no answer
 * for; this calls the real `t` once for it, exactly as the TypeScript would
 * (no params argument at all where Go passed none), and runs Go again with
 * the answers so far until it finishes. The other Translate-taking adapters
 * use it too.
 */
export function goTranslated<T>(fn: string, t: Translate, ...args: unknown[]): T {
  const answers: [string, string][] = [];
  for (;;) {
    const step = goPure<{ done?: T; need?: { key: MessageKey; params?: [string, string | number][] } }>(
      fn,
      answers,
      ...args
    );
    if (!step.need) return step.done as T;
    const { key, params } = step.need;
    answers.push([key, params ? t(key, Object.fromEntries(params)) : t(key)]);
  }
}

export function hubActiveText(status: HubStatus, t: Translate): string {
  return goTranslated("renderer/hubStatusText.hubActiveText", t, status);
}

export function hubTestText(result: HubMethodTestResult, t: Translate): string {
  return goTranslated("renderer/hubStatusText.hubTestText", t, result);
}
