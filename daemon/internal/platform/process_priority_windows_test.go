//go:build windows

package platform

import (
	"testing"

	"golang.org/x/sys/windows"
)

func TestSetTunnelPriorityFollowsTheTunnel(t *testing.T) {
	self := windows.CurrentProcess()
	before, err := windows.GetPriorityClass(self)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		SetTunnelPriority(false)
		windows.SetPriorityClass(self, before)
	})

	const (
		below  = windows.BELOW_NORMAL_PRIORITY_CLASS
		normal = windows.NORMAL_PRIORITY_CLASS
		above  = windows.ABOVE_NORMAL_PRIORITY_CLASS
	)
	type step struct {
		choose uint32 // a class someone sets by hand first; 0 for none
		up     bool
		want   uint32
	}
	for _, c := range []struct {
		name  string
		steps []step
	}{
		{"a tunnel comes and goes, twice", []step{
			{normal, true, above}, {0, true, above}, {0, false, normal}, {0, false, normal}, {0, true, above}, {0, false, normal}}},
		{"below normal by hand", []step{{below, true, below}, {0, false, below}}},
		{"above normal by hand", []step{{above, true, above}, {0, false, above}}},
		{"no tunnel yet, above normal by hand", []step{{above, false, above}}},
		{"chosen while a tunnel is up", []step{{normal, true, above}, {below, true, below}, {0, false, below}, {above, false, above}}},
	} {
		for i, s := range c.steps {
			if s.choose != 0 {
				if err := windows.SetPriorityClass(self, s.choose); err != nil {
					t.Fatal(err)
				}
			}
			if err := SetTunnelPriority(s.up); err != nil {
				t.Fatalf("%s, step %d: %v", c.name, i, err)
			}
			if got, err := windows.GetPriorityClass(self); err != nil || got != s.want {
				t.Errorf("%s, step %d: class %#x (%v), want %#x", c.name, i, got, err, s.want)
			}
		}
	}
}
