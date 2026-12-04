package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/deaddrop"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// src/main/deadDrop.ts -> daemon/desktopcore/deaddrop/deaddrop.go
//
// fetchDeadDropPayload takes a fetchText callback from the old test. It runs
// as a callback run (see m_shared_hubCredList.go): Go calls fetchText, the
// adapter runs it and replies with what it resolved to.
func init() {
	registerPure("main/deadDrop.constants", func([]any) (any, error) {
		return map[string]any{
			"DEAD_DROP_URLS":            deaddrop.DeadDropURLs(),
			"DEAD_DROP_MIN_INTERVAL_MS": deaddrop.DeadDropMinIntervalMs,
		}, nil
	})
	registerPure("main/deadDrop.deadDropDue", func(a []any) (any, error) {
		return deaddrop.DeadDropDue(deadDropNumber(arg(a, 0)), deadDropNumber(arg(a, 1))), nil
	})
	registerOp("main/deadDrop.httpsGetText", func(ctx context.Context, _ *Session, raw json.RawMessage) (any, error) {
		var a struct {
			URL       string   `json:"url"`
			TimeoutMs *float64 `json:"timeoutMs"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		timeout := 6000 * time.Millisecond
		if a.TimeoutMs != nil {
			timeout = deadDropDuration(*a.TimeoutMs)
		}
		body, ok, err := deaddrop.HTTPSGetText(ctx, a.URL, timeout)
		if err != nil {
			return nil, &ErrorReply{Kind: "Error", Fields: map[string]any{"message": err.Error()}}
		}
		if !ok {
			return nil, nil
		}
		return clientkit.JSDecodeUTF8(body), nil
	})
	registerOp("main/deadDrop.fetchDeadDropPayload", func(_ context.Context, s *Session, raw json.RawMessage) (any, error) {
		// options arrives toWire-encoded, minus fetchText, which stays in
		// JavaScript; hasFetchText says whether there was one.
		var a struct {
			Run          string          `json:"run"`
			Options      json.RawMessage `json:"options"`
			HasFetchText bool            `json:"hasFetchText"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		options, err := decodeJS(a.Options)
		if err != nil {
			return nil, err
		}
		o, _ := options.(map[string]any)
		opts, typeError, err := deadDropFetchOptions(o)
		if err != nil {
			return nil, err
		}
		r := hubRun(s, a.Run)
		if a.HasFetchText {
			opts.FetchText = func(_ context.Context, url string, timeout time.Duration) ([]byte, error) {
				rep := r.call("fetchText", map[string]any{
					"url":       url,
					"timeoutMs": float64(timeout) / float64(time.Millisecond),
				}, -1)
				if rep.Threw {
					return nil, errors.New(rep.Message)
				}
				return deadDropFetched(rep.Value)
			}
		}
		go func() {
			result, ok := deaddrop.FetchDeadDropPayload(context.Background(), opts)
			switch {
			case ok:
				r.finish(result)
			case typeError != "":
				// The TS reached a url that is not a string and threw.
				r.finish(map[string]any{"typeError": typeError})
			default:
				r.finish(nil)
			}
		}()
		return true, nil
	})
}

// deadDropFetchOptions reads DeadDropFetchOptions. A urls entry that is not a
// string makes the TS throw when the loop reaches it, so the Go gets the
// entries before it, and typeError says what to throw if none of them worked.
func deadDropFetchOptions(o map[string]any) (deaddrop.FetchOptions, string, error) {
	keys, _ := o["keys"].(map[string]any)
	active, _ := keys["active"].(string)
	reserve, _ := keys["reserve"].(string)
	opts := deaddrop.FetchOptions{
		Keys:   hub.DeadDropKeys{Active: active, Reserve: reserve},
		MinSeq: deadDropNumber(o["minSeq"]),
		NowMs:  deadDropNumber(o["nowMs"]),
	}
	typeError := ""
	switch urls := o["urls"].(type) {
	case nil:
	case string:
		// for...of walks a string's characters, none of them "https://".
		opts.URLs = []string{}
	case []any:
		opts.URLs = []string{}
		for _, u := range urls {
			s, ok := u.(string)
			if !ok {
				typeError = "url.startsWith is not a function"
				break
			}
			opts.URLs = append(opts.URLs, s)
		}
	default:
		if urls != clientkit.Undefined {
			opts.URLs = []string{}
			typeError = "urls is not iterable"
		}
	}
	switch t := o["timeoutMs"].(type) {
	case nil:
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return opts, "", fmt.Errorf("deadDrop: timeoutMs %v cannot cross to Go", t)
		}
		d := deadDropDuration(t)
		opts.Timeout = &d
	default:
		if t != clientkit.Undefined {
			return opts, "", fmt.Errorf("deadDrop: timeoutMs %v cannot cross to Go", t)
		}
	}
	return opts, typeError, nil
}

func deadDropDuration(ms float64) time.Duration {
	return time.Duration(ms * float64(time.Millisecond))
}

// deadDropFetched is the body a fetchText resolved to: the adapter sends a
// string as {text} and a Buffer as {bytes}, and a falsy value as null.
func deadDropFetched(v any) ([]byte, error) {
	m, _ := v.(map[string]any)
	if text, ok := m["text"].(string); ok {
		return []byte(text), nil
	}
	if b64, ok := m["bytes"].(string); ok {
		return base64.StdEncoding.DecodeString(b64)
	}
	return nil, nil
}
