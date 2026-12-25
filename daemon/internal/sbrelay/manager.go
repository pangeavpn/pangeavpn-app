// Package sbrelay runs one in-process sing-box outbound as WireGuard's loopback
// UDP peer. Hysteria2, TUIC, wss and the CDN routes are all this shape, differing only in the outbound.
package sbrelay

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/transport"
)

const (
	outboundTag = "relay-out"
	dialTimeout = 10 * time.Second
	// An ECH attempt has a plain fallback behind it, so a network that drops it shouldn't cost the full wait.
	echDialTimeout = 6 * time.Second
)

// ProtectPath, when set, is the unix socket each outbound fd is handed to.
// Mobile points it at VpnService.protect(); desktop leaves it "".
var ProtectPath string

// spec is what a transport's profile builds into: the outbound plus where it relays.
type spec struct {
	outbound option.Outbound
	// extra outbounds ride in the same engine; annotate may dial them while the pin still holds.
	extra      []option.Outbound
	remote     string
	targetHost string
	targetPort int
	localPort  int
	annotate   func(context.Context, *box.Box, error) error
	// inspect, once the session is up, names the issuer when a TLS-inspecting filter the
	// user trusts carries it; "" otherwise. See refusalProbe.interceptedBy.
	inspect func(context.Context, *box.Box) string
	// extraRoots are added to the system store, which the platform verifier still checks first.
	extraRoots []string
	// applyPin, set only for a shared destination, points the outbound at a pinned dial and
	// returns any outbound that dial needs alongside it.
	pinHost  string
	applyPin func(Pin) []option.Outbound
	// fallback is the same route without ECH, dialed when this one fails.
	fallback *spec
}

// Pin is a destination pinned to the physical NIC; see nicpin.Pin.
type Pin struct {
	Server    string
	Interface string
	Mark      uint32
	Dial      func(ctx context.Context, network, address string) (net.Conn, error)
	Release   func()
}

// Pinner pins host's sockets to the physical NIC, or fails so the dial never goes unpinned.
type Pinner func(ctx context.Context, host string) (Pin, error)

type Manager[P any] struct {
	name   string
	source state.LogSource
	build  func(P) (spec, error)
	pin    Pinner

	startMu sync.Mutex

	mu             sync.RWMutex
	logs           *state.LogStore
	running        bool
	profile        P
	engine         *box.Box
	localConn      *net.UDPConn
	remote         net.PacketConn
	cancel         context.CancelFunc
	boundLocalPort int
	done           chan struct{}
	generation     uint64
	// interceptor is the issuer a TLS-inspecting filter signed this session's certificate
	// with, found after the session came up; "" when the server's own answered.
	interceptor string
}

var (
	_ transport.Manager           = (*Manager[state.TUICProfile])(nil)
	_ transport.SessionWaiter     = (*Manager[state.TUICProfile])(nil)
	_ transport.BoundPortReporter = (*Manager[state.TUICProfile])(nil)
)

// SetPinner makes every later Start pin a shared destination's sockets to the physical NIC.
// Desktop only: mobile protects sockets instead, and leaves this unset.
func (m *Manager[P]) SetPinner(pin Pinner) {
	m.startMu.Lock()
	defer m.startMu.Unlock()
	m.pin = pin
}

// Start dials the outbound synchronously, so an unreachable server or a bad
// certificate fails here rather than at WireGuard's first handshake.
func (m *Manager[P]) Start(ctx context.Context, profile P) error {
	m.startMu.Lock()
	defer m.startMu.Unlock()

	m.mu.RLock()
	running, current := m.running, m.profile
	m.mu.RUnlock()
	if running && reflect.DeepEqual(current, profile) {
		return nil
	}

	sp, err := m.build(profile)
	if err != nil {
		return err
	}
	if running {
		if err := m.Stop(ctx); err != nil {
			return fmt.Errorf("%s: stop previous session: %w", m.name, err)
		}
	}

	err = m.launch(ctx, profile, sp)
	// A refused upgrade came from the edge itself, so dialing it without ECH changes nothing.
	var pinErr pinError
	if err == nil || sp.fallback == nil || ctx.Err() != nil || refusedUpgrade(err) || errors.As(err, &pinErr) {
		return err
	}
	m.logs.Add(state.LogWarn, m.source, fmt.Sprintf("%s over ECH failed, dialing without it: %v", m.name, err))
	if plainErr := m.launch(ctx, profile, *sp.fallback); plainErr != nil {
		return fmt.Errorf("%w; over ECH before that: %v", plainErr, strings.TrimPrefix(err.Error(), m.name+": "))
	}
	return nil
}

