package state

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestLogStoreClearEmptiesTheBufferInPlace(t *testing.T) {
	store := NewLogStore(10)
	store.Add(LogInfo, SourceDaemon, "before")

	store.Clear()
	if got := store.Since(0); len(got) != 0 {
		t.Fatalf("entries after Clear = %d, want 0", len(got))
	}

	store.Add(LogInfo, SourceDaemon, "after")
	if got := store.Since(0); len(got) != 1 || got[0].Msg != "after" {
		t.Fatalf("entries after a later Add = %+v, want only the new one", got)
	}
}

func TestLogStoreClearLeavesTheFileSinkAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "daemon.log")
	store := NewLogStore(10)
	if err := store.AttachFile(path, 1<<20, 2); err != nil {
		t.Fatalf("AttachFile: %v", err)
	}
	defer store.CloseFile()

	store.Add(LogInfo, SourceDaemon, "first")
	store.Clear()
	store.Add(LogInfo, SourceDaemon, "second")

	lines := readLines(t, path)
	if len(lines) != 2 || !strings.Contains(lines[1], "second") {
		t.Fatalf("disk lines = %q, want both entries still mirrored", lines)
	}
}

func TestLogStoreClearIsSafeAlongsideAdd(t *testing.T) {
	store := NewLogStore(50)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				store.Add(LogInfo, SourceDaemon, "x")
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				store.Clear()
			}
		}()
	}
	wg.Wait()
	if got := len(store.Since(0)); got > 50 {
		t.Fatalf("entries = %d, over the cap", got)
	}
}

func TestLogStoreKeepsExactlyTheLastEntriesOnceFull(t *testing.T) {
	const limit = 16
	store := NewLogStore(limit)
	added := make([]string, 0, 5*limit)
	for i := range cap(added) {
		added = append(added, fmt.Sprint("line ", i))
		store.Add(LogInfo, SourceDaemon, added[i])

		want := added[max(0, len(added)-limit):]
		for _, since := range []int64{0, 1} {
			got := store.Since(since)
			if len(got) != len(want) || got[0].Msg != want[0] || got[len(got)-1].Msg != want[len(want)-1] {
				t.Fatalf("after %d entries, Since(%d) = %d entries from %q, want %d from %q", i+1, since, len(got), got[0].Msg, len(want), want[0])
			}
		}
	}
	if grown := cap(store.entries); grown > limit+limit/8+1 {
		t.Errorf("the buffer grew to %d entries", grown)
	}
}

func TestLogStoreSinceAllocatesNothingWhenNothingIsNew(t *testing.T) {
	store := NewLogStore(100)
	store.Add(LogInfo, SourceDaemon, "old")
	since := store.Since(0)[0].TS + 1

	var got []LogEntry
	if allocs := testing.AllocsPerRun(100, func() { got = store.Since(since) }); allocs != 0 {
		t.Errorf("%v allocations for no new entries", allocs)
	}
	if got == nil || len(got) != 0 { // nil would reach the app as null, not []
		t.Errorf("Since = %#v, want an empty list", got)
	}
}

func benchmarkFullStore() *LogStore {
	store := NewLogStore(4000)
	for range 4000 {
		store.Add(LogInfo, SourceDaemon, "network changed")
	}
	return store
}

func BenchmarkLogStoreAddWhenFull(b *testing.B) {
	store := benchmarkFullStore()
	for b.Loop() {
		store.Add(LogInfo, SourceDaemon, "network changed")
	}
}

func BenchmarkLogStoreSinceNothingNew(b *testing.B) {
	store := benchmarkFullStore()
	since := store.Since(0)[3999].TS + 1
	b.ReportAllocs()
	for b.Loop() {
		store.Since(since)
	}
}
