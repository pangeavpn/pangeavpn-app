package main

import (
	"encoding/json"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/profile"
)

// src/shared/surveyTargets.ts -> daemon/internal/clientkit/profile/survey.go
func init() {
	registerPure("shared/surveyTargets.constants", func([]any) (any, error) {
		return map[string]any{
			"SURVEY_MAX_TARGETS": float64(profile.SurveyMaxTargets),
			"CDN_CONTROL_NAME":   profile.CDNControlName,
		}, nil
	})
	registerPure("shared/surveyTargets.serverSurveyTargets", func(a []any) (any, error) {
		// withControl = true: the default applies to undefined only.
		withControl := true
		if v := arg(a, 1); v != clientkit.Undefined {
			withControl = clientkit.JSTruthy(v)
		}
		return profile.ServerSurveyTargets(arg(a, 0), withControl), nil
	})
	registerPure("shared/surveyTargets.dialledServerId", func(a []any) (any, error) {
		id, _ := arg(a, 0).(string)
		if server, ok := profile.DialledServerID(id); ok {
			return server, nil
		}
		return nil, nil
	})
	registerPure("shared/surveyTargets.planSurvey", func(a []any) (any, error) {
		servers, _ := arg(a, 0).([]any)
		last, _ := arg(a, 1).(string)
		return profile.PlanSurvey(servers, last), nil
	})
	// The groups come back as the adapter sent them out: only how many
	// targets each has is read, so each arrives as a count.
	registerPure("shared/surveyTargets.formatSurvey", func(a []any) (any, error) {
		var in []struct {
			ServerID any               `json:"serverId"`
			Targets  []json.RawMessage `json:"targets"`
		}
		if err := decodeInto(a, 0, &in); err != nil {
			return nil, err
		}
		groups := make([]profile.SurveyGroup, len(in))
		for i, g := range in {
			groups[i] = profile.SurveyGroup{ServerID: g.ServerID, Targets: make([]profile.SurveyTarget, len(g.Targets))}
		}
		lines := []string{}
		if list, ok := arg(a, 1).([]any); ok {
			for _, line := range list {
				lines = append(lines, clientkit.JSString(line))
			}
		}
		at, ok := arg(a, 2).(float64)
		if !ok {
			return nil, &ErrorReply{Kind: "range", Message: clientkit.ErrInvalidTimeValue.Error()}
		}
		text, err := profile.FormatSurvey(groups, lines, at)
		if err != nil {
			return nil, &ErrorReply{Kind: "range", Message: err.Error()}
		}
		return text, nil
	})
}