func (m *Manager[P]) launch(ctx context.Context, profile P, sp spec) error {
	releasePin := func() {}
	var pinOutbounds []option.Outbound
	if m.pin != nil && sp.applyPin != nil {
		pin, err := m.pin(ctx, sp.pinHost)
		if err != nil {
			return pinError{fmt.Errorf("%s: %w", m.name, err)}
		}
		if pin.Release != nil {
			releasePin = pin.Release
		}
		if pin.Server == "" || (pin.Interface == "" && pin.Mark == 0 && pin.Dial == nil) {
			releasePin()
			return pinError{fmt.Errorf("%s: pin for %s binds nothing; refusing to dial it unpinned", m.name, sp.pinHost)}
		}
		pinOutbounds = sp.applyPin(pin)
	}

	outbounds := append([]option.Outbound{sp.outbound}, sp.extra...)
	options := option.Options{
		Log:       &option.LogOptions{Level: "warn"},
		Outbounds: append(outbounds, pinOutbounds...),
	}
	if len(sp.extraRoots) > 0 {
		options.Certificate = &option.CertificateOptions{Certificate: sp.extraRoots}
	}
	engineCtx, cancel := context.WithCancel(context.Background())
	engine, err := box.New(box.Options{Context: registryContext(engineCtx), Options: options})
	if err != nil {
		cancel()
		releasePin()
		return fmt.Errorf("%s: build engine: %w", m.name, err)
	}
	if err := engine.Start(); err != nil {
		engine.Close()
		cancel()
		releasePin()
		return fmt.Errorf("%s: start engine: %w", m.name, err)
	}
	outbound, loaded := engine.Outbound().Outbound(outboundTag)
	if !loaded {
		engine.Close()
		cancel()
		releasePin()
		return fmt.Errorf("%s: outbound not registered", m.name)
	}

	destination := M.ParseSocksaddrHostPort(sp.targetHost, uint16(sp.targetPort))
	timeout := dialTimeout
	if sp.fallback != nil {
		timeout = echDialTimeout
	}
	dialCtx, dialCancel := context.WithTimeout(engineCtx, timeout)
	stopPropagation := context.AfterFunc(ctx, dialCancel)
	// QUIC (Hysteria2, TUIC) redials through a spurious "network changed" reset within the
	// dial budget; a single flap mid-handshake must not fail the transport.
	remote, err := transport.ListenPacketResilient(dialCtx, func(c context.Context) (net.PacketConn, error) {
		return outbound.ListenPacket(c, destination)
	})
	stopPropagation()
	dialCancel()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		} else if sp.annotate != nil {
			err = sp.annotate(ctx, engine, err)
		}
		engine.Close()
		cancel()
		releasePin()
		return fmt.Errorf("%s: handshake: %w", m.name, err)
	}

	localConn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: sp.localPort})
	if err != nil {
		remote.Close()
		engine.Close()
		cancel()
		releasePin()
		return fmt.Errorf("%s: listen local udp: %w", m.name, err)
	}
	boundPort := localConn.LocalAddr().(*net.UDPAddr).Port

	done := make(chan struct{})
	m.mu.Lock()
	m.generation++
	generation := m.generation
	m.engine = engine
	m.localConn = localConn
	m.remote = remote
	m.cancel = cancel
	m.boundLocalPort = boundPort
	m.running = true
	m.profile = profile
	m.done = done
	m.mu.Unlock()

	target := net.JoinHostPort(sp.targetHost, strconv.Itoa(sp.targetPort))
	m.logs.Add(state.LogInfo, m.source, fmt.Sprintf("%s started, listening on 127.0.0.1:%d, relaying to %s (target %s)",
		m.name, boundPort, sp.remote, target))

	if sp.inspect != nil {
		go m.inspect(engineCtx, engine, generation, sp.inspect)
	}

	go func() {
		bridgeErr := transport.BridgeUDP(engineCtx, localConn, remote, destinationAddr(sp.targetHost, sp.targetPort))
		cancel()
		localConn.Close()
		remote.Close()

		m.mu.Lock()
		if m.generation == generation {
			m.clearLocked()
		}
		m.mu.Unlock()

		if bridgeErr != nil {
			m.logs.Add(state.LogWarn, m.source, fmt.Sprintf("%s bridge exited: %v", m.name, bridgeErr))
		} else {
			m.logs.Add(state.LogInfo, m.source, m.name+" stopped")
		}
		engine.Close()
		releasePin()
		close(done)
	}()
	return nil
}

