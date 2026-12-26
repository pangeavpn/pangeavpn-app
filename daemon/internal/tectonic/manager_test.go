package tectonic

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tect "github.com/pangeavpn/tectonic"
	"github.com/pangeavpn/tectonic/lane"
	"github.com/pangeavpn/tectonic/server"
	"github.com/pangeavpn/tectonic/wire"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// testNode is a real Tectonic server whose "WireGuard" echoes every datagram.
type testNode struct {
	addr   string
	secret []byte
	pin    string
}

func startNode(t *testing.T) *testNode {
	t.Helper()
	echo, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { echo.Close() })
	go func() {
		buf := make([]byte, 65535)
		for {
			n, from, err := echo.ReadFromUDP(buf)
			if err != nil {
				return
			}
			echo.WriteToUDP(buf[:n], from)
		}
	}()
	return startNodeFor(t, echo.LocalAddr().(*net.UDPAddr).Port)
}

// startNodeFor is a node in front of the WireGuard on a loopback port.
func startNodeFor(t testing.TB, wireGuardPort int) *testNode {
	t.Helper()
	cert := selfSigned(t)
	leaf, _ := x509.ParseCertificate(cert.Certificate[0])
	n := &testNode{secret: bytes.Repeat([]byte{7}, 32), pin: lane.PinOf(leaf).String()}
	srv, err := server.New(server.Config{
		NodeSecret:         n.secret,
		CoverDomain:        "n1.cover.test",
		OwnCertificate:     func() (*tls.Certificate, error) { return &cert, nil },
		DefaultCertificate: func() (*tls.Certificate, error) { return &cert, nil },
		Cover: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			io.WriteString(w, "<html>hello</html>")
		}),
		WireGuard: fmt.Sprintf("127.0.0.1:%d", wireGuardPort),
	})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	n.addr = ln.Addr().String()
	return n
}

func selfSigned(t testing.TB) tls.Certificate {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// profile issues a credential the way the hub does. SNI mode none checks the
// pin, so the test needs no CA.
func (n *testNode) profile(t testing.TB, expiry time.Time) state.TectonicProfile {
	t.Helper()
	id, err := wire.NewKeyID(expiry)
	if err != nil {
		t.Fatal(err)
	}
	dk := wire.DeviceKey(n.secret, id)
	return state.TectonicProfile{
		Node: n.addr, CoverDomain: "n1.cover.test", KeyID: id[:], DeviceKey: dk[:],
		Pins: []string{n.pin}, SNIMode: "none",
	}
}

func newTestManager() *Manager {
	return NewManager(state.NewLogStore(200), func() string { return "test-net" })
}

func TestRelaysDatagramsThroughTheNode(t *testing.T) {
	node := startNode(t)
	m := newTestManager()
	ctx := context.Background()
	if err := m.Start(ctx, node.profile(t, time.Now().Add(24*time.Hour))); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer m.Stop(ctx)
	if err := m.WaitForSession(ctx, 10*time.Second); err != nil {
		t.Fatalf("WaitForSession: %v", err)
	}
	if !m.Status().Running || m.BoundLocalPort() == 0 {
		t.Fatalf("status %+v port %d, want running on a bound port", m.Status(), m.BoundLocalPort())
	}

	wg, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: m.BoundLocalPort()})
	if err != nil {
		t.Fatal(err)
	}
	defer wg.Close()
	for i := 0; i < 20; i++ {
		msg := []byte(strings.Repeat("x", 100+i*50))
		if i == 0 {
			// Only WireGuard starts the relay, and it speaks first with an initiation.
			msg = append([]byte{1, 0, 0, 0}, make([]byte, 144)...)
		}
		if _, err := wg.Write(msg); err != nil {
			t.Fatal(err)
		}
		wg.SetReadDeadline(time.Now().Add(5 * time.Second))
		buf := make([]byte, 4096)
		n, err := wg.Read(buf)
		if err != nil {
			t.Fatalf("datagram %d: %v", i, err)
		}
		if !bytes.Equal(buf[:n], msg) {
			t.Fatalf("datagram %d came back changed", i)
		}
	}

	if err := m.Stop(ctx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if m.Status().Running || m.BoundLocalPort() != 0 {
		t.Fatal("still running after Stop")
	}
}

