//go:build windows

package platform

import (
	"sync"

	"golang.org/x/sys/windows"
)

// tunnelPriority remembers whether the class was raised here, and so is ours to lower.
var tunnelPriority struct {
	sync.Mutex
	raised bool
}

// SetTunnelPriority runs this process a step above normal while a tunnel is up. Every packet passes
// through it, and a game that keeps the cores busy would otherwise make each one wait for its turn.
// A class someone chose for the process, above normal included, is left alone.
func SetTunnelPriority(up bool) error {
	tunnelPriority.Lock()
	defer tunnelPriority.Unlock()
	if up == tunnelPriority.raised {
		return nil
	}
	from, to := uint32(windows.NORMAL_PRIORITY_CLASS), uint32(windows.ABOVE_NORMAL_PRIORITY_CLASS)
	if !up {
		from, to = to, from
	}
	self := windows.CurrentProcess()
	class, err := windows.GetPriorityClass(self)
	if err != nil {
		return err
	}
	if class != from {
		tunnelPriority.raised = false // someone's own choice, from before or since
		return nil
	}
	if err := windows.SetPriorityClass(self, to); err != nil {
		return err
	}
	tunnelPriority.raised = up
	return nil
}