// destinationAddr leaves a hostname target for the server to resolve; resolving
// it here would leak under Lockdown.
func destinationAddr(host string, port int) net.Addr {
	if ip := net.ParseIP(host); ip != nil {
		return &net.UDPAddr{IP: ip, Port: port}
	}
	return M.ParseSocksaddrHostPort(host, uint16(port))
}

// inspect records whether a TLS-inspecting filter carries the session, off the connect
// path: the app tells the user, since the filter sees the route's name and its credential
// even though WireGuard inside stays end to end.
func (m *Manager[P]) inspect(ctx context.Context, engine *box.Box, generation uint64, inspect func(context.Context, *box.Box) string) {
	ctx, cancel := context.WithTimeout(ctx, 2*probeTimeout)
	defer cancel()
	issuer := inspect(ctx, engine)
	if issuer == "" {
		return
	}
	m.mu.Lock()
	current := m.generation == generation && m.running
	if current {
		m.interceptor = issuer
	}
	m.mu.Unlock()
	if current {
		m.logs.Add(state.LogWarn, m.source, fmt.Sprintf("%s is carried through a TLS-inspecting filter: its certificate is from %q, a root only this user trusts; WireGuard inside stays end to end", m.name, issuer))
	}
}

func (m *Manager[P]) clearLocked() {
	var zero P
	m.running = false
	m.interceptor = ""
	m.profile = zero
	m.engine = nil
	m.localConn = nil
	m.remote = nil
	m.cancel = nil
	m.boundLocalPort = 0
	m.done = nil
}

// WaitForSession never blocks: Start already completed the handshake.
func (m *Manager[P]) WaitForSession(context.Context, time.Duration) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.running {
		return fmt.Errorf("%s is not running", m.name)
	}
	return nil
}

func (m *Manager[P]) BoundLocalPort() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.boundLocalPort
}

func (m *Manager[P]) Status() state.TransportStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.running {
		return state.TransportStatus{}
	}
	pid := os.Getpid()
	return state.TransportStatus{Running: true, PID: &pid, Interceptor: m.interceptor}
}

func (m *Manager[P]) Stop(ctx context.Context) error {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return nil
	}
	localConn, remote, cancel, done := m.localConn, m.remote, m.cancel, m.done
	m.mu.Unlock()

	cancel()
	localConn.Close()
	remote.Close()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		m.forceReset()
		m.logs.Add(state.LogWarn, m.source, m.name+" stop timed out; forced shutdown")
		return nil
	case <-ctx.Done():
		m.forceReset()
		m.logs.Add(state.LogWarn, m.source, m.name+" stop cancelled; forced shutdown")
		return ctx.Err()
	}
}

// forceReset bumps the generation so the stuck bridge goroutine can't clobber a later Start.
func (m *Manager[P]) forceReset() {
	m.mu.Lock()
	engine := m.engine
	m.clearLocked()
	m.generation++
	m.mu.Unlock()
	if engine != nil {
		engine.Close()
	}
}

// pinError fails the same way with or without ECH, so it skips the plain retry.
type pinError struct{ error }

func (e pinError) Unwrap() error { return e.error }
