//go:build darwin || windows

package wg

// keepPolicyRules is Linux's job alone: only there do ip rules send apps into the tunnel.
func (m *wireGuardGoManager) keepPolicyRules() error { return nil }
