package api

import (
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// tailscaleDNSInterval spaces the checks, as on macOS each one starts a program.
const tailscaleDNSInterval = 15 * time.Second

// tailscaleDNSTick keeps track, while connected, of whether the user's Tailscale answers public
// names in place of the VPN's resolver. That is allowed; the apps only say so.
func (s *Service) tailscaleDNSTick(now time.Time) {
	if current, _ := s.machine.Get(); current != state.StateConnected || s.tailscaleDNS == nil {
		s.tailscaleDNSAt = time.Time{}
		s.tailscaleDNSOn.Store(false)
		return
	}
	if !s.tailscaleDNSAt.IsZero() && now.Sub(s.tailscaleDNSAt) < tailscaleDNSInterval {
		return
	}
	s.tailscaleDNSAt = now
	on := s.tailscaleDNS()
	if on && !s.tailscaleDNSOn.Load() {
		s.logs.Add(state.LogInfo, state.SourceDaemon, "Tailscale answers DNS: its network overrides DNS servers")
	}
	s.tailscaleDNSOn.Store(on)
}
