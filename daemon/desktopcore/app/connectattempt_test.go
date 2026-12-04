package app

import "testing"

func TestAttemptTracker(t *testing.T) {
	var tr AttemptTracker
	if tr.Cancel() != nil || tr.HasActive() {
		t.Fatal("an idle tracker has nothing to cancel")
	}
	first := tr.Begin()
	if first.ID != 1 || tr.IsCancelled(first) || !tr.HasActive() {
		t.Fatal("a fresh attempt is live")
	}
	// A second press supersedes the first and cancels its context.
	second := tr.Begin()
	if !tr.IsCancelled(first) || first.Context().Err() == nil || tr.IsCancelled(second) {
		t.Fatal("supersede")
	}
	tr.End(first) // a stale end leaves the live attempt alone
	tr.Commit(first)
	if tr.IsCancelled(second) {
		t.Fatal("a stale attempt cleared the current one")
	}
	// Cancel marks before it aborts.
	done := make(chan bool, 1)
	go func() {
		<-second.Context().Done()
		done <- tr.IsCancelled(second)
	}()
	if tr.Cancel() != second || tr.Cancel() != nil {
		t.Fatal("cancel reports the attempt once")
	}
	if !<-done {
		t.Fatal("the abort was seen before the cancel")
	}
	third := tr.Begin()
	tr.Commit(third)
	if tr.Cancel() != nil || tr.IsCancelled(third) || third.Context().Err() != nil {
		t.Fatal("a committed attempt cannot be cancelled")
	}
	tr.End(third)
	if tr.HasActive() || tr.Cancel() != nil {
		t.Fatal("an ended attempt is gone")
	}
	tr.Reset()
	if tr.Begin().ID != 1 {
		t.Fatal("reset restarts the ids")
	}
}
