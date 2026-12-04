package hub

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// stringKind is a CredKind over trimmed, case-insensitive strings.
var stringKind = CredKind[string]{
	IsValid: func(v any) (string, bool) {
		s, ok := v.(string)
		return s, ok && strings.TrimSpace(s) != ""
	},
	Normalize: func(s string) string { return strings.ToLower(strings.TrimSpace(s)) },
	Same:      func(a, b string) bool { return a == b },
}

func TestMergeAdvertised(t *testing.T) {
	next, ok := MergeAdvertised(stringKind, []string{"c", "a"}, []any{"A", " b", nil, "C", "a"})
	if !ok || !slices.Equal(next, []string{"c", "a", "b"}) {
		t.Fatalf("merge = %v, %v", next, ok)
	}
	if _, ok := MergeAdvertised(stringKind, []string{"a"}, []any{"a "}); ok {
		t.Fatal("an unchanged list must report no change")
	}
	if _, ok := MergeAdvertised(stringKind, []string{"a"}, nil); ok {
		t.Fatal("an empty advertisement must not replace the cache")
	}
}

func TestRestoreAndSeedCached(t *testing.T) {
	if got := RestoreCached(stringKind, "Single"); !slices.Equal(got, []string{"single"}) {
		t.Fatalf("a bare value = %v", got)
	}
	if got := RestoreCached(stringKind, []string{"x", "X"}); !slices.Equal(got, []string{"x"}) {
		t.Fatalf("a Go slice = %v", got)
	}
	defaults := []string{"d"}
	seeded := SeedCached(stringKind, 0.0, defaults)
	seeded[0] = "mutated"
	if defaults[0] != "d" {
		t.Fatal("SeedCached must hand out a copy")
	}
}

func TestFirstWorkingFallsThrough(t *testing.T) {
	var failed []int
	w, ok := FirstWorking(context.Background(), []string{"a", "b", "c"},
		func(_ context.Context, c string, i int) (int, bool, error) {
			switch c {
			case "a":
				return 0, false, errors.New("refused")
			case "b":
				return 0, false, nil
			}
			return 0, true, nil // a zero value is still an answer
		},
		func(_ error, i int) { failed = append(failed, i) })
	if !ok || w.Index != 2 || w.Value != 0 || !slices.Equal(failed, []int{0}) {
		t.Fatalf("FirstWorking = %+v, %v, failed %v", w, ok, failed)
	}
}

func TestFastestWorkingNeverLaunchesAfterSettling(t *testing.T) {
	var mu sync.Mutex
	var started []int
	w, ok := FastestWorking(context.Background(), []int{0, 1, 2},
		func(_ context.Context, _ int, i int) (string, bool, error) {
			mu.Lock()
			started = append(started, i)
			mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			return "first", true, nil
		}, 200*time.Millisecond)
	if !ok || w.Index != 0 || w.Value != "first" {
		t.Fatalf("FastestWorking = %+v, %v", w, ok)
	}
	time.Sleep(450 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(started, []int{0}) {
		t.Fatalf("started %v after settling", started)
	}
}

func TestFastestWorkingSettlesWithoutWaitingForAHang(t *testing.T) {
	hang := make(chan struct{})
	defer close(hang)
	w, ok := FastestWorking(context.Background(), []int{0, 1},
		func(_ context.Context, _ int, i int) (int, bool, error) {
			if i == 0 {
				<-hang
				return 0, false, nil
			}
			return 7, true, nil
		}, 10*time.Millisecond)
	if !ok || w.Index != 1 || w.Value != 7 {
		t.Fatalf("FastestWorking = %+v, %v", w, ok)
	}
	if _, ok := FastestWorking(context.Background(), []int{}, func(context.Context, int, int) (int, bool, error) {
		return 1, true, nil
	}, 0); ok {
		t.Fatal("an empty list has no winner")
	}
}

func TestNodeTimerDelay(t *testing.T) {
	for in, want := range map[time.Duration]time.Duration{
		0:                             time.Millisecond,
		500 * time.Microsecond:        time.Millisecond,
		30 * time.Millisecond:         30 * time.Millisecond,
		2147483648 * time.Millisecond: time.Millisecond,
		2147483647 * time.Millisecond: 2147483647 * time.Millisecond,
	} {
		if got := nodeTimerDelay(in); got != want {
			t.Errorf("nodeTimerDelay(%v) = %v, want %v", in, got, want)
		}
	}
}
