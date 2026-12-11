package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// A cancel read on the line after its request (controller.abort() straight
// after the call, as hubTransport.test.ts does) must end that request, in
// whatever order their goroutines come to run. Handled on a goroutine from
// the first, the cancel now and then ran before the request had registered
// and was lost; the request then ran to its timeout (8 s in that test).
func TestCancelReadRightAfterItsRequest(t *testing.T) {
	registerOp("test/session.wait", func(ctx context.Context, _ *Session, _ json.RawMessage) (any, error) {
		select {
		case <-ctx.Done():
			return "cancelled", nil
		case <-time.After(5 * time.Second):
			return "ran out", nil
		}
	})
	s := newSession()
	for i := 0; i < 300; i++ {
		id := 2*i + 1
		// main.go's read loop: each line admitted as read, then run on a
		// goroutine. The cancel's goroutine is started first here, the
		// order that lost it.
		run := s.Admit(Request{ID: id, Op: "test/session.wait"})
		cancel := s.Admit(Request{ID: id + 1, Op: "cancel", Args: json.RawMessage(fmt.Sprintf(`{"target":%d}`, id))})
		go cancel()
		done := make(chan Reply, 1)
		go func() { done <- run() }()
		select {
		case reply := <-done:
			if reply.Result != "cancelled" {
				t.Fatalf("request %d: %v, want cancelled", id, reply.Result)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("request %d was not cancelled", id)
		}
	}
	s.mu.Lock()
	left := len(s.cancels)
	s.mu.Unlock()
	if left != 0 {
		t.Errorf("%d requests still registered after they finished", left)
	}
}
