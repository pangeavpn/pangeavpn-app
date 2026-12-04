package loop

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestAsyncRunsUntilFirstAwaitThenCallerContinues(t *testing.T) {
	l := NewVirtual(time.Unix(0, 0))
	var log []string
	l.Post(func() {
		gate := l.NewPromise()
		l.Go(func() {
			log = append(log, "a1")
			l.Await(gate)
			log = append(log, "a2")
		})
		log = append(log, "caller")
		l.Go(func() {
			log = append(log, "b1")
			l.Await(l.Resolved(nil))
			log = append(log, "b2")
			gate.Resolve(nil)
		})
		log = append(log, "caller2")
	})
	l.RunPending()
	want := []string{"a1", "caller", "b1", "caller2", "b2", "a2"}
	if !reflect.DeepEqual(log, want) {
		t.Fatalf("order = %v, want %v", log, want)
	}
}

func TestTimersFireInDeadlineOrder(t *testing.T) {
	l := NewVirtual(time.Unix(0, 0))
	var log []string
	var at []float64
	l.Post(func() {
		l.SetTimeout(func() { log = append(log, "300"); at = append(at, l.NowMs()) }, 300)
		l.SetTimeout(func() { log = append(log, "100") }, 100)
		id := l.SetTimeout(func() { log = append(log, "cleared") }, 200)
		l.ClearTimeout(id)
		l.Go(func() {
			l.Await(l.Sleep(150))
			log = append(log, "slept")
		})
	})
	l.Advance(250 * time.Millisecond)
	if !reflect.DeepEqual(log, []string{"100", "slept"}) {
		t.Fatalf("after 250ms: %v", log)
	}
	l.Advance(100 * time.Millisecond)
	if !reflect.DeepEqual(log, []string{"100", "slept", "300"}) || at[0] != 300 {
		t.Fatalf("after 350ms: %v at %v", log, at)
	}
}

func TestThrowRejectsAndAllCollects(t *testing.T) {
	l := NewVirtual(time.Unix(0, 0))
	var got []any
	var gotErr error
	l.Post(func() {
		l.Go(func() {
			v, err := l.Await(l.All(l.Resolved(1), l.Async(func() any { l.Await(l.Sleep(10)); return 2 })))
			got, _ = v.([]any)
			_, gotErr = l.Await(l.Async(func() any { Throw(errors.New("boom")); return nil }))
			_ = err
		})
	})
	l.Advance(20 * time.Millisecond)
	if !reflect.DeepEqual(got, []any{1, 2}) || gotErr == nil || gotErr.Error() != "boom" {
		t.Fatalf("got %v, %v", got, gotErr)
	}
}
