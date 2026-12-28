package platform

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestTCPOffloadComesBackOnlyIfItWasTakenAway(t *testing.T) {
	note := filepath.Join(t.TempDir(), tcpOffloadFile)
	value, sets, fail := uint32(1), 0, false
	daemon := func() *tcpOffload {
		return &tcpOffload{
			note: func() (string, error) { return note, nil },
			get:  func() (uint32, error) { return value, nil },
			set: func(v uint32) error {
				if sets++; fail {
					return errors.New("not permitted")
				}
				value = v
				return nil
			},
		}
	}
	want := func(when string, wantValue uint32, wantSets int) {
		t.Helper()
		if value != wantValue || sets != wantSets {
			t.Fatalf("%s: %d after %d changes, want %d after %d", when, value, sets, wantValue, wantSets)
		}
	}

	o := daemon()
	o.allow(true)
	want("nothing to undo", 1, 0)
	o.allow(false)
	o.allow(false)
	want("steering", 0, 1)

	fail = true
	o.allow(true)
	want("a failed restore", 0, 2)
	fail = false
	daemon().allow(true) // the next daemon, after a crash
	want("restored", 1, 3)
	o.allow(true)
	want("already restored", 1, 3)

	value = 0 // the user's own choice
	o.allow(false)
	o.allow(true)
	want("off all along", 0, 3)
}
