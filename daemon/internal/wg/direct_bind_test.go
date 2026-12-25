//go:build darwin || linux || windows

package wg

import (
	"fmt"
	"net"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/transport"
)

// sentBind is a transport's session that only notes what a device sends.
type sentBind struct {
	conn.Bind
	stop chan struct{}
	sent chan int
}

func (b *sentBind) Open(uint16) ([]conn.ReceiveFunc, uint16, error) {
	b.stop = make(chan struct{})
	stop := b.stop
	return []conn.ReceiveFunc{func([][]byte, []int, []conn.Endpoint) (int, error) {
		<-stop
		return 0, net.ErrClosed
	}}, 0, nil
}

func (b *sentBind) Close() error { close(b.stop); return nil }

func (b *sentBind) Send(bufs [][]byte, _ conn.Endpoint) error {
	for _, p := range bufs {
		select {
		case b.sent <- len(p):
		default:
		}
	}
	return nil
}

// The device the daemon creates uses a transport's session itself where the transport offers one.
func TestDeviceUsesATransportSessionOnOffer(t *testing.T) {
	session, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := session.LocalAddr().(*net.UDPAddr).Port
	bind := &sentBind{sent: make(chan int, 1)}
	offer := transport.OfferDirect(port, session, bind)
	defer offer.Close()

	m := &wireGuardGoManager{logs: state.NewLogStore(64), sessions: map[string]*tunnelSession{}}
	parsed := splitTestConfig(t, "")
	parsed.wgConfig += fmt.Sprintf("Endpoint = 127.0.0.1:%d\nPersistentKeepalive = 25\n", port)
	dev, _, err := m.createInProcessDeviceWithFactory("pangea0", parsed.mtu, parsed.wgConfig,
		func(string, int) (tun.Device, error) { return tuntest.NewChannelTUN().TUN(), nil }, tunnelInfoFor("pangea0", parsed))
	if err != nil {
		t.Fatal(err)
	}
	defer dev.Close()
	select {
	case n := <-bind.sent:
		if n != device.MessageInitiationSize {
			t.Fatalf("the device sent %d bytes first, want a handshake initiation", n)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the device did not use the session")
	}
}

func TestDeviceBindFollowsTheEndpoint(t *testing.T) {
	_, direct := deviceBind("[Peer]\nEndpoint = 127.0.0.1:51820 # relay\n").(*transport.DirectBind)
	if !direct {
		t.Error("a device behind a transport cannot use its session")
	}
	_, direct = deviceBind("[Peer]\nEndpoint = 198.51.100.5:51820\n").(*transport.DirectBind)
	if direct == conn.StdNetSupportsStickySockets {
		t.Errorf("plain WireGuard: DirectBind = %v; wireguard-go must see its own bind exactly where it tracks routes for it", direct)
	}
}
