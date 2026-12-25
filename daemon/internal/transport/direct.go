package transport

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// A transport that moves datagrams without a socket of its own offers its session under the
// loopback port it relays from. A WireGuard device on a DirectBind whose endpoint is that port then
// uses the session itself: no socket in between, and packets move in batches. The rest of the daemon
// goes on naming a transport by 127.0.0.1:port, and any other endpoint goes out of ordinary sockets.

// DirectSession is a transport's session as its loopback relay sees it, given to BridgeUDP. The relay
// has the session until a device takes it, and then neither reads from it nor writes to it.
type DirectSession struct {
	net.PacketConn
	port uint16
	bind conn.Bind // the same session as a device reads it; open while one has it

	// turn holds a token while someone may read the session: the relay for one read, a device
	// for as long as it has the session.
	turn chan struct{}
	held atomic.Bool // a device has the session, or is taking it
	// relaying: a WireGuard device spoke to the loopback port, so replies go back that way.
	relaying atomic.Bool

	closeOnce sync.Once
	closed    chan struct{}
}

// direct holds the sessions on offer, by loopback port.
var direct = struct {
	sync.Mutex
	sessions map[uint16]*DirectSession
}{sessions: map[uint16]*DirectSession{}}

// OfferDirect offers session to devices in this process whose endpoint is 127.0.0.1:port, until it
// ends or is closed. bind moves the same datagrams and its Send must not block.
func OfferDirect(port int, session net.PacketConn, bind conn.Bind) *DirectSession {
	s := &DirectSession{
		PacketConn: session, port: uint16(port), bind: bind,
		turn: make(chan struct{}, 1), closed: make(chan struct{}),
	}
	direct.Lock()
	direct.sessions[s.port] = s
	direct.Unlock()
	return s
}

func offeredAt(port uint16) *DirectSession {
	direct.Lock()
	defer direct.Unlock()
	return direct.sessions[port]
}

func (s *DirectSession) withdraw() {
	direct.Lock()
	if direct.sessions[s.port] == s {
		delete(direct.sessions, s.port)
	}
	direct.Unlock()
}

// Close withdraws the offer and closes the session.
func (s *DirectSession) Close() error {
	s.withdraw()
	s.closeOnce.Do(func() { close(s.closed) })
	return s.PacketConn.Close()
}

// WriteTo sends for the relay. Any local process can write to the loopback port, so nothing gets past
// a device that has the session, and only a WireGuard initiation starts the relay.
func (s *DirectSession) WriteTo(p []byte, addr net.Addr) (int, error) {
	if s.held.Load() || !s.relaying.Load() && !isWireGuardInitiation(p) {
		return len(p), nil
	}
	s.relaying.Store(true)
	return s.PacketConn.WriteTo(p, addr)
}

// ReadFrom reads for the relay while no device has the session. It reads before anyone has spoken
// too, dropping what comes: that is how the relay hears that the session ended.
func (s *DirectSession) ReadFrom(p []byte) (int, net.Addr, error) {
	for {
		select {
		case s.turn <- struct{}{}:
		case <-s.closed:
			return 0, nil, net.ErrClosed
		}
		n, addr, err := s.PacketConn.ReadFrom(p)
		<-s.turn
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue // a device is taking the session
		}
		if err != nil || s.relaying.Load() {
			return n, addr, err
		}
	}
}

// take gives the session to a device once the relay has let go of it. One at a time.
func (s *DirectSession) take() (conn.ReceiveFunc, bool) {
	if !s.held.CompareAndSwap(false, true) {
		return nil, false
	}
	fns, _, err := s.bind.Open(0)
	if err != nil || len(fns) != 1 {
		s.bind.Close()
		s.held.Store(false)
		return nil, false
	}
	s.SetReadDeadline(time.Unix(1, 0)) // ends a read the relay is waiting in
	s.turn <- struct{}{}
	s.relaying.Store(false)
	return fns[0], true
}

// giveBack returns the session to its relay.
func (s *DirectSession) giveBack() {
	s.bind.Close()
	s.SetReadDeadline(time.Time{})
	<-s.turn
	s.held.Store(false)
}

// directEndpoint is the loopback port of a transport whose session is on offer.
type directEndpoint struct{ netip.AddrPort }

func (directEndpoint) ClearSrc()             {}
func (directEndpoint) SrcToString() string   { return "" }
func (e directEndpoint) DstToString() string { return e.String() }
func (e directEndpoint) DstToBytes() []byte  { b, _ := e.MarshalBinary(); return b }
func (e directEndpoint) DstIP() netip.Addr   { return e.Addr() }
func (directEndpoint) SrcIP() netip.Addr     { return netip.Addr{} }

