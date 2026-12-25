package cloak

import (
	"bytes"
	"context"
	"io"
	"net"
	"syscall"
	"testing"
	"time"

	"github.com/pangeavpn/cloak/common"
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

// Three records waiting on the socket must come back whole and in order, with the later ones
// already read ahead by the time the first is parsed: closing the socket then loses nothing.
func TestDialedConnReadsWaitingRecordsAhead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var stream []byte
	for i := range 3 {
		stream = append(stream, common.AddRecordLayer(bytes.Repeat([]byte{byte(i + 1)}, 1442), common.ApplicationData, common.VersionTLS13)...)
	}
	go func() {
		if c, err := ln.Accept(); err == nil {
			defer c.Close()
			c.Write(stream)
			io.Copy(io.Discard, c)
		}
	}()

	conn, err := (&cancellableDialer{ctx: context.Background(), dialer: newNetDialer()}).Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	time.Sleep(200 * time.Millisecond) // let all three arrive
	records, buf := common.NewTLSConn(conn), make([]byte, 20480)
	for i := range 3 {
		n, err := records.Read(buf)
		if err != nil || !bytes.Equal(buf[:n], bytes.Repeat([]byte{byte(i + 1)}, 1442)) {
			t.Fatalf("record %d: %d bytes, %v", i, n, err)
		}
		if i == 0 {
			conn.Close()
		}
	}
	if _, err := records.Read(buf); err == nil {
		t.Fatal("read past the last record of a closed connection")
	}
}

func TestDialReportsAFailureWithoutAConn(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	conn, err := (&cancellableDialer{ctx: ctx, dialer: newNetDialer()}).Dial("tcp", "127.0.0.1:1")
	if err == nil || conn != nil {
		t.Fatalf("Dial on a cancelled context = %v, %v; want no conn and an error", conn, err)
	}
}
