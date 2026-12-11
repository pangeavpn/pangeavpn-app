package cloak

import (
	"net"
	"syscall"
	"testing"
	"time"
)

func TestNewNetDialerTakesTheHostsSettings(t *testing.T) {
	control := func(string, string, syscall.RawConn) error { return nil }
	stretched := net.KeepAliveConfig{Enable: true, Idle: 2 * time.Minute, Interval: 15 * time.Second, Count: 9}
	tests := []struct {
		name      string
		control   func(string, string, syscall.RawConn) error
		keepAlive net.KeepAliveConfig
	}{
		// Zero leaves KeepAlive at 0 too, which is Go's own default probing.
		{"desktop sets nothing", nil, net.KeepAliveConfig{}},
		{"mobile protects the socket and stretches the probe", control, stretched},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oldControl, oldKeepAlive := DialerControl, DialerKeepAlive
			t.Cleanup(func() { DialerControl, DialerKeepAlive = oldControl, oldKeepAlive })
			DialerControl, DialerKeepAlive = tt.control, tt.keepAlive

			d := newNetDialer()
			if d.KeepAliveConfig != tt.keepAlive {
				t.Fatalf("KeepAliveConfig = %+v, want %+v", d.KeepAliveConfig, tt.keepAlive)
			}
			if d.KeepAlive != 0 {
				t.Fatalf("KeepAlive = %s, want 0 so an unset config means Go's default", d.KeepAlive)
			}
			if (d.Control == nil) != (tt.control == nil) {
				t.Fatalf("Control set = %t, want %t", d.Control != nil, tt.control != nil)
			}
		})
	}
}
