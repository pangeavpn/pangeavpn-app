package sbrelay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	boxservice "github.com/sagernet/sing-box/adapter/service"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/dns"
	dnslocal "github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/hysteria2"
	"github.com/sagernet/sing-box/protocol/tuic"
	"github.com/sagernet/sing/common/json/badoption"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/transport"
)

const (
	testQUICHost     = "quic.pangea.test"
	testQUICUUID     = "6e6a9d3c-7e2b-4c0e-9a57-6d3a1b8f2c41"
	testQUICPassword = "test-auth-password"
	testQUICObfs     = "test-salamander-password"
)

// quicNode is a stock sing-box Hysteria2 or TUIC listener as the nodes run it.
type quicNode struct {
	port int
	pin  string
}

func startQUICNode(t *testing.T, kind string) quicNode {
	t.Helper()
	certPEM, keyPEM := newTestCA(t).leaf(t, testQUICHost)
	block, _ := pem.Decode([]byte(certPEM))
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	probe, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	node := quicNode{port: probe.LocalAddr().(*net.UDPAddr).Port, pin: base64.StdEncoding.EncodeToString(digest[:])}
	probe.Close()

	listen := badoption.Addr(netip.MustParseAddr("127.0.0.1"))
	listenOptions := option.ListenOptions{Listen: &listen, ListenPort: uint16(node.port)}
	tls := option.InboundTLSOptionsContainer{TLS: &option.InboundTLSOptions{
		Enabled:     true,
		ALPN:        badoption.Listable[string]{"h3"},
		Certificate: badoption.Listable[string]{certPEM},
		Key:         badoption.Listable[string]{keyPEM},
	}}
	in := option.Inbound{Type: C.TypeHysteria2, Tag: "quic-in", Options: &option.Hysteria2InboundOptions{
		ListenOptions:              listenOptions,
		Obfs:                       &option.Hysteria2Obfs{Type: obfsTypeSalamander, Password: testQUICObfs},
		Users:                      []option.Hysteria2User{{Password: testQUICPassword}},
		InboundTLSOptionsContainer: tls,
	}}
	if kind == "tuic" {
		in = option.Inbound{Type: C.TypeTUIC, Tag: "quic-in", Options: &option.TUICInboundOptions{
			ListenOptions:              listenOptions,
			Users:                      []option.TUICUser{{UUID: testQUICUUID, Password: testQUICPassword}},
			CongestionControl:          "bbr",
			InboundTLSOptionsContainer: tls,
		}}
	}

	inbounds := inbound.NewRegistry()
	hysteria2.RegisterInbound(inbounds)
	tuic.RegisterInbound(inbounds)
	outbounds := outbound.NewRegistry()
	direct.RegisterOutbound(outbounds)
	transports := dns.NewTransportRegistry()
	dnslocal.RegisterTransport(transports)
	ctx, cancel := context.WithCancel(context.Background())
	ctx = box.Context(ctx, inbounds, outbounds, endpoint.NewRegistry(), transports, boxservice.NewRegistry(), certificate.NewRegistry())
	server, err := box.New(box.Options{Context: ctx, Options: option.Options{
		Log:       &option.LogOptions{Level: "warn"},
		Inbounds:  []option.Inbound{in},
		Outbounds: []option.Outbound{{Type: C.TypeDirect, Tag: "direct"}},
	}})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		server.Close()
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		server.Close()
		cancel()
	})
	return node
}

// startUDPEcho stands in for the node's WireGuard listener.
func startUDPEcho(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		buf := make([]byte, 2048)
		for {
			n, src, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			conn.WriteToUDP(buf[:n], src)
		}
	}()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

// smallDropper is a path to the node that, once told to, loses every datagram under
// 200 bytes both ways: acknowledgements, and the tail of any packet sent in two pieces.
type smallDropper struct {
	port     int
	dropping atomic.Bool
}

