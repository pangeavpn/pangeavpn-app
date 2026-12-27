package wg

import (
	"strings"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
)

// tailscaleGlobalDNSKey is where the open-source tailscaled registers as the resolver for all names.
const tailscaleGlobalDNSKey = "State:/Network/Service/FF457792-79C0-4A25-8392-D875BBEACCA6/DNS"

// TailscaleAnswersDNS reports whether the user's Tailscale network has "Override DNS servers" on, so
// that public names go to a server of its choice. False also where that can't be told, which is
// always so for Tailscale's Mac app: macOS shows its resolver as the main one either way.
func TailscaleAnswersDNS() bool {
	if _, utun := platform.FindTailscale(); utun == "" {
		return false
	}
	out, err := darwinScutil("show " + tailscaleGlobalDNSKey)
	return err == nil && scutilShowsResolver(string(out))
}

// scutilShowsResolver tells a DNS entry from "No such key". With MagicDNS alone tailscaled removes
// its entry and leaves files for its own suffixes in /etc/resolver.
func scutilShowsResolver(out string) bool {
	return strings.HasPrefix(strings.TrimSpace(out), "<dictionary>") && strings.Contains(out, "ServerAddresses")
}