func TestSameProfileKeepsTheSessionAndANewOneReplacesIt(t *testing.T) {
	node := startNode(t)
	m := newTestManager()
	ctx := context.Background()
	p := node.profile(t, time.Now().Add(24*time.Hour))
	if err := m.Start(ctx, p); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(ctx)
	port := m.BoundLocalPort()
	if err := m.Start(ctx, *state.CloneTectonicProfile(&p)); err != nil {
		t.Fatal(err)
	}
	if m.BoundLocalPort() != port {
		t.Fatal("an identical profile restarted the session")
	}
	if err := m.Start(ctx, node.profile(t, time.Now().Add(48*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := m.WaitForSession(ctx, 10*time.Second); err != nil {
		t.Fatalf("new session: %v", err)
	}
}

func TestRejectsBadProfilesWithoutStopping(t *testing.T) {
	node := startNode(t)
	m := newTestManager()
	ctx := context.Background()
	good := node.profile(t, time.Now().Add(24*time.Hour))
	if err := m.Start(ctx, good); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(ctx)

	hostname := good
	hostname.Node = "node.example:443"
	expired := node.profile(t, time.Now().Add(-48*time.Hour))
	badMode := good
	badMode.SNIMode = "sideways"
	shortKey := good
	shortKey.DeviceKey = good.DeviceKey[:8]

	for name, p := range map[string]state.TectonicProfile{
		"hostname": hostname, "expired": expired, "sni mode": badMode, "short key": shortKey,
	} {
		err := m.Start(ctx, p)
		if err == nil {
			t.Errorf("%s: Start accepted it", name)
		}
		if name == "expired" && !errors.Is(err, tect.ErrCredentialRejected) {
			t.Errorf("expired: %v, want ErrCredentialRejected", err)
		}
	}
	if err := m.WaitForSession(ctx, 5*time.Second); err != nil {
		t.Fatalf("a rejected profile took down the live session: %v", err)
	}
}

func TestWrongCredentialNeverLogsIn(t *testing.T) {
	node := startNode(t)
	m := newTestManager()
	ctx := context.Background()
	p := node.profile(t, time.Now().Add(24*time.Hour))
	p.DeviceKey = bytes.Repeat([]byte{1}, 32)
	if err := m.Start(ctx, p); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(ctx)
	if err := m.WaitForSession(ctx, 3*time.Second); err == nil {
		t.Fatal("a wrong device key logged in")
	}
}

func TestProtectRunsOnEveryLaneSocket(t *testing.T) {
	node := startNode(t)
	calls := make(chan int, 64)
	Protect = func(fd int) bool { calls <- fd; return true }
	defer func() { Protect = nil }()
	m := newTestManager()
	ctx := context.Background()
	if err := m.Start(ctx, node.profile(t, time.Now().Add(24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(ctx)
	if err := m.WaitForSession(ctx, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(calls) == 0 {
		t.Fatal("no lane socket was offered to Protect")
	}
}

func TestUnprotectedLaneNeverDials(t *testing.T) {
	node := startNode(t)
	Protect = func(int) bool { return false }
	defer func() { Protect = nil }()
	m := newTestManager()
	ctx := context.Background()
	if err := m.Start(ctx, node.profile(t, time.Now().Add(24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(ctx)
	if err := m.WaitForSession(ctx, 2*time.Second); err == nil {
		t.Fatal("a lane logged in on a socket Protect refused")
	}
}

// Lanes spread one per address, and the extra ones are an optimisation: a
// hostname among them is dropped with a line in the log, rather than
// refusing a profile whose first address works.
func TestExtraNodeAddressesKeepOnlyLiterals(t *testing.T) {
	m := newTestManager()
	for name, tc := range map[string]struct {
		in   []string
		want []string
	}{
		"literals":        {[]string{"198.51.100.5:443", "198.51.100.6"}, []string{"198.51.100.5:443", "198.51.100.6"}},
		"a name is gone":  {[]string{"node2.example:443", "198.51.100.5"}, []string{"198.51.100.5"}},
		"blanks are gone": {[]string{"  ", ""}, nil},
		"v6":              {[]string{"[2001:db8::1]:443"}, []string{"[2001:db8::1]:443"}},
		"none":            {nil, nil},
	} {
		got := m.extraNodes(tc.in)
		if len(got) != len(tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: %v, want %v", name, got, tc.want)
				break
			}
		}
	}
}

// And a profile that carries them reaches the client as they are.
func TestProfileCarriesTheOtherNodeAddresses(t *testing.T) {
	node := startNode(t)
	m := newTestManager()
	p := node.profile(t, time.Now().Add(24*time.Hour))
	p.Nodes = []string{"198.51.100.5:443", "not-an-ip"}
	cfg, err := m.config(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Profile.Nodes) != 1 || cfg.Profile.Nodes[0] != "198.51.100.5:443" {
		t.Fatalf("Nodes = %v", cfg.Profile.Nodes)
	}
}

// The own pins go to Tectonic with the rest of the profile.
func TestProfileCarriesTheOwnPins(t *testing.T) {
	node := startNode(t)
	m := newTestManager()
	p := node.profile(t, time.Now().Add(24*time.Hour))
	p.CoverDomain = "cover.example"
	p.OwnPins = []string{"own=", "next="}
	cfg, err := m.config(p)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.Profile.OwnPins, p.OwnPins) {
		t.Fatalf("OwnPins = %v, want %v", cfg.Profile.OwnPins, p.OwnPins)
	}
}

// A network change reaches the live session, which opens a lane from the new
// network at once; one it is already on, no network, or a stopped manager
// moves nothing.
func TestSetNetworkMovesTheSessionOntoNewLanes(t *testing.T) {
	node := startNode(t)
	var dials atomic.Int32
	Protect = func(int) bool { dials.Add(1); return true }
	defer func() { Protect = nil }()
	m := newTestManager()
	moves := func() int {
		n := 0
		for _, e := range m.logs.Since(0) {
			if strings.Contains(e.Msg, "moving the session onto new lanes") {
				n++
			}
		}
		return n
	}
	// settled waits out the lanes the pool opens of its own accord, a second
	// one a moment after the first, and returns how many it dialled.
	settled := func() int32 {
		t.Helper()
		n, since := dials.Load(), time.Now()
		for deadline := time.Now().Add(10 * time.Second); time.Since(since) < 1500*time.Millisecond; time.Sleep(20 * time.Millisecond) {
			if d := dials.Load(); d != n {
				n, since = d, time.Now()
			}
			if time.Now().After(deadline) {
				t.Fatal("the pool kept opening lanes")
			}
		}
		return n
	}

	m.SetNetwork("other-net")
	ctx := context.Background()
	if err := m.Start(ctx, node.profile(t, time.Now().Add(24*time.Hour))); err != nil {
		t.Fatal(err)
	}
	defer m.Stop(ctx)
	if err := m.WaitForSession(ctx, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	before := settled()
	m.SetNetwork("test-net")
	m.SetNetwork("")
	if got, after := moves(), settled(); got != 0 || after != before {
		t.Fatalf("on the network it started on: moves = %d and %d lanes dialled, want 0 and %d", got, after, before)
	}

	m.SetNetwork("other-net")
	if got := moves(); got != 1 {
		t.Fatalf("moves = %d after the network changed, want 1", got)
	}
	for deadline := time.Now().Add(5 * time.Second); dials.Load() == before; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no lane was opened from the new network")
		}
	}
	m.SetNetwork("other-net")
	if got := moves(); got != 1 {
		t.Fatalf("moves = %d after the same network again, want 1", got)
	}
}

// startMoved starts a session on node and returns what counts the lanes it has dialled and the
// times it was moved because its network came back.
func startMoved(t *testing.T, m *Manager, profile state.TectonicProfile) (dials *atomic.Int32, returns func() int) {
	t.Helper()
	dials = new(atomic.Int32)
	Protect = func(int) bool { dials.Add(1); return true }
	if err := m.Start(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.Stop(context.Background())
		Protect = nil
	})
	return dials, func() int {
		n := 0
		for _, e := range m.logs.Since(0) {
			if strings.Contains(e.Msg, "the network is back") {
				n++
			}
		}
		return n
	}
}

func shortReturnGap(t *testing.T, d time.Duration) {
	old := returnGap
	returnGap = d
	t.Cleanup(func() { returnGap = old })
}

// The network goes and the same one comes back, as on a Wi-Fi blip or a sleep: the session moves
// onto a new lane then, once, and not while the network is away.
func TestTheSameNetworkBackMovesTheSession(t *testing.T) {
	node := startNode(t)
	m := newTestManager()
	dials, returns := startMoved(t, m, node.profile(t, time.Now().Add(24*time.Hour)))
	if err := m.WaitForSession(context.Background(), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	before := dials.Load()

	m.NetworkLost()
	if got := returns(); got != 0 {
		t.Fatalf("moved %d times with no network to move to", got)
	}
	m.SetNetwork("test-net")
	m.SetNetwork("test-net")
	if got := returns(); got != 1 {
		t.Fatalf("moved %d times when the network came back, want once", got)
	}
	for deadline := time.Now().Add(5 * time.Second); dials.Load() == before; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no lane was opened once the network was back")
		}
	}
	if stats := m.conn.Stats(); stats.Mode.Mode != tect.SNINone {
		t.Fatalf("SNI mode %v, want the profile's", stats.Mode.Mode)
	}
}

// A link that flaps moves the session once a returnGap at most, but the last return is never missed,
// and none is acted on while the network is away again.
func TestAFlappingNetworkMovesTheSessionOnceAGap(t *testing.T) {
	const gap = 400 * time.Millisecond
	shortReturnGap(t, gap)
	node := startNode(t)
	m := newTestManager()
	_, returns := startMoved(t, m, node.profile(t, time.Now().Add(24*time.Hour)))
	for range 5 {
		m.NetworkLost()
		m.SetNetwork("test-net")
	}
	if got := returns(); got != 1 {
		t.Fatalf("moved %d times while the link flapped, want 1", got)
	}
	time.Sleep(gap + gap/2)
	if got := returns(); got != 2 {
		t.Fatalf("moved %d times a gap after the link settled, want 2", got)
	}
	m.NetworkLost()
	m.SetNetwork("test-net") // within the gap, so it waits
	m.NetworkLost()
	time.Sleep(gap + gap/2)
	if got := returns(); got != 2 {
		t.Fatalf("moved %d times with the network away, want 2", got)
	}
	m.SetNetwork("test-net")
	if got := returns(); got != 3 {
		t.Fatalf("moved %d times once it was back, want 3", got)
	}
}

// A sleep moves the session as a lost network does, but not again when it is noticed only after the
// network's return has already moved it.
func TestASleepMovesTheSessionOnce(t *testing.T) {
	const gap = 400 * time.Millisecond
	shortReturnGap(t, gap)
	node := startNode(t)
	m := newTestManager()
	_, returns := startMoved(t, m, node.profile(t, time.Now().Add(24*time.Hour)))
	m.HostSlept()
	m.SetNetwork("test-net")
	if got := returns(); got != 1 {
		t.Fatalf("moved %d times after a sleep, want 1", got)
	}
	m.HostSlept()
	m.SetNetwork("test-net")
	time.Sleep(gap + gap/2)
	m.SetNetwork("test-net")
	if got := returns(); got != 1 {
		t.Fatalf("moved %d times for one sleep noticed twice, want 1", got)
	}
}

// cutter relays to a node until its connections are cut.
type cutter struct {
	ln    net.Listener
	mu    sync.Mutex
	conns []net.Conn
}

func startCutter(t *testing.T, node string) *cutter {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &cutter{ln: ln}
	t.Cleanup(func() { ln.Close(); c.cut() })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", node)
			if err != nil {
				in.Close()
				continue
			}
			c.mu.Lock()
			c.conns = append(c.conns, in, out)
			c.mu.Unlock()
			go func() { io.Copy(out, in); out.Close() }()
			go func() { io.Copy(in, out); in.Close() }()
		}
	}()
	return c
}

func (c *cutter) cut() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, conn := range c.conns {
		conn.Close()
	}
	c.conns = nil
}

// The dials that fail during an outage make the library take the CDN. That says nothing about how
// the session went before it, so one on direct lanes moves when the network is back, and by them.
func TestAnOutageDoesNotMakeADirectSessionACDNOne(t *testing.T) {
	node := startNode(t)
	link := startCutter(t, node.addr)
	profile := node.profile(t, time.Now().Add(24*time.Hour))
	profile.Node = link.ln.Addr().String()
	profile.CDN = &state.TectonicCDNRoute{Host: "edge.cdn.example", Path: "/ws", Edge: "127.0.0.1:9"}
	m := newTestManager()
	m.modes = tect.NewMemoryModeStore()
	var down atomic.Bool
	Protect = func(int) bool { return !down.Load() }
	t.Cleanup(func() { Protect = nil })
	if err := m.Start(context.Background(), profile); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Stop(context.Background()) })
	if err := m.WaitForSession(context.Background(), 10*time.Second); err != nil {
		t.Fatal(err)
	}
	wg, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: m.BoundLocalPort()})
	if err != nil {
		t.Fatal(err)
	}
	defer wg.Close()
	// Only WireGuard starts the relay, and it speaks first with an initiation.
	initiation := make([]byte, 148)
	initiation[0] = 1
	wg.SetReadDeadline(time.Now().Add(3 * time.Second))
	wg.Write(initiation)
	if _, err := wg.Read(make([]byte, 2048)); err != nil {
		t.Fatalf("nothing crossed before the outage: %v", err)
	}

	down.Store(true)
	link.cut()
	m.NetworkLost()
	for deadline := time.Now().Add(20 * time.Second); !onCDN(m.conn); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the outage's failures never turned the session to the CDN")
		}
		wg.Write([]byte("wants a lane"))
	}
	m.NetworkLost() // said again, late in the outage
	down.Store(false)
	m.SetNetwork("test-net")
	if onCDN(m.conn) {
		t.Fatal("the session was left on the CDN by an outage")
	}
	wg.SetReadDeadline(time.Now().Add(3 * time.Second))
	wg.Write([]byte("back"))
	if _, err := wg.Read(make([]byte, 2048)); err != nil {
		t.Fatalf("nothing crossed once the network was back: %v", err)
	}
}

