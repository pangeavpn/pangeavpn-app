package mobile

import (
	"strings"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

func TestKeepaliveSecondsFollowsTheCarrier(t *testing.T) {
	udp := &state.Profile{Shadowsocks: &state.ShadowsocksProfile{}}
	uot := &state.Profile{Shadowsocks: &state.ShadowsocksProfile{UDPOverTCP: true}}
	tests := []struct {
		name    string
		kind    string
		profile *state.Profile
		want    int
	}{
		{"cloak rides TCP", "cloak", nil, streamKeepalive},
		{"reality rides TCP", "reality", nil, streamKeepalive},
		{"anytls rides TCP", "anytls", nil, streamKeepalive},
		{"naive rides TCP", "naive", nil, streamKeepalive},
		{"shadowsocks inside its TCP stream", "shadowsocks", uot, streamKeepalive},
		{"shadowsocks as UDP needs its mapping held", "shadowsocks", udp, datagramKeepalive},
		{"shadowsocks with no profile", "shadowsocks", nil, datagramKeepalive},
		{"hysteria2 is UDP", "hysteria2", nil, datagramKeepalive},
		{"tuic is UDP", "tuic", nil, datagramKeepalive},
		{"tectonic shapes around the keepalive", "tectonic", nil, datagramKeepalive},
		{"a CDN edge's idle limit is unknown", "cdn", nil, datagramKeepalive},
		{"a CDN edge's idle limit is unknown, websocket", "cdnws", nil, datagramKeepalive},
		{"snowflake", "snowflake", nil, datagramKeepalive},
		{"an unknown carrier", "", nil, datagramKeepalive},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := keepaliveSeconds(tt.kind, tt.profile); got != tt.want {
				t.Fatalf("keepaliveSeconds(%q) = %d, want %d", tt.kind, got, tt.want)
			}
		})
	}
}

// The idle rekey rides the first keepalive sent after wgRekeyAfter, so that
// moment is what the host's liveness check and the nodes' idle limits see.
func TestKeepalivesStillRenewTheHandshakeInTime(t *testing.T) {
	for name, keepalive := range map[string]int{"datagram": datagramKeepalive, "stream": streamKeepalive} {
		t.Run(name, func(t *testing.T) {
			rekeyAt := keepalive
			for rekeyAt <= wgRekeyAfter {
				rekeyAt += keepalive
			}
			// Margin for the handshake's 5 s retries before the host calls it stale.
			if margin := hostStaleAfter - rekeyAt; margin < 45 {
				t.Fatalf("idle rekey at %d s leaves %d s before the host reconnects, want at least 45", rekeyAt, margin)
			}
			// A keepalive exactly on the rekey mark may be sent a moment too early to trigger it.
			if early := rekeyAt - wgRekeyAfter; early < 5 {
				t.Fatalf("idle rekey at %d s is only %d s past the rekey mark", rekeyAt, early)
			}
			if 2*keepalive >= nodeIdleReap {
				t.Fatalf("a %d s keepalive lets one loss reach the nodes' %d s idle limit", keepalive, nodeIdleReap)
			}
		})
	}
}

func TestBuildUAPICarriesTheKeepalive(t *testing.T) {
	for _, keepalive := range []int{datagramKeepalive, streamKeepalive} {
		uapi := buildUAPI([]byte{1}, []byte{2}, nil, 4242, keepalive)
		want := "persistent_keepalive_interval=" + map[int]string{datagramKeepalive: "25", streamKeepalive: "65"}[keepalive] + "\n"
		if !strings.Contains(uapi, want) {
			t.Fatalf("config lacks %q:\n%s", want, uapi)
		}
	}
}

func TestCloakKeepAliveProbesRarelyButStillProbes(t *testing.T) {
	if !cloakKeepAlive.Enable {
		t.Fatal("TCP keep-alive is off: a connection a NAT dropped would never be noticed while idle")
	}
	// No more often than WireGuard's own keepalive, yet inside a NAT's TCP timeout.
	if idle := cloakKeepAlive.Idle; idle < streamKeepalive*time.Second || idle > 4*time.Minute {
		t.Fatalf("idle = %s, want between %d s and 4 min", idle, streamKeepalive)
	}
	if cloakKeepAlive.Interval != 15*time.Second || cloakKeepAlive.Count != 9 {
		t.Fatalf("retry = %s x %d, want Go's default 15s x 9", cloakKeepAlive.Interval, cloakKeepAlive.Count)
	}
}