func newSmallDropper(t *testing.T, node int) *smallDropper {
	t.Helper()
	client, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	server, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: node})
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Close()
		server.Close()
	})
	d := &smallDropper{port: client.LocalAddr().(*net.UDPAddr).Port}
	var peer atomic.Pointer[net.UDPAddr]
	forward := func(read func([]byte) (int, error), write func([]byte)) {
		buf := make([]byte, 2048)
		for {
			n, err := read(buf)
			if err != nil {
				return
			}
			if n >= 200 || !d.dropping.Load() {
				write(buf[:n])
			}
		}
	}
	go forward(func(buf []byte) (int, error) {
		n, addr, err := client.ReadFromUDP(buf)
		if err == nil {
			peer.Store(addr)
		}
		return n, err
	}, func(pkt []byte) { server.Write(pkt) })
	go forward(server.Read, func(pkt []byte) { client.WriteToUDP(pkt, peer.Load()) })
	return d
}

type relayManager interface {
	Status() state.TransportStatus
	BoundLocalPort() int
	Stop(context.Context) error
}

// startQUICRelay starts kind's manager against the node through the given port.
func startQUICRelay(t *testing.T, kind string, node quicNode, port, echo int) relayManager {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var m relayManager
	var err error
	if kind == "tuic" {
		tuicManager := NewTUIC(state.NewLogStore(50))
		m, err = tuicManager, tuicManager.Start(ctx, state.TUICProfile{
			RemoteHost: "127.0.0.1", RemotePort: port, UUID: testQUICUUID, Password: testQUICPassword,
			ServerName: testQUICHost, Insecure: true, PinSHA256: node.pin, TargetPort: echo,
		})
	} else {
		hy2 := NewHysteria2(state.NewLogStore(50))
		m, err = hy2, hy2.Start(ctx, testHysteria2Profile(node, port, echo))
	}
	if err != nil {
		t.Fatalf("%s: %v", kind, err)
	}
	t.Cleanup(func() { m.Stop(context.Background()) })
	return m
}

func testHysteria2Profile(node quicNode, port, echo int) state.Hysteria2Profile {
	return state.Hysteria2Profile{
		RemoteHost: "127.0.0.1", RemotePort: port, ServerName: testQUICHost, Password: testQUICPassword,
		ObfsPassword: testQUICObfs, Insecure: true, PinSHA256: node.pin, TargetPort: echo,
	}
}

// echoes sends one datagram through the relay as WireGuard would, again every 200 ms until
// wait is up, and reports whether it came back whole.
func echoes(t *testing.T, relayPort, size int, wait time.Duration) bool {
	t.Helper()
	conn := dialRelay(t, relayPort)
	defer conn.Close()
	return echoesOn(conn, size, wait)
}

// dialRelay is a local sender. The relay keeps answering the first one it heard.
func dialRelay(t *testing.T, relayPort int) *net.UDPConn {
	t.Helper()
	conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: relayPort})
	if err != nil {
		t.Fatal(err)
	}
	return conn
}

func echoesOn(conn *net.UDPConn, size int, wait time.Duration) bool {
	pkt := bytes.Repeat([]byte{0xa5}, size)
	buf := make([]byte, 2048)
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		conn.Write(pkt)
		conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		for {
			n, err := conn.Read(buf)
			if err != nil {
				break
			}
			if n == size {
				return bytes.Equal(buf[:n], pkt)
			}
		}
	}
	return false
}

func TestQUICTransportsRelayToTheNodesWireGuard(t *testing.T) {
	echo := startUDPEcho(t)
	for _, kind := range []string{"hysteria2", "tuic"} {
		node := startQUICNode(t, kind)
		m := startQUICRelay(t, kind, node, node.port, echo)
		if !echoes(t, m.BoundLocalPort(), 1412, 10*time.Second) {
			t.Errorf("%s: a full WireGuard datagram did not come back", kind)
		}
	}
}

