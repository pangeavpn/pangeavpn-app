package cloak

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/pangeavpn/cloak/client"
	"github.com/pangeavpn/cloak/common"
	mux "github.com/pangeavpn/cloak/multiplex"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/transport"
	log "github.com/sirupsen/logrus"
)

type Manager interface {
	Start(ctx context.Context, profile state.CloakProfile) error
	Stop(ctx context.Context) error
	Status() state.CloakStatus
}

var (
	_ transport.SessionWaiter     = (*inProcessManager)(nil)
	_ transport.BoundPortReporter = (*inProcessManager)(nil)
)

var hookOnce sync.Once

func NewManager(logs *state.LogStore) Manager {
	return &inProcessManager{logs: logs}
}

// DialerControl, when non-nil, is installed as the Control func on the
// net.Dialer used for outbound Cloak session dials. Mobile platforms use this
// to route the dial's raw fd through a VPN socket-protect callback so the
// dial itself doesn't get captured by the TUN. Desktop leaves this nil.
var DialerControl func(network, address string, c syscall.RawConn) error

// DialerKeepAlive, when enabled, replaces Go's default TCP keep-alive (a probe
// after 15 s idle) on each Cloak connection. Mobile stretches it, since every
// probe wakes the radio; desktop leaves it zero.
var DialerKeepAlive net.KeepAliveConfig

// newNetDialer is the dialer for Cloak's outbound TCP connections.
func newNetDialer() *net.Dialer {
	return &net.Dialer{Control: DialerControl, KeepAliveConfig: DialerKeepAlive}
}

type inProcessManager struct {
	mu            sync.RWMutex
	logs          *state.LogStore
	running       bool
	starting      bool
	stopping      bool
	udpConn       *net.UDPConn
	done          chan struct{}
	session       chan struct{}
	hasSession    bool
	sesh          *mux.Session
	sessionCtx    context.Context
	sessionCancel context.CancelFunc
	// boundLocalPort is the actual bound port; differs from profile.LocalPort
	// when the caller requested dynamic allocation (LocalPort=0).
	boundLocalPort int
	// generation bumps every Start; goroutine cleanup only clobbers shared
	// state if its generation still matches the current one.
	generation uint64
}

// cancellableDialer wraps a net.Dialer so TCP dials are bound to a context,
// letting MakeSession's retry loop exit in bounded time during Stop().
type cancellableDialer struct {
	ctx    context.Context
	dialer *net.Dialer
}

func (d *cancellableDialer) Dial(network, address string) (net.Conn, error) {
	conn, err := d.dialer.DialContext(d.ctx, network, address)
	if err != nil {
		return nil, err
	}
	return &readAheadConn{Conn: conn, r: bufio.NewReaderSize(conn, readAheadSize)}, nil
}

const readAheadSize = 64 << 10

// readAheadConn takes what has already arrived in one system call. Cloak reads each record
// as 5 bytes and then the rest, and a record carries a single WireGuard packet.
type readAheadConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *readAheadConn) Read(p []byte) (int, error) { return c.r.Read(p) }

