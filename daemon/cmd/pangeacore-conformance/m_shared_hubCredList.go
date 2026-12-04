package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/hub"
)

// src/shared/hubCredList.ts -> daemon/internal/clientkit/hub/credlist.go
//
// firstWorking and fastestWorking take callbacks that live in the old test.
// The Go function runs in a goroutine (a "callback run"); each callback it
// makes becomes an event the adapter polls for with step "next", runs in
// JavaScript, and answers with step "reply". Go makes every scheduling
// decision; JavaScript only runs the callbacks and reports how they ended.

// hubJSReply is how a JavaScript callback ended.
type hubJSReply struct {
	// OK is a non-null, non-undefined result (TS `value !== null && value !== undefined`).
	OK bool `json:"ok"`
	// Value is the result itself, for callbacks whose result Go reads.
	Value any `json:"value"`
	// Threw reports a throw or rejection; Message is String(error).
	Threw   bool   `json:"threw"`
	Message string `json:"message"`
}

// hubJSRun is one callback run.
type hubJSRun struct {
	mu       sync.Mutex
	cond     *sync.Cond
	queue    []map[string]any
	wake     chan struct{}
	replies  map[int]chan hubJSReply
	nextCall int
	// launched and settled order launch events by index (see awaitTurn).
	launched int
	settled  bool
}

func hubRun(s *Session, run string) *hubJSRun {
	return s.Object("hubJSRun/"+run, func() any {
		r := &hubJSRun{wake: make(chan struct{}, 1), replies: map[int]chan hubJSReply{}}
		r.cond = sync.NewCond(&r.mu)
		return r
	}).(*hubJSRun)
}

