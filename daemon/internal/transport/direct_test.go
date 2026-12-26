package transport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// fakeSession is a transport's session, both as its relay reads it and as a device does.
type fakeSession struct {
	net.PacketConn // never called
	down           chan []byte
	up             chan []byte
	endOnce        sync.Once
	ended          chan struct{}
	err            error

	mu       sync.Mutex
	deadline time.Time
	moved    chan struct{}
	stop     chan struct{}
}

func newFakeSession() *fakeSession {
	return &fakeSession{
		down: make(chan []byte, 256), up: make(chan []byte, 256),
		ended: make(chan struct{}), moved: make(chan struct{}),
	}
}

func (f *fakeSession) end(err error) {
	f.endOnce.Do(func() {
		f.err = err
		close(f.ended)
	})
}

func (f *fakeSession) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		f.mu.Lock()
		moved, past := f.moved, !f.deadline.IsZero()
		f.mu.Unlock()
		if past {
			return 0, nil, os.ErrDeadlineExceeded
		}
		select {
		case b := <-f.down:
			return copy(p, b), nil, nil
		case <-f.ended:
			return 0, nil, f.err
		case <-moved:
		}
	}
}

func (f *fakeSession) WriteTo(p []byte, _ net.Addr) (int, error) {
	f.up <- append([]byte(nil), p...)
	return len(p), nil
}

func (f *fakeSession) SetReadDeadline(t time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deadline = t
	close(f.moved)
	f.moved = make(chan struct{})
	return nil
}

func (f *fakeSession) Close() error {
	f.end(net.ErrClosed)
	return nil
}

// fakeSessionBind is a fakeSession as a device sees it.
type fakeSessionBind struct {
	conn.Bind
	f *fakeSession
}

func (b fakeSessionBind) Open(uint16) ([]conn.ReceiveFunc, uint16, error) {
	stop := make(chan struct{})
	b.f.mu.Lock()
	b.f.stop = stop
	b.f.mu.Unlock()
	return []conn.ReceiveFunc{func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		select {
		case p := <-b.f.down:
			sizes[0] = copy(bufs[0], p)
			return 1, nil
		case <-b.f.ended:
			return 0, b.f.err
		case <-stop:
			return 0, net.ErrClosed
		}
	}}, 0, nil
}

func (b fakeSessionBind) Close() error {
	b.f.mu.Lock()
	defer b.f.mu.Unlock()
	if b.f.stop != nil {
		close(b.f.stop)
		b.f.stop = nil
	}
	return nil
}

func (b fakeSessionBind) Send(bufs [][]byte, _ conn.Endpoint) error {
	for _, p := range bufs {
		b.f.WriteTo(p, nil)
	}
	return nil
}

// relayedSession is a session on offer, with the relay every transport runs on its loopback port.
type relayedSession struct {
	*fakeSession
	port int
	done chan error // what the relay returned
}

func offerFake(t *testing.T) relayedSession {
	t.Helper()
	local, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	f := newFakeSession()
	r := relayedSession{f, local.LocalAddr().(*net.UDPAddr).Port, make(chan error, 1)}
	s := OfferDirect(r.port, f, fakeSessionBind{f: f})
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan struct{})
	go func() {
		r.done <- BridgeUDP(ctx, local, s, nil)
		close(finished)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("the relay did not stop")
		}
	})
	return r
}