func (m *inProcessManager) Start(ctx context.Context, profile state.CloakProfile) error {
	_ = ctx

	m.mu.Lock()
	if m.running || m.starting {
		m.mu.Unlock()
		return nil
	}
	m.starting = true
	m.mu.Unlock()

	clearStarting := func() {
		m.mu.Lock()
		m.starting = false
		m.mu.Unlock()
	}

	remoteHost := strings.TrimSpace(profile.RemoteHost)
	if remoteHost == "" {
		clearStarting()
		return errors.New("cloak remote host is required")
	}

	rawConfig, err := buildRawConfig(profile, remoteHost)
	if err != nil {
		clearStarting()
		return fmt.Errorf("build cloak config: %w", err)
	}

	localAddr := net.JoinHostPort(rawConfig.LocalHost, rawConfig.LocalPort)
	udpAddr, err := net.ResolveUDPAddr("udp", localAddr)
	if err != nil {
		clearStarting()
		return fmt.Errorf("resolve local UDP addr %s: %w", localAddr, err)
	}

	// Retry briefly in case a previous cloak instance's socket is still being
	// released by the OS. Total wait <= ~1s; runs without holding m.mu.
	udpConn, err := listenUDPWithRetry(udpAddr, 10, 100*time.Millisecond)
	if err != nil {
		clearStarting()
		return fmt.Errorf("listen UDP %s: %w", localAddr, err)
	}

	// Resolve the actual bound port; when the caller passed LocalPort=0 the
	// kernel picks an ephemeral port and we need to surface it upward.
	boundPort := udpAddr.Port
	if laddr, ok := udpConn.LocalAddr().(*net.UDPAddr); ok {
		boundPort = laddr.Port
	}
	boundLocalAddr := udpConn.LocalAddr().String()

	worldState := common.RealWorldState
	localConfig, remoteConfig, authInfo, err := rawConfig.ProcessRawConfig(worldState)
	if err != nil {
		udpConn.Close()
		clearStarting()
		return fmt.Errorf("process cloak config: %w", err)
	}
	_ = localConfig // we manage the UDP listener ourselves

	done := make(chan struct{})
	session := make(chan struct{})
	sessionCtx, sessionCancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.generation++
	generation := m.generation
	m.udpConn = udpConn
	m.running = true
	m.starting = false
	m.stopping = false
	m.done = done
	m.session = session
	m.hasSession = false
	m.sesh = nil
	m.sessionCtx = sessionCtx
	m.sessionCancel = sessionCancel
	m.boundLocalPort = boundPort
	m.mu.Unlock()

	pid := os.Getpid()
	m.logs.Add(state.LogInfo, state.SourceCloak, fmt.Sprintf("in-process cloak started (pid=%d) listening on %s", pid, boundLocalAddr))
	m.logs.Add(state.LogInfo, state.SourceCloak, fmt.Sprintf("cloak remote=%s encryption=%s numConn=%d udp=%t",
		remoteConfig.RemoteAddr, profile.EncryptionMethod, remoteConfig.NumConn, authInfo.Unordered))

	// Install the logrus hook exactly once; logrus has no removal API, so
	// re-adding it on every Start would duplicate every log line N times.
	hookOnce.Do(func() {
		log.AddHook(&logStoreHook{logs: m.logs})
		// The hook is the only reader wanted: logrus's default stderr is the
		// daemon's crash log, and dial errors there name the server.
		log.SetOutput(io.Discard)
	})

	dialer := &cancellableDialer{ctx: sessionCtx, dialer: newNetDialer()}

	// Seed from a fresh random value each Start so a reconnect before the
	// server reaps the previous session doesn't reuse its SessionId.
	var idBuf [4]byte
	rand.Read(idBuf[:])
	sessionCounter := binary.BigEndian.Uint32(idBuf[:])
	newSession := func() *mux.Session {
		sessionCounter++
		authInfo.SessionId = sessionCounter
		sesh, err := client.MakeSession(sessionCtx, remoteConfig, authInfo, dialer)
		if err != nil {
			// Cancelled (Stop called) or otherwise unable to build a session.
			// Returning nil signals RouteUDP to exit cleanly.
			return nil
		}
		if !m.markSessionEstablished(generation, sesh) {
			// A newer Start has already superseded this generation; don't
			// hand a stale session to WaitForSession callers.
			sesh.Close()
			return nil
		}
		return sesh
	}

	go func() {
		err := client.RouteUDP(udpConn, localConfig.Timeout, remoteConfig.Singleplex, newSession)

		m.mu.Lock()
		wasStopping := m.stopping
		// Only clear shared state if this goroutine still owns the current
		// generation; a zombie goroutine must not clobber a newer Start.
		if m.generation == generation {
			m.running = false
			m.udpConn = nil
			m.done = nil
			if m.session != nil {
				close(m.session)
			}
			m.session = nil
			m.stopping = false
			m.boundLocalPort = 0
			if m.sesh != nil {
				m.sesh.Close()
				m.sesh = nil
			}
			if m.sessionCancel != nil {
				m.sessionCancel()
			}
			m.sessionCtx = nil
			m.sessionCancel = nil
		}
		m.mu.Unlock()

		if err != nil && !wasStopping {
			m.logs.Add(state.LogError, state.SourceCloak, fmt.Sprintf("cloak exited with error: %v", err))
		} else {
			m.logs.Add(state.LogInfo, state.SourceCloak, "in-process cloak stopped")
		}

		close(done)
	}()

	return nil
}