func (r *hubJSRun) push(event map[string]any) {
	r.mu.Lock()
	r.queue = append(r.queue, event)
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// call runs callback fn in JavaScript and waits for how it ended. A turn of
// 0 or more orders the call among launches (see awaitTurn).
func (r *hubJSRun) call(fn string, fields map[string]any, turn int) hubJSReply {
	event := map[string]any{"fn": fn}
	for k, v := range fields {
		event[k] = v
	}
	ch := make(chan hubJSReply, 1)
	r.mu.Lock()
	if turn >= 0 {
		r.awaitTurn(turn)
	}
	r.nextCall++
	event["call"] = r.nextCall
	r.replies[r.nextCall] = ch
	// Queued under the same lock that hands the turn on, so events reach
	// JavaScript in launch order.
	r.queue = append(r.queue, event)
	r.mu.Unlock()
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return <-ch
}

// notify runs callback fn in JavaScript without waiting for it.
func (r *hubJSRun) notify(fn string, fields map[string]any) {
	event := map[string]any{"fn": fn}
	for k, v := range fields {
		event[k] = v
	}
	r.push(event)
}

// finish ends the run with result.
func (r *hubJSRun) finish(result any) {
	r.mu.Lock()
	r.settled = true
	r.cond.Broadcast()
	r.mu.Unlock()
	r.push(map[string]any{"done": true, "result": result})
}

// awaitTurn, called with mu held, holds the launch of attempt index until
// every lower index has launched. Goroutines start in no particular order,
// but JavaScript starts attempts launched together in index order, and the
// old test observes it. Once the run has settled, nothing waits.
func (r *hubJSRun) awaitTurn(index int) {
	for r.launched != index && !r.settled {
		r.cond.Wait()
	}
	if r.launched == index {
		r.launched++
	}
	r.cond.Broadcast()
}

func (r *hubJSRun) next(ctx context.Context) (map[string]any, error) {
	for {
		r.mu.Lock()
		if len(r.queue) > 0 {
			event := r.queue[0]
			r.queue = r.queue[1:]
			r.mu.Unlock()
			return event, nil
		}
		r.mu.Unlock()
		select {
		case <-r.wake:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (r *hubJSRun) reply(call int, rep hubJSReply) {
	r.mu.Lock()
	ch := r.replies[call]
	delete(r.replies, call)
	r.mu.Unlock()
	if ch != nil {
		ch <- rep
	}
}

// hubJSAttempt is an Attempt whose body is the JavaScript callback. Go only
// needs to know whether it answered; the adapter keeps the value.
func hubJSAttempt(r *hubJSRun, ordered bool) hub.Attempt[int, struct{}] {
	return func(_ context.Context, _ int, index int) (struct{}, bool, error) {
		turn := -1
		if ordered {
			turn = index
		}
		rep := r.call("attempt", map[string]any{"index": index}, turn)
		if rep.Threw {
			return struct{}{}, false, errors.New(rep.Message)
		}
		return struct{}{}, rep.OK, nil
	}
}

// hubWinIndex is a Win as the adapter reads it: the index, or null.
func hubWinIndex[T any](w hub.Win[T], ok bool) any {
	if !ok {
		return nil
	}
	return w.Index
}

// hubCredKinds are the CredKinds a TS caller can hand to the generic
// functions: those a ported module exports (tagged by its adapter).
var hubCredKinds = map[string]hubCredKindShim{}

type hubCredKindShim interface {
	restore(stored any) (any, error)
	seed(stored any, defaults any) (any, error)
	merge(current any, advertised []any) (any, error)
}

type hubCredKind[C any] struct{ kind hub.CredKind[C] }

func (k hubCredKind[C]) restore(stored any) (any, error) {
	return hub.RestoreCached(k.kind, stored), nil
}

func (k hubCredKind[C]) seed(stored any, defaults any) (any, error) {
	var d []C
	if err := decodeInto([]any{defaults}, 0, &d); err != nil {
		return nil, err
	}
	return hub.SeedCached(k.kind, stored, d), nil
}

func (k hubCredKind[C]) merge(current any, advertised []any) (any, error) {
	var c []C
	if err := decodeInto([]any{current}, 0, &c); err != nil {
		return nil, err
	}
	return hubNullableList(hub.MergeAdvertised(k.kind, c, advertised)), nil
}

func hubCredKindArg(a []any, i int) (hubCredKindShim, error) {
	name := str(a, i)
	k, ok := hubCredKinds[name]
	if !ok {
		return nil, fmt.Errorf("hubCredList: no Go CredKind %q", name)
	}
	return k, nil
}

func init() {
	registerPure("shared/hubCredList.mergeAdvertised", func(a []any) (any, error) {
		k, err := hubCredKindArg(a, 0)
		if err != nil {
			return nil, err
		}
		advertised, _ := arg(a, 2).([]any)
		return k.merge(arg(a, 1), advertised)
	})
	registerPure("shared/hubCredList.promoteEntry", func(a []any) (any, error) {
		list, _ := arg(a, 0).([]any)
		index, err := hubIntArg(a, 1)
		if err != nil {
			return nil, err
		}
		return hubNullableList(hub.PromoteEntry(list, index)), nil
	})
	registerPure("shared/hubCredList.restoreCached", func(a []any) (any, error) {
		k, err := hubCredKindArg(a, 0)
		if err != nil {
			return nil, err
		}
		return k.restore(arg(a, 1))
	})
	registerPure("shared/hubCredList.seedCached", func(a []any) (any, error) {
		k, err := hubCredKindArg(a, 0)
		if err != nil {
			return nil, err
		}
		return k.seed(arg(a, 1), arg(a, 2))
	})

	registerOp("shared/hubCredList.firstWorking", func(_ context.Context, s *Session, raw json.RawMessage) (any, error) {
		var a struct {
			Run        string `json:"run"`
			Count      int    `json:"count"`
			HasOnError bool   `json:"hasOnError"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		r := hubRun(s, a.Run)
		var onError func(error, int)
		if a.HasOnError {
			onError = func(_ error, index int) { r.notify("onError", map[string]any{"index": index}) }
		}
		go func() {
			w, ok := hub.FirstWorking(context.Background(), make([]int, a.Count), hubJSAttempt(r, false), onError)
			r.finish(hubWinIndex(w, ok))
		}()
		return true, nil
	})
	registerOp("shared/hubCredList.fastestWorking", func(_ context.Context, s *Session, raw json.RawMessage) (any, error) {
		var a struct {
			Run       string  `json:"run"`
			Count     int     `json:"count"`
			StaggerMs float64 `json:"staggerMs"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		r := hubRun(s, a.Run)
		stagger := time.Duration(a.StaggerMs * float64(time.Millisecond))
		go func() {
			w, ok := hub.FastestWorking(context.Background(), make([]int, a.Count), hubJSAttempt(r, true), stagger)
			r.finish(hubWinIndex(w, ok))
		}()
		return true, nil
	})
	// The polling side of every callback run.
	registerOp("shared/hubCredList.callbacks", func(ctx context.Context, s *Session, raw json.RawMessage) (any, error) {
		var a struct {
			Run  string `json:"run"`
			Step string `json:"step"`
			Call int    `json:"call"`
			// TimeoutMs bounds a "next" (0: wait for an event); on expiry it
			// returns {"idle": true}.
			TimeoutMs float64 `json:"timeoutMs"`
			hubJSReply
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		r := hubRun(s, a.Run)
		switch a.Step {
		case "next":
			if a.TimeoutMs <= 0 {
				return r.next(ctx)
			}
			waitCtx, cancel := context.WithTimeout(ctx, time.Duration(a.TimeoutMs*float64(time.Millisecond)))
			defer cancel()
			event, err := r.next(waitCtx)
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				return map[string]any{"idle": true}, nil
			}
			return event, err
		case "reply":
			r.reply(a.Call, a.hubJSReply)
			return true, nil
		}
		return nil, fmt.Errorf("hubCredList.callbacks: unknown step %q", a.Step)
	})
}
