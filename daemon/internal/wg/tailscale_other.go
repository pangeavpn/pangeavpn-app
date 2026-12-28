//go:build darwin || linux

package wg

// followTailscale is Windows' job alone: a fixed ip rule does it on Linux, and the lock on macOS.
func (m *wireGuardGoManager) followTailscale(*tunnelSession, map[uint64]struct{}) {}