// listenUDPWithRetry attempts to bind a UDP socket, retrying on transient
// "address already in use" errors from a just-released port.
func listenUDPWithRetry(addr *net.UDPAddr, attempts int, delay time.Duration) (*net.UDPConn, error) {
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for i := 0; i < attempts; i++ {
		conn, err := net.ListenUDP("udp", addr)
		if err == nil {
			return conn, nil
		}
		lastErr = err
		if !isAddrInUseErr(err) {
			return nil, err
		}
		time.Sleep(delay)
	}
	return nil, lastErr
}

func isAddrInUseErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	s := err.Error()
	// Covers Linux/macOS's message and Windows's WSAEADDRINUSE wording.
	return strings.Contains(s, "address already in use") ||
		strings.Contains(s, "Only one usage of each socket address")
}

// Records sesh as the live session and signals WaitForSession, unless a
// newer Start has superseded generation, in which case it returns false.
func (m *inProcessManager) markSessionEstablished(generation uint64, sesh *mux.Session) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.generation != generation {
		return false
	}
	if m.sesh != nil && m.sesh != sesh {
		m.sesh.Close()
	}
	m.sesh = sesh
	if !m.hasSession {
		m.hasSession = true
		if m.session != nil {
			close(m.session)
			m.session = nil
		}
	}
	return true
}

func (m *inProcessManager) WaitForSession(ctx context.Context, timeout time.Duration) error {
	m.mu.RLock()
	if !m.running {
		m.mu.RUnlock()
		return errors.New("cloak is not running")
	}
	if m.hasSession {
		m.mu.RUnlock()
		return nil
	}
	session := m.session
	m.mu.RUnlock()

	if session == nil {
		return errors.New("cloak session waiter unavailable")
	}

	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-session:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return fmt.Errorf("cloak session not established within %s", timeout)
	}
}

func (m *inProcessManager) Stop(ctx context.Context) error {
	m.mu.Lock()
	if !m.running || m.udpConn == nil {
		m.mu.Unlock()
		return nil
	}

	m.stopping = true
	udpConn := m.udpConn
	done := m.done
	sessionCancel := m.sessionCancel
	generation := m.generation
	m.mu.Unlock()

	// Cancel first so any in-flight MakeSession retry unblocks immediately,
	// then close the UDP socket to kick RouteUDP out of its ReadFrom loop.
	if sessionCancel != nil {
		sessionCancel()
	}
	udpConn.Close()

	// Wait for RouteUDP's goroutine to finish; generous ceiling in case
	// something downstream (e.g. the mux session close) misbehaves.
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()

	select {
	case <-done:
		return nil
	case <-timer.C:
		m.forceResetStateLocked(generation)
		m.logs.Add(state.LogWarn, state.SourceCloak, "cloak stop timed out; forced shutdown (RouteUDP may still be draining)")
		return nil
	case <-ctx.Done():
		m.forceResetStateLocked(generation)
		return nil
	}
}

