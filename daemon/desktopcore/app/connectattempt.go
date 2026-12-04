package app

import (
	"context"
	"sync"
)

// Port of src/main/connectAttempt.ts: tracks the one in-flight connect
// attempt so the user can stop it. IsCancelled checked immediately before
// the daemon connect is what makes stop mean stopped.

// ConnectAttempt is one Connect press.
type ConnectAttempt struct {
	// ID is monotonic: cancelling by id can't kill a newer attempt.
	ID int
	// cancelled and committed are guarded by the tracker that made the attempt.
	cancelled bool
	// committed: past the point where tearing the tunnel down would be wrong.
	committed bool
	ctx       context.Context
	abort     context.CancelFunc
}

// Context ends when the attempt is cancelled; the attempt's HTTP requests
// run under it (the TS's controller.signal).
func (a *ConnectAttempt) Context() context.Context { return a.ctx }

// AttemptTracker holds the current attempt. The zero value is ready.
type AttemptTracker struct {
	mu      sync.Mutex
	current *ConnectAttempt
	nextID  int
}

// Begin opens a new attempt, replacing (and cancelling) any previous one: a
// second Connect press supersedes the first rather than racing it.
func (t *AttemptTracker) Begin() *ConnectAttempt {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.current != nil && !t.current.cancelled {
		t.cancelLocked()
	}
	if t.nextID == 0 {
		t.nextID = 1
	}
	ctx, abort := context.WithCancel(context.Background())
	t.current = &ConnectAttempt{ID: t.nextID, ctx: ctx, abort: abort}
	t.nextID++
	return t.current
}

// Commit marks the attempt past its point of no return: once the tunnel is
// up, Stop must disconnect explicitly instead of racing a cancel.
func (t *AttemptTracker) Commit(a *ConnectAttempt) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.current != nil && t.current.ID == a.ID {
		t.current.committed = true
	}
}

// Cancel cancels the in-flight attempt, if any, and returns it so the caller
// knows whether to tear a tunnel down. A committed attempt cannot be
// cancelled here.
func (t *AttemptTracker) Cancel() *ConnectAttempt {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cancelLocked()
}

func (t *AttemptTracker) cancelLocked() *ConnectAttempt {
	c := t.current
	if c == nil || c.cancelled || c.committed {
		return nil
	}
	c.cancelled = true
	// Abort AFTER marking cancelled: anything woken by the abort that
	// re-reads the flag must never observe a live attempt whose requests
	// are already dead.
	c.abort()
	return c
}

// IsCancelled is true once a has been cancelled, or superseded by a newer
// attempt. It is checked above all immediately before the daemon connect.
func (t *AttemptTracker) IsCancelled(a *ConnectAttempt) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return a.cancelled || t.current == nil || t.current.ID != a.ID
}

// End clears the attempt when it finishes normally, so a later cancel
// press is a no-op. Only the attempt that owns the slot may clear it.
func (t *AttemptTracker) End(a *ConnectAttempt) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.current != nil && t.current.ID == a.ID {
		t.current = nil
	}
}

// HasActive reports whether a connect attempt is in flight right now.
func (t *AttemptTracker) HasActive() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.current != nil && !t.current.cancelled
}

// State reports an attempt's flags as the tracker holds them.
func (t *AttemptTracker) State(a *ConnectAttempt) (cancelled, committed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return a.cancelled, a.committed
}

// Reset drops any attempt state, ids included (the TS's test seam).
func (t *AttemptTracker) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.current = nil
	t.nextID = 1
}
