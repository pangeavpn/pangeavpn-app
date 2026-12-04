package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/store"
)

// src/main/panicWipe.ts -> daemon/desktopcore/store/panicwipe.go
//
// performPanicWipe takes the test's action callbacks. They cannot cross the
// bridge, so the wipe runs in Go on a callbackPump: each time the Go code
// calls an action, the pending op returns {call: {action, args}}; the
// adapter runs the TS callback and resumes with its error (or null), and
// the Go code carries on. The order of calls is decided in Go alone.

type pumpCall struct {
	Action string `json:"action"`
	Args   []any  `json:"args"`
}

type callbackPump struct {
	calls    chan pumpCall
	results  chan error
	finished chan error
}

func newCallbackPump(run func(call func(action string, args ...any) error) error) *callbackPump {
	p := &callbackPump{calls: make(chan pumpCall), results: make(chan error), finished: make(chan error, 1)}
	go func() { p.finished <- run(p.call) }()
	return p
}

func (p *callbackPump) call(action string, args ...any) error {
	if args == nil {
		args = []any{}
	}
	p.calls <- pumpCall{Action: action, Args: args}
	return <-p.results
}

// next waits for the Go side's next callback, or its end.
func (p *callbackPump) next(ctx context.Context) (any, error) {
	select {
	case c := <-p.calls:
		// encodeJS: a callback argument may be NaN (a pid), which JSON cannot carry.
		return encodeJS(map[string]any{"call": map[string]any{"action": c.Action, "args": c.Args}}), nil
	case err := <-p.finished:
		if err != nil {
			return nil, err
		}
		return map[string]any{"done": true}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (p *callbackPump) resume(ctx context.Context, callbackError *string) (any, error) {
	var err error
	if callbackError != nil {
		err = errors.New(*callbackError)
	}
	select {
	case p.results <- err:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return p.next(ctx)
}

// panicContext reads a PanicWipeContext the way the TS reads its fields.
func panicContext(v any) store.PanicWipeContext {
	m, _ := v.(map[string]any)
	s := func(k string) string { x, _ := m[k].(string); return x }
	pid, ok := m["appPid"].(float64)
	if !ok {
		pid = math.NaN()
	}
	return store.PanicWipeContext{
		Platform:     s("platform"),
		IsPackaged:   m["isPackaged"] == true,
		AppPID:       pid,
		HomeDir:      s("homeDir"),
		AppDataDir:   s("appDataDir"),
		UserDataDir:  s("userDataDir"),
		LogsDir:      s("logsDir"),
		UserStateDir: s("userStateDir"),
	}
}

func init() {
	registerPure("main/panicWipe.constants", func([]any) (any, error) {
		return map[string]any{
			"PANIC_WIPE_ACCELERATOR":       store.PanicWipeAccelerator,
			"PANIC_DOUBLE_PRESS_WINDOW_MS": float64(store.PanicDoublePressWindowMS),
		}, nil
	})
	registerPure("main/panicWipe.userStatePathsToRemove", func(a []any) (any, error) {
		return store.UserStatePathsToRemove(panicContext(arg(a, 0))), nil
	})
	registerPure("main/panicWipe.deferredUserCleanupCommand", func(a []any) (any, error) {
		if c := store.DeferredUserCleanupCommand(panicContext(arg(a, 0))); c != nil {
			return c, nil
		}
		return nil, nil
	})

	registerOp("main/panicWipe", func(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
		var a struct {
			Method string          `json:"method"`
			WipeID int             `json:"wipeId"`
			Ctx    json.RawMessage `json:"ctx"`
			Error  *string         `json:"error"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		key := fmt.Sprintf("panicWipe/%d", a.WipeID)
		switch a.Method {
		case "perform":
			wireCtx, err := decodeJS(a.Ctx)
			if err != nil {
				return nil, err
			}
			wipeCtx := panicContext(wireCtx)
			pump := s.Object(key, func() any {
				return newCallbackPump(func(call func(string, ...any) error) error {
					return store.PerformPanicWipe(wipeCtx, store.PanicWipeActions{
						LowerLock:              func() error { return call("lowerLock") },
						RequestDaemonUninstall: func(pid float64) error { return call("requestDaemonUninstall", pid) },
						StopDaemonProcess:      func() error { return call("stopDaemonProcess") },
						RemoveLoginItem:        func() error { return call("removeLoginItem") },
						RemovePath:             func(target string) error { return call("removePath", target) },
						SpawnDetached: func(file string, args []string) error {
							return call("spawnDetached", file, args)
						},
						Notify: func(phase store.PanicPhase) error { return call("notify", string(phase)) },
						Quit:   func() error { return call("quit") },
						Logf:   func(message string) error { return call("logf", message) },
					})
				})
			}).(*callbackPump)
			return pump.next(ctx)
		case "resume":
			pump, ok := s.Object(key, func() any { return nil }).(*callbackPump)
			if !ok {
				return nil, fmt.Errorf("no panic wipe %d in progress", a.WipeID)
			}
			return pump.resume(ctx, a.Error)
		}
		return nil, fmt.Errorf("panicWipe.%s is not ported", a.Method)
	})
}