// Hops within a one-port range equal to the node's port, so the client lands on the listener
// while still going through the hopping socket.
func TestHysteria2RelaysWhileHoppingPorts(t *testing.T) {
	node := startQUICNode(t, "hysteria2")
	profile := testHysteria2Profile(node, node.port, startUDPEcho(t))
	profile.RemotePorts = []string{strconv.Itoa(node.port) + ":" + strconv.Itoa(node.port)}
	m := NewHysteria2(state.NewLogStore(50))
	if err := m.Start(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(context.Background())
	if !echoes(t, m.BoundLocalPort(), 1412, 10*time.Second) {
		t.Fatal("no echo through the hopping socket")
	}
}

// Its packets used to pass through a loopback SOCKS and HTTP proxy that had no password.
func TestHysteria2RunsNoLocalProxy(t *testing.T) {
	node := startQUICNode(t, "hysteria2")
	m := NewHysteria2(state.NewLogStore(50))
	if err := m.Start(context.Background(), testHysteria2Profile(node, node.port, startUDPEcho(t))); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(context.Background())
	if in := m.engine.Inbound().Inbounds(); len(in) != 0 {
		t.Fatalf("the engine listens on %d inbounds of its own, want none", len(in))
	}
}

func TestHysteria2StartFailsWhenTheNodeRefusesTheLogin(t *testing.T) {
	node := startQUICNode(t, "hysteria2")
	profile := testHysteria2Profile(node, node.port, 51820)
	profile.Password = "wrong"
	m := NewHysteria2(state.NewLogStore(50))
	if err := m.Start(context.Background(), profile); err == nil {
		m.Stop(context.Background())
		t.Fatal("Start succeeded with a password the node refuses")
	}
	if m.Status().Running || m.BoundLocalPort() != 0 {
		t.Fatal("a refused login left the relay up")
	}
}

// sing-box closes its QUIC sessions when the host's default route changes. The relay must
// then report itself down, and a restart on the same port, as the daemon's health check does
// it, must carry traffic again.
func TestQUICRelayDiesOnANetworkChangeAndRestarts(t *testing.T) {
	ctx := context.Background()
	node := startQUICNode(t, "hysteria2")
	profile := testHysteria2Profile(node, node.port, startUDPEcho(t))
	m := NewHysteria2(state.NewLogStore(50))
	if err := m.Start(ctx, profile); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(ctx)
	port := m.BoundLocalPort()

	out, _ := m.engine.Outbound().Outbound(outboundTag)
	out.(adapter.InterfaceUpdateListener).InterfaceUpdated(ctx)
	for deadline := time.Now().Add(5 * time.Second); m.Status().Running; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the relay still reports running after its session was closed")
		}
	}

	profile.LocalPort = port
	if err := m.Start(ctx, profile); err != nil {
		t.Fatalf("restart on port %d: %v", port, err)
	}
	if m.BoundLocalPort() != port || !echoes(t, port, 1412, 10*time.Second) {
		t.Fatalf("no echo on port %d after the restart (bound %d)", port, m.BoundLocalPort())
	}
}

// A full WireGuard packet at the clamped MTU is one QUIC datagram each way, and 16 bytes more
// is two: with every small datagram lost, only the first still gets through.
func TestAClampedPacketTravelsInOneDatagram(t *testing.T) {
	const wireGuardOverhead = 32
	echo := startUDPEcho(t)
	for _, kind := range []string{"hysteria2", "tuic"} {
		node := startQUICNode(t, kind)
		path := newSmallDropper(t, node.port)
		port := startQUICRelay(t, kind, node, path.port, echo).BoundLocalPort()
		over := ClampMTU(kind) + 16 + wireGuardOverhead
		conn := dialRelay(t, port)
		defer conn.Close()
		if !echoesOn(conn, over, 10*time.Second) {
			t.Fatalf("%s: no echo over a clean path", kind)
		}
		path.dropping.Store(true)
		if !echoesOn(conn, ClampMTU(kind)+wireGuardOverhead, 5*time.Second) {
			t.Errorf("%s: a full packet at MTU %d needed a second datagram", kind, ClampMTU(kind))
		}
		if echoesOn(conn, over, time.Second) {
			t.Errorf("%s: %d bytes fit one datagram too, so the clamp is lower than it needs to be", kind, over)
		}
	}
}

func TestOnlyTheQUICTransportsAreClamped(t *testing.T) {
	want := map[string]int{"hysteria2": 1136, "tuic": 1136}
	for _, kind := range append(slices.Clone(transport.AutoCascadeOrder), "wireguard", "") {
		if got := ClampMTU(kind); got != want[kind] {
			t.Errorf("ClampMTU(%q) = %d, want %d", kind, got, want[kind])
		}
	}
}
