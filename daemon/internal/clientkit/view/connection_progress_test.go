package view

import "testing"

// The old TS test drives the injectable scheduler; this covers the Go-timer
// default, which it cannot reach: cancelling before the first delay shows nothing.
func TestScheduleConnectionMessagesAfterCancels(t *testing.T) {
	shown := make(chan string, 3)
	clear := ScheduleConnectionMessagesAfter([3]string{"a", "b", "c"}, func(m string) { shown <- m })
	clear()
	select {
	case m := <-shown:
		t.Fatalf("showed %q after cancel", m)
	default:
	}
}
