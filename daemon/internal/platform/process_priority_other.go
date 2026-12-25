//go:build !windows

package platform

// SetTunnelPriority does nothing off Windows.
func SetTunnelPriority(bool) error { return nil }
