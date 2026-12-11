package mobile

// What an idle tunnel sends. Each packet holds a phone's radio in its
// high-power state for seconds, so these are as rare as the carrier allows.

import (
	"net"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

const (
	// datagramKeepalive holds a UDP mapping open in a NAT that forgets one after 30 s.
	datagramKeepalive = 25
	// streamKeepalive is for a carrier on TCP, whose mapping lasts minutes. The
	// second one lands past WireGuard's 120 s rekey, so an idle tunnel still
	// proves itself with a handshake every 130 s, as it did every 125 s at 25.
	streamKeepalive = 65
)

// Bounds on streamKeepalive, all in seconds.
const (
	wgRekeyAfter = 120
	// hostStaleAfter is the handshake age at which the iOS extension reconnects.
	hostStaleAfter = 180
	// nodeIdleReap is the shortest idle limit on the nodes: the multihop relay's
	// 180 s. Cloak and Shadowsocks allow 300 s, sing-box's UDP sessions 5 min.
	nodeIdleReap = 180
)

// keepaliveSeconds is WireGuard's persistent keepalive over the carrier kind.
// Only carriers known to ride one TCP path to a node get the long one: the
// QUIC ones ping every 10 s themselves, Tectonic shapes its idle traffic
// around the keepalive, and a CDN edge's idle limit is not ours to know.
func keepaliveSeconds(kind string, profile *state.Profile) int {
	switch kind {
	case "cloak", "reality", "anytls", "naive":
		return streamKeepalive
	case "shadowsocks":
		if profile != nil && profile.Shadowsocks != nil && profile.Shadowsocks.UDPOverTCP {
			return streamKeepalive
		}
	}
	return datagramKeepalive
}

// cloakKeepAlive probes an idle Cloak connection after two minutes, not Go's
// 15 s: Cloak holds three connections open, so the default woke the radio
// every few seconds. Two minutes is still inside any NAT's TCP timeout, and an
// unanswered probe is retried as before.
var cloakKeepAlive = net.KeepAliveConfig{
	Enable:   true,
	Idle:     2 * time.Minute,
	Interval: 15 * time.Second,
	Count:    9,
}
