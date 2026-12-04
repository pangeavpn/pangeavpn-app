package main

import (
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/splittunnel"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// src/renderer/splitTunnelView.ts -> daemon/internal/clientkit/view/split_tunnel_view.go
func init() {
	registerPure("renderer/splitTunnelView.splitRuleKey", func(a []any) (any, error) {
		return view.SplitRuleKey(str(a, 0), str(a, 1)), nil
	})
	registerPure("renderer/splitTunnelView.splitEntryKey", func(a []any) (any, error) {
		entry, _ := arg(a, 0).(map[string]any)
		id, _ := entry["id"].(string)
		rule, _ := entry["rule"].(string)
		return view.SplitEntryKey(id, rule, str(a, 1)), nil
	})
	registerPure("renderer/splitTunnelView.splitEntryPath", func(a []any) (any, error) {
		entry, err := stvEntry(a, 0)
		if err != nil {
			return nil, err
		}
		return view.SplitEntryPath(entry), nil
	})
	registerPure("renderer/splitTunnelView.fallbackSplitEntry", func(a []any) (any, error) {
		return view.FallbackSplitEntry(str(a, 0), str(a, 1)), nil
	})
	registerPure("renderer/splitTunnelView.middleEllipsis", func(a []any) (any, error) {
		return view.MiddleEllipsis(str(a, 0), rvNumber(arg(a, 1))), nil
	})
	registerPure("renderer/splitTunnelView.foldForSearch", func(a []any) (any, error) {
		return view.FoldForSearch(str(a, 0), str(a, 1)), nil
	})
	registerPure("renderer/splitTunnelView.splitEntryMatches", func(a []any) (any, error) {
		entry, err := stvEntry(a, 0)
		if err != nil {
			return nil, err
		}
		return view.SplitEntryMatches(entry, str(a, 1), str(a, 2)), nil
	})
	registerPure("renderer/splitTunnelView.groupSplitRows", func(a []any) (any, error) {
		// The adapter sends the Map as [key, entry] pairs and the Set as an array.
		var in struct {
			Entries  [][2]any `json:"entries"`
			Pinned   []string `json:"pinned"`
			Excluded []string `json:"excluded"`
			Catalog  []string `json:"catalog"`
			Query    string   `json:"query"`
			Locale   string   `json:"locale"`
		}
		if err := decodeInto(a, 0, &in); err != nil {
			return nil, err
		}
		input := view.SplitGroupInput{
			Entries:  map[string]splittunnel.AppEntry{},
			Pinned:   in.Pinned,
			Excluded: in.Excluded,
			Catalog:  in.Catalog,
			Query:    in.Query,
			Locale:   in.Locale,
		}
		for _, pair := range in.Entries {
			key, _ := pair[0].(string)
			entry, err := stvEntry([]any{pair[1]}, 0)
			if err != nil {
				return nil, err
			}
			input.Entries[key] = entry
		}
		excluded, catalog := view.GroupSplitRows(input)
		return map[string]any{"excluded": excluded, "catalog": catalog}, nil
	})
	registerPure("renderer/splitTunnelView.splitRailSummary", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			config, err := stvLists(args, 1)
			if err != nil {
				return nil, err
			}
			return view.SplitRailSummary(str(args, 0), config, t), nil
		})
	})
	registerPure("renderer/splitTunnelView.splitPickerSummary", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			config, err := stvLists(args, 0)
			if err != nil {
				return nil, err
			}
			return view.SplitPickerSummary(config, t), nil
		})
	})
	registerPure("renderer/splitTunnelView.splitAppErrorText", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			return view.SplitAppErrorText(str(args, 0), t), nil
		})
	})
	registerPure("renderer/splitTunnelView.isolateLtr", func(a []any) (any, error) {
		return view.IsolateLtr(str(a, 0)), nil
	})
	registerPure("renderer/splitTunnelView.isolateAuto", func(a []any) (any, error) {
		return view.IsolateAuto(str(a, 0)), nil
	})
	registerPure("renderer/splitTunnelView.splitCidrErrorText", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			var invalid []splittunnel.Invalid
			if err := decodeInto(args, 0, &invalid); err != nil {
				return nil, err
			}
			return view.SplitCidrErrorText(invalid, t), nil
		})
	})
	registerPure("renderer/splitTunnelView.splitRangesSaveError", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			var invalid []splittunnel.Invalid
			if err := decodeInto(args, 0, &invalid); err != nil {
				return nil, err
			}
			return view.SplitRangesSaveError(invalid, str(args, 1), t), nil
		})
	})
	registerPure("renderer/splitTunnelView.splitInvalidByRule", func(a []any) (any, error) {
		var invalid []splittunnel.Invalid
		if err := decodeInto(a, 0, &invalid); err != nil {
			return nil, err
		}
		pairs := []any{}
		for _, r := range view.SplitInvalidByRule(invalid, str(a, 1)) {
			pairs = append(pairs, []any{r.Key, r.Code})
		}
		return pairs, nil
	})
	registerPure("renderer/splitTunnelView.splitAppsUnavailable", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			config, _ := arg(args, 0).(map[string]any)
			reason, _ := config["unavailableReason"].(string)
			note := view.SplitAppsUnavailable(rvTruthy(config["appsSupported"]), reason, t)
			if note == nil {
				return nil, nil
			}
			return note, nil
		})
	})
	registerPure("renderer/splitTunnelView.splitPaneNote", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			var apps *view.SplitAppsNote
			if err := decodeInto(args, 0, &apps); err != nil {
				return nil, err
			}
			var enabled *bool
			if e, ok := arg(args, 1).(bool); ok {
				enabled = &e
			}
			note := view.SplitPaneNoteFor(apps, enabled, t)
			if note == nil {
				return nil, nil
			}
			return note, nil
		})
	})
	registerPure("renderer/splitTunnelView.placeChildren", func(a []any) (any, error) {
		// The adapter numbers the DOM nodes: the parent's children, then the
		// nodes to place, the same node always getting the same number.
		var current, nodes []int
		if err := decodeInto(a, 0, &current); err != nil {
			return nil, err
		}
		if err := decodeInto(a, 1, &nodes); err != nil {
			return nil, err
		}
		ops := []any{}
		for _, op := range view.PlaceChildren(current, nodes) {
			var before any
			if !op.AtEnd {
				before = op.Before
			}
			ops = append(ops, map[string]any{"kind": string(op.Kind), "node": op.Node, "before": before})
		}
		return ops, nil
	})
	registerPure("renderer/splitTunnelView.splitRowNote", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			entry, err := stvEntry(args, 0)
			if err != nil {
				return nil, err
			}
			note := view.SplitRowNoteFor(entry, str(args, 1), t)
			if note == nil {
				return nil, nil
			}
			return note, nil
		})
	})
	registerPure("renderer/splitTunnelView.splitCidrsAdjusted", func(a []any) (any, error) {
		return view.SplitCidrsAdjusted(str(a, 0), rvStrings(arg(a, 1))), nil
	})
	registerPure("renderer/splitTunnelView.splitStatusOf", func(a []any) (any, error) {
		split := view.SplitStatusOf(arg(a, 0))
		if split == nil {
			return nil, nil
		}
		// A map, so a rule count of Infinity goes back tagged.
		return map[string]any{
			"enabled":           split.Enabled,
			"rules":             split.Rules,
			"pending":           split.Pending,
			"unavailableReason": split.UnavailableReason,
			"cidrsDropped":      split.CidrsDropped,
		}, nil
	})
	registerPure("renderer/splitTunnelView.splitChipVisible", func(a []any) (any, error) {
		return view.SplitChipVisible(arg(a, 0) == true, arg(a, 1)), nil
	})
}

// stvEntry decodes argument i as a SplitTunnelAppEntry.
func stvEntry(a []any, i int) (splittunnel.AppEntry, error) {
	var entry splittunnel.AppEntry
	err := decodeInto(a, i, &entry)
	return entry, err
}

// stvLists decodes argument i as the enabled/apps/cidrs part of a config,
// nil for null.
func stvLists(a []any, i int) (*view.SplitLists, error) {
	if arg(a, i) == nil {
		return nil, nil
	}
	var lists view.SplitLists
	err := decodeInto(a, i, &lists)
	return &lists, err
}