func (r relayedSession) dial(t *testing.T) *net.UDPConn {
	t.Helper()
	c, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: r.port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// testDevice reads a bind the way wireguard-go does.
type testDevice struct {
	bind conn.Bind
	got  chan string
	eps  chan conn.Endpoint
	wg   sync.WaitGroup
}

func newTestDevice(t *testing.T) *testDevice {
	t.Helper()
	d := &testDevice{bind: NewDirectBind(), got: make(chan string, 256), eps: make(chan conn.Endpoint, 256)}
	d.open(t)
	t.Cleanup(func() { d.close(t) })
	return d
}

func (d *testDevice) open(t *testing.T) {
	t.Helper()
	fns, _, err := d.bind.Open(0)
	if err != nil {
		t.Fatal(err)
	}
	for _, fn := range fns {
		d.wg.Go(func() {
			n := d.bind.BatchSize()
			bufs, sizes, eps := make([][]byte, n), make([]int, n), make([]conn.Endpoint, n)
			for i := range bufs {
				bufs[i] = make([]byte, 2048)
			}
			for {
				count, err := fn(bufs, sizes, eps)
				if err != nil {
					return
				}
				for i := range count {
					d.got <- string(bufs[i][:sizes[i]])
					d.eps <- eps[i]
				}
			}
		})
	}
}

func (d *testDevice) close(t *testing.T) {
	t.Helper()
	d.bind.Close()
	stopped := make(chan struct{})
	go func() { d.wg.Wait(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("a receive function outlived the bind")
	}
}

func (d *testDevice) endpoint(t *testing.T, port int) conn.Endpoint {
	t.Helper()
	ep, err := d.bind.ParseEndpoint(fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	return ep
}

func (d *testDevice) send(t *testing.T, ep conn.Endpoint, msg string) {
	t.Helper()
	if err := d.bind.Send([][]byte{[]byte(msg)}, ep); err != nil {
		t.Fatal(err)
	}
}

func expect[T comparable](t *testing.T, what string, from chan T, want T) {
	t.Helper()
	select {
	case got := <-from:
		if got != want {
			t.Fatalf("%s: got %v, want %v", what, got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: nothing came, want %v", what, want)
	}
}

func expectUp(t *testing.T, s relayedSession, want string) {
	t.Helper()
	select {
	case got := <-s.up:
		if string(got) != want {
			t.Fatalf("the session was sent %q, want %q", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("the session was sent nothing, want %q", want)
	}
}

func initiation() []byte {
	p := make([]byte, wireGuardInitiationLen)
	p[0] = 1
	return p
}

// Every batch the device has yet to handle can be as long as this, so a longer one than the sockets' is
// memory: at 32 a slow Mac could be left holding 2 GB.
func TestDirectBind_BatchesNoLongerThanTheSockets(t *testing.T) {
	if got, want := NewDirectBind().BatchSize(), conn.NewDefaultBind().BatchSize(); got != want {
		t.Fatalf("batches of %d, want the default bind's %d", got, want)
	}
}

func TestDirectBind_UsesTheSessionOnOffer(t *testing.T) {
	s, d := offerFake(t), newTestDevice(t)
	ep := d.endpoint(t, s.port)
	d.send(t, ep, "up")
	expectUp(t, s, "up")
	s.down <- []byte("down")
	expect(t, "down", d.got, "down")
	// The peer's endpoint roams to where its packets come from, so it has to be the same one.
	expect(t, "endpoint", d.eps, ep)
}

// Any process on the machine can write to the loopback port. While a device has the session that must
// neither reach the node nor start the relay reading what the device is waiting for.
func TestDirectBind_StrayDatagramsTakeNothing(t *testing.T) {
	s, d := offerFake(t), newTestDevice(t)
	ep := d.endpoint(t, s.port)
	d.send(t, ep, "hello")
	expectUp(t, s, "hello")

	stray := s.dial(t)
	for _, p := range [][]byte{{0}, initiation(), {4, 0, 0, 0, 9}} {
		if _, err := stray.Write(p); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	for i := range 200 {
		msg := fmt.Sprint("packet ", i)
		s.down <- []byte(msg)
		expect(t, "after the stray datagrams", d.got, msg)
	}
	if len(s.up) != 0 {
		t.Fatalf("a stray datagram reached the node: %q", <-s.up)
	}
	stray.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if n, err := stray.Read(make([]byte, 2048)); err == nil {
		t.Fatalf("the stray sender was handed %d bytes", n)
	}
}

// Until a device comes the relay serves the port, but only to something that speaks WireGuard.
func TestDirectSession_OnlyAnInitiationStartsTheRelay(t *testing.T) {
	s := offerFake(t)
	stray, wg := s.dial(t), s.dial(t)
	if _, err := stray.Write([]byte{0}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	s.down <- []byte("early")
	stray.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if n, err := stray.Read(make([]byte, 2048)); err == nil {
		t.Fatalf("the stray sender was handed %d bytes", n)
	}

	if _, err := wg.Write(initiation()); err != nil {
		t.Fatal(err)
	}
	expectUp(t, s, string(initiation()))
	// The server's answer to that initiation is what moves the replies to wg.
	response := make([]byte, wireGuardResponseLen)
	response[0] = 2
	s.down <- response
	buf := make([]byte, 2048)
	wg.SetReadDeadline(time.Now().Add(5 * time.Second))
	if n, err := wg.Read(buf); err != nil || n != len(response) {
		t.Fatalf("the relay returned %q, %v", buf[:n], err)
	}

	// A device takes the session over from a relay already at work.
	d := newTestDevice(t)
	d.send(t, d.endpoint(t, s.port), "device")
	expectUp(t, s, "device")
	for i := range 50 {
		msg := fmt.Sprint("packet ", i)
		s.down <- []byte(msg)
		expect(t, "after the take-over", d.got, msg)
	}
}

// The daemon hears that a transport died from its relay returning, whether or not a device has the session.
func TestDirectSession_EndReachesTheRelay(t *testing.T) {
	for _, attached := range []bool{false, true} {
		t.Run(fmt.Sprintf("device=%v", attached), func(t *testing.T) {
			s, d := offerFake(t), newTestDevice(t)
			ep := d.endpoint(t, s.port)
			if attached {
				d.send(t, ep, "hello")
				expectUp(t, s, "hello")
			}
			over := errors.New("credential rejected")
			s.end(over)
			expect(t, "relay", s.done, over)
			if offeredAt(uint16(s.port)) != nil {
				t.Fatal("a session that ended is still on offer")
			}
			d.send(t, ep, "lost") // no error for the device to log while the transport restarts

			// The next session on the port is taken up without touching the device.
			next := newFakeSession()
			defer OfferDirect(s.port, next, fakeSessionBind{f: next}).Close()
			d.send(t, ep, "again")
			expectUp(t, relayedSession{fakeSession: next}, "again")
			next.down <- []byte("back")
			expect(t, "restarted", d.got, "back")
		})
	}
}

func TestDirectBind_FollowsTheEndpoint(t *testing.T) {
	first, second, d := offerFake(t), offerFake(t), newTestDevice(t)
	d.send(t, d.endpoint(t, first.port), "one")
	expectUp(t, first, "one")
	d.send(t, d.endpoint(t, second.port), "two")
	expectUp(t, second, "two")
	second.down <- []byte("from two")
	expect(t, "second session", d.got, "from two")

	// Any other transport stays on its loopback socket.
	relay, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer relay.Close()
	d.send(t, d.endpoint(t, relay.LocalAddr().(*net.UDPAddr).Port), "three")
	buf := make([]byte, 2048)
	relay.SetReadDeadline(time.Now().Add(5 * time.Second))
	n, from, err := relay.ReadFromUDP(buf)
	if err != nil || string(buf[:n]) != "three" {
		t.Fatalf("the other transport got %q, %v", buf[:n], err)
	}
	if _, err := relay.WriteToUDP([]byte("from three"), from); err != nil {
		t.Fatal(err)
	}
	expect(t, "other transport", d.got, "from three")

	d.send(t, d.endpoint(t, first.port), "four")
	expectUp(t, first, "four")
	first.down <- []byte("from one")
	expect(t, "back to the first", d.got, "from one")
}

// A resume or a transport restart closes and reopens the bind. What comes down meanwhile must not wait
// for the device to have something to send.
func TestDirectBind_ReopenedTakesTheSessionUpAgain(t *testing.T) {
	s, d := offerFake(t), newTestDevice(t)
	d.send(t, d.endpoint(t, s.port), "hello")
	expectUp(t, s, "hello")
	d.close(t)
	d.open(t)
	s.down <- []byte("down")
	expect(t, "after reopening", d.got, "down")
}

func TestDirectBind_OneDeviceAtATime(t *testing.T) {
	s, d := offerFake(t), newTestDevice(t)
	d.send(t, d.endpoint(t, s.port), "first")
	expectUp(t, s, "first")
	other := newTestDevice(t)
	other.send(t, other.endpoint(t, s.port), "second")
	s.down <- []byte("down")
	expect(t, "the device that has it", d.got, "down")
	d.close(t)
	other.send(t, other.endpoint(t, s.port), "third")
	expectUp(t, s, "third")
}
