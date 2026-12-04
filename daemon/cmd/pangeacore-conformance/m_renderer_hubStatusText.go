package main

import (
	"fmt"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// src/renderer/hubStatusText.ts -> daemon/internal/clientkit/view/hub_status_text.go
func init() {
	registerPure("renderer/hubStatusText.constants", func([]any) (any, error) {
		keys := []any{}
		for _, name := range view.HubMethodNames {
			keys = append(keys, []any{name, view.HubMethodTitleKeys[name]})
		}
		return map[string]any{"HUB_METHOD_TITLE_KEYS": keys}, nil
	})
	registerPure("renderer/hubStatusText.hubActiveText", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			var status view.HubStatus
			if err := decodeInto(args, 0, &status); err != nil {
				return nil, err
			}
			return view.HubActiveText(status, t), nil
		})
	})
	registerPure("renderer/hubStatusText.hubTestText", func(a []any) (any, error) {
		return rvTranslated(a, func(args []any, t view.Translate) (any, error) {
			var result view.HubMethodTestResult
			if err := decodeInto(args, 0, &result); err != nil {
				return nil, err
			}
			return view.HubTestText(result, t), nil
		})
	})
}

// rvNeedTranslation stops a replay at the first t call the adapter has not
// answered yet.
type rvNeedTranslation struct {
	key    string
	params []view.Param
}

// rvTranslated runs a function that takes the renderer's t, which is a
// JavaScript callback. a[0] holds the [key, text] answers the adapter has
// collected so far, in call order; the rest are the function's own
// arguments. Each t call is answered from that list; at the first call past
// its end the run stops and asks the adapter for it ({need}), and the
// adapter calls the real t and runs the whole function again with one more
// answer. The functions are deterministic, so every run makes the same
// calls, and the real t sees each call exactly once, in the TypeScript's
// order. The finished result comes back as {done}.
func rvTranslated(a []any, run func(args []any, t view.Translate) (any, error)) (result any, err error) {
	answers, _ := arg(a, 0).([]any)
	next := 0
	t := func(key string, params []view.Param) string {
		if next < len(answers) {
			pair, _ := answers[next].([]any)
			next++
			if len(pair) != 2 || pair[0] != key {
				panic(fmt.Sprintf("replay diverged: t(%q) where the last run asked for %v", key, pair))
			}
			text, _ := pair[1].(string)
			return text
		}
		panic(rvNeedTranslation{key, params})
	}
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		need, ok := r.(rvNeedTranslation)
		if !ok {
			panic(r)
		}
		request := map[string]any{"key": need.key}
		if need.params != nil {
			pairs := []any{}
			for _, p := range need.params {
				pairs = append(pairs, []any{p.Name, p.Value})
			}
			request["params"] = pairs
		}
		result, err = map[string]any{"need": request}, nil
	}()
	done, err := run(a[min(1, len(a)):], t)
	if err != nil {
		return nil, err
	}
	return map[string]any{"done": done}, nil
}
