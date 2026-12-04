package main

import (
	"fmt"
	"sort"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
)

// src/main/connectAttempt.ts -> daemon/desktopcore/app/connectattempt.go
//
// The TS API is synchronous, so the adapter calls goPure, a fresh process
// each time. The tracker's state therefore lives in its history: the
// adapter sends every state-changing call since the last reset, Go replays
// them on a new AttemptTracker and then runs the call asked for. It
// answers with the result, every attempt's flags, and which attempts'
// contexts that call cancelled, so the adapter can abort the matching
// AbortControllers after the state is updated, as the TS does.
func init() {
	registerPure("main/connectAttempt.run", func(a []any) (any, error) {
		type call struct {
			Op string `json:"op"`
			ID int    `json:"id"`
		}
		var history []call
		if err := decodeInto(a, 0, &history); err != nil {
			return nil, err
		}
		var now call
		if err := decodeInto(a, 1, &now); err != nil {
			return nil, err
		}
		var t app.AttemptTracker
		attempts := map[int]*app.ConnectAttempt{}
		byID := func(id int) *app.ConnectAttempt {
			if at, ok := attempts[id]; ok {
				return at
			}
			// An attempt this tracker never made: its own flags are clear.
			return &app.ConnectAttempt{ID: id}
		}
		run := func(c call) (any, error) {
			switch c.Op {
			case "begin":
				at := t.Begin()
				attempts[at.ID] = at
				return at.ID, nil
			case "commit":
				t.Commit(byID(c.ID))
				return nil, nil
			case "cancel":
				if at := t.Cancel(); at != nil {
					return at.ID, nil
				}
				return nil, nil
			case "isCancelled":
				return t.IsCancelled(byID(c.ID)), nil
			case "end":
				t.End(byID(c.ID))
				return nil, nil
			case "hasActive":
				return t.HasActive(), nil
			case "reset":
				t.Reset()
				return nil, nil
			}
			return nil, fmt.Errorf("connectAttempt: unknown op %q", c.Op)
		}
		for _, c := range history {
			if _, err := run(c); err != nil {
				return nil, err
			}
		}
		live := map[int]bool{}
		for id, at := range attempts {
			live[id] = at.Context().Err() == nil
		}
		value, err := run(now)
		if err != nil {
			return nil, err
		}
		aborted := []int{}
		states := []map[string]any{}
		for id, at := range attempts {
			if live[id] && at.Context().Err() != nil {
				aborted = append(aborted, id)
			}
			cancelled, committed := t.State(at)
			states = append(states, map[string]any{"id": id, "cancelled": cancelled, "committed": committed})
		}
		sort.Ints(aborted)
		return map[string]any{"value": value, "aborted": aborted, "attempts": states}, nil
	})
}
