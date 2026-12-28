//go:build darwin || linux || windows

package wg

import "strings"

// HasPresharedKey reports whether every [Peer] in the config carries a
// PresharedKey, which is what makes the tunnel post-quantum keyed.
func HasPresharedKey(wgConfig string) bool {
	_, peers, err := parseUAPISource(wgConfig)
	if err != nil || len(peers) == 0 {
		return false
	}
	for _, peer := range peers {
		if !peerHasPresharedKey(peer) {
			return false
		}
	}
	return true
}

func peerHasPresharedKey(peer []kv) bool {
	for _, entry := range peer {
		if strings.EqualFold(entry.key, "PresharedKey") && entry.value != "" {
			return true
		}
	}
	return false
}

// KeyReplaced reports whether two configs hold different private keys. One without a key says nothing.
func KeyReplaced(before, after string) bool {
	a, b := privateKey(before), privateKey(after)
	return a != "" && b != "" && a != b
}

func privateKey(wgConfig string) string {
	iface, _, err := parseUAPISource(wgConfig)
	if err != nil {
		return ""
	}
	for _, entry := range iface {
		if strings.EqualFold(entry.key, "PrivateKey") {
			return entry.value
		}
	}
	return ""
}