// Moving would make the library forget that direct lanes are blocked here, so a session that goes by
// the CDN is left to redial.
func TestTheSameNetworkBackLeavesACDNSessionAlone(t *testing.T) {
	node := startNode(t)
	profile := node.profile(t, time.Now().Add(24*time.Hour))
	profile.CDN = &state.TectonicCDNRoute{Host: "edge.cdn.example", Path: "/ws", Edge: "127.0.0.1:9"}
	m := newTestManager()
	m.modes = tect.NewMemoryModeStore()
	m.modes.(tect.VerdictStore).SetVerdict("test-net", "quiet "+node.addr, time.Now().Add(time.Minute))
	_, returns := startMoved(t, m, profile)
	if got := m.conn.Stats().Carrier; got != lane.CDN.String() {
		t.Fatalf("carrier %q, want the CDN", got)
	}
	m.NetworkLost()
	m.SetNetwork("test-net")
	if got := returns(); got != 0 {
		t.Fatalf("a session on the CDN was moved %d times, want 0", got)
	}
}

// The CDN's ECH config goes to Tectonic with the route; a damaged one is left out.
func TestProfileCarriesTheCDNsECHConfig(t *testing.T) {
	node := startNode(t)
	m := newTestManager()
	withECH := func(ech string) []byte {
		p := node.profile(t, time.Now().Add(24*time.Hour))
		p.CDN = &state.TectonicCDNRoute{Host: "cdn.example", Path: "/ws", ECH: ech}
		cfg, err := m.config(p)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Profile.CDN == nil {
			t.Fatalf("ech %q: no CDN route", ech)
		}
		return cfg.Profile.CDN.ECH
	}
	if got := withECH("AAIBAg=="); got != nil {
		t.Fatalf("ECH %v went to a library with no fallback", got)
	}
	prev := passCDNECH
	passCDNECH = true
	t.Cleanup(func() { passCDNECH = prev })
	for ech, want := range map[string][]byte{
		"":           nil,
		"AAIBAg==":   {0, 2, 1, 2},
		"AAkBAg==":   nil, // says it is longer than it is
		"not base64": nil,
	} {
		if got := withECH(ech); !slices.Equal(got, want) {
			t.Fatalf("ech %q: got %v, want %v", ech, got, want)
		}
	}
}