// Drops shared state to stopped even if RouteUDP hasn't finished. No-ops if
// generation is stale: a fresh Start already owns the current state.
func (m *inProcessManager) forceResetStateLocked(generation uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.generation != generation {
		return
	}
	m.running = false
	m.boundLocalPort = 0
	m.udpConn = nil
	m.done = nil
	if m.session != nil {
		close(m.session)
	}
	m.session = nil
	m.stopping = false
	if m.sesh != nil {
		m.sesh.Close()
		m.sesh = nil
	}
	if m.sessionCancel != nil {
		m.sessionCancel()
	}
	m.sessionCtx = nil
	m.sessionCancel = nil
	// Bump generation so any still-running goroutine from this Start does
	// not later restore these fields.
	m.generation++
}

func (m *inProcessManager) Status() state.CloakStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if !m.running {
		return state.CloakStatus{Running: false}
	}

	pid := os.Getpid()
	return state.CloakStatus{
		Running: true,
		PID:     &pid,
	}
}

// BoundLocalPort reports the loopback UDP port the manager is bound to, or 0
// when not running; used to discover a dynamically-allocated (LocalPort=0) port.
func (m *inProcessManager) BoundLocalPort() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if !m.running {
		return 0
	}
	return m.boundLocalPort
}

func buildRawConfig(profile state.CloakProfile, remoteHost string) (*client.RawConfig, error) {
	uid, err := base64.StdEncoding.DecodeString(profile.UID)
	if err != nil {
		return nil, fmt.Errorf("decode UID: %w", err)
	}

	pubKey, err := base64.StdEncoding.DecodeString(profile.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("decode PublicKey: %w", err)
	}

	encMethod := profile.EncryptionMethod
	if encMethod == "" {
		encMethod = "plain"
	}

	// Fall back to the default cover SNI when the profile carries none.
	serverName := strings.TrimSpace(profile.ServerName)
	if serverName == "" {
		serverName = "www.microsoft.com"
	}

	// LocalPort == 0 requests an ephemeral port, sidestepping Windows Hyper-V
	// UDP exclusion ranges that can claim 51820 at boot.
	localPort := strconv.Itoa(profile.LocalPort)
	if profile.LocalPort < 0 {
		return nil, fmt.Errorf("LocalPort must be >= 0, got %d", profile.LocalPort)
	}

	remotePort := strconv.Itoa(profile.RemotePort)
	if profile.RemotePort <= 0 {
		remotePort = "443"
	}

	// The server resolves this against its own ProxyBook, so an exit the node
	// was not configured for is refused there rather than relayed.
	proxyMethod := profile.ProxyMethod
	if proxyMethod == "" {
		proxyMethod = state.DefaultCloakProxyMethod
	}

	return &client.RawConfig{
		ServerName:       serverName,
		ProxyMethod:      proxyMethod,
		EncryptionMethod: encMethod,
		UID:              uid,
		PublicKey:        pubKey,
		NumConn:          3,
		LocalHost:        "127.0.0.1",
		LocalPort:        localPort,
		RemoteHost:       remoteHost,
		RemotePort:       remotePort,
		UDP:              true,
		BrowserSig:       "firefox",
		Transport:        "direct",
		StreamTimeout:    300,
	}, nil
}

// logStoreHook is a logrus.Hook that forwards Cloak log entries to the daemon LogStore.
type logStoreHook struct {
	logs *state.LogStore
}

func (h *logStoreHook) Levels() []log.Level {
	return log.AllLevels
}

func (h *logStoreHook) Fire(entry *log.Entry) error {
	switch entry.Level {
	case log.DebugLevel, log.TraceLevel:
		return nil // skip verbose logs to avoid flooding the log store
	case log.ErrorLevel, log.FatalLevel, log.PanicLevel:
		h.logs.Add(state.LogError, state.SourceCloak, entry.Message)
	case log.WarnLevel:
		h.logs.Add(state.LogWarn, state.SourceCloak, entry.Message)
	default:
		h.logs.Add(state.LogInfo, state.SourceCloak, entry.Message)
	}
	return nil
}
