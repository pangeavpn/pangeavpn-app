package tectonic

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/tuntest"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/transport"
)

var clientIP, serverIP = netip.MustParseAddr("10.77.0.1"), netip.MustParseAddr("10.77.0.2")

// wgPeer is a WireGuard device over a channel instead of an interface.
type wgPeer struct {
	dev *device.Device
	tun *tuntest.ChannelTUN
}

func newWGPeer(t testing.TB, bind conn.Bind, uapi string) wgPeer {
	t.Helper()
	tun := tuntest.NewChannelTUN()
	dev := device.NewDevice(tun.TUN(), bind, device.NewLogger(device.LogLevelSilent, ""))
	if err := dev.IpcSet(uapi); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Close)
	return wgPeer{dev, tun}
}

// testTunnel is the WireGuard server behind the nodes and the one client it knows, on the bind the
// daemon and the phones give their device.
type testTunnel struct {
	server, client wgPeer
	serverPort     int
	clientPriv     string
	serverPub      string
}

func newTestTunnel(t testing.TB) *testTunnel {
	t.Helper()
	key := func() (priv, pub string) {
		k, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(k.Bytes()), hex.EncodeToString(k.PublicKey().Bytes())
	}
	clientPriv, clientPub := key()
	serverPriv, serverPub := key()
	w := &testTunnel{clientPriv: clientPriv, serverPub: serverPub}
	w.server = newWGPeer(t, conn.NewDefaultBind(), fmt.Sprintf(
		"private_key=%s\nlisten_port=0\npublic_key=%s\nallowed_ip=%s/32\n", serverPriv, clientPub, clientIP))
	uapi, err := w.server.dev.IpcGet()
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(uapi, "\n") {
		if port, ok := strings.CutPrefix(line, "listen_port="); ok {
			fmt.Sscan(port, &w.serverPort)
		}
	}
	return w
}

func (w *testTunnel) uapi(port int) string {
	return fmt.Sprintf("private_key=%s\npublic_key=%s\nallowed_ip=%s/32\nendpoint=127.0.0.1:%d\n",
		w.clientPriv, w.serverPub, serverIP, port)
}

func (w *testTunnel) connect(t testing.TB, port int) {
	t.Helper()
	w.client = newWGPeer(t, transport.NewDirectBind(), w.uapi(port))
}

func (w *testTunnel) up(size int) []byte   { return ipPacket(clientIP, serverIP, size) }
func (w *testTunnel) down(size int) []byte { return ipPacket(serverIP, clientIP, size) }

// works waits for a packet to cross each way.
func (w *testTunnel) works(t testing.TB, what string) {
	t.Helper()
	cross := func(from, to wgPeer, pkt []byte) bool {
		for {
			select {
			case <-to.tun.Inbound: // from before
				continue
			case <-time.After(100 * time.Millisecond):
			}
			break
		}
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			from.tun.Outbound <- pkt
			select {
			case got := <-to.tun.Inbound:
				return bytes.Equal(got, pkt)
			case <-time.After(200 * time.Millisecond):
			}
		}
		return false
	}
	if !cross(w.client, w.server, w.up(100)) {
		t.Fatalf("%s: nothing goes up", what)
	}
	if !cross(w.server, w.client, w.down(100)) {
		t.Fatalf("%s: nothing comes down", what)
	}
}

func ipPacket(src, dst netip.Addr, size int) []byte {
	p := make([]byte, size)
	p[0], p[8], p[9] = 0x45, 64, 17
	binary.BigEndian.PutUint16(p[2:], uint16(size))
	copy(p[12:16], src.AsSlice())
	copy(p[16:20], dst.AsSlice())
	return p
}

func startSession(t testing.TB, p state.TectonicProfile) *Manager {
	t.Helper()
	m := newTestManager()
	if err := m.Start(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(context.Background()) })
	if err := m.WaitForSession(context.Background(), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return m
}

// One device stays up while everything behind it changes, as in a switch on the desktop and between
// the rungs of a phone's cascade.
func TestDeviceFollowsTheTransport(t *testing.T) {
	w := newTestTunnel(t)
	tomorrow := time.Now().Add(24 * time.Hour)
	first := startSession(t, startNodeFor(t, w.serverPort).profile(t, tomorrow))
	w.connect(t, first.BoundLocalPort())
	w.works(t, "first node")
	if err := w.client.dev.BindUpdate(); err != nil {
		t.Fatal(err)
	}
	w.works(t, "after a rebind")

	profile := startNodeFor(t, w.serverPort).profile(t, tomorrow)
	second := startSession(t, profile)
	if err := w.client.dev.IpcSet(w.uapi(second.BoundLocalPort())); err != nil {
		t.Fatal(err)
	}
	w.works(t, "second node with the first still up")
	first.Stop(context.Background())
	w.works(t, "second node alone")

	// Any other transport is a socket on the loopback; here WireGuard itself.
	if err := w.client.dev.IpcSet(w.uapi(w.serverPort)); err != nil {
		t.Fatal(err)
	}
	w.works(t, "over a socket")
	if err := w.client.dev.IpcSet(w.uapi(second.BoundLocalPort())); err != nil {
		t.Fatal(err)
	}
	w.works(t, "back on the session")
}

