// Go-backed stand-in for src/shared/surveyTargets.ts
// (daemon/internal/clientkit/profile/survey.go).
import { goPure } from "../../goBridge.ts";
import type { ServerInfo } from "../../../src/shared/ipc.ts";
import type { SurveyGroup, SurveyTarget } from "../../../src/shared/surveyTargets.ts";

export type { SurveyGroup, SurveyTarget };

const constants = goPure<{ SURVEY_MAX_TARGETS: number; CDN_CONTROL_NAME: string }>("shared/surveyTargets.constants");
export const SURVEY_MAX_TARGETS = constants.SURVEY_MAX_TARGETS;
export const CDN_CONTROL_NAME = constants.CDN_CONTROL_NAME;

export function serverSurveyTargets(server: ServerInfo, withControl?: boolean): SurveyTarget[] {
  return goPure("shared/surveyTargets.serverSurveyTargets", server, withControl);
}

export function dialledServerId(profileId: string | null): string | null {
  return goPure("shared/surveyTargets.dialledServerId", profileId);
}

export function planSurvey(servers: readonly ServerInfo[], lastProfileId: string | null): SurveyGroup[] {
  return goPure("shared/surveyTargets.planSurvey", servers, lastProfileId);
}

export function formatSurvey(groups: readonly SurveyGroup[], lines: readonly string[], at: Date): string {
  // An invalid Date's NaN crosses as it is, so Go refuses it as toISOString does.
  return goPure("shared/surveyTargets.formatSurvey", groups, lines, at.getTime());
}