// DirectBind is wireguard-go's default bind, plus the sessions offered with OfferDirect. It takes the
// session its device last sent to, so moving the peer's endpoint is all a switch needs. The batch size
// stays the default's: 1024 batches can wait for a device that falls behind, in buffers of 64 KB on
// macOS, and the sockets' size is the one that already holds.
type DirectBind struct {
	conn.Bind

	using atomic.Pointer[directUse] // the session the device has; nil for none

	mu      sync.Mutex
	stop    chan struct{} // closed when the bind closes; nil while it is closed
	changed chan struct{} // closed and replaced when a session is taken
	last    uint16        // the port last sent to, whose session a reopened bind takes up again
}

type directUse struct {
	session *DirectSession
	recv    conn.ReceiveFunc
	ep      conn.Endpoint
}

// NewDirectBind is the bind for a device whose peer sits behind a transport.
func NewDirectBind() conn.Bind {
	return &DirectBind{Bind: conn.NewDefaultBind(), changed: make(chan struct{})}
}

// Open implements conn.Bind. The device gets one receive function more, for the session.
func (b *DirectBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	fns, actual, err := b.Bind.Open(port)
	if err != nil {
		return nil, 0, err
	}
	stop := make(chan struct{})
	b.mu.Lock()
	b.stop = stop
	last := b.last
	b.mu.Unlock()
	if last != 0 {
		b.take(last)
	}
	return append(fns, func(bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
		return b.receive(stop, bufs, sizes, eps)
	}), actual, nil
}

// Close implements conn.Bind. The session goes back to its relay.
func (b *DirectBind) Close() error {
	b.mu.Lock()
	if b.stop != nil {
		close(b.stop)
		b.stop = nil
	}
	b.dropLocked()
	b.mu.Unlock()
	return b.Bind.Close()
}

var loopback = netip.AddrFrom4([4]byte{127, 0, 0, 1})

// ParseEndpoint implements conn.Bind.
func (b *DirectBind) ParseEndpoint(s string) (conn.Endpoint, error) {
	if ap, err := netip.ParseAddrPort(s); err == nil && ap.Addr() == loopback && offeredAt(ap.Port()) != nil {
		return directEndpoint{ap}, nil
	}
	return b.Bind.ParseEndpoint(s)
}

// Send implements conn.Bind. What is sent while the transport restarts is lost, as on the wire.
func (b *DirectBind) Send(bufs [][]byte, ep conn.Endpoint) error {
	d, ok := ep.(directEndpoint)
	if !ok {
		return b.Bind.Send(bufs, ep)
	}
	use := b.using.Load()
	if use == nil || use.session.port != d.Port() {
		if use = b.take(d.Port()); use == nil {
			return nil
		}
	}
	if err := use.session.bind.Send(bufs, ep); err != nil && !errors.Is(err, net.ErrClosed) {
		return err
	}
	return nil
}

// take gives the device the session offered at port in place of the one it has, or nil if there is none.
func (b *DirectBind) take(port uint16) *directUse {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.stop == nil {
		return nil
	}
	b.last = port
	if use := b.using.Load(); use != nil && use.session.port == port {
		return use
	}
	b.dropLocked()
	s := offeredAt(port)
	if s == nil {
		return nil
	}
	recv, ok := s.take()
	if !ok {
		return nil
	}
	use := &directUse{session: s, recv: recv, ep: directEndpoint{netip.AddrPortFrom(loopback, port)}}
	b.using.Store(use)
	close(b.changed)
	b.changed = make(chan struct{})
	return use
}

func (b *DirectBind) dropLocked() {
	if use := b.using.Swap(nil); use != nil {
		use.session.giveBack()
	}
}

// receive reads the session the device has, and waits while it has none.
func (b *DirectBind) receive(stop chan struct{}, bufs [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
	for {
		use := b.using.Load()
		if use == nil {
			b.mu.Lock()
			changed := b.changed
			use = b.using.Load()
			b.mu.Unlock()
			if use == nil {
				select {
				case <-stop:
					return 0, net.ErrClosed
				case <-changed:
				}
				continue
			}
		}
		n, err := use.recv(bufs, sizes, eps)
		if err == nil {
			for i := range eps[:n] {
				eps[i] = use.ep
			}
			return n, nil
		}
		// Still the device's session, so it was not dropped: it is over. Its relay reads the same
		// error next and ends the transport, which is what recovery watches for.
		b.mu.Lock()
		if b.using.Load() == use {
			use.session.withdraw()
			b.dropLocked()
		}
		b.mu.Unlock()
	}
}