// The health check restarts a transport that died by itself, on the port it had. It has to see that
// it died, and the device has to come back without being touched.
func TestDeadSessionIsReportedAndItsRestartTakenUp(t *testing.T) {
	w := newTestTunnel(t)
	m := startSession(t, startNodeFor(t, w.serverPort).profile(t, time.Now().Add(24*time.Hour)))
	w.connect(t, m.BoundLocalPort())
	w.works(t, "first session")

	m.mu.RLock()
	profile, port, conn := m.profile, m.boundLocalPort, m.conn
	m.mu.RUnlock()
	conn.Close()
	for deadline := time.Now().Add(5 * time.Second); m.Status().Running; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session ended and the manager still says it is running")
		}
	}
	w.client.tun.Outbound <- w.up(100) // into a transport that isn't there

	profile.LocalPort = port
	if err := m.Start(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	w.works(t, "restarted session")
}

// A datagram from another process to the loopback port must not cost the device a single packet.
func TestStrayDatagramCostsTheDeviceNothing(t *testing.T) {
	w := newTestTunnel(t)
	m := startSession(t, startNodeFor(t, w.serverPort).profile(t, time.Now().Add(24*time.Hour)))
	w.connect(t, m.BoundLocalPort())
	w.works(t, "before")

	stray, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: m.BoundLocalPort()})
	if err != nil {
		t.Fatal(err)
	}
	defer stray.Close()
	for _, p := range [][]byte{{0}, append([]byte{1, 0, 0, 0}, make([]byte, 144)...)} {
		if _, err := stray.Write(p); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	const packets = 300
	for i := range packets {
		w.server.tun.Outbound <- w.down(1000)
		select {
		case <-w.client.tun.Inbound:
		case <-time.After(3 * time.Second):
			t.Fatalf("packet %d of %d never arrived", i, packets)
		}
	}
	stray.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if n, err := stray.Read(make([]byte, 2048)); err == nil {
		t.Fatalf("the stray sender was handed %d bytes", n)
	}
}

// The node can send faster than a device takes packets. What then waits in this process is Tectonic's
// own queue and the 1024 batches wireguard-go lets wait on any bind, and nothing beside them.
func TestWhatWaitsForASlowDeviceIsBounded(t *testing.T) {
	w := newTestTunnel(t)
	m := startSession(t, startNodeFor(t, w.serverPort).profile(t, time.Now().Add(24*time.Hour)))
	w.connect(t, m.BoundLocalPort())
	w.works(t, "before")

	// Nothing reads the client's interface, so all that crosses has to wait or be dropped.
	pkt := w.down(1300)
	for range 100_000 {
		w.server.tun.Outbound <- pkt
	}
	time.Sleep(500 * time.Millisecond)
	waited := 0
	for idle := false; !idle; {
		select {
		case <-w.client.tun.Inbound:
			waited++
		case <-time.After(500 * time.Millisecond):
			idle = true
		}
	}
	const tectonicQueue, onTheWay = 16384, 256
	most := tectonicQueue + device.QueueInboundSize*conn.NewDefaultBind().BatchSize() + onTheWay
	t.Logf("%d packets waited, %d may", waited, most)
	if waited > most {
		t.Fatalf("%d packets waited for the device, want at most %d", waited, most)
	}
	w.works(t, "after")
}

// On iOS a session is not on offer, and the same device goes through the relay.
func TestDeviceUsesTheRelayWithoutAnOffer(t *testing.T) {
	offersSession = false
	t.Cleanup(func() { offersSession = runtime.GOOS != "ios" })
	w := newTestTunnel(t)
	m := startSession(t, startNodeFor(t, w.serverPort).profile(t, time.Now().Add(24*time.Hour)))
	w.connect(t, m.BoundLocalPort())
	w.works(t, "through the relay")

	addr := fmt.Sprintf("127.0.0.1:%d", m.BoundLocalPort())
	got, err := transport.NewDirectBind().ParseEndpoint(addr)
	if err != nil {
		t.Fatal(err)
	}
	if socket, err := conn.NewDefaultBind().ParseEndpoint(addr); err != nil || reflect.TypeOf(got) != reflect.TypeOf(socket) {
		t.Fatalf("the device would use %T, want a socket's %T (%v)", got, socket, err)
	}
}
