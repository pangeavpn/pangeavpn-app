package hub

// Port of src/shared/hubCredList.ts.
//
// Cache rules shared by every control-plane proxy method: one list of nodes,
// refreshed from the hub, reordered by what last worked, seeded when empty.

import (
	"context"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// CredKind is one kind of cached control-plane credentials.
type CredKind[C any] struct {
	// IsValid is the type guard: ok reports whether value is a usable C, and
	// c is that C. value is a decoded JSON value or a C.
	IsValid func(value any) (c C, ok bool)
	// Normalize trims a validated candidate, so padding from the hub never
	// reaches the cache.
	Normalize func(candidate C) C
	Same      func(a, b C) bool
}

// MergeAdvertised returns every node the hub named, deduplicated, or ok false
// (TS: null) when nothing changed. Caches every one, since one node's
// credentials would strand the client on rotation.
func MergeAdvertised[C any](kind CredKind[C], current []C, advertised []any) (next []C, ok bool) {
	next = RestoreCached(kind, advertised)
	if len(next) == 0 {
		return nil, false
	}

	// Keep the node that last worked in front when the hub still lists it, so a
	// refresh does not undo PromoteEntry.
	if len(current) > 0 {
		leader := current[0]
		at := -1
		for i, c := range next {
			if kind.Same(c, leader) {
				at = i
				break
			}
		}
		if at > 0 {
			next = moveToFront(next, at)
		}
	}

	unchanged := len(next) == len(current)
	for i := 0; unchanged && i < len(next); i++ {
		unchanged = kind.Same(next[i], current[i])
	}
	if unchanged {
		return nil, false
	}
	return next, true
}

// PromoteEntry moves the entry that just worked to the front, so the next
// start skips the dead ones. ok false (TS: null) when there is nothing to move.
func PromoteEntry[C any](list []C, index int) (next []C, ok bool) {
	if index <= 0 || index >= len(list) {
		return nil, false
	}
	return moveToFront(list, index), true
}

// Win is the answer an attempt gave and the index of the entry that gave it.
type Win[T any] struct {
	Value T
	Index int
}

// Attempt tries one entry. ok false is the TS `null`/`undefined`: no answer
// from this entry. A non-nil error is the TS throw.
type Attempt[C, T any] func(ctx context.Context, creds C, index int) (value T, ok bool, err error)

// FirstWorking tries every cached node until one answers, reporting which
// index won (ok false: none did, TS null). A node that fails or has a rotated
// key must not end the search; onError, when set, hears about each failure.
func FirstWorking[C, T any](ctx context.Context, list []C, attempt Attempt[C, T], onError func(err error, index int)) (Win[T], bool) {
	for index, creds := range list {
		value, ok, err := attempt(ctx, creds, index)
		if err != nil {
			if onError != nil {
				onError(err, index)
			}
			continue
		}
		if ok {
			return Win[T]{Value: value, Index: index}, true
		}
	}
	return Win[T]{}, false
}

// FastestWorking is FirstWorking with attempts overlapping, each started
// stagger after the one before: it settles on the first answer, or ok false
// once every attempt has failed. Like the TS, it does not cancel the attempts
// still running when it settles, and never starts a staggered attempt after.
func FastestWorking[C, T any](ctx context.Context, list []C, attempt Attempt[C, T], stagger time.Duration) (Win[T], bool) {
	if len(list) == 0 {
		return Win[T]{}, false
	}
	var (
		mu      sync.Mutex
		pending = len(list)
		settled bool
		timers  []*time.Timer
		result  Win[T]
		won     bool
		done    = make(chan struct{})
	)
	// finish runs with mu held.
	finish := func(w Win[T], ok bool) {
		if settled {
			return
		}
		settled = true
		for _, t := range timers {
			t.Stop()
		}
		result, won = w, ok
		close(done)
	}
	launch := func(creds C, index int) {
		go func() {
			value, ok, err := attempt(ctx, creds, index)
			mu.Lock()
			defer mu.Unlock()
			if err == nil && ok {
				finish(Win[T]{Value: value, Index: index}, true)
			}
			pending--
			if pending == 0 {
				finish(Win[T]{}, false)
			}
		}()
	}

	mu.Lock()
	for index, creds := range list {
		if index == 0 || stagger <= 0 {
			launch(creds, index)
			continue
		}
		timers = append(timers, time.AfterFunc(nodeTimerDelay(time.Duration(index)*stagger), func() {
			mu.Lock()
			defer mu.Unlock()
			// A timer that fired as the race settled must not launch.
			if !settled {
				launch(creds, index)
			}
		}))
	}
	mu.Unlock()
	<-done
	return result, won
}

// nodeTimerDelay is setTimeout's clamp: a delay under 1 ms or over
// 2147483647 ms runs after 1 ms.
func nodeTimerDelay(d time.Duration) time.Duration {
	if d < time.Millisecond || d > 2147483647*time.Millisecond {
		return time.Millisecond
	}
	return d
}

// RestoreCached returns the valid entries, normalized and deduplicated.
// Accepts a bare object too, the pre-list shape an existing install may still
// have on disk.
func RestoreCached[C any](kind CredKind[C], stored any) []C {
	if !clientkit.JSTruthy(stored) {
		return []C{}
	}
	var list []any
	switch t := stored.(type) {
	case []C:
		for _, c := range t {
			list = append(list, c)
		}
	default:
		list = jsListOrSingle(stored)
	}
	out := []C{}
	for _, candidate := range list {
		c, ok := kind.IsValid(candidate)
		if !ok {
			continue
		}
		normalized := kind.Normalize(c)
		duplicate := false
		for _, o := range out {
			if kind.Same(o, normalized) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			out = append(out, normalized)
		}
	}
	return out
}

// SeedCached returns the stored list, or copies of the shipped nodes when
// nothing usable is stored.
func SeedCached[C any](kind CredKind[C], stored any, defaults []C) []C {
	if restored := RestoreCached(kind, stored); len(restored) > 0 {
		return restored
	}
	return append(make([]C, 0, len(defaults)), defaults...)
}
