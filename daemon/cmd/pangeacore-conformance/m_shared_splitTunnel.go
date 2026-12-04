package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/splittunnel"
)

// src/shared/splitTunnel.ts -> daemon/internal/clientkit/splittunnel
func init() {
	registerPure("shared/splitTunnel.constants", func([]any) (any, error) {
		return map[string]any{"DEFAULT_SPLIT_TUNNEL_CONFIG": splittunnel.DefaultConfig()}, nil
	})
	registerPure("shared/splitTunnel.normalizeSplitTunnelConfig", func(a []any) (any, error) {
		fallback := splittunnel.DefaultConfig()
		if arg(a, 1) != clientkit.Undefined {
			if err := decodeInto(a, 1, &fallback); err != nil {
				return nil, err
			}
		}
		return splittunnel.NormalizeConfig(arg(a, 0), fallback), nil
	})
	registerPure("shared/splitTunnel.parseSplitTunnelInvalid", func(a []any) (any, error) {
		if invalid, ok := splittunnel.ParseInvalid(str(a, 0)); ok {
			return invalid, nil
		}
		return nil, nil
	})
	registerPure("shared/splitTunnel.parseCidrText", func(a []any) (any, error) {
		return splittunnel.ParseCidrText(str(a, 0)), nil
	})
	registerPure("shared/splitTunnel.splitRuleKey", func(a []any) (any, error) {
		return splittunnel.SplitRuleKey(str(a, 0), str(a, 1)), nil
	})
	registerPure("shared/splitTunnel.sameSplitRule", func(a []any) (any, error) {
		return splittunnel.SameSplitRule(str(a, 0), str(a, 1), str(a, 2)), nil
	})
	registerPure("shared/splitTunnel.withAppChange", func(a []any) (any, error) {
		return splittunnel.WithAppChange(rvStrings(arg(a, 0)), str(a, 1), arg(a, 2) == true, str(a, 3)), nil
	})
	registerPure("shared/splitTunnel.protectRulesFor", func(a []any) (any, error) {
		return splittunnel.ProtectRulesFor(str(a, 0), str(a, 1)), nil
	})
	registerOp("shared/splitTunnel.writer", stWriterOp)
}

// The writer is asynchronous and calls back into its backend and protect,
// which are JavaScript, so it runs in the long-lived session process, one Go
// Writer per TS writer, and the adapter pumps it:
//
//   - {kind: "call"} invokes a Writer method, which takes its place in line
//     at once (the adapter sends calls one at a time, in call order), and
//     replies with the invocation's id.
//   - {kind: "next"} hands over the answer to the last callback, if any, and
//     replies with the writer's next event: a callback for the adapter to
//     make ({callback}), or an invocation that has settled ({done}).
//
// A rejection from a JavaScript callback comes back as a token, and an
// invocation failing with it is reported with that token, so the adapter
// rethrows the very error the backend threw.
type stWriter struct {
	writer *splittunnel.Writer
	events chan map[string]any

	mu         sync.Mutex
	nextID     int
	callbacks  map[int]chan stAnswer
	nextInvoke int
}

type stAnswer struct {
	value any
	err   error
}

// stJSError is a rejection from a JavaScript callback.
type stJSError struct{ token any }

func (e stJSError) Error() string { return fmt.Sprintf("javascript error %v", e.token) }

// callback asks the adapter to call name(args...) and waits for its answer.
func (w *stWriter) callback(name string, args ...any) stAnswer {
	w.mu.Lock()
	w.nextID++
	id := w.nextID
	answer := make(chan stAnswer, 1)
	w.callbacks[id] = answer
	w.mu.Unlock()
	w.events <- map[string]any{"callback": map[string]any{"id": id, "name": name, "args": args}}
	return <-answer
}

type stBackend struct{ w *stWriter }

func (b stBackend) Get() (*splittunnel.Config, error) {
	answer := b.w.callback("get")
	if answer.err != nil || answer.value == nil {
		return nil, answer.err
	}
	var config splittunnel.Config
	if err := decodeInto([]any{answer.value}, 0, &config); err != nil {
		return nil, err
	}
	return &config, nil
}

func (b stBackend) Set(body splittunnel.WriteBody, current splittunnel.Config) (*splittunnel.Result, error) {
	answer := b.w.callback("set", body, current)
	if answer.err != nil || answer.value == nil {
		return nil, answer.err
	}
	var result splittunnel.Result
	if err := decodeInto([]any{answer.value}, 0, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func stWriterOp(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
	var in struct {
		Kind     string          `json:"kind"`
		WriterID int             `json:"writerId"`
		Platform string          `json:"platform"`
		Method   string          `json:"method"`
		Args     json.RawMessage `json:"args"`
		Answer   *struct {
			ID    int             `json:"id"`
			Value json.RawMessage `json:"value"`
			Error any             `json:"error"`
		} `json:"answer"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	w := s.Object(fmt.Sprintf("splitTunnelWriter/%d", in.WriterID), func() any {
		w := &stWriter{events: make(chan map[string]any), callbacks: map[int]chan stAnswer{}}
		w.writer = splittunnel.NewWriter(stBackend{w}, in.Platform, func() []string {
			answer := w.callback("protect")
			// protect cannot fail in Go; a throwing JavaScript protect is outside the port.
			return rvStrings(answer.value)
		})
		return w
	}).(*stWriter)

	switch in.Kind {
	case "call":
		var args []any
		if len(in.Args) > 0 {
			if err := json.Unmarshal(in.Args, &args); err != nil {
				return nil, err
			}
		}
		var outcome <-chan splittunnel.Outcome
		switch in.Method {
		case "setEnabled":
			outcome = w.writer.SetEnabled(arg(args, 0) == true)
		case "setApp":
			outcome = w.writer.SetApp(str(args, 0), arg(args, 1) == true)
		case "setCidrs":
			outcome = w.writer.SetCidrs(str(args, 0))
		default:
			return nil, fmt.Errorf("splitTunnel writer: unknown method %q", in.Method)
		}
		w.mu.Lock()
		w.nextInvoke++
		id := w.nextInvoke
		w.mu.Unlock()
		go func() {
			o := <-outcome
			done := map[string]any{"invocation": id}
			var jsErr stJSError
			switch {
			case o.Err == nil:
				done["result"] = o.Result
			case errors.Is(o.Err, splittunnel.ErrUnsupported):
				done["error"] = map[string]any{"unsupported": true}
			case errors.As(o.Err, &jsErr):
				done["error"] = map[string]any{"token": jsErr.token}
			default:
				done["error"] = map[string]any{"message": o.Err.Error()}
			}
			w.events <- map[string]any{"done": done}
		}()
		return map[string]any{"invocation": id}, nil
	case "next":
		if in.Answer != nil {
			w.mu.Lock()
			answer := w.callbacks[in.Answer.ID]
			delete(w.callbacks, in.Answer.ID)
			w.mu.Unlock()
			if answer == nil {
				return nil, fmt.Errorf("splitTunnel writer: no callback %d", in.Answer.ID)
			}
			if in.Answer.Error != nil {
				answer <- stAnswer{err: stJSError{in.Answer.Error}}
			} else {
				var value any
				if len(in.Answer.Value) > 0 {
					decoded, err := decodeJS(in.Answer.Value)
					if err != nil {
						return nil, err
					}
					value = decoded
				}
				answer <- stAnswer{value: value}
			}
		}
		select {
		case event := <-w.events:
			return event, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, fmt.Errorf("splitTunnel writer: unknown kind %q", in.Kind)
}
