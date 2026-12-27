//go:build windows && (amd64 || arm64)

package platform

import (
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

// The real BFE must answer for each filter of the lock, or every health tick would rebuild a lock
// that is whole; and one removed over another handle, as by another program, must come back.
func TestLiveWFPReassertPutsARemovedFilterBack(t *testing.T) {
	if os.Getenv("PANGEA_LIVE_LOCK") != "1" {
		t.Skip("set PANGEA_LIVE_LOCK=1 on a disposable admin machine")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("needs admin")
	}
	isolateStateDir(t)
	other, err := wfpOpen()
	if err != nil {
		t.Fatal(err)
	}
	defer other.close()

	ks := NewKillSwitch()
	defer func() {
		if err := ks.Clear(t.Context()); err != nil {
			t.Errorf("clear: %v", err)
		}
	}()
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, true, false); err != nil {
		t.Fatal(err)
	}
	reassert := func(after string, want bool) {
		t.Helper()
		if restored, err := ks.(Reasserter).Reassert(t.Context()); err != nil || restored != want {
			t.Fatalf("%s: Reassert = %v, %v; want %v", after, restored, err, want)
		}
	}
	reassert("a fresh lock", false)
	for _, step := range persistentLockFilters {
		if err := other.deleteFilterByKey(step.key); err != nil {
			t.Fatalf("remove %q: %v", step.name, err)
		}
		reassert(step.name+" removed", true)
		if live, err := other.filterExistsByKey(step.key); err != nil || !live {
			t.Fatalf("%q did not come back (%v)", step.name, err)
		}
	}
	reassert("the last rebuild", false)
	if err := liveDial(liveTarget + ":443"); err == nil {
		t.Errorf("%s was reached through the rebuilt lock", liveTarget)
	}

	if err := ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	reassert("a Clear", false)
	for _, step := range persistentLockFilters {
		if live, err := other.filterExistsByKey(step.key); err != nil || live {
			t.Fatalf("%q is there after a Clear (%v)", step.name, err)
		}
	}
}
