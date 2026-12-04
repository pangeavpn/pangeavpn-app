package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/app"
)

// src/main/serverFallback.ts -> daemon/desktopcore/app/serverfallback.go
//
// runServerFallback's loop runs in Go; the test's attempt and isRetryable
// run in the adapter through the callback bridge. Values cross as keys
// into adapter-held maps, both ways: the adapter wraps attempt so it
// always resolves an envelope, {ok, key}, holding the resolved value or
// the thrown one under key. isRetryable is then called with the very
// object attempt threw, and the failure that ends the run is rethrown by
// identity (the old test checks `error === failure`), as is the value a
// successful attempt resolved.
func init() {
	registerPure("main/serverFallback.buildServerRetryOrder", func(a []any) (any, error) {
		list, _ := arg(a, 0).([]any)
		servers := make([]app.RetryServer, 0, len(list))
		for _, item := range list {
			obj, _ := item.(map[string]any)
			s := app.RetryServer{}
			s.ID, _ = obj["id"].(string)
			// typeof load === "number": NaN and ±Infinity included, rejected by loadOf.
			if n, ok := obj["load"].(float64); ok {
				s.Load = &n
			}
			servers = append(servers, s)
		}
		return app.BuildServerRetryOrder(servers, str(a, 1)), nil
	})
	registerCallbackOp("main/serverFallback.runServerFallback", func(ctx context.Context, r *callbackRun, raw json.RawMessage) (any, error) {
		var a struct {
			ServerIDs []string `json:"serverIds"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		attempt := func(ctx context.Context, serverID string, index int) (float64, error) {
			v, err := r.Call(ctx, "attempt", map[string]any{"serverId": serverID, "index": index})
			if err != nil {
				return 0, err
			}
			var env struct {
				OK  bool    `json:"ok"`
				Key float64 `json:"key"`
			}
			if err := json.Unmarshal(v, &env); err != nil {
				return 0, err
			}
			if !env.OK {
				return 0, &attemptFailure{key: env.Key}
			}
			return env.Key, nil
		}
		isRetryable := func(ctx context.Context, err error) (bool, error) {
			var failure *attemptFailure
			if !errors.As(err, &failure) {
				return false, nil
			}
			v, cerr := r.Call(ctx, "isRetryable", map[string]any{"key": failure.key})
			if cerr != nil {
				return false, cerr
			}
			value, derr := decodeJS(v)
			if derr != nil {
				return false, derr
			}
			return toBooleanJS(value), nil
		}
		result, err := app.RunServerFallback(ctx, a.ServerIDs, attempt, isRetryable)
		var failure *attemptFailure
		if errors.As(err, &failure) {
			return nil, &ErrorReply{Kind: "attempt", Message: "attempt failed", Fields: map[string]any{"key": failure.key}}
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"serverId": result.ServerID, "key": result.Value}, nil
	})
}

// attemptFailure is a rejected attempt; key names the thrown value in the adapter.
type attemptFailure struct{ key float64 }

func (e *attemptFailure) Error() string { return "attempt failed" }
