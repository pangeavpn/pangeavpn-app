package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/reach"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/sbrelay"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/shadowsocks"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/tectonic"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/transport"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/wg"
)

// ErrTransportExhausted is returned only after auto mode tried every configured
// transport for one server. Desktop may then safely try another server.
var ErrTransportExhausted = errors.New("all configured transports failed")

// ErrHostOffline is returned when a dial found the host has no route out at
// all; the cascade stops there, since every other transport would fail the same.
var ErrHostOffline = errors.New("no internet connection")

// ErrDisconnectIncomplete reports a teardown that left the host in a state the
// user must act on: a live tunnel, or a kill switch still blocking the internet.
var ErrDisconnectIncomplete = errors.New("disconnect incomplete")

const offlineHoldDetail = "no internet connection; connecting when the network returns"

// errRebuildBusy signals a recovery path found opMu already held by a real
// operation (Connect/Switch, or an overlapping rebuild). It is not a failed rebuild.
var errRebuildBusy = errors.New("operation in progress")

// cloakManager is transport.Manager (Stop) plus Start/Status with Cloak's
// concrete types. cloak.Manager's real signature — Start(ctx, state.CloakProfile) error; Stop(ctx) error;
type cloakManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.CloakProfile) error
	Status() state.CloakStatus
}

// naiveManager is transport.Manager (Stop) plus Start/Status with
// NaiveProxy's concrete types. naive.Manager (Task 5) is built to satisfy this directly.
type naiveManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.NaiveProfile) error
	Status() state.TransportStatus
}

// realityManager is transport.Manager (Stop) plus Start/Status with
// VLESS+REALITY's concrete types. reality.Manager satisfies this directly.
type realityManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.RealityProfile) error
	Status() state.TransportStatus
}

// hysteria2Manager is transport.Manager (Stop) plus Start/Status with
// Hysteria2's concrete types. sbrelay's Hysteria2 manager satisfies this directly.
type hysteria2Manager interface {
	transport.Manager
	Start(ctx context.Context, profile state.Hysteria2Profile) error
	Status() state.TransportStatus
}

// shadowsocksManager is transport.Manager (Stop) plus Start/Status with
// Shadowsocks's concrete types. shadowsocks.Manager satisfies this directly.
type shadowsocksManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.ShadowsocksProfile) error
	Status() state.TransportStatus
}

// anytlsManager is transport.Manager (Stop) plus Start/Status with AnyTLS's
// concrete types. anytls.Manager satisfies this directly.
type anytlsManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.AnyTLSProfile) error
	Status() state.TransportStatus
}

type tectonicManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.TectonicProfile) error
	Status() state.TransportStatus
	SetGamingMode(on bool)
	SetNetwork(network string)
	NetworkLost()
	HostSlept()
}

type tuicManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.TUICProfile) error
	Status() state.TransportStatus
}

type cdnManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.CDNProfile) error
	Status() state.TransportStatus
}

type wssManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.WSSProfile) error
	Status() state.TransportStatus
}

// shadowsocksProxyManager carries hub control-plane traffic: no WireGuard, no
// activeTransport, runs before a profile exists. shadowsocks.ProxyManager fits.
type shadowsocksProxyManager interface {
	Start(ctx context.Context, profile state.ShadowsocksProfile) (int, error)
	Stop(ctx context.Context) error
	Port() int
	// Credentials returns the Basic Auth username/password required to use
	// the live proxy port; both empty when stopped.
	Credentials() (string, string)
	hubProxyDialer
}

// realityProxyManager is shadowsocksProxyManager over VLESS+REALITY, whose node
// pins this user to the hub. reality.ProxyManager fits.
type realityProxyManager interface {
	Start(ctx context.Context, profile state.RealityProfile) (int, error)
	Stop(ctx context.Context) error
	Port() int
	Credentials() (string, string)
	hubProxyDialer
}

// snowflakeManager is transport.Manager (Stop) plus Start/Status with
// Snowflake's concrete types. snowflake.Manager satisfies this directly.
type snowflakeManager interface {
	transport.Manager
	Start(ctx context.Context, profile state.SnowflakeProfile) error
	Status() state.TransportStatus
}

// transportMemory records and recalls the transport that last established a tunnel
// on a given network, so auto-connect can try it first. A nil field disables this.
type transportMemory interface {
	Lookup(networkKey string) (string, bool)
	Record(networkKey, transport string) error
	Clear() error
}

type Service struct {
	machine     *state.Machine
	logs        *state.LogStore
	config      *state.ConfigStore
	cloak       cloakManager
	naive       naiveManager
	reality     realityManager
	hysteria2   hysteria2Manager
	shadowsocks shadowsocksManager
	anytls      anytlsManager
	tuic        tuicManager
	tectonic    tectonicManager
	cdn         cdnManager
	cdnws       cdnManager
	wss         wssManager
	snowflake   snowflakeManager
	wg          wg.Manager
	killSwitch  platform.KillSwitch

	// userRootsPEM are roots the signed-in user trusts, sent by the app because this
	// service's account cannot read them. Memory only; the app resends before each connect.
	userRootsMu  sync.RWMutex
	userRootsPEM string

	// transportMemory remembers the last-good transport per network; nil disables
	// the reorder/record optimization. Both fields are set once and read-only after.
	transportMemory transportMemory
	networkKey      func() string
	// hostInternet is the OS connectivity oracle (online, known); nil falls back
	// to the network fingerprint. Injectable so offline behavior is testable.
	hostInternet func() (bool, bool)
	// physicalRoute answers behind an armed kill switch, where the OS oracle
	// can't probe; see hostVerdict.
	physicalRoute func() (string, string, error)

	// shadowsocksProxy serves the hub control plane; nil leaves /ssproxy/*
	// reporting unavailable. Set once at startup.
	shadowsocksProxy shadowsocksProxyManager
	// realityProxy is the same over REALITY; nil leaves /realityproxy/*
	// reporting unavailable. Set once at startup.
	realityProxy realityProxyManager

	opMu sync.Mutex

	// cancelConnect aborts the in-flight Connect when set, so Disconnect can
	// bail out of a connect stuck inside WaitForSession without waiting for its timeout.
	cancelMu      sync.Mutex
	cancelConnect context.CancelFunc
	// cancelSeq identifies the registered cancel; cancelRecovery marks it as a
	// background rebuild's, which a user operation may preempt.
	cancelSeq      uint64
	cancelRecovery bool

	profileMu      sync.RWMutex
	currentProfile *state.Profile

	// sessionOpts are the options the live session was brought up with, so a health-check
	// rebuild can reproduce it (AllowLAN shapes both the kill switch and AllowedIPs).
	sessionOpts ConnectOptions

	// activeMu guards activeTransportKind, which of {cloak, naive, reality, hysteria2,
	// shadowsocks, anytls, snowflake} is live for the session; empty when disconnected.
	activeMu            sync.RWMutex
	activeTransportKind string
	// connectingTransportKind is the cascade candidate currently being tried,
	// "" outside a bring-up. Also guarded by activeMu.
	connectingTransportKind string

	// recoveryMu guards the reconnect schedule for a session that dropped on its own:
	// rebuilds tried, when the next is due, and the post-resume health-check hold.
	recoveryMu       sync.Mutex
	recoveryAttempts int
	recoveryNextAt   time.Time
	healthHoldUntil  time.Time
	// recoveryNetwork is the fingerprint recoveryNextAt was booked on: our own adapter
	// churn fires network events too, so only a move off it may cut the wait short.
	recoveryNetwork string
	// offlineHoldUntil backs off recovery while the host has no route out (a dial
	// returning "unreachable network"), so a link drop holds instead of hammering restart.
	offlineHoldUntil time.Time
	// offlineHeld outlives the hold timer, until a bring-up succeeds or fails for
	// another reason, so paced re-dials keep reporting "no internet". Guarded by recoveryMu.
	offlineHeld bool
	// keptDeviceDead marks a running device recovery or a switch kept for a session that
	// is not up, which Connect must release rather than adopt. Guarded by recoveryMu.
	keptDeviceDead bool
	// netChangeGen counts network changes that cleared the holds, so an attempt that
	// outlived one does not re-arm the hold it cleared. Guarded by recoveryMu.
	netChangeGen uint64

	// lastNetSig is the last default-route signature (interface|address) logged, so
	// onNetworkChanged records a flap only when the route actually moves. On a network
	// whose client shifts the local address (a corporate VPN such as Zscaler), the
	// cadence of these ring entries is the signal that tells us whether a handshake can
	// ever complete. Guarded by recoveryMu.
	lastNetSig string

	// resumeFreshUntil marks the window after a host resume in which a single failed
	// probe round is enough to rebuild; resumeNotedAt dedupes one wake's notifications.
	resumeFreshUntil time.Time
	resumeNotedAt    time.Time

	// dnsProbe* schedule the end-to-end data-path check: next round due, consecutive
	// failures, and the earliest a probe-driven rebuild may fire again.
	dnsProbeNextAt     time.Time
	dnsProbeFailures   int
	dnsProbeQuietUntil time.Time
	// dataPathRescueLoggedAt is when the health loop last reported a host that
	// swallows the daemon's probe replies while the peer keeps answering.
	dataPathRescueLoggedAt time.Time

	// dnsGuardNextAt is the earliest the DNS guard may run again. Zero (the normal
	// state) means every health tick; it is pushed out only after a correction.
	dnsGuardNextAt time.Time

	// recoveryLead places the transport that just died in the next cascade; lastDead*
	// is the previous death. transportsExhausted is the app's cue to try another server.
	recoveryLead        cascadeLead
	lastDeadKind        string
	lastDeadAt          time.Time
	transportsExhausted bool

	// upstreamHold* park recovery while the tunnel and the hub are both silent:
	// the held profile, the time box's end, and the next hub probe.
	upstreamHoldProfile string
	upstreamHoldUntil   time.Time
	upstreamProbeAt     time.Time
	upstreamProbes      int

	// endpointRouteRepairs counts consecutive health checks that had to re-pin the
	// tunnel's endpoint routes, so a route that never settles can't hold off recovery.
	endpointRouteRepairs int
	// endpointRouteRepinnedAt is when that last put a route back. Guarded by recoveryMu.
	endpointRouteRepinnedAt time.Time

	// probeResolver resolves over the live tunnel to prove it still carries
	// traffic. Defaults to probeResolverOverUDP; tests stub it, and a nil value disables the check.
	probeResolver func(ctx context.Context, tunnelInterface, server string) error

	// reachProbe asks the hub over one route whether the host's own network works;
	// tests stub it, and nil disables the check (see reach_verdict.go).
	reachProbe    func(ctx context.Context, route reachRoute) reach.Outcome
	reachBaseline *reachBaseline

	// recoveryDelays is the backoff between reconnect attempts; the last entry
	// repeats for every attempt beyond it. Tests shorten it.
	recoveryDelays []time.Duration

	// networkRepair is the post-disconnect route/DNS cleanup, injectable so
	// tests don't spawn real netsh/powershell. Runs in the background.
	networkRepair func(ctx context.Context, tunnelNames []string) ([]string, error)

	// systemEvents supplies host resume/network-change signals; injectable so
	// tests feed events without OS notifications. A nil channel disables it.
	systemEvents func(ctx context.Context) (<-chan platform.SystemEvent, error)

	// healthKick wakes the health loop ahead of its next tick after a system
	// event, so recovery reacts in milliseconds rather than a tick later.
	healthKick chan struct{}
	// healthBusy is set while the health loop is at work rather than waiting (watchLock).
	healthBusy atomic.Bool

	// tailscaleDNS asks the system whether Tailscale answers public names; tests stub it, and nil
	// disables the check. The health loop alone asks, last at tailscaleDNSAt (see tailscale_dns.go).
	tailscaleDNS   func() bool
	tailscaleDNSAt time.Time
	tailscaleDNSOn atomic.Bool

	// repairCancel aborts the in-flight background repair; a new connect must
	// not race adapter renews under its fresh tunnel. Guarded by repairMu.
	repairMu     sync.Mutex
	repairCancel context.CancelFunc

	// repairNames and repairSeq let a cancelled repair be restarted if the
	// connect that interrupted it fails. Guarded by repairMu.
	repairNames []string
	repairSeq   int

	// raceConfig overrides transport.DefaultRaceConfig when set; tests set it small.
	raceConfig transport.RaceConfig

	// handshakeTimeout overrides the per-transport handshake budget; tests set it small.
	// Zero in production, so a rebuild's longer context budget and the default both apply.
	handshakeTimeout time.Duration

	// dataPathBudget bounds how long the bring-up gate waits on a host that has
	// no usable adapter or route yet. Defaults to dataPathGateBudget; tests set it small.
	dataPathBudget time.Duration

	// cloakStartedFor is the remote startCloakTransport last started Cloak against, so
	// a live cloak.Status().Running is trusted as "already bridging this server" only then.
	cloakMu         sync.Mutex
	cloakStartedFor state.CloakProfile

	// splitTunnel holds the split-tunnel settings and what the live session applied of
	// them; see split_tunnel.go. Inert until SetSplitTunnel wires it in.
	splitTunnel *splitTunnelState
}

type wgPreflightChecker interface {
	Preflight(ctx context.Context, profile state.WireGuardProfile) error
}

// wgInPlaceSwitcher marks a manager whose live device Start can re-point at a
// new server (Windows); Switch then keeps the adapter instead of rebuilding it.
type wgInPlaceSwitcher interface {
	PinEndpointRoutes(ctx context.Context, profile state.WireGuardProfile) error
}

type wgActiveInterfaceReporter interface {
	ActiveInterfaceName(ctx context.Context, profile state.WireGuardProfile) (string, error)
}

// wgTunnelLUIDReporter reports the Windows interface LUID of the live tunnel
// device, which identifies the adapter exactly where its name does not.
type wgTunnelLUIDReporter interface {
	ActiveTunnelLUID(ctx context.Context, profile state.WireGuardProfile) (uint64, error)
}

// wgRouteGuard re-pins the tunnel's endpoint bypass routes when the host has
// moved or dropped the default route they hang off, reporting whether it corrected anything.
type wgRouteGuard interface {
	EnsureEndpointRoutes(ctx context.Context, profile state.WireGuardProfile) (bool, error)
}

// wgSocketRebinder reopens live device UDP binds after a host resume, when a
// socket may still be tied to a pre-sleep address. Optional capability.
type wgSocketRebinder interface {
	RebindDeviceSockets(ctx context.Context) int
}

// wgTCPClamper sizes TCP inside the tunnel to a transport whose datagrams are smaller than the
// interface's MTU. Optional: without it full-size packets travel in pieces.
type wgTCPClamper interface {
	SetClampMTU(mtu int)
}

// wgCloseNotifier says when the adapter of a running tunnel is about to go. Asserted for the
// same reason.
type wgCloseNotifier interface {
	SetBeforeClose(fn func())
}

// wgTunnelReadiness reports whether the tunnel's adapter is usable — address out of
// DAD and AllowedIPs routes published. Optional: a manager without it is probed straight away.
type wgTunnelReadiness interface {
	TunnelReady(ctx context.Context, profile state.WireGuardProfile) (bool, error)
}

// wgDNSGuard re-asserts the tunnel's resolvers when the host stops pointing at them.
// Optional: a manager without it leaves host DNS alone after bring-up.
type wgDNSGuard interface {
	EnsureDNS(ctx context.Context, profile state.WireGuardProfile) (bool, error)
}

var wgListenPortPattern = regexp.MustCompile(`(?im)^\s*ListenPort\s*=\s*(\d+)\s*$`)

// wgLoopbackEndpointPattern matches "Endpoint = 127.0.0.1:<port>" lines in a WireGuard
// [Peer] section, rewritten when cloak's loopback socket binds an ephemeral port.
var wgLoopbackEndpointPattern = regexp.MustCompile(`(?im)^(\s*Endpoint\s*=\s*127\.0\.0\.1:)\d+(\s*)$`)

// wgEndpointPattern matches an "Endpoint = <host:port>" line whatever it points
// at, for repointing the tunnel at the node itself (see startDirectWireGuard).
var wgEndpointPattern = regexp.MustCompile(`(?im)^(\s*Endpoint\s*=\s*)\S+(\s*)$`)

// wgMTUPattern matches the "MTU = N" line in a WireGuard config's [Interface].
var wgMTUPattern = regexp.MustCompile(`(?im)^(\s*MTU\s*=\s*)(\d+)(\s*)$`)

// shadowsocksMaxMTU caps the tunnel MTU while Shadowsocks carries it: SS wraps each
// datagram in a salt, address header and AEAD tag on top of WireGuard's own 32 B.
const shadowsocksMaxMTU = shadowsocks.MaxTunnelMTU

// clampWireGuardMTU lowers an existing MTU line to max, leaving a lower one
// alone. Returns the text unchanged when there is no MTU line to rewrite.
func clampWireGuardMTU(configText string, max int) string {
	return wgMTUPattern.ReplaceAllStringFunc(configText, func(line string) string {
		groups := wgMTUPattern.FindStringSubmatch(line)
		if len(groups) != 4 {
			return line
		}
		current, err := strconv.Atoi(groups[2])
		if err != nil || current <= max {
			return line
		}
		return groups[1] + strconv.Itoa(max) + groups[3]
	})
}

func NewService(
	machine *state.Machine,
	logs *state.LogStore,
	config *state.ConfigStore,
	cloakManager cloakManager,
	naiveManager naiveManager,
	realityManager realityManager,
	hysteria2Manager hysteria2Manager,
	shadowsocksManager shadowsocksManager,
	anytlsManager anytlsManager,
	snowflakeManager snowflakeManager,
	wgManager wg.Manager,
	killSwitch platform.KillSwitch,
) *Service {
	cdn := sbrelay.NewCDN(logs)
	cdn.SetPinner(pinCDNEdge)
	cdnws := sbrelay.NewCDNWS(logs)
	cdnws.SetPinner(pinCDNEdge)
	tectonicManager := tectonic.NewManager(logs, currentNetworkKey)
	tectonicManager.SetEdgePinner(pinTectonicEdge)
	s := &Service{
		machine:        machine,
		logs:           logs,
		config:         config,
		cloak:          cloakManager,
		naive:          naiveManager,
		reality:        realityManager,
		hysteria2:      hysteria2Manager,
		shadowsocks:    shadowsocksManager,
		anytls:         anytlsManager,
		tuic:           sbrelay.NewTUIC(logs),
		tectonic:       tectonicManager,
		cdn:            cdn,
		cdnws:          cdnws,
		wss:            sbrelay.NewWSS(logs),
		snowflake:      snowflakeManager,
		wg:             wgManager,
		killSwitch:     killSwitch,
		dataPathBudget: dataPathGateBudget,
		networkKey:     currentNetworkKey,
		hostInternet:   platform.HostInternet,
		physicalRoute:  platform.PhysicalDefaultRoute,
		recoveryDelays: defaultRecoveryDelays,
		probeResolver:  probeResolverOverUDP,
		reachProbe:     probeReachRoute,
		reachBaseline:  newReachBaseline(),
		networkRepair:  platform.RepairNetworkAfterTunnelDisconnect,
		systemEvents:   platform.WatchSystemEvents,
		healthKick:     make(chan struct{}, 1),
		tailscaleDNS:   wg.TailscaleAnswersDNS,
		splitTunnel:    newSplitTunnelState(),
	}
	// Start replaces an adapter it cannot switch in place, without coming through stopTunnel.
	if closer, ok := wgManager.(wgCloseNotifier); ok {
		closer.SetBeforeClose(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			s.dropTunnelPermit(ctx)
		})
	}
	return s
}

// SetTransportMemory wires in the per-network last-good-transport cache. Called once
// at startup; a nil store leaves it off, so connects always walk the full cascade.
func (s *Service) SetTransportMemory(store transportMemory) {
	s.transportMemory = store
}

func (s *Service) SetUserRoots(pem string) {
	s.userRootsMu.Lock()
	s.userRootsPEM = pem
	s.userRootsMu.Unlock()
}

// cdnStart is the profile the CDN relay dials with: the CDN edge is the one TLS
// a school's inspecting proxy can terminate, so it alone takes the user's roots.
func (s *Service) cdnStart(profile state.CDNProfile) state.CDNProfile {
	s.userRootsMu.RLock()
	profile.ExtraRootsPEM = s.userRootsPEM
	s.userRootsMu.RUnlock()
	return profile
}

// ClearTransportMemory forgets every remembered network. No-op when the cache
// is not wired, since then there is nothing to forget.
func (s *Service) ClearTransportMemory() error {
	if s.transportMemory == nil {
		return nil
	}
	return s.transportMemory.Clear()
}

// SetShadowsocksProxy wires the hub proxy; nil makes /ssproxy/* report it
// unavailable.
func (s *Service) SetShadowsocksProxy(proxy shadowsocksProxyManager) {
	s.shadowsocksProxy = proxy
}

// StartShadowsocksProxy returns the proxy's loopback port. Permits the remote
// first, or a Lockdown lock would block our own dial.
func (s *Service) StartShadowsocksProxy(ctx context.Context, profile state.ShadowsocksProfile) (int, error) {
	if s.shadowsocksProxy == nil {
		return 0, errors.New("shadowsocks proxy is not available")
	}
	if host := strings.TrimSpace(profile.RemoteHost); host != "" {
		s.noteHubProxyPermit(host)
		if err := s.PermitHosts(ctx, []string{host}); err != nil {
			s.logs.Add(state.LogWarn, state.SourceShadowsocks, fmt.Sprintf(
				"could not permit shadowsocks hub proxy remote %s through the kill switch: %v", host, err))
		}
	}
	return s.shadowsocksProxy.Start(ctx, profile)
}

func (s *Service) StopShadowsocksProxy(ctx context.Context) error {
	if s.shadowsocksProxy == nil {
		return nil
	}
	return s.shadowsocksProxy.Stop(ctx)
}

// ShadowsocksProxyCredentials returns the live proxy's Basic Auth
// username/password, both empty if no proxy is running.
func (s *Service) ShadowsocksProxyCredentials() (string, string) {
	if s.shadowsocksProxy == nil {
		return "", ""
	}
	return s.shadowsocksProxy.Credentials()
}

// SetRealityProxy wires the REALITY hub proxy; nil makes /realityproxy/*
// report it unavailable.
func (s *Service) SetRealityProxy(proxy realityProxyManager) {
	s.realityProxy = proxy
}

// StartRealityProxy returns the proxy's loopback port. Permits the remote
// first, or a Lockdown lock would block our own dial.
func (s *Service) StartRealityProxy(ctx context.Context, profile state.RealityProfile) (int, error) {
	if s.realityProxy == nil {
		return 0, errors.New("reality proxy is not available")
	}
	if host := strings.TrimSpace(profile.RemoteHost); host != "" {
		s.noteHubProxyPermit(host)
		if err := s.PermitHosts(ctx, []string{host}); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf(
				"could not permit reality hub proxy remote %s through the kill switch: %v", host, err))
		}
	}
	return s.realityProxy.Start(ctx, profile)
}

func (s *Service) StopRealityProxy(ctx context.Context) error {
	if s.realityProxy == nil {
		return nil
	}
	return s.realityProxy.Stop(ctx)
}

// RealityProxyCredentials returns the live proxy's Basic Auth
// username/password, both empty if no proxy is running.
func (s *Service) RealityProxyCredentials() (string, string) {
	if s.realityProxy == nil {
		return "", ""
	}
	return s.realityProxy.Credentials()
}

// activeTransport returns whichever manager is live for the current session, or nil
// if disconnected. Most call sites use this instead of branching on transport kind.
func (s *Service) activeTransport() transport.Manager {
	s.activeMu.RLock()
	kind := s.activeTransportKind
	s.activeMu.RUnlock()
	return s.managerForKind(kind)
}

// managerForKind maps a transport kind to its manager, or nil for an unknown
// or empty kind. Managers are fixed at construction, so this needs no lock.
func (s *Service) managerForKind(kind string) transport.Manager {
	switch kind {
	case "cloak":
		return s.cloak
	case "naive":
		return s.naive
	case "reality":
		return s.reality
	case "hysteria2":
		return s.hysteria2
	case "shadowsocks":
		return s.shadowsocks
	case "anytls":
		return s.anytls
	case "tuic":
		return s.tuic
	case "tectonic":
		return s.tectonic
	case "cdn":
		return s.cdn
	case "cdnws":
		return s.cdnws
	case "wss":
		return s.wss
	case "snowflake":
		return s.snowflake
	case transportKindWireGuard:
		// Nothing to manage: no transport is the point of the direct method.
		return nil
	default:
		return nil
	}
}

// transportRunning reports whether kind's own manager has it up; plain WireGuard has none to be down.
func (s *Service) transportRunning(kind string) bool {
	if kind == "cloak" {
		return s.cloak.Status().Running
	}
	mgr, ok := s.managerForKind(kind).(statusManager)
	return !ok || mgr.Status().Running
}

func (s *Service) setActiveTransportKind(kind string) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	s.activeTransportKind = kind
}

// fitTunnelTo clamps TCP inside the tunnel to what kind carries in one datagram, and lifts
// the last transport's clamp when kind needs none.
func (s *Service) fitTunnelTo(kind string) {
	clamper, ok := s.wg.(wgTCPClamper)
	if !ok {
		return
	}
	mtu := sbrelay.ClampMTU(kind)
	clamper.SetClampMTU(mtu)
	if mtu > 0 {
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("clamping TCP to a %d-byte MTU while %s carries the tunnel", mtu, kind))
	}
}

func (s *Service) setConnectingTransportKind(kind string) {
	s.activeMu.Lock()
	defer s.activeMu.Unlock()
	s.connectingTransportKind = kind
}

func (s *Service) activeTransportKindSnapshot() string {
	s.activeMu.RLock()
	defer s.activeMu.RUnlock()
	return s.activeTransportKind
}

func (s *Service) StartBackground(ctx context.Context) {
	// Run reconciliation off the startup path so the HTTP API starts serving immediately:
	// the kill-switch re-apply can block on WFP syscalls that stall until boot finishes.
	go s.reconcileStartup(ctx)
	go s.healthLoop(ctx)
	go s.watchLock(ctx)
	go s.watchSystemEvents(ctx)
	go s.splitReconcileLoop(ctx)
}

// ConnectOptions carries per-connect toggles from the client. Defaults to
// strict behavior (no LAN bypass) when zero-valued.
type ConnectOptions struct {
	// AllowLAN permits local-network IPv4 ranges both at the kill switch
	// and in the WireGuard AllowedIPs, so captive-portal re-checks and gateway liveness probes work on restrictive WiFi.
	AllowLAN bool

	// Lockdown marks the kill switch as an intentional lock that survives
	// daemon restarts (re-applied on startup rather than cleared as stale).
	Lockdown bool

	// "cloak", "naive", "reality", "hysteria2", "shadowsocks", "anytls",
	// "snowflake", or "" for the auto cascade (see transport.AutoCascadeOrder).
	PreferredTransport string

	// DisableTransportRace makes the auto cascade try transports strictly one
	// at a time. Racing is on by default, so the zero value keeps it on.
	DisableTransportRace bool

	// GamingMode copies light traffic onto a second Tectonic lane each way.
	GamingMode bool
}

// registerCancel publishes cancel as the interruptible operation. The returned
// func unregisters it unless a newer operation has since taken the slot.
func (s *Service) registerCancel(cancel context.CancelFunc, recovery bool) func() {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	return s.registerCancelLocked(cancel, recovery)
}

func (s *Service) registerCancelLocked(cancel context.CancelFunc, recovery bool) func() {
	s.cancelSeq++
	seq := s.cancelSeq
	s.cancelConnect = cancel
	s.cancelRecovery = recovery
	return func() {
		s.cancelMu.Lock()
		defer s.cancelMu.Unlock()
		if s.cancelSeq == seq {
			s.cancelConnect = nil
			s.cancelRecovery = false
		}
	}
}

// claimRecoveryCancel is registerCancel for a rebuild: it yields (nil) whenever the slot
// is taken, since its holder has opMu, so it never displaces a user operation or the reconciler.
func (s *Service) claimRecoveryCancel(cancel context.CancelFunc) func() {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.cancelConnect != nil {
		return nil
	}
	return s.registerCancelLocked(cancel, true)
}

// preemptRecovery interrupts a background rebuild that holds opMu, so a user
// operation is not queued behind a whole transport cascade.
func (s *Service) preemptRecovery() {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	if s.recoveringLocked() {
		s.cancelConnect()
		s.logs.Add(state.LogInfo, state.SourceDaemon, "interrupting the background rebuild for a user operation")
	}
}

// recovering says whether a background rebuild is running.
func (s *Service) recovering() bool {
	s.cancelMu.Lock()
	defer s.cancelMu.Unlock()
	return s.recoveringLocked()
}

func (s *Service) recoveringLocked() bool { return s.cancelConnect != nil && s.cancelRecovery }

func (s *Service) Connect(ctx context.Context, profileID string, opts ConnectOptions) (err error) {
	s.preemptRecovery()
	defer s.kickSplitReconcileIfPending()
	s.opMu.Lock()
	defer s.opMu.Unlock()
	// The user owns the session now; a silent-network hold must not rebuild what
	// this Connect brings up or adopts.
	s.clearUpstreamHold()
	// Nor may a lead left by a rebuild that never ran reorder this cascade.
	_ = s.takeRecoveryLead()

	// Make this Connect interruptible by Disconnect — see cancelConnect docs.
	connectCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer s.registerCancel(cancel, false)()
	ctx = connectCtx

	profile, found := s.config.FindProfile(profileID)
	if !found {
		return fmt.Errorf("profile not found: %s", profileID)
	}

	if err := validateProfile(profile); err != nil {
		return err
	}
	profile = state.ApplyHop(profile)

	currentState, _ := s.machine.Get()
	if currentState == state.StateConnecting || currentState == state.StateDisconnecting {
		return errors.New("daemon busy")
	}
	if currentState == state.StateConnected {
		if active, ok := s.getCurrentProfile(); ok {
			if active.ID == profile.ID {
				if keyReplaced(active, profile) {
					return s.switchLocked(ctx, currentState, active, profile, opts)
				}
				s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("profile %s already connected", profile.ID))
				return nil
			}
			err := fmt.Errorf("profile %s is active; disconnect before connecting profile %s", active.ID, profile.ID)
			s.setError(err.Error())
			return err
		}
	}
	// ERROR can be left over a tunnel that is still up, by that refusal or a transport that died. The attach
	// below would take it for this session whatever it runs on: every profile's device has the same name.
	adoptKind := opts.PreferredTransport
	if held, ok := s.getCurrentProfile(); ok && currentState == state.StateError {
		if kind := s.activeTransportKindSnapshot(); kind != "" && s.deviceRunning(ctx, held) {
			fits := transport.IsAuto(opts.PreferredTransport) || opts.PreferredTransport == kind
			if held.ID != profile.ID || keyReplaced(held, profile) || !fits || !s.transportRunning(kind) {
				return s.switchLocked(ctx, currentState, held, profile, opts)
			}
			adoptKind = kind
		}
	}

	// A connect that fails after interrupting the repair must re-run it, or a
	// genuinely broken host network is stranded with no retry.
	interruptedRepair := s.cancelNetworkRepair()
	defer func() {
		if err != nil {
			s.startNetworkRepair(interruptedRepair)
		}
	}()
	adopted, err := s.attachToRunningSession(ctx, profile, adoptKind)
	if err != nil {
		s.setError(err.Error())
		return err
	}
	if adopted {
		if err := s.armKillSwitchForAdoptedTunnel(ctx, profile, opts); err != nil {
			s.setError(err.Error())
			return err
		}
		s.setSessionOpts(opts)
		return nil
	}

	wireGuardProfile, err := wireGuardProfileFor(profile, opts.AllowLAN, s.splitCIDRsFor(profile, opts.AllowLAN))
	if err != nil {
		s.setError(fmt.Sprintf("allow-lan config transform failed: %v", err))
		return err
	}
	if checker, ok := s.wg.(wgPreflightChecker); ok {
		if err := checker.Preflight(ctx, wireGuardProfile); err != nil {
			s.setError(fmt.Sprintf("wireguard preflight failed: %v", err))
			return err
		}
	}

	if err := s.ensureNoOtherRunningWireGuard(ctx, profile.ID); err != nil {
		s.setError(err.Error())
		return err
	}

	if err := s.ensureNoRunningWireGuard(ctx, profile); err != nil {
		s.setError(err.Error())
		return err
	}

	s.machine.Set(state.StateConnecting, "enabling kill switch")
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("connect requested with profile %s", profile.ID))
	stepStart := time.Now()
	permittedHosts := s.sessionKillSwitchPermits(profile, opts.AllowLAN)
	s.syncDaemonEgress(ctx, daemonEgressHosts(profile))
	if err := s.killSwitch.Enable(ctx, permittedHosts, opts.AllowLAN, opts.Lockdown); err != nil {
		s.setError(fmt.Sprintf("kill switch enable failed: %v", err))
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("kill switch enabled (%dms)", time.Since(stepStart).Milliseconds()))

	// The lock is up for this session: record it now, so a failed bring-up, a
	// crash or a restart all rebuild toward it instead of stranding the lock.
	s.setCurrentProfile(profile)
	s.setSessionOpts(opts)
	if err := s.bringUpAfterKillSwitch(ctx, profile, opts); err != nil {
		if !errors.Is(err, ErrHostOffline) {
			s.deferRecovery(connectRetryGrace)
		}
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "connect flow completed")
	return nil
}

// connectRetryGrace keeps the daemon's own retry out of the way of the app's
// server cascade right after a user-driven connect fails.
const connectRetryGrace = 15 * time.Second

// deferRecovery pushes the next automatic rebuild out to at least d from now.
func (s *Service) deferRecovery(d time.Duration) {
	network := s.currentNetworkKey()
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	if next := time.Now().Add(d); next.After(s.recoveryNextAt) {
		s.recoveryNextAt = next
		s.recoveryNetwork = network
	}
}

// wireGuardProfileFor builds the WireGuard profile a session runs with: the transport's own
// endpoints bypass the tunnel, and AllowLAN and the split ranges carve AllowedIPs.
func wireGuardProfileFor(profile state.Profile, allowLAN bool, splitCIDRs []netip.Prefix) (state.WireGuardProfile, error) {
	wireGuardProfile := withTransportBypassHosts(profile)
	if len(splitCIDRs) > 0 && !splitRoutesFit(profile, allowLAN, splitCIDRs) {
		splitCIDRs = nil
	}
	rewritten, err := carveAllowedIPs(wireGuardProfile, allowLAN, splitCIDRs)
	if err != nil {
		return state.WireGuardProfile{}, err
	}
	// Undo an older app's endpoint carve; a range the user split out stays theirs.
	var include []netip.Prefix
	for _, edge := range sharedEdgePrefixes(profile) {
		if !slices.ContainsFunc(splitCIDRs, func(p netip.Prefix) bool { return p.Contains(edge.Addr()) }) {
			include = append(include, edge)
		}
	}
	if rewritten, err = wg.TransformWGConfigInclude(rewritten, include); err != nil {
		return state.WireGuardProfile{}, err
	}
	// Also with nothing carved out: another VPN's route to a range that holds a resolver would
	// otherwise win over the tunnel's wide one.
	var resolvers []netip.Addr
	for _, p := range resolverPrefixes(wireGuardProfile) {
		resolvers = append(resolvers, p.Addr())
	}
	if rewritten, err = wg.TransformWGConfigHostRoutes(rewritten, resolvers); err != nil {
		return state.WireGuardProfile{}, err
	}
	wireGuardProfile.ConfigText = rewritten
	return wireGuardProfile, nil
}

// bringUpAfterKillSwitch starts the transport + WireGuard and updates the
// kill switch. Assumes opMu held, kill switch already Enable()d. Shared by Connect and Switch.
func (s *Service) bringUpAfterKillSwitch(ctx context.Context, profile state.Profile, opts ConnectOptions) (err error) {
	// Cancelled here too because Switch and the recovery rebuild reach this
	// without going through Connect; restarted on failure for the same reason.
	interruptedRepair := s.cancelNetworkRepair()
	defer func() {
		if err != nil {
			s.startNetworkRepair(interruptedRepair)
		}
	}()
	// The routes follow what the lock actually permits, from one read of the settings.
	splitCIDRs := s.syncSplitForBringUp(ctx, profile, opts.AllowLAN)
	defer func() {
		if err != nil {
			// A kept device may never have received these routes.
			s.updateAppliedSplit(func(a *appliedSplit) { a.known = false })
		}
	}()
	wireGuardProfile, err := wireGuardProfileFor(profile, opts.AllowLAN, splitCIDRs)
	if err != nil {
		s.setError(fmt.Sprintf("allow-lan config transform failed: %v", err))
		return err
	}
	s.machine.Set(state.StateConnecting, "starting transport")
	stepStart := time.Now()

	netGen := s.networkChangeGen()
	networkKey := s.currentNetworkKey()
	s.tectonic.SetGamingMode(opts.GamingMode)
	kind, err := s.startTransportWithHandshake(ctx, &profile, &wireGuardProfile, opts.PreferredTransport, networkKey, !opts.DisableTransportRace)
	if err != nil {
		if errors.Is(err, ErrHostOffline) {
			s.holdBringUpOffline(err, netGen, networkKey)
			return err
		}
		s.clearOfflineHold()
		s.setError(fmt.Sprintf("transport start failed: %v", err))
		return err
	}
	s.clearOfflineHold()
	s.clearUpstreamHold()
	s.setKeptDeviceDead(false)
	s.setActiveTransportKind(kind)
	s.rememberTransport(networkKey, kind)
	s.refreshReachBaseline(networkKey, profile)
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("%s tunnel established with wireguard handshake (%dms)", kind, time.Since(stepStart).Milliseconds()))

	s.setCurrentProfile(profile)
	s.setSessionOpts(opts)
	s.prefetchProfileHosts()
	// A new session starts with a clean slate: a deferral count left over
	// from the last one must not blunt this session's first genuine repair.
	s.resetEndpointRouteRepairs()
	s.machine.Set(state.StateConnected, "tunnel active")
	return nil
}

// holdBringUpOffline parks a bring-up that found no route out: ERROR carries the
// offline flag, the kill switch stays armed, and recovery re-dials on a link.
func (s *Service) holdBringUpOffline(err error, netGen uint64, startKey string) {
	armed := s.enterOfflineHold(netGen, startKey)
	s.machine.Set(state.StateError, offlineHoldDetail)
	s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("%s (%v)", offlineHoldNote(armed, "the connection"), err))
}

// armKillSwitchForAdoptedTunnel enables and updates the kill switch for a
// tunnel Connect just adopted rather than built.
func (s *Service) armKillSwitchForAdoptedTunnel(ctx context.Context, profile state.Profile, opts ConnectOptions) error {
	wireGuardProfile, err := wireGuardProfileFor(profile, opts.AllowLAN, s.splitCIDRsFor(profile, opts.AllowLAN))
	if err != nil {
		return fmt.Errorf("allow-lan config transform failed: %w", err)
	}
	s.machine.Set(state.StateConnecting, "arming kill switch for adopted tunnel")
	s.syncDaemonEgress(ctx, daemonEgressHosts(profile))
	if err := s.killSwitch.Enable(ctx, s.sessionKillSwitchPermits(profile, opts.AllowLAN), opts.AllowLAN, opts.Lockdown); err != nil {
		return fmt.Errorf("kill switch enable failed for adopted tunnel: %w", err)
	}
	tunnel := s.resolveTunnelRef(ctx, wireGuardProfile)
	if err := s.killSwitch.Update(ctx, tunnel); err != nil {
		return fmt.Errorf("kill switch tunnel update failed for adopted tunnel: %w", err)
	}
	// Adoption never rebuilds, so the device's AllowedIPs are moved onto the stored ranges in place.
	s.applySplitLive(ctx, profile, opts.AllowLAN, true)
	s.machine.Set(state.StateConnected, "adopted tunnel active")
	return nil
}

// tearDownFailedBringUp stops the tunnel a bring-up had running before it
// failed, so the next Connect is not refused by a session nobody owns.
func (s *Service) tearDownFailedBringUp(wireGuardProfile state.WireGuardProfile) {
	// Not the caller's context: it may already be cancelled, and this cleanup
	// still has to run.
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	if err := s.stopTunnel(cleanupCtx, wireGuardProfile); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("cleanup after failed bring-up: wireguard stop warning: %v", err))
	}
	if active := s.activeTransport(); active != nil {
		if err := active.Stop(cleanupCtx); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("cleanup after failed bring-up: transport stop warning: %v", err))
		}
	}
	s.setActiveTransportKind("")
}

// rebindWireGuardEndpoint checks whether mgr bound a different local port than
// configured (LocalPort=0 requests dynamic allocation) and rewrites the peer Endpoint to match.
func (s *Service) rebindWireGuardEndpoint(mgr any, configuredLocalPort int, wireGuardProfile *state.WireGuardProfile) int {
	reporter, ok := mgr.(transport.BoundPortReporter)
	if !ok {
		return configuredLocalPort
	}
	boundPort := reporter.BoundLocalPort()
	if boundPort <= 0 || boundPort == configuredLocalPort {
		return configuredLocalPort
	}
	rewritten, replaced := rewriteLoopbackEndpointPort(wireGuardProfile.ConfigText, boundPort)
	if !replaced {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("transport bound loopback port %d but no matching Endpoint=127.0.0.1 line found in wireguard config; connection may fail", boundPort))
		return configuredLocalPort
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("transport bound loopback port %d; rewrote wireguard peer endpoint", boundPort))
	wireGuardProfile.ConfigText = rewritten
	return boundPort
}

// waitForManagedTransportStable polls isRunning until it reports true or duration elapses,
// catching Start() returning nil but the process exiting right after (e.g. a port conflict).
func (s *Service) waitForManagedTransportStable(ctx context.Context, isRunning func() bool, localPort int, duration time.Duration) error {
	if isRunning() {
		return nil
	}

	deadline := time.Now().Add(duration)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
		if isRunning() {
			return nil
		}
		if time.Now().After(deadline) {
			break
		}
	}

	if localPort > 0 {
		if owners, err := platform.UDPPortOwners(ctx, localPort, []int{os.Getpid()}); err == nil && len(owners) > 0 {
			return fmt.Errorf("transport process exited during startup; local port %d is already occupied by pid %d", localPort, owners[0])
		}
		return fmt.Errorf("transport process exited during startup; local port %d is already occupied by another process", localPort)
	}
	return errors.New("transport process exited during startup")
}

// startCloakTransport runs Cloak's start sequence. Caller owns cleanup on
// failure (stop cloak).
func (s *Service) startCloakTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	if !s.cloak.Status().Running || !s.cloakStartedForRemote(profile.Cloak) {
		cloakStartProfile := profile.Cloak
		cloakStartProfile.LocalPort = 0
		if err := s.cloak.Start(ctx, cloakStartProfile); err != nil {
			return fmt.Errorf("start: %w", err)
		}
		s.rememberCloakRemote(profile.Cloak)
	}
	profile.Cloak.LocalPort = s.rebindWireGuardEndpoint(s.cloak, profile.Cloak.LocalPort, wireGuardProfile)
	cloakRunning := func() bool { return s.cloak.Status().Running }
	if err := s.waitForManagedTransportStable(ctx, cloakRunning, profile.Cloak.LocalPort, 200*time.Millisecond); err != nil {
		return err
	}
	// Deliberately do not wait for a Cloak session here: RouteUDP only dials after
	// the first WireGuard packet arrives, and WireGuard starts only after this returns.
	return nil
}

// cloakStartedForRemote reports whether Cloak was last started against the
// same server as target (ignoring LocalPort, which is rebound per session).
func (s *Service) cloakStartedForRemote(target state.CloakProfile) bool {
	s.cloakMu.Lock()
	defer s.cloakMu.Unlock()
	last := s.cloakStartedFor
	last.LocalPort = target.LocalPort
	return last == target
}

func (s *Service) rememberCloakRemote(target state.CloakProfile) {
	s.cloakMu.Lock()
	defer s.cloakMu.Unlock()
	s.cloakStartedFor = target
}

// startNaiveTransport runs NaiveProxy's start sequence, mirroring
// startCloakTransport. Cleans up (stops naive) on its own failure, since it's always the last transport tried.
func (s *Service) startNaiveTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	// De-alias from the config store's shared *NaiveProfile before mutating LocalPort.
	naiveCopy := *profile.Naive
	profile.Naive = &naiveCopy

	naiveStartProfile := *profile.Naive
	naiveStartProfile.LocalPort = 0
	if err := s.naive.Start(ctx, naiveStartProfile); err != nil {
		return fmt.Errorf("start: %w", err)
	}

	profile.Naive.LocalPort = s.rebindWireGuardEndpoint(s.naive, profile.Naive.LocalPort, wireGuardProfile)
	naiveRunning := func() bool { return s.naive.Status().Running }
	if err := s.waitForManagedTransportStable(ctx, naiveRunning, profile.Naive.LocalPort, 200*time.Millisecond); err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.naive.Stop(cleanupCtx)
		cleanupCancel()
		return err
	}
	if waiter, ok := s.naive.(transport.SessionWaiter); ok {
		waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := waiter.WaitForSession(waitCtx, 10*time.Second)
		cancel()
		if err != nil {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.naive.Stop(cleanupCtx)
			cleanupCancel()
			return fmt.Errorf("session: %w", err)
		}
	}
	return nil
}

// startRealityTransport runs VLESS+REALITY's start sequence, mirroring
// startNaiveTransport. Cleans up (stops reality) on its own failure, since it's always the last transport tried.
func (s *Service) startRealityTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	// De-alias from the config store's shared *RealityProfile before mutating LocalPort.
	realityCopy := *profile.Reality
	profile.Reality = &realityCopy

	realityStartProfile := *profile.Reality
	realityStartProfile.LocalPort = 0
	if err := s.reality.Start(ctx, realityStartProfile); err != nil {
		return fmt.Errorf("start: %w", err)
	}

	profile.Reality.LocalPort = s.rebindWireGuardEndpoint(s.reality, profile.Reality.LocalPort, wireGuardProfile)
	realityRunning := func() bool { return s.reality.Status().Running }
	if err := s.waitForManagedTransportStable(ctx, realityRunning, profile.Reality.LocalPort, 200*time.Millisecond); err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.reality.Stop(cleanupCtx)
		cleanupCancel()
		return err
	}
	if waiter, ok := s.reality.(transport.SessionWaiter); ok {
		waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := waiter.WaitForSession(waitCtx, 10*time.Second)
		cancel()
		if err != nil {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.reality.Stop(cleanupCtx)
			cleanupCancel()
			return fmt.Errorf("session: %w", err)
		}
	}
	return nil
}

// startHysteria2Transport de-aliases the store's *Hysteria2Profile before startRelay writes the bound port into it.
func (s *Service) startHysteria2Transport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	hysteria2Copy := *profile.Hysteria2
	profile.Hysteria2 = &hysteria2Copy
	start := hysteria2Copy
	start.LocalPort = 0
	return s.startRelay(ctx, s.hysteria2, func(ctx context.Context) error { return s.hysteria2.Start(ctx, start) }, &hysteria2Copy.LocalPort, wireGuardProfile)
}

// startShadowsocksTransport runs Shadowsocks's start sequence, mirroring
// startRealityTransport minus the SessionWaiter block — see Manager.Start.
func (s *Service) startShadowsocksTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	// De-alias from the config store's shared *ShadowsocksProfile before mutating LocalPort.
	shadowsocksCopy := *profile.Shadowsocks
	profile.Shadowsocks = &shadowsocksCopy

	if clamped := clampWireGuardMTU(wireGuardProfile.ConfigText, shadowsocksMaxMTU); clamped != wireGuardProfile.ConfigText {
		wireGuardProfile.ConfigText = clamped
		s.logs.Add(state.LogInfo, state.SourceShadowsocks, fmt.Sprintf(
			"clamped wireguard MTU to %d for the shadowsocks transport", shadowsocksMaxMTU))
	}

	shadowsocksStartProfile := *profile.Shadowsocks
	shadowsocksStartProfile.LocalPort = 0
	if err := s.shadowsocks.Start(ctx, shadowsocksStartProfile); err != nil {
		return fmt.Errorf("start: %w", err)
	}

	profile.Shadowsocks.LocalPort = s.rebindWireGuardEndpoint(s.shadowsocks, profile.Shadowsocks.LocalPort, wireGuardProfile)
	shadowsocksRunning := func() bool { return s.shadowsocks.Status().Running }
	if err := s.waitForManagedTransportStable(ctx, shadowsocksRunning, profile.Shadowsocks.LocalPort, 200*time.Millisecond); err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.shadowsocks.Stop(cleanupCtx)
		cleanupCancel()
		return err
	}
	return nil
}

// startAnyTLSTransport de-aliases the store's *AnyTLSProfile before startRelay writes the bound port into it.
func (s *Service) startAnyTLSTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	anytlsCopy := *profile.AnyTLS
	profile.AnyTLS = &anytlsCopy
	start := anytlsCopy
	start.LocalPort = 0
	return s.startRelay(ctx, s.anytls, func(ctx context.Context) error { return s.anytls.Start(ctx, start) }, &anytlsCopy.LocalPort, wireGuardProfile)
}

// startTectonicTransport de-aliases the store's *TectonicProfile before startRelay writes the bound port into it.
func (s *Service) startTectonicTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	tectonicCopy := state.CloneTectonicProfile(profile.Tectonic)
	profile.Tectonic = tectonicCopy
	start := *state.CloneTectonicProfile(tectonicCopy)
	start.LocalPort = 0
	return s.startRelay(ctx, s.tectonic, func(ctx context.Context) error { return s.tectonic.Start(ctx, start) }, &tectonicCopy.LocalPort, wireGuardProfile)
}

func (s *Service) startTUICTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	tuicCopy := *profile.TUIC
	profile.TUIC = &tuicCopy
	start := tuicCopy
	start.LocalPort = 0
	return s.startRelay(ctx, s.tuic, func(ctx context.Context) error { return s.tuic.Start(ctx, start) }, &tuicCopy.LocalPort, wireGuardProfile)
}

func (s *Service) startCDNTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	cdnCopy := *profile.CDN
	profile.CDN = &cdnCopy
	start := s.cdnStart(cdnCopy)
	start.LocalPort = 0
	return s.startRelay(ctx, s.cdn, func(ctx context.Context) error { return s.cdn.Start(ctx, start) }, &cdnCopy.LocalPort, wireGuardProfile)
}

func (s *Service) startCDNWSTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	cdnwsCopy := *profile.CDNWS
	profile.CDNWS = &cdnwsCopy
	start := s.cdnStart(cdnwsCopy)
	start.LocalPort = 0
	return s.startRelay(ctx, s.cdnws, func(ctx context.Context) error { return s.cdnws.Start(ctx, start) }, &cdnwsCopy.LocalPort, wireGuardProfile)
}

func (s *Service) startWSSTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	wssCopy := *profile.WSS
	profile.WSS = &wssCopy
	start := s.wssStart(wssCopy)
	start.LocalPort = 0
	return s.startRelay(ctx, s.wss, func(ctx context.Context) error { return s.wss.Start(ctx, start) }, &wssCopy.LocalPort, wireGuardProfile)
}

// wssStart adds the user's own roots, as cdnStart does: an inspecting filter whose CA only
// the signed-in user trusts must still verify, since the node's name is checked by chain.
func (s *Service) wssStart(profile state.WSSProfile) state.WSSProfile {
	s.userRootsMu.RLock()
	profile.ExtraRootsPEM = s.userRootsPEM
	s.userRootsMu.RUnlock()
	return profile
}

type statusManager interface {
	transport.Manager
	Status() state.TransportStatus
}

// startRelay runs the start sequence shared by in-process transports that dial
// inside Start, and stops mgr on its own failure.
func (s *Service) startRelay(ctx context.Context, mgr statusManager, start func(context.Context) error, localPort *int, wireGuardProfile *state.WireGuardProfile) error {
	if err := start(ctx); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	stop := func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = mgr.Stop(cleanupCtx)
		cleanupCancel()
	}
	*localPort = s.rebindWireGuardEndpoint(mgr, *localPort, wireGuardProfile)
	running := func() bool { return mgr.Status().Running }
	if err := s.waitForManagedTransportStable(ctx, running, *localPort, 200*time.Millisecond); err != nil {
		stop()
		return err
	}
	if waiter, ok := mgr.(transport.SessionWaiter); ok {
		waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := waiter.WaitForSession(waitCtx, 10*time.Second)
		cancel()
		if err != nil {
			stop()
			return fmt.Errorf("session: %w", err)
		}
	}
	return nil
}

// startSnowflakeTransport runs Snowflake's start sequence, mirroring
// startNaiveTransport. Cleans up (stops snowflake) on its own failure.
func (s *Service) startSnowflakeTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	// De-alias from the config store's shared *SnowflakeProfile before mutating LocalPort.
	snowflakeCopy := *profile.Snowflake
	profile.Snowflake = &snowflakeCopy

	snowflakeStartProfile := *profile.Snowflake
	snowflakeStartProfile.LocalPort = 0
	if err := s.snowflake.Start(ctx, snowflakeStartProfile); err != nil {
		return fmt.Errorf("start: %w", err)
	}

	profile.Snowflake.LocalPort = s.rebindWireGuardEndpoint(s.snowflake, profile.Snowflake.LocalPort, wireGuardProfile)
	snowflakeRunning := func() bool { return s.snowflake.Status().Running }
	if err := s.waitForManagedTransportStable(ctx, snowflakeRunning, profile.Snowflake.LocalPort, 200*time.Millisecond); err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.snowflake.Stop(cleanupCtx)
		cleanupCancel()
		return err
	}
	if waiter, ok := s.snowflake.(transport.SessionWaiter); ok {
		// Snowflake rendezvous (broker polling, ICE gathering, DTLS/SCTP handshake) is
		// noticeably slower than other transports' TLS/QUIC, so it gets a longer timeout.
		waitCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := waiter.WaitForSession(waitCtx, 30*time.Second)
		cancel()
		if err != nil {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.snowflake.Stop(cleanupCtx)
			cleanupCancel()
			return fmt.Errorf("session: %w", err)
		}
	}
	return nil
}

// transportKindWireGuard names the direct method: WireGuard straight to the
// node's own UDP listener, with nothing in front of it.
const transportKindWireGuard = "wireguard"

// startDirectWireGuard points the tunnel at the node itself instead of a
// loopback bridge. Nothing to start — the "transport" is the absence of one.
func (s *Service) startDirectWireGuard(_ context.Context, _ *state.Profile, wireGuardProfile *state.WireGuardProfile) error {
	endpoint, err := validDirectEndpoint(wireGuardProfile.DirectEndpoint)
	if err != nil {
		return err
	}
	rewritten, replaced := rewriteWireGuardEndpoint(wireGuardProfile.ConfigText, endpoint)
	if !replaced {
		return errors.New("wireguard config has no Endpoint line to repoint at the node")
	}
	wireGuardProfile.ConfigText = rewritten
	s.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf(
		"connecting straight to %s with no transport in front of it", endpoint))
	return nil
}

// validDirectEndpoint accepts a host:port with a numeric port, the shape a WireGuard
// Endpoint line needs, so a malformed profile fails with a readable error, not a rejected config.
func validDirectEndpoint(endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", errors.New("this profile carries no direct wireguard endpoint")
	}
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil || strings.TrimSpace(host) == "" {
		return "", fmt.Errorf("direct wireguard endpoint %q is not host:port", endpoint)
	}
	if portNum, err := strconv.Atoi(port); err != nil || portNum <= 0 || portNum > 65535 {
		return "", fmt.Errorf("direct wireguard endpoint %q has no valid port", endpoint)
	}
	return endpoint, nil
}

// snowflakeReleaseGated disables the Snowflake transport for this release: its
// WebRTC peer IP is discovered dynamically, so the always-on kill switch can never permit it.
const snowflakeReleaseGated = true

// transportCandidates is transport.Select plus the desktop-only direct method,
// which auto mode never picks and so stays out of the shared cascade.
func (s *Service) transportCandidates(profile *state.Profile, preferredTransport string) ([]transport.Candidate, error) {
	if preferredTransport != transportKindWireGuard {
		return transport.Select(profile, preferredTransport, s)
	}
	if _, err := validDirectEndpoint(profile.WireGuard.DirectEndpoint); err != nil {
		return nil, fmt.Errorf("plain wireguard requested but %w", err)
	}
	return []transport.Candidate{{Kind: transportKindWireGuard, Start: s.startDirectWireGuard}}, nil
}

// StarterFor makes Service a transport.Starter: Cloak is always available, the
// others need their profile block, and Snowflake is release-gated here.
func (s *Service) StarterFor(profile *state.Profile, kind string) (transport.StartFn, transport.Availability) {
	switch kind {
	case "cloak":
		return s.startCloakTransport, transport.Available
	case "reality":
		if profile.Reality == nil {
			return nil, transport.NotConfigured
		}
		return s.startRealityTransport, transport.Available
	case "hysteria2":
		if profile.Hysteria2 == nil {
			return nil, transport.NotConfigured
		}
		return s.startHysteria2Transport, transport.Available
	case "naive":
		if profile.Naive == nil {
			return nil, transport.NotConfigured
		}
		return s.startNaiveTransport, transport.Available
	case "shadowsocks":
		if profile.Shadowsocks == nil {
			return nil, transport.NotConfigured
		}
		return s.startShadowsocksTransport, transport.Available
	case "anytls":
		if profile.AnyTLS == nil {
			return nil, transport.NotConfigured
		}
		return s.startAnyTLSTransport, transport.Available
	case "tectonic":
		// Never multihop: the node relays only to its own WireGuard (see state.ApplyHop).
		if profile.Tectonic == nil || profile.Hop != nil {
			return nil, transport.NotConfigured
		}
		return s.startTectonicTransport, transport.Available
	case "tuic":
		if profile.TUIC == nil {
			return nil, transport.NotConfigured
		}
		return s.startTUICTransport, transport.Available
	case "cdn":
		if profile.CDN == nil {
			return nil, transport.NotConfigured
		}
		return s.startCDNTransport, transport.Available
	case "cdnws":
		if profile.CDNWS == nil {
			return nil, transport.NotConfigured
		}
		return s.startCDNWSTransport, transport.Available
	case "wss":
		if profile.WSS == nil {
			return nil, transport.NotConfigured
		}
		return s.startWSSTransport, transport.Available
	case "snowflake":
		if snowflakeReleaseGated {
			return nil, transport.Unavailable
		}
		if profile.Snowflake == nil {
			return nil, transport.NotConfigured
		}
		return s.startSnowflakeTransport, transport.Available
	default:
		return nil, transport.NotConfigured
	}
}

// startTransportWithHandshake brings up the first candidate transport that
// carries a real WireGuard handshake, and returns its kind.
// In auto mode with race set, it dials candidates in parallel; see raceTransports.
func (s *Service) startTransportWithHandshake(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile, preferredTransport, networkKey string, race bool) (string, error) {
	autoMode := transport.IsAuto(preferredTransport)
	candidates, err := s.transportCandidates(profile, preferredTransport)
	if err != nil {
		return "", err
	}
	candidates = s.reorderByMemory(candidates, preferredTransport, networkKey)
	candidates = s.applyRecoveryLead(candidates)
	defer s.setConnectingTransportKind("")

	if autoMode && race && len(candidates) > 1 {
		return s.raceTransports(ctx, profile, wireGuardProfile, candidates)
	}

	var failures cascadeFailures
	for i, candidate := range candidates {
		s.setConnectingTransportKind(candidate.Kind)
		// A fresh copy per candidate: start funcs mutate ConfigText (MTU clamp, loopback
		// rewrite), and without this a failed candidate's rewrite leaked into the next.
		attempt := *wireGuardProfile
		if err := s.bringUpTransport(ctx, profile, &attempt, candidate.Kind, candidate.Start); err != nil {
			// A cancelled context means Disconnect interrupted us; stop trying.
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			failures = append(failures, err)
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("%s transport did not establish a tunnel: %v", candidate.Kind, err))
			if hostNetworkUnreachable(err) || s.hostOffline() {
				return "", fmt.Errorf("%w: %v", ErrHostOffline, err)
			}
			continue
		}
		*wireGuardProfile = attempt
		if i > 0 {
			s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("fell back to %s transport", candidate.Kind))
		}
		return candidate.Kind, nil
	}

	if !autoMode && len(failures) == 1 {
		return "", failures[0]
	}
	return "", fmt.Errorf("%w: %w", ErrTransportExhausted, failures)
}

// raceCandidate is one candidate's own copies of the profile and WireGuard
// config, which its start func rewrites (local port, MTU clamp, loopback endpoint).
type raceCandidate struct {
	profile   state.Profile
	wireGuard state.WireGuardProfile
}

// raceTransports is the auto cascade with the dials run in parallel: each
// candidate's transport connection to the node is raced (transport.Race), then
// WireGuard is brought up over the best-ranked one that connected. The real
// handshake and data-path checks still decide; a candidate that fails them hands
// over to the next one already connected.
func (s *Service) raceTransports(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile, candidates []transport.Candidate) (string, error) {
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("racing %d transports", len(candidates)))
	newAttempt := func() *raceCandidate {
		// A fresh copy per candidate: start funcs mutate the profile and ConfigText.
		return &raceCandidate{profile: *profile, wireGuard: *wireGuardProfile}
	}
	res, err := transport.Race(ctx, len(candidates), s.raceConfigOrDefault(), transport.RaceFuncs[*raceCandidate]{
		Lazy: func(i int) bool { return transport.LazyDial[candidates[i].Kind] },
		Start: func(ctx context.Context, i int) (*raceCandidate, error) {
			attempt := newAttempt()
			if err := s.startCandidate(ctx, &attempt.profile, &attempt.wireGuard, candidates[i].Kind, candidates[i].Start); err != nil {
				if ctx.Err() == nil {
					s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("%s transport did not connect: %v", candidates[i].Kind, err))
				}
				return nil, err
			}
			return attempt, nil
		},
		Verify: func(ctx context.Context, i int, attempt *raceCandidate) error {
			err := s.verifyCandidate(ctx, &attempt.profile, &attempt.wireGuard, candidates[i].Kind)
			if err != nil && ctx.Err() == nil {
				s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("%s transport did not establish a tunnel: %v", candidates[i].Kind, err))
			}
			return err
		},
		Discard: func(i int, attempt *raceCandidate) {
			s.stopCandidateTransport(&attempt.profile, candidates[i].Kind, "losing the race")
		},
		Fatal: func(err error) bool {
			return hostNetworkUnreachable(err) || s.hostOffline()
		},
		OnVerify: func(i int) { s.setConnectingTransportKind(candidates[i].Kind) },
	})

	if errors.Is(err, transport.ErrRaceFatal) {
		return "", fmt.Errorf("%w: %v", ErrHostOffline, err)
	}
	if err != nil {
		return "", err
	}
	if res.Winner >= 0 {
		*profile = res.Value.profile
		*wireGuardProfile = res.Value.wireGuard
		kind := candidates[res.Winner].Kind
		if res.Winner > 0 {
			s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("fell back to %s transport", kind))
		}
		return kind, nil
	}

	var failures cascadeFailures
	for _, failure := range res.Failures {
		if failure != nil {
			failures = append(failures, failure)
		}
	}
	return "", fmt.Errorf("%w: %w", ErrTransportExhausted, failures)
}

func (s *Service) raceConfigOrDefault() transport.RaceConfig {
	if s.raceConfig.MaxInFlight > 0 {
		return s.raceConfig
	}
	return transport.DefaultRaceConfig
}

// cascadeFailures reads like the "; " list the logs and app already know while
// keeping each candidate's error reachable through errors.Is.
type cascadeFailures []error

func (c cascadeFailures) Error() string {
	msgs := make([]string, 0, len(c))
	for _, err := range c {
		msgs = append(msgs, err.Error())
	}
	return strings.Join(msgs, "; ")
}

func (c cascadeFailures) Unwrap() []error { return c }

// currentNetworkKey returns the fingerprint of the network the host is on, or
// "" when it can't be determined. Nil-safe wrapper around the injectable networkKey func.
func (s *Service) currentNetworkKey() string {
	if s.networkKey == nil {
		return ""
	}
	return s.networkKey()
}

// reorderByMemory promotes the last-good transport for this network, logging
// the promotion. Ordering itself lives in transport.ReorderByMemory.
func (s *Service) reorderByMemory(candidates []transport.Candidate, preferredTransport, networkKey string) []transport.Candidate {
	if s.transportMemory == nil {
		return candidates
	}
	reordered, promoted := transport.ReorderByMemory(candidates, preferredTransport, networkKey, s.transportMemory)
	if promoted != "" {
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("trying %s first (last worked on this network)", promoted))
	}
	return reordered
}

// cascadeLead is the transport whose data path just died: redialled first, or
// sent to the back once it keeps dying (see noteDeadTransport).
type cascadeLead struct {
	kind   string
	demote bool
}

func (s *Service) applyRecoveryLead(candidates []transport.Candidate) []transport.Candidate {
	lead := s.takeRecoveryLead()
	if lead.kind == "" || len(candidates) < 2 {
		return candidates
	}
	var match, rest []transport.Candidate
	for _, candidate := range candidates {
		if candidate.Kind == lead.kind {
			match = append(match, candidate)
		} else {
			rest = append(rest, candidate)
		}
	}
	if lead.demote {
		return append(rest, match...)
	}
	return append(match, rest...)
}

// takeRecoveryLead reads and clears the lead, which applies to the next cascade
// only — a later session must not inherit it.
func (s *Service) takeRecoveryLead() cascadeLead {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	lead := s.recoveryLead
	s.recoveryLead = cascadeLead{}
	return lead
}

// rememberTransport records kind as the last-good transport for networkKey so the
// next auto-connect tries it first. Best-effort: any failure just forfeits the optimization.
func (s *Service) rememberTransport(networkKey, kind string) {
	if s.transportMemory == nil || networkKey == "" || kind == "" {
		return
	}
	// A direct connection says nothing about which obfuscated transport gets
	// through here, and auto mode never offers it — recording it would only displace a memory that is useful.
	if kind == transportKindWireGuard {
		return
	}
	if err := s.transportMemory.Record(networkKey, kind); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("failed to record last-good transport for network: %v", err))
	}
}

// bringUpTransport starts one transport, brings WireGuard up over it, and waits
// for a real WireGuard handshake — the proof the tunnel reaches the server through this transport.
func (s *Service) bringUpTransport(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile, kind string, start transport.StartFn) error {
	if err := s.startCandidate(ctx, profile, wireGuardProfile, kind, start); err != nil {
		return err
	}
	return s.verifyCandidate(ctx, profile, wireGuardProfile, kind)
}

// startCandidate runs one transport's start, and stops it again if that fails.
// It never touches WireGuard, so racing candidates may run it side by side.
func (s *Service) startCandidate(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile, kind string, start transport.StartFn) error {
	if err := start(ctx, profile, wireGuardProfile); err != nil {
		s.stopCandidateTransport(profile, kind, "failed bring-up")
		return fmt.Errorf("%s: %w", kind, err)
	}
	return nil
}

// stopCandidateTransport stops kind's manager and frees its local port. why
// names the cleanup in the logs.
func (s *Service) stopCandidateTransport(profile *state.Profile, kind, why string) {
	mgr := s.managerForKind(kind)
	if mgr == nil {
		return
	}
	mgrCleanupCtx, mgrCleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
	if stopErr := mgr.Stop(mgrCleanupCtx); stopErr != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("%s cleanup after %s: transport stop warning: %v", kind, why, stopErr))
	}
	mgrCleanupCancel()

	// Best-effort: a transport that didn't release its local port
	// in time would otherwise block the next candidate from binding it.
	if port := transportLocalPort(profile, kind); port > 0 {
		killCtx, killCancel := context.WithTimeout(context.Background(), 2*time.Second)
		if killed, killErr := platform.KillUDPPortOwners(killCtx, port, []int{os.Getpid()}); killErr == nil && len(killed) > 0 {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("%s cleanup: killed leftover process(es) still holding local port %d: %v", kind, port, killed))
		}
		killCancel()
	}
}

// verifyCandidate brings WireGuard up over a started transport and proves it
// carries traffic. On failure it tears both down again. One at a time only:
// there is a single WireGuard device.
func (s *Service) verifyCandidate(ctx context.Context, profile *state.Profile, wireGuardProfile *state.WireGuardProfile, kind string) (err error) {
	defer func() {
		if err != nil {
			// Each stop gets its own deadline: on the common handshake-timeout
			// path, wg.Stop consuming a deadline shared with mgr.Stop left the transport never killed.
			if !keepDeviceOnFailure(ctx) {
				wgCleanupCtx, wgCleanupCancel := context.WithTimeout(context.Background(), 2*time.Second)
				if stopErr := s.stopTunnel(wgCleanupCtx, *wireGuardProfile); stopErr != nil {
					s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("%s cleanup after failed bring-up: wireguard stop warning: %v", kind, stopErr))
				}
				wgCleanupCancel()
			}
			s.stopCandidateTransport(profile, kind, "failed bring-up")
		}
	}()

	s.fitTunnelTo(kind)
	s.machine.Set(state.StateConnecting, fmt.Sprintf("starting wireguard over %s", kind))
	if err = s.wg.Start(ctx, *wireGuardProfile); err != nil {
		return fmt.Errorf("%s: wireguard start: %w", kind, err)
	}

	var wgStatus state.WireGuardStatus
	if wgStatus, err = s.wg.Status(ctx, *wireGuardProfile); err != nil {
		return fmt.Errorf("%s: wireguard status: %w", kind, err)
	}
	if !wgStatus.Running {
		err = fmt.Errorf("%s: wireguard failed to reach running state: %s", kind, wgStatus.Detail)
		return err
	}

	// The permit must open before the probe: WFP blocks the daemon's own packets out the
	// tunnel adapter, so a locked probe always times out. It runs alongside the wait.
	updateDone := make(chan error, 1)
	go func() {
		updateStart := time.Now()
		tunnel := s.resolveTunnelRef(ctx, *wireGuardProfile)
		updateErr := s.killSwitch.Update(ctx, tunnel)
		if updateErr == nil {
			s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf(
				"kill switch updated (%dms), permitting %s (LUID %d)", time.Since(updateStart).Milliseconds(), tunnel.Name, tunnel.WindowsLUID))
		}
		updateDone <- updateErr
	}()

	s.machine.Set(state.StateConnecting, fmt.Sprintf("waiting for %s handshake", kind))
	handshakeStart := time.Now()
	if err = s.waitForWireGuardHandshake(ctx, *wireGuardProfile); err != nil {
		<-updateDone
		return fmt.Errorf("%s: %w", kind, err)
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("%s wireguard handshake completed (%dms)", kind, time.Since(handshakeStart).Milliseconds()))

	if err = <-updateDone; err != nil {
		return fmt.Errorf("%s: kill switch tunnel update: %w", kind, err)
	}

	s.machine.Set(state.StateConnecting, fmt.Sprintf("checking traffic over %s", kind))
	probeStart := time.Now()
	if err = s.proveDataPath(ctx, kind, *wireGuardProfile); err != nil {
		return fmt.Errorf("%s: %w", kind, err)
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("%s data path verified (%dms)", kind, time.Since(probeStart).Milliseconds()))
	return nil
}

// transportLocalPort reads the local port a candidate was configured to bind,
// or 0 if kind isn't configured on profile. Used only for best-effort cleanup after a failed bring-up.
func transportLocalPort(profile *state.Profile, kind string) int {
	switch kind {
	case "cloak":
		return profile.Cloak.LocalPort
	case "naive":
		if profile.Naive != nil {
			return profile.Naive.LocalPort
		}
	case "reality":
		if profile.Reality != nil {
			return profile.Reality.LocalPort
		}
	case "hysteria2":
		if profile.Hysteria2 != nil {
			return profile.Hysteria2.LocalPort
		}
	case "shadowsocks":
		if profile.Shadowsocks != nil {
			return profile.Shadowsocks.LocalPort
		}
	case "anytls":
		if profile.AnyTLS != nil {
			return profile.AnyTLS.LocalPort
		}
	case "tectonic":
		if profile.Tectonic != nil {
			return profile.Tectonic.LocalPort
		}
	case "tuic":
		if profile.TUIC != nil {
			return profile.TUIC.LocalPort
		}
	case "cdn":
		if profile.CDN != nil {
			return profile.CDN.LocalPort
		}
	case "cdnws":
		if profile.CDNWS != nil {
			return profile.CDNWS.LocalPort
		}
	case "wss":
		if profile.WSS != nil {
			return profile.WSS.LocalPort
		}
	case "snowflake":
		if profile.Snowflake != nil {
			return profile.Snowflake.LocalPort
		}
	}
	return 0
}

// defaultWireGuardHandshakeTimeout bounds how long a single transport is given
// to carry a first WireGuard handshake before it is abandoned for the next candidate.
const defaultWireGuardHandshakeTimeout = 10 * time.Second

// rebuildHandshakeTimeout is the per-transport budget when recovering a dropped session:
// the usual cause is a host network still settling, which the first-connect budget outran.
const rebuildHandshakeTimeout = 20 * time.Second

type handshakeBudgetKey struct{}

func withHandshakeBudget(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, handshakeBudgetKey{}, d)
}

// handshakeTimeoutFor resolves the budget for one wait: an explicitly configured
// timeout (tests) wins, then the context's budget, then the default.
func handshakeTimeoutFor(ctx context.Context, configured time.Duration) time.Duration {
	if configured > 0 {
		return configured
	}
	if budget, ok := ctx.Value(handshakeBudgetKey{}).(time.Duration); ok && budget > 0 {
		return budget
	}
	return defaultWireGuardHandshakeTimeout
}

type minHandshakeKey struct{}

// withMinHandshake makes the handshake wait require a timestamp strictly newer
// than after, so a device reused in place is judged on a fresh handshake.
func withMinHandshake(ctx context.Context, after int64) context.Context {
	return context.WithValue(ctx, minHandshakeKey{}, after)
}

func minHandshakeFrom(ctx context.Context) int64 {
	if after, ok := ctx.Value(minHandshakeKey{}).(int64); ok {
		return after
	}
	return 0
}

type keepDeviceKey struct{}

// withKeepDeviceOnFailure keeps the WireGuard device when a candidate fails, so
// the next one re-points it instead of recreating the adapter.
func withKeepDeviceOnFailure(ctx context.Context) context.Context {
	return context.WithValue(ctx, keepDeviceKey{}, true)
}

func keepDeviceOnFailure(ctx context.Context) bool {
	keep, _ := ctx.Value(keepDeviceKey{}).(bool)
	return keep
}

// wireGuardHandshakePollInterval is how often waitForWireGuardHandshake
// re-reads WireGuard status while waiting for the first handshake. A read takes
// microseconds in-process, and a connect waits for whatever this adds.
const wireGuardHandshakePollInterval = 20 * time.Millisecond

// waitForWireGuardHandshake blocks until WireGuard reports a handshake newer
// than the context's minimum (0 for a fresh device), or the timeout elapses.
func (s *Service) waitForWireGuardHandshake(ctx context.Context, wireGuardProfile state.WireGuardProfile) error {
	timeout := handshakeTimeoutFor(ctx, s.handshakeTimeout)
	minHandshake := minHandshakeFrom(ctx)
	deadline := time.Now().Add(timeout)
	turnOver, over := transport.TurnOver(ctx), false
	for {
		status, err := s.wg.Status(ctx, wireGuardProfile)
		if err != nil {
			return fmt.Errorf("wireguard status during handshake wait: %w", err)
		}
		if !status.Running {
			return errors.New("wireguard interface went down before handshake")
		}
		if status.LastHandshakeUnix > minHandshake {
			return nil
		}
		if over {
			return transport.ErrTurnOver
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no wireguard handshake within %s", timeout)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-turnOver:
			over = true
		case <-time.After(wireGuardHandshakePollInterval):
		}
	}
}

// Switch hot-swaps profile without dropping the kill switch. Interruptible
// by Disconnect.
func (s *Service) Switch(ctx context.Context, newProfileID string, opts ConnectOptions) error {
	s.preemptRecovery()
	defer s.kickSplitReconcileIfPending()
	s.opMu.Lock()
	defer s.opMu.Unlock()
	s.clearUpstreamHold()
	_ = s.takeRecoveryLead()

	switchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer s.registerCancel(cancel, false)()
	ctx = switchCtx

	// ERROR with a held profile is a session recovery has not handed back yet;
	// re-pointing it is the user's way out, so it switches like a live one.
	currentState, _ := s.machine.Get()
	oldProfile, ok := s.getCurrentProfile()
	if currentState != state.StateConnected && !(currentState == state.StateError && ok) {
		return fmt.Errorf("switch requires connected state; currently %s", currentState)
	}
	if !ok {
		return errors.New("no active profile to switch from")
	}

	newProfile, found := s.config.FindProfile(newProfileID)
	if !found {
		return fmt.Errorf("profile not found: %s", newProfileID)
	}
	if newProfile.ID == oldProfile.ID && !keyReplaced(oldProfile, newProfile) && currentState == state.StateConnected {
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("switch: already on %s, no-op", newProfile.ID))
		return nil
	}
	if err := validateProfile(newProfile); err != nil {
		return err
	}
	return s.switchLocked(ctx, currentState, oldProfile, state.ApplyHop(newProfile), opts)
}

// keyReplaced reports whether the hub has registered a profile again since the session took it. The ID stays,
// but the node answers only the new key.
func keyReplaced(live, stored state.Profile) bool {
	return live.ID == stored.ID && wg.KeyReplaced(live.WireGuard.ConfigText, stored.WireGuard.ConfigText)
}

// switchLocked moves the session from oldProfile to newProfile. Assumes opMu held, and that currentState has a
// session to move.
func (s *Service) switchLocked(ctx context.Context, currentState state.DaemonState, oldProfile, newProfile state.Profile, opts ConnectOptions) error {
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("switch requested: %s -> %s (kill switch stays active)", oldProfile.ID, newProfile.ID))

	// Anything that can refuse the new server runs before the teardown, so a failure
	// costs nothing. Re-arming while the old tunnel is up is safe: the lock is never down.
	refuse := func(err error, detail string) error {
		s.logs.Add(state.LogError, state.SourceDaemon, fmt.Sprintf("switch: %s", detail))
		s.machine.Set(currentState, fmt.Sprintf("staying on %s: %s", oldProfile.ID, detail))
		return err
	}

	wireGuardProfile, err := wireGuardProfileFor(newProfile, opts.AllowLAN, s.splitCIDRsFor(newProfile, opts.AllowLAN))
	if err != nil {
		return refuse(err, fmt.Sprintf("allow-lan config transform failed: %v", err))
	}
	if checker, ok := s.wg.(wgPreflightChecker); ok {
		if err := checker.Preflight(ctx, wireGuardProfile); err != nil {
			return refuse(err, fmt.Sprintf("wireguard preflight failed: %v", err))
		}
	}

	s.machine.Set(state.StateConnecting, fmt.Sprintf("switching to %s: updating kill switch", newProfile.ID))
	stepStart := time.Now()
	s.syncDaemonEgress(ctx, daemonEgressHosts(newProfile))
	if err := s.killSwitch.Enable(ctx, s.sessionKillSwitchPermits(newProfile, opts.AllowLAN), opts.AllowLAN, opts.Lockdown); err != nil {
		// The session stays on the old server, so its CDN edge gets its permit back.
		s.syncDaemonEgress(ctx, daemonEgressHosts(oldProfile))
		return refuse(err, fmt.Sprintf("kill switch re-enable failed: %v", err))
	}
	lockMs := time.Since(stepStart).Milliseconds()
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("kill switch re-enabled for %s (%dms)", newProfile.ID, lockMs))
	phase := time.Now()

	// Adapter reuse: pin the new server's bypass routes while the old tunnel
	// still owns the default route, then let wg.Start re-point the live device.
	// Not on the same server: the device would still show the handshake from before.
	keepDevice := false
	if pinner, ok := s.wg.(wgInPlaceSwitcher); ok && newProfile.ID != oldProfile.ID && s.deviceRunning(ctx, oldProfile) {
		if err := pinner.PinEndpointRoutes(ctx, wireGuardProfile); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("switch: could not pre-route the new endpoints (%v); rebuilding the device", err))
		} else {
			keepDevice = true
			ctx = withKeepDeviceOnFailure(ctx)
		}
	}
	if !keepDevice {
		s.machine.Set(state.StateConnecting, fmt.Sprintf("switching to %s: stopping wireguard", newProfile.ID))
		if err := s.stopTunnel(ctx, withTransportBypassHosts(oldProfile)); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("switch: wg stop warning: %v", err))
		}
	}

	routesMs := time.Since(phase).Milliseconds()
	phase = time.Now()
	s.machine.Set(state.StateConnecting, fmt.Sprintf("switching to %s: stopping transport", newProfile.ID))
	if active := s.activeTransport(); active != nil {
		transportStopCtx, transportStopCancel := context.WithTimeout(context.Background(), 4*time.Second)
		if err := active.Stop(transportStopCtx); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("switch: transport stop warning: %v", err))
		}
		transportStopCancel()
	}
	s.setActiveTransportKind("")
	stopMs := time.Since(phase).Milliseconds()
	phase = time.Now()

	// Set eagerly, not cleared: a failed bring-up below still needs a current profile
	// for retryDroppedSession to rebuild toward, or the kill switch has nothing to recover to.
	s.setCurrentProfile(newProfile)
	s.setSessionOpts(opts)

	if err := s.bringUpAfterKillSwitch(ctx, newProfile, opts); err != nil {
		if keepDevice && errors.Is(err, ErrHostOffline) {
			s.setKeptDeviceDead(true)
		}
		if !errors.Is(err, ErrHostOffline) {
			if keepDevice {
				s.releaseKeptDevice(newProfile)
			}
			// Same grace as a failed Connect: the app's server cascade goes next,
			// not a rebuild that would hold opMu against it for minutes.
			s.deferRecovery(connectRetryGrace)
		}
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("switch flow completed: %s -> %s (%dms: lock %dms, routes %dms, stop %dms, bring-up %dms)",
		oldProfile.ID, newProfile.ID, time.Since(stepStart).Milliseconds(), lockMs, routesMs, stopMs, time.Since(phase).Milliseconds()))
	return nil
}

// ClearKillSwitch removes any active kill-switch rules without touching VPN
// session state, for when Lockdown is turned off while already disconnected.
func (s *Service) ClearKillSwitch(ctx context.Context) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	if !s.lockRemains() {
		s.releaseOrphanedLockSettings()
		return nil
	}
	if why, held := s.sessionHeld(); held {
		return fmt.Errorf("%w: %s", ErrSessionHeld, why)
	}
	ksCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := s.killSwitch.Clear(ksCtx); err != nil {
		s.logs.Add(state.LogError, state.SourceDaemon, fmt.Sprintf("kill switch clear (manual) failed: %v", err))
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "kill switch cleared (manual)")
	return nil
}

// lockRemains reports whether there is a lock to take down, if only part of one.
func (s *Service) lockRemains() bool {
	if s.killSwitch.Active() {
		return true
	}
	finder, ok := s.killSwitch.(platform.RemnantFinder)
	return ok && finder.HasRemnants()
}

// loadKillSwitchState reads the persisted kill-switch state. Indirected for
// tests.
var loadKillSwitchState = platform.LoadKillSwitchStatePublic

// ErrSessionHeld is returned when a manual clear would open the lock from
// under a session the user never ended.
var ErrSessionHeld = errors.New("kill switch is guarding a session; disconnect first")

// sessionHeld reports whether the lock still guards a session the user has
// not ended: a live state, a profile in recovery, or a recorded session.
func (s *Service) sessionHeld() (string, bool) {
	switch current, detail := s.machine.Get(); {
	case current == state.StateConnecting || current == state.StateConnected || current == state.StateDisconnecting:
		return "the daemon is " + strings.ToLower(string(current)), true
	case current == state.StateError && detail == orphanedLockDetail:
		return "the previous session's lock is still holding", true
	}
	if _, ok := s.getCurrentProfile(); ok {
		return "a session is being recovered", true
	}
	if record, err := loadSessionRecord(); err == nil && record.ProfileID != "" {
		return "the last session was never disconnected", true
	}
	return "", false
}

// PermitHosts opens a control-plane hole in an already-engaged kill switch.
// A Lockdown lock engaged while disconnected blocks everything, including the Pangea hub.
func (s *Service) PermitHosts(ctx context.Context, hosts []string) error {
	if settled, err := s.permitSettled(hosts); settled {
		return err
	}
	s.preemptRecovery()
	s.opMu.Lock()
	defer s.opMu.Unlock()

	if !s.killSwitch.Active() {
		return nil
	}

	asked := ipLiterals(hosts)
	if len(asked) == 0 {
		asked = ipLiterals(s.storedControlPlaneHosts())
	}
	permits := s.controlPlanePermits(asked)
	if len(permits) != len(asked) {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch: of the control-plane endpoints %v only %v may be permitted; the rest are shared CDN addresses, resolvers or not public", asked, permits))
	}
	if len(permits) == 0 {
		return errors.New("no control-plane IP to permit: none supplied and no provisioned profile carries one")
	}
	if unknown := s.unvouchedPermits(permits); len(unknown) > 0 {
		if s.sessionInProgress() {
			return unvouchedError(unknown)
		}
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch: permitting control-plane address %v that no stored profile vouches for (idle lock)", unknown))
	}

	// A live tunnel would carry these itself, which is no use when that tunnel
	// is the one the caller is leaving or the one that just died.
	s.routeAroundTunnel(ctx, permits)

	// Reuse the persisted AllowLAN/Locked flags: widening the permit set must not change
	// the lock kind (dropping Locked would make a deliberate lockdown look like crash leftover).
	persisted, err := loadKillSwitchState()
	if err != nil {
		return fmt.Errorf("read kill switch state: %w", err)
	}
	if !persisted.Active {
		return errors.New("kill switch is active but no persisted state describes it; refusing to re-apply")
	}

	merged := mergeUniqueSorted(s.persistedEndpoints(persisted), permits)
	if slices.Equal(merged, sortedCopy(persisted.EndpointIPs)) {
		return nil
	}

	ksCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.killSwitch.Enable(ksCtx, merged, persisted.AllowLAN, persisted.Locked); err != nil {
		s.logs.Add(state.LogError, state.SourceDaemon, fmt.Sprintf("kill switch control-plane permit failed: %v", err))
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("kill switch permitted control-plane endpoints %v", permits))
	return nil
}

// permitSettled says that a background rebuild is running and PermitHosts would leave the lock as it is, and gives
// its answer. The search for a way to the hub asks for one node after another: a rebuild cut short for each would
// hardly get done.
func (s *Service) permitSettled(hosts []string) (bool, error) {
	permits := s.controlPlanePermits(hosts)
	if !s.recovering() || len(permits) == 0 || !s.killSwitch.Active() || !s.sessionInProgress() {
		return false, nil
	}
	if unknown := s.unvouchedPermits(permits); len(unknown) > 0 {
		return true, unvouchedError(unknown)
	}
	if _, pins := s.wg.(wgInPlaceSwitcher); pins {
		return false, nil // the tunnel may still need a route around it
	}
	persisted, err := loadKillSwitchState()
	if err != nil || !persisted.Active {
		return false, nil
	}
	open := s.persistedEndpoints(persisted)
	return !slices.ContainsFunc(permits, func(ip string) bool { return !slices.Contains(open, ip) }), nil
}

// routeAroundTunnel pins bypass routes for hosts while a session is up. A no-op
// without a live device or on managers that cannot pin routes.
func (s *Service) routeAroundTunnel(ctx context.Context, hosts []string) {
	pinner, ok := s.wg.(wgInPlaceSwitcher)
	if !ok {
		return
	}
	profile, ok := s.getCurrentProfile()
	if !ok {
		return
	}
	wireGuardProfile := profile.WireGuard
	wireGuardProfile.BypassHosts = hosts
	if err := pinner.PinEndpointRoutes(ctx, wireGuardProfile); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("could not route control-plane endpoints %v around the tunnel: %v", hosts, err))
		return
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("routed control-plane endpoints %v around the tunnel", hosts))
}

// storedControlPlaneHosts is the bypass hosts of every stored profile — where
// the app records the hub IP it provisioned through (see the desktop client's provision()).
func (s *Service) storedControlPlaneHosts() []string {
	var out []string
	for _, profile := range s.config.Get().Profiles {
		out = append(out, profile.WireGuard.BypassHosts...)
	}
	return out
}

// controlPlanePermits is what of hosts may be opened for the app to reach the hub, also without a
// session: the address literals a session would permit too, so no shared CDN edge, no resolver and
// no LAN address.
func (s *Service) controlPlanePermits(hosts []string) []string {
	return slices.DeleteFunc(s.withoutStoredSharedEdges(ipLiterals(hosts)), func(ip string) bool {
		addr, err := netip.ParseAddr(ip)
		return err != nil || !platform.DaemonEgressAddr(addr) || s.IsStoredResolver(addr)
	})
}

// IsStoredResolver reports whether a stored profile sends its lookups to addr. No lock may open
// that address, with a session or without: the lookups would leave in clear.
func (s *Service) IsStoredResolver(addr netip.Addr) bool {
	ip := addr.Unmap().String()
	for _, profile := range s.config.Get().Profiles {
		if slices.ContainsFunc(wg.Resolvers(profile.WireGuard), func(server string) bool { return hostKey(server) == ip }) {
			return true
		}
	}
	return false
}

// persistedEndpoints is what a re-arm from disk may permit to every app. A lock saved by an
// older version may hold a named CDN edge's resolved addresses, so only vouched ones stay.
func (s *Service) persistedEndpoints(st platform.KillSwitchState) []string {
	ips := s.withoutStoredSharedEdges(st.EndpointIPs)
	if st.Version >= platform.KillSwitchStateVersion {
		return ips
	}
	vouched := s.vouchedHosts()
	var kept, dropped []string
	for _, ip := range ips {
		if vouched[hostKey(ip)] {
			kept = append(kept, ip)
		} else {
			dropped = append(dropped, ip)
		}
	}
	if len(dropped) > 0 {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch: not re-arming %v from an older version's lock; no stored profile vouches for them", dropped))
	}
	return kept
}

// withoutStoredSharedEdges drops any stored profile's shared CDN edge from hosts.
func (s *Service) withoutStoredSharedEdges(hosts []string) []string {
	for _, profile := range s.config.Get().Profiles {
		hosts = withoutSharedHosts(profile, hosts)
	}
	return hosts
}

// syncDaemonEgress hands the lock the shared CDN edges only the daemon's own pinned sockets
// may reach. A failure leaves those transports blocked, never the edges open to every app.
func (s *Service) syncDaemonEgress(ctx context.Context, hosts []string) {
	permitter, ok := s.killSwitch.(platform.DaemonEgressPermitter)
	if !ok {
		return
	}
	vouched := s.vouchedHosts()
	dedicated := make([]string, 0, len(vouched))
	for ip := range vouched {
		dedicated = append(dedicated, ip)
	}
	if err := permitter.SetDaemonEgress(ctx, hosts, dedicated); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch: daemon-only CDN permits not applied, so CDN transports stay blocked: %v", err))
	}
}

// ipLiterals keeps only entries that are already IPv4 addresses, so no caller
// can make the kill switch depend on a DNS lookup it is itself blocking.
func ipLiterals(hosts []string) []string {
	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		host = strings.TrimSpace(host)
		if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
			out = append(out, ip.To4().String())
		}
	}
	return out
}

func sortedCopy(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func mergeUniqueSorted(a, b []string) []string {
	merged := slices.Clone(a)
	for _, s := range b {
		if !slices.Contains(merged, s) {
			merged = append(merged, s)
		}
	}
	slices.Sort(merged)
	return slices.Compact(merged)
}

// EngageKillSwitch turns on the kill switch without starting a VPN session,
// giving the device a fail-closed network lock.
func (s *Service) EngageKillSwitch(ctx context.Context, profileID string, allowLAN bool) error {
	s.opMu.Lock()
	defer s.opMu.Unlock()

	if s.killSwitch.Active() {
		// Already armed, but it may only now be becoming a Lockdown lock.
		return s.markKillSwitchLocked(ctx, allowLAN)
	}

	// IP literals only, so the lock lands instantly with no DNS resolution —
	// which would otherwise delay the block (leaking until it lands) and can hang the request.
	_ = profileID
	hubPermits := s.controlPlanePermits(s.storedControlPlaneHosts())
	ksCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s.syncDaemonEgress(ksCtx, nil)
	if err := s.killSwitch.Enable(ksCtx, hubPermits, allowLAN, true); err != nil {
		s.logs.Add(state.LogError, state.SourceDaemon, fmt.Sprintf("kill switch engage failed: %v", err))
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("kill switch engaged (lockdown, no connection), hub permits %v", hubPermits))
	return nil
}

// Records an already-engaged lock as a Lockdown lock so reconcileStartup re-applies
// it instead of clearing it as stale. Re-arms with the persisted endpoints, unchanged.
func (s *Service) markKillSwitchLocked(ctx context.Context, allowLAN bool) error {
	persisted, err := loadKillSwitchState()
	if errors.Is(err, platform.ErrKillSwitchStateUnreadable) {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("lockdown not recorded: kill switch state file is corrupt: %v", err))
		return nil
	}
	if err != nil || !persisted.Active {
		s.logs.Add(state.LogWarn, state.SourceDaemon, "lockdown not recorded: kill switch state unreadable or inactive")
		return nil
	}
	if persisted.Locked {
		return nil
	}
	ksCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := s.killSwitch.Enable(ksCtx, s.persistedEndpoints(persisted), allowLAN || persisted.AllowLAN, true); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("could not record lockdown on the engaged kill switch: %v", err))
		return nil
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "engaged kill switch marked as a lockdown lock")
	return nil
}

// teardownMode says who is ending the session, which decides what the lock
// does afterwards: only the user lowers it, only the user narrows it.
type teardownMode int

const (
	teardownUser     teardownMode = iota // Disconnect: clear the lock
	teardownLockdown                     // Disconnect under Lockdown: keep, narrowed to the hub
	teardownShutdown                     // process exit: keep everything for the next start
)

// NoteDisconnectReason records, in the ring buffer a diagnostics report captures,
// which app-side path asked for the next teardown. The desktop app log can roll
// past the moment before a report is sent, so without this a disconnect in the
// daemon ring has no attributable cause.
func (s *Service) NoteDisconnectReason(reason string) {
	if reason == "" {
		reason = "unspecified"
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "disconnect requested by app: "+reason)
}

// Disconnect tears down the active VPN session. When keepKillSwitch is true (Lockdown
// mode), the firewall rules stay engaged until the caller explicitly clears them.
func (s *Service) Disconnect(ctx context.Context, keepKillSwitch bool) error {
	mode := teardownUser
	if keepKillSwitch {
		mode = teardownLockdown
	}
	return s.disconnect(ctx, mode)
}

// Shutdown stops the tunnel for process exit and lowers nothing: the lock and
// the session record outlive the process, and the next start redials.
func (s *Service) Shutdown(ctx context.Context) error {
	return s.disconnect(ctx, teardownShutdown)
}

// Uninstall restores the network, forgets all session state, then spawns the
// privileged self-removal. The daemon is already elevated, so nothing prompts.
func (s *Service) Uninstall(ctx context.Context, appPID int) error {
	if err := s.disconnect(ctx, teardownUser); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("uninstall disconnect: %v", err))
	}
	if err := ForgetSession(); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("uninstall forget session: %v", err))
	}
	if err := ForgetSplitTunnel(); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("uninstall forget split tunnel: %v", err))
	}
	if err := s.ClearKillSwitch(ctx); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("uninstall clear kill switch: %v", err))
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "uninstall requested; spawning self-removal")
	return platform.SpawnSelfUninstall(appPID)
}

// InstallUpdate hands a downloaded release package to the platform installer,
// which verifies it and installs it detached. Nothing is torn down here: the
// package's preinstall stops this daemon, and the session resumes on restart.
func (s *Service) InstallUpdate(pkgPath, sha256 string) error {
	if err := platform.InstallUpdatePackage(pkgPath, sha256); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("update install refused: %v", err))
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "update package verified; installing")
	return nil
}

func (s *Service) disconnect(ctx context.Context, mode teardownMode) error {
	// Interrupt any in-flight Connect first so we don't queue behind a
	// 10s WaitForSession. The cancelled connect will exit, release opMu, and run its own cleanup.
	s.cancelMu.Lock()
	if cancel := s.cancelConnect; cancel != nil {
		cancel()
	}
	s.cancelMu.Unlock()

	s.opMu.Lock()
	defer s.opMu.Unlock()

	currentState, _ := s.machine.Get()
	if currentState == state.StateDisconnecting {
		return nil
	}

	// Teardown must finish regardless of the caller's context, or an HTTP
	// abort could leave WireGuard up with no profile left for recovery.
	teardownCtx, teardownCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer teardownCancel()

	profile, hasProfile := s.getCurrentProfile()

	s.machine.Set(state.StateDisconnecting, "stopping wireguard")
	// Warnings are plumbing that failed to tidy itself; the session is gone
	// either way. Only failures — state the user is still living with — fail.
	var cleanupWarnings []string
	var cleanupFailures []string
	profilesToStop := make([]state.Profile, 0, 4)
	seenTunnelNames := make(map[string]struct{}, 4)

	addProfile := func(candidate state.Profile) {
		tunnelName := strings.TrimSpace(candidate.WireGuard.TunnelName)
		if tunnelName == "" {
			return
		}
		key := strings.ToLower(tunnelName)
		if _, seen := seenTunnelNames[key]; seen {
			return
		}
		seenTunnelNames[key] = struct{}{}
		profilesToStop = append(profilesToStop, candidate)
	}

	if hasProfile {
		addProfile(profile)
	}
	for _, running := range s.findRunningWireGuardProfiles(teardownCtx) {
		addProfile(running)
	}

	s.dropTunnelPermit(teardownCtx)
	for _, runningProfile := range profilesToStop {
		if err := s.wg.Stop(teardownCtx, withTransportBypassHosts(runningProfile)); err != nil {
			// The verify pass below decides whether the tunnel actually survived.
			cleanupWarnings = append(cleanupWarnings, fmt.Sprintf("wireguard stop failed for %s: %v", runningProfile.WireGuard.TunnelName, err))
			s.logs.Add(state.LogWarn, state.SourceDaemon, cleanupWarnings[len(cleanupWarnings)-1])
		}
	}

	s.machine.Set(state.StateDisconnecting, "verifying wireguard")
	for _, runningProfile := range profilesToStop {
		status, err := s.wg.Status(teardownCtx, withTransportBypassHosts(runningProfile))
		if err != nil {
			cleanupWarnings = append(cleanupWarnings, fmt.Sprintf("wireguard status check failed for %s: %v", runningProfile.WireGuard.TunnelName, err))
			s.logs.Add(state.LogWarn, state.SourceDaemon, cleanupWarnings[len(cleanupWarnings)-1])
			continue
		}
		if status.Running {
			// Traffic may still be leaving through the tunnel they just tore down.
			cleanupFailures = append(cleanupFailures, fmt.Sprintf("wireguard tunnel %s still running (%s)", runningProfile.WireGuard.TunnelName, status.Detail))
			s.logs.Add(state.LogError, state.SourceDaemon, cleanupFailures[len(cleanupFailures)-1])
		}
	}

	s.machine.Set(state.StateDisconnecting, "stopping transport")
	// Use a short timeout for transport stop — don't let it block disconnect.
	if active := s.activeTransport(); active != nil {
		transportCtx, transportCancel := context.WithTimeout(context.Background(), 4*time.Second)
		if err := active.Stop(transportCtx); err != nil {
			cleanupWarnings = append(cleanupWarnings, fmt.Sprintf("transport stop failed: %v", err))
			s.logs.Add(state.LogWarn, state.SourceDaemon, cleanupWarnings[len(cleanupWarnings)-1])
		}
		transportCancel()
	}
	s.setActiveTransportKind("")

	repairTunnelNames := make([]string, 0, len(profilesToStop))
	for _, p := range profilesToStop {
		if name := strings.TrimSpace(p.WireGuard.TunnelName); name != "" {
			repairTunnelNames = append(repairTunnelNames, name)
		}
	}

	// Always clear profile and kill switch regardless of earlier errors.
	s.clearCurrentProfile(mode == teardownShutdown)
	s.resetRecovery()
	s.resetEndpointRouteRepairs()

	if s.lockRemains() {
		switch mode {
		case teardownShutdown:
			s.logs.Add(state.LogInfo, state.SourceDaemon, "kill switch left armed across daemon exit; the next start reconciles it")
		case teardownLockdown:
			// Lockdown keeps the lock, not the session's permits: the departing server
			// comes out as the dead tunnel's interface did, only the hub stays.
			if err := s.clearSplitPermits(teardownCtx); err != nil {
				cleanupFailures = append(cleanupFailures, fmt.Sprintf("dropping the split-tunnel range permits failed: %v", err))
				s.logs.Add(state.LogError, state.SourceDaemon, cleanupFailures[len(cleanupFailures)-1])
			}
			s.syncDaemonEgress(teardownCtx, nil)
			hubPermits := s.controlPlanePermits(s.storedControlPlaneHosts())
			if err := s.killSwitch.Enable(teardownCtx, hubPermits, false, true); err != nil {
				// Not the shape Lockdown promised: the departing server may
				// still be permitted through.
				cleanupFailures = append(cleanupFailures, fmt.Sprintf("lockdown re-arm after disconnect failed: %v", err))
				s.logs.Add(state.LogError, state.SourceDaemon, cleanupFailures[len(cleanupFailures)-1])
			} else {
				s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("kill switch retained (lockdown mode), narrowed to control-plane hosts %v", hubPermits))
			}
		default:
			s.machine.Set(state.StateDisconnecting, "clearing kill switch")
			ksCtx, ksCancel := context.WithTimeout(context.Background(), 3*time.Second)
			if err := s.killSwitch.Clear(ksCtx); err != nil {
				// Leaves the host with no internet at all.
				cleanupFailures = append(cleanupFailures, fmt.Sprintf("kill switch clear failed: %v", err))
				s.logs.Add(state.LogError, state.SourceDaemon, cleanupFailures[len(cleanupFailures)-1])
				// The lock stays up, so at least it must not keep the session's ranges open.
				_ = s.clearSplitPermits(teardownCtx)
			} else {
				s.logs.Add(state.LogInfo, state.SourceDaemon, "kill switch cleared")
			}
			ksCancel()
		}
	} else if mode != teardownShutdown {
		// An idle switch only records them, but the next arm would install what it holds.
		_ = s.clearSplitPermits(teardownCtx)
	}
	s.resetAppliedSplit()

	// Always transition to disconnected, even with partial cleanup failures.
	s.machine.Set(state.StateDisconnected, "idle")
	s.startNetworkRepair(repairTunnelNames)
	if len(cleanupWarnings) > 0 {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("disconnect completed with warnings: %s", strings.Join(cleanupWarnings, "; ")))
	}
	if len(cleanupFailures) > 0 {
		detail := strings.Join(cleanupFailures, "; ")
		s.logs.Add(state.LogError, state.SourceDaemon, fmt.Sprintf("disconnect incomplete: %s", detail))
		return fmt.Errorf("%w: %s", ErrDisconnectIncomplete, detail)
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "disconnect flow completed")
	return nil
}

// networkRepairTimeout bounds the background post-disconnect repair; renews
// can block on DHCP, and nothing user-visible waits on this anymore.
const networkRepairTimeout = 45 * time.Second

// startNetworkRepair runs the post-disconnect route/DNS cleanup in the
// background: the user is already disconnected, only the host's plumbing waits.
func (s *Service) startNetworkRepair(tunnelNames []string) {
	if s.networkRepair == nil || len(tunnelNames) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), networkRepairTimeout)
	s.repairMu.Lock()
	if s.repairCancel != nil {
		s.repairCancel()
	}
	s.repairCancel = cancel
	s.repairNames = tunnelNames
	s.repairSeq++
	seq := s.repairSeq
	s.repairMu.Unlock()

	go func() {
		defer cancel()
		actions, err := s.networkRepair(ctx, tunnelNames)
		s.repairMu.Lock()
		if s.repairSeq == seq {
			s.repairCancel = nil
			s.repairNames = nil
		}
		s.repairMu.Unlock()
		for _, action := range actions {
			s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("post-disconnect repair: %s", action))
		}
		// A deliberate cancel (new connect superseding this repair) is quiet; a
		// genuine failure or the 45s deadline expiring is worth a warning.
		if err != nil && !errors.Is(ctx.Err(), context.Canceled) {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("post-disconnect network repair failed: %v", err))
		}
	}()
}

// cancelNetworkRepair aborts any in-flight background repair so it can't renew
// adapters under a fresh tunnel; returns its tunnel names for a later restart.
func (s *Service) cancelNetworkRepair() []string {
	s.repairMu.Lock()
	defer s.repairMu.Unlock()
	if s.repairCancel == nil {
		return nil
	}
	s.repairCancel()
	s.repairCancel = nil
	names := s.repairNames
	s.repairNames = nil
	return names
}

func (s *Service) Status(ctx context.Context) state.StatusResponse {
	stateValue, detail := s.machine.Get()

	s.activeMu.RLock()
	activeKind := s.activeTransportKind
	connectingKind := s.connectingTransportKind
	s.activeMu.RUnlock()

	cloakStatus := s.cloak.Status()
	naiveStatus := s.naive.Status()
	realityStatus := s.reality.Status()
	hysteria2Status := s.hysteria2.Status()
	shadowsocksStatus := s.shadowsocks.Status()
	anytlsStatus := s.anytls.Status()
	tuicStatus := s.tuic.Status()
	tectonicStatus := s.tectonic.Status()
	cdnStatus := s.cdn.Status()
	cdnwsStatus := s.cdnws.Status()
	wssStatus := s.wss.Status()
	snowflakeStatus := s.snowflake.Status()

	wgStatus := state.WireGuardStatus{Running: false, Detail: "not connected"}
	profileID := ""
	if profile, ok := s.getCurrentProfile(); ok {
		profileID = profile.ID
		if activeKind == "cloak" {
			cloakStatus = s.cloakStatusForProfile(ctx, profile)
		}

		result, err := s.wg.Status(ctx, profile.WireGuard)
		if err != nil {
			wgStatus = state.WireGuardStatus{Running: false, Detail: "status check failed"}
		} else {
			wgStatus = result
		}
		// The key is write-only over the UAPI; the config is what still knows.
		wgStatus.PostQuantum = wg.HasPresharedKey(profile.WireGuard.ConfigText)
	}

	return state.StatusResponse{
		State:               stateValue,
		Detail:              detail,
		ProfileID:           profileID,
		ActiveTransport:     activeKind,
		ConnectingTransport: connectingKind,
		Cloak:               cloakStatus,
		Naive:               naiveStatus,
		Reality:             realityStatus,
		Hysteria2:           hysteria2Status,
		Shadowsocks:         shadowsocksStatus,
		AnyTLS:              anytlsStatus,
		TUIC:                tuicStatus,
		Tectonic:            tectonicStatus,
		CDN:                 cdnStatus,
		CDNWS:               cdnwsStatus,
		WSS:                 wssStatus,
		Snowflake:           snowflakeStatus,
		WireGuard:           wgStatus,
		KillSwitchActive:    s.killSwitch.Active(),
		Reconnecting:        s.recoveryPending(),
		TransportsExhausted: s.transportsAreExhausted(),
		Offline:             offlineForState(stateValue, s.offlineNow()),
		SplitTunnel:         s.splitTunnelStatus(),
		TailscaleDNS:        stateValue == state.StateConnected && s.tailscaleDNSOn.Load(),
		StartedAt:           state.ProcessStartedAt,
		Build:               state.Build(),
	}
}

// offlineForState hides "no internet" only mid-teardown: DISCONNECTING is a
// transient the user asked for, everywhere else they should see the outage.
func offlineForState(current state.DaemonState, hostOffline bool) bool {
	if !hostOffline {
		return false
	}
	switch current {
	case state.StateConnected, state.StateConnecting, state.StateError, state.StateDisconnected:
		return true
	default:
		return false
	}
}

func (s *Service) Logs(since int64) []state.LogEntry {
	return s.logs.Since(since)
}

// FileLogs returns the on-disk log tail. The ring dies with the process, so the
// file is the only source for what happened before this boot.
func (s *Service) FileLogs(maxBytes int64) ([]state.LogEntry, error) {
	path, err := platform.LogPath()
	if err != nil {
		return nil, err
	}
	return state.TailEntries(path, maxBytes)
}

// CrashLog returns the daemon's raw stderr, where a panic or fatal fault lands.
func (s *Service) CrashLog(maxBytes int64) (string, error) {
	path, err := platform.CrashLogPath()
	if err != nil {
		return "", err
	}
	return state.TailText(path, maxBytes)
}

func (s *Service) Config() state.Config {
	return s.config.Get()
}

func (s *Service) UpdateConfig(cfg state.Config) error {
	// A client that timed out mid-switch restores its pre-switch snapshot; the
	// profile the session runs on stays until the session ends.
	if live, ok := s.getCurrentProfile(); ok && !hasProfileID(cfg.Profiles, live.ID) {
		kept := live
		if stored, found := s.config.FindProfile(live.ID); found {
			kept = stored
		}
		cfg.Profiles = append(cfg.Profiles, kept)
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("config update dropped the live profile %s; keeping it while the session runs", live.ID))
	}
	if err := s.config.Set(cfg); err != nil {
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "config updated")
	if current, _ := s.machine.Get(); current == state.StateConnected {
		s.prefetchProfileHosts()
	}
	return nil
}

// prefetchProfileHosts warms the lookup cache for every server's hosts, so no switch waits on DNS.
// Only call it with a tunnel up: unprompted lookups of them all would show on the network's resolver.
func (s *Service) prefetchProfileHosts() {
	for _, profile := range s.config.Get().Profiles {
		platform.PrefetchHosts(withTransportBypassHosts(profile).BypassHosts)
		// No longer routed, but the lock still resolves them; warm them while the tunnel carries the lookup.
		platform.PrefetchHosts(daemonEgressHosts(profile))
	}
}

// healthTickInterval is how often the health loop samples the live session.
const healthTickInterval = 3 * time.Second

// suspendGapThreshold is how far behind schedule a health tick must land before
// it is read as "the host was asleep" rather than "the host was busy".
const suspendGapThreshold = 30 * time.Second

// resumeSettleGrace is how long health checks pause after a detected resume.
// The tunnel is almost certainly dead, but the host's interfaces and routes come back over several seconds.
const resumeSettleGrace = 15 * time.Second

// defaultRecoveryDelays is the backoff between attempts to rebuild a session
// that dropped on its own.
var defaultRecoveryDelays = []time.Duration{
	2 * time.Second,
	5 * time.Second,
	10 * time.Second,
	20 * time.Second,
	30 * time.Second,
	60 * time.Second,
}

func (s *Service) healthLoop(ctx context.Context) {
	ticker := time.NewTicker(healthTickInterval)
	defer ticker.Stop()

	gaps := newSuspendGapTracker(time.Now())
	for {
		kicked := false
		select {
		case <-ctx.Done():
			return
		case <-s.healthKick:
			kicked = true
		case <-ticker.C:
		}
		if gap, slept := gaps.tick(time.Now()); slept {
			s.onHealthGap(ctx, gap, kicked)
		}
		s.healthBusy.Store(true)
		s.runHealthCheck(ctx)
		// After the check, so a retried range apply never races recovery for opMu.
		s.splitTick()
		s.tailscaleDNSTick(time.Now())
		s.healthBusy.Store(false)
		gaps = gaps.checkDone(time.Now())
	}
}

// watchLock looks after the lock while the health loop can't: rebuilding a session keeps that busy
// for as long as it takes, and the network change behind it is also when other programs reload
// the firewall.
func (s *Service) watchLock(ctx context.Context) {
	ticker := time.NewTicker(healthTickInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.lockTick(ctx)
		}
	}
}

func (s *Service) lockTick(ctx context.Context) {
	if s.healthBusy.Load() {
		s.reassertKillSwitch(ctx)
	}
}

// onHealthGap handles a sleep read off the health loop's schedule. A kick means the network's
// return woke the loop ahead of its ticker, so there is nothing to wait for and the check goes
// ahead; Tectonic alone is told, as that check will not find its lanes dead for a while.
func (s *Service) onHealthGap(ctx context.Context, gap time.Duration, kicked bool) {
	if kicked {
		s.moveTectonicAfterSleep(ctx)
		return
	}
	s.onSystemResume(ctx, fmt.Sprintf("health check gap of %s", gap.Round(time.Second)))
}

// suspendGapTracker reads host sleep off the health loop's schedule: the gap
// from one check ending to the next tick, so a check that ran long is not sleep.
type suspendGapTracker struct {
	lastCheckEnd time.Time
}

func newSuspendGapTracker(now time.Time) suspendGapTracker {
	return suspendGapTracker{lastCheckEnd: now}
}

// tick reports how long the loop was idle and whether that reads as a suspend.
func (t suspendGapTracker) tick(now time.Time) (time.Duration, bool) {
	// Wall clock, not monotonic: on darwin/linux the monotonic clock pauses
	// during suspend, so a monotonic diff never sees the gap.
	gap := now.Round(0).Sub(t.lastCheckEnd.Round(0))
	return gap, gap > suspendGapThreshold
}

// checkDone restarts the idle clock once a check returns, however long it ran.
func (t suspendGapTracker) checkDone(now time.Time) suspendGapTracker {
	return suspendGapTracker{lastCheckEnd: now}
}

// resumeFreshWindow is how long after a resume a single failed probe round is enough
// to rebuild: the host just woke, so the usual two-round debounce only delays the inevitable.
const resumeFreshWindow = 90 * time.Second

// resumeDedupeWindow collapses the burst of notifications one wake produces
// (RESUMEAUTOMATIC, RESUMESUSPEND, and the health loop's own gap detection).
const resumeDedupeWindow = 10 * time.Second

// watchSystemEvents feeds host resume and network-change signals into the
// recovery logic, replacing timer guesses with the OS's own notifications.
func (s *Service) watchSystemEvents(ctx context.Context) {
	if s.systemEvents == nil {
		return
	}
	events, err := s.systemEvents(ctx)
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("system event notifications unavailable; falling back to timers: %v", err))
		return
	}
	if events == nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-events:
			if !ok {
				return
			}
			switch event {
			case platform.SystemEventResumed:
				s.onSystemResume(ctx, "host resume notification")
			case platform.SystemEventNetworkChanged:
				s.onNetworkChanged()
			}
		}
	}
}

// onSystemResume prepares recovery for the network the host is waking into:
// rebind sockets, hold health checks until interfaces return, then re-probe.
func (s *Service) onSystemResume(ctx context.Context, cause string) {
	s.splitNetworkChanged()
	s.recoveryMu.Lock()
	now := time.Now()
	if now.Sub(s.resumeNotedAt) < resumeDedupeWindow {
		s.recoveryMu.Unlock()
		return
	}
	s.resumeNotedAt = now
	s.resumeFreshUntil = now.Add(resumeFreshWindow)
	s.healthHoldUntil = now.Add(resumeSettleGrace)
	s.recoveryAttempts = 0
	s.recoveryNextAt = time.Time{}
	// Rounds that failed while the host was asleep say nothing about the
	// network it woke up on, and a pre-sleep rebuild cooldown protects nothing.
	s.dnsProbeFailures = 0
	s.dnsProbeQuietUntil = time.Time{}
	s.dnsProbeNextAt = s.healthHoldUntil
	s.recoveryMu.Unlock()

	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf(
		"resume detected (%s); letting the network settle before checking the tunnel", cause))
	if rebinder, ok := s.wg.(wgSocketRebinder); ok {
		if rebound := rebinder.RebindDeviceSockets(ctx); rebound > 0 {
			s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("rebound %d wireguard device socket(s) after resume", rebound))
		}
	}
	s.moveTectonicAfterSleep(ctx)
}

// moveTectonicAfterSleep tells Tectonic its lanes died while the host slept: the session moves onto
// new ones now if there is a network to dial from, and otherwise once onNetworkChanged reports one.
func (s *Service) moveTectonicAfterSleep(ctx context.Context) {
	if s.tectonic == nil {
		return
	}
	s.tectonic.HostSlept()
	if s.networkLooksUsable() && !s.noPhysicalRoute() {
		s.setTectonicNetwork(ctx, s.currentNetworkKey())
	}
}

// setTectonicNetwork tells Tectonic the network it is on, which can have it dial at once. Its
// direct lanes go by the node's bypass route, and the OS may have dropped that along with the
// link, so the route goes back first: a dial before it would go into the tunnel and hang there.
func (s *Service) setTectonicNetwork(ctx context.Context, network string) {
	if s.activeTransportKindSnapshot() == "tectonic" {
		if profile, ok := s.getCurrentProfile(); ok {
			s.ensureEndpointRoutes(ctx, profile)
		}
	}
	s.tectonic.SetNetwork(network)
}

// onNetworkChanged reacts to the host's connectivity moving: once the network
// fingerprint says there is something to dial from, waiting out timers only delays recovery.
func (s *Service) onNetworkChanged() {
	// First, ahead of the early return: a network that just went is a change too.
	s.splitNetworkChanged()
	if !s.networkLooksUsable() || s.noPhysicalRoute() {
		// The network the retry was booked on is gone, so its return is a real change.
		s.recoveryMu.Lock()
		s.recoveryNetwork = ""
		changed := s.lastNetSig != "down"
		s.lastNetSig = "down"
		s.recoveryMu.Unlock()
		if s.tectonic != nil {
			s.tectonic.NetworkLost()
		}
		if changed {
			s.logs.Add(state.LogInfo, state.SourceDaemon, "network changed: no usable default route (link down)")
		}
		return
	}
	iface, addr := s.defaultRouteDescription()
	network := s.currentNetworkKey()
	s.recoveryMu.Lock()
	now := time.Now()
	if now.Before(s.healthHoldUntil) {
		s.healthHoldUntil = now
	}
	if now.Before(s.recoveryNextAt) && (network == "" || network != s.recoveryNetwork) {
		s.recoveryNextAt = time.Time{}
	}
	if now.Before(s.dnsProbeNextAt) {
		s.dnsProbeNextAt = time.Time{}
	}
	// The link is back: drop the offline hold so the health kick below retries
	// transport recovery now instead of waiting out the backoff window.
	s.offlineHoldUntil = time.Time{}
	s.upstreamProbeAt = time.Time{}
	s.netChangeGen++
	sig := iface + "|" + addr
	changed := sig != s.lastNetSig
	s.lastNetSig = sig
	s.recoveryMu.Unlock()
	// Tectonic outlives a network change, so it is told: it moves onto lanes opened from
	// the new network, or the one that is back, now, not once the old ones have failed.
	if s.tectonic != nil {
		s.setTectonicNetwork(context.Background(), network)
	}
	// Log only a real move, so the ring's timestamps measure how fast the default
	// route flaps — the number that decides whether any handshake can finish.
	if changed {
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf(
			"network changed: default route now via %s %s", iface, addr))
	}
	s.kickHealthCheck()
}

// defaultRouteDescription names the interface and address carrying the default
// route, for the network-change log. It never fails: an unknown route still logs.
func (s *Service) defaultRouteDescription() (iface, addr string) {
	if s.physicalRoute == nil {
		return "unknown", ""
	}
	name, address, err := s.physicalRoute()
	if err != nil {
		return "unknown", ""
	}
	return name, address
}

// noPhysicalRoute is a definite "nothing to dial from". Windows' hint can still say
// online off our own kept adapter after the uplink went, so it can't decide this alone.
func (s *Service) noPhysicalRoute() bool {
	if s.physicalRoute == nil {
		return false
	}
	_, _, err := s.physicalRoute()
	return errors.Is(err, platform.ErrNoDefaultRoute)
}

// kickHealthCheck asks the health loop to run now; a kick already pending is
// enough, so this never blocks.
func (s *Service) kickHealthCheck() {
	if s.healthKick == nil {
		return
	}
	select {
	case s.healthKick <- struct{}{}:
	default:
	}
}

// reassertKillSwitch restores an armed lock that another tool removed.
func (s *Service) reassertKillSwitch(ctx context.Context) {
	reasserter, ok := s.killSwitch.(platform.Reasserter)
	if !ok {
		return
	}
	restored, err := reasserter.Reassert(ctx)
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch: its rules are gone and could not be restored: %v", err))
		return
	}
	if restored {
		s.logs.Add(state.LogWarn, state.SourceDaemon, "kill switch: its rules had been removed or overruled; restored them")
	}
}

func (s *Service) runHealthCheck(ctx context.Context) {
	// Ahead of every hold, and for an idle Lockdown lock too.
	s.reassertKillSwitch(ctx)
	if follower, ok := s.killSwitch.(platform.TailscaleFollower); ok {
		follower.FollowTailscale()
	}
	if s.healthHeld() {
		return
	}
	if s.tickUpstreamHold(ctx) {
		return
	}

	currentState, _ := s.machine.Get()
	if currentState == state.StateError {
		s.retryDroppedSession(ctx)
		return
	}
	if currentState != state.StateConnected {
		return
	}

	profile, ok := s.getCurrentProfile()
	if !ok {
		s.setErrorFromHealthCheck("health check failed: missing active profile")
		return
	}

	s.activeMu.RLock()
	activeKind := s.activeTransportKind
	s.activeMu.RUnlock()

	transportRunning := false
	switch activeKind {
	case "cloak":
		transportRunning = s.cloakStatusForProfile(ctx, profile).Running
	case "naive":
		transportRunning = s.naive.Status().Running
	case "reality":
		transportRunning = s.reality.Status().Running
	case "hysteria2":
		transportRunning = s.hysteria2.Status().Running
	case "shadowsocks":
		transportRunning = s.shadowsocks.Status().Running
	case "anytls":
		transportRunning = s.anytls.Status().Running
	case "tuic":
		transportRunning = s.tuic.Status().Running
	case "tectonic":
		transportRunning = s.tectonic.Status().Running
	case "cdn":
		transportRunning = s.cdn.Status().Running
	case "cdnws":
		transportRunning = s.cdnws.Status().Running
	case "wss":
		transportRunning = s.wss.Status().Running
	case "snowflake":
		transportRunning = s.snowflake.Status().Running
	case transportKindWireGuard:
		// No transport process to be up; the WireGuard checks below are the whole
		// health picture for a direct session.
		transportRunning = true
	}

	if !transportRunning {
		// No route out: park in a stable offline hold instead of restarting the
		// transport every tick and flip-flopping the state through ERROR. This is the churn a link drop caused.
		if s.offlineHoldActive() {
			return
		}
		netGen, startKey := s.networkChangeGen(), s.currentNetworkKey()
		if err := s.recoverActiveTransport(ctx, profile, activeKind); err != nil {
			// Whoever holds opMu owns the session right now; the next tick re-checks.
			if errors.Is(err, errRebuildBusy) {
				return
			}
			if hostNetworkUnreachable(err) || s.hostOffline() {
				armed := s.enterOfflineHold(netGen, startKey)
				s.logs.Add(state.LogWarn, state.SourceDaemon, offlineHoldNote(armed, activeKind))
				return
			}
			s.clearOfflineHold()
			s.setErrorFromHealthCheck(fmt.Sprintf("health check failed: %s transport is not running and restart failed: %v", activeKind, err))
			return
		}
		s.clearOfflineHold()
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("health check recovered %s transport", activeKind))
	}

	wgStatus, err := s.wg.Status(ctx, profile.WireGuard)
	if err != nil {
		s.setErrorFromHealthCheck(fmt.Sprintf("health check failed: wireguard status error: %v", err))
		return
	}
	if !wgStatus.Running {
		s.setErrorFromHealthCheck(fmt.Sprintf("health check failed: wireguard tunnel is down (%s)", wgStatus.Detail))
		return
	}
	// Checked before the silence detector because a lost bypass route is one of
	// the things that silences a tunnel, and re-pinning it is far cheaper than the rebuild below.
	routeRepaired := s.ensureEndpointRoutes(ctx, profile)

	// A stale handshake is a hint, never the verdict: WireGuard's counters say
	// nothing about whether the tunnel still carries traffic.
	if !routeRepaired && s.wireGuardHandshakeStale(wgStatus) {
		age := time.Since(time.Unix(wgStatus.LastHandshakeUnix, 0)).Round(time.Second)
		if !s.canProveDataPath(profile) {
			// Same reasoning as escalateDeadDataPath: with no host network the
			// rebuild fails everywhere and reads as exhaustion to the app.
			if !s.networkLooksUsable() {
				s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf(
					"wireguard tunnel is silent (no handshake for %s), but the host has no network to rebuild on; waiting for it", age))
				return
			}
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("wireguard tunnel is silent (no handshake for %s); rebuilding session", age))
			s.attemptSessionRebuild(ctx, profile, fmt.Sprintf("wireguard tunnel is silent (no handshake for %s)", age))
			return
		}
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("no wireguard handshake for %s; testing the tunnel now", age))
		s.probeDataPathNow()
	}

	if !s.killSwitch.Active() {
		s.setErrorFromHealthCheck("health check failed: kill switch was cleared unexpectedly")
		return
	}

	// A route that was just re-pinned has not had a round trip on it yet, so
	// probing now would judge the session on the path it no longer uses.
	if routeRepaired {
		return
	}

	// Everything above says the session is up; these two ask whether it still
	// works — whether the host still resolves through it, and whether the tunnel still carries anything.
	s.ensureTunnelDNS(ctx, profile)

	if s.dataPathIsDead(ctx, profile) {
		s.escalateDeadDataPath(ctx, profile, activeKind)
		return
	}

	s.resetRecovery()
}

// escalateDeadDataPath rebuilds a session whose tunnel stopped carrying traffic
// through the whole cascade, led by the transport that died (see noteDeadTransport).
func (s *Service) escalateDeadDataPath(ctx context.Context, profile state.Profile, activeKind string) {
	// A tunnel with no host network under it is not a blocked transport; a
	// cascade dialled now fails everywhere and reads as exhaustion to the app.
	if !s.networkLooksUsable() {
		s.deferDataPathRebuild()
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf(
			"%s tunnel stopped carrying traffic, but the host has no network to rebuild on; waiting for it", activeKind))
		return
	}
	// Asked before the transport is marked dead: a silent network is not its fault.
	if s.holdForSilentNetwork(ctx, profile, fmt.Sprintf("%s tunnel stopped carrying traffic", activeKind)) {
		s.deferDataPathRebuild()
		return
	}
	if s.sessionMoved(profile) {
		return
	}
	s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf(
		"%s tunnel stopped carrying traffic; %s", activeKind, s.noteDeadForCascade(activeKind)))
	s.attemptSessionRebuild(ctx, profile, "tunnel stopped carrying traffic")
}

// noteDeadForCascade marks kind for the next cascade as a dead data path does
// (redialled first, demoted if it keeps dying) and says what happens next.
func (s *Service) noteDeadForCascade(kind string) string {
	next := "reconnecting it"
	if kind == "" {
		return next
	}
	if preferred := s.getSessionOpts().PreferredTransport; preferred == "" || preferred == "auto" {
		next = "redialling it before the other transports"
		if s.noteDeadTransport(kind) {
			next = fmt.Sprintf("it died again within %s, so trying every other transport first", transportFlapWindow)
		}
	}
	return next
}

// transportFlapWindow: a transport that dies again this soon after a redial is being
// killed under load (DPI), not stalling on a lossy path, so it goes to the back.
const transportFlapWindow = 10 * time.Minute

// noteDeadTransport sets the next cascade's lead for kind and reports whether it is demoted.
func (s *Service) noteDeadTransport(kind string) (demote bool) {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	now := time.Now()
	demote = kind == s.lastDeadKind && now.Sub(s.lastDeadAt) < transportFlapWindow
	s.recoveryLead = cascadeLead{kind: kind, demote: demote}
	if demote {
		// Settled either way: if the cascade lands back here, nothing else gets through.
		s.lastDeadKind, s.lastDeadAt = "", time.Time{}
		return true
	}
	s.lastDeadKind, s.lastDeadAt = kind, now
	// A redial that DPI kills again must be caught at probe cadence, not after the cooldown.
	s.dnsProbeQuietUntil = time.Time{}
	return false
}

// probeDataPathNow brings the next probe round forward to this tick.
func (s *Service) probeDataPathNow() {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.dnsProbeNextAt = time.Time{}
}

// setTransportsExhausted records whether the cascade ran out on this server, so
// Status can tell the app to rotate.
func (s *Service) setTransportsExhausted(exhausted bool) {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.transportsExhausted = exhausted
}

// hostNetworkUnreachable reports whether a failed cascade ran into the host
// having no route out (a NIC mid-resume), rather than every transport being blocked.
func hostNetworkUnreachable(err error) bool {
	if err == nil {
		return false
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		for _, inner := range multi.Unwrap() {
			if hostNetworkUnreachable(inner) {
				return true
			}
		}
		return false
	}
	if errors.Is(err, errDataPathGate) {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{"unreachable network", "unreachable host", "network is unreachable", "no route to host", "network is down", "dead network"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

func (s *Service) transportsAreExhausted() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return s.transportsExhausted
}

// retryDroppedSession keeps rebuilding a session that dropped on its own until
// it comes back. Without it a single failed rebuild is terminal: the health check stops at StateError.
func (s *Service) retryDroppedSession(ctx context.Context) {
	profile, ok := s.getCurrentProfile()
	if !ok {
		return
	}
	// No internet at all (wifi/ethernet physically down): hold. Don't rebuild into a dead
	// network, and don't let a still-recent handshake flip this to a transient CONNECTED.
	if s.offlineHoldActive() || s.hostOffline() {
		return
	}
	// Not every error means a broken tunnel — a refused Connect stamps one on a session
	// still carrying traffic. A live, fail-closed session just gets its state back.
	if s.sessionIsHealthy(ctx, profile) {
		if s.machine.CompareAndSet([]state.DaemonState{state.StateError}, state.StateConnected, "tunnel active") {
			s.logs.Add(state.LogInfo, state.SourceDaemon, "tunnel is still handshaking; clearing the error state")
		}
		s.resetRecovery()
		return
	}
	// Nothing to dial out of yet (still resuming, WiFi not re-associated). That
	// is a wait, not a failed attempt — it must not push the backoff out.
	if !s.networkLooksUsable() {
		return
	}
	if !s.recoveryDue() {
		return
	}
	s.attemptSessionRebuild(ctx, profile, "connection lost")
}

// attemptSessionRebuild runs one rebuild and books the result against the retry
// schedule; ran is false only when another operation held opMu and nothing ran.
func (s *Service) attemptSessionRebuild(ctx context.Context, profile state.Profile, cause string) (ran bool) {
	s.setTransportsExhausted(false)
	err := s.rebuildSilentSession(ctx, profile)
	if errors.Is(err, errRebuildBusy) {
		// A real operation (or an overlapping rebuild) already owns opMu;
		// this tick simply didn't get to run, which must not burn a retry attempt or push the backoff out.
		return false
	}
	ran = true
	// Cancelled means a user operation took over and owns the state from here;
	// booking it would stamp a stale error over that operation.
	if errors.Is(err, context.Canceled) {
		return
	}
	// No route out is a wait, not a failed attempt: bring-up already parked the
	// session in the offline hold, and backoff here would only delay the reconnect.
	if errors.Is(err, ErrHostOffline) {
		return
	}
	if s.holdIfNetworkSilent(ctx, profile, err) {
		return
	}
	// Exhaustion is the app's cue to rotate servers; a cascade that ran into a
	// dead host network says nothing about this server.
	s.setTransportsExhausted(errors.Is(err, ErrTransportExhausted) && !hostNetworkUnreachable(err))

	attempt := s.beginRecoveryAttempt()
	if attempt > 1 {
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("reconnecting dropped session (attempt %d)", attempt))
	}

	if err != nil {
		delay := s.scheduleNextRecovery(attempt)
		detail := fmt.Sprintf("%s and reconnect attempt %d failed: %v; retrying in %s", cause, attempt, err, delay)
		// A Disconnect can land mid-rebuild and interrupt it; CompareAndSet
		// only stamps Error over Connected/Error.
		if !s.machine.CompareAndSet([]state.DaemonState{state.StateConnected, state.StateError}, state.StateError, detail) {
			s.resetRecovery()
			return
		}
		s.logs.Add(state.LogError, state.SourceDaemon, detail)
		return
	}

	if attempt > 1 {
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("session recovered after %d reconnect attempts", attempt))
	}
	s.resetRecovery()
	return ran
}

// sessionIsHealthy reports whether the session is in fact carrying traffic fail-closed:
// interface up, newest handshake inside the stale window, kill switch still armed.
func (s *Service) sessionIsHealthy(ctx context.Context, profile state.Profile) bool {
	if !s.killSwitch.Active() {
		return false
	}
	// A device kept through a failed rebuild has no transport behind it.
	if s.activeTransportKindSnapshot() == "" {
		return false
	}
	status, err := s.wg.Status(ctx, profile.WireGuard)
	if err != nil || !status.Running || status.LastHandshakeUnix <= 0 {
		return false
	}
	return !s.wireGuardHandshakeStale(status)
}

// networkLooksUsable reports whether the host has a path to dial out on. It
// prefers the OS's connectivity verdict over an interface scan; unknown counts as usable.
func (s *Service) networkLooksUsable() bool {
	if online, known := s.hostVerdict(); known {
		return online
	}
	if s.networkKey == nil {
		return true
	}
	return s.networkKey() != ""
}

// hostOffline reports a confident "no internet" from the OS. An unknown verdict
// counts as online, so a platform that can't tell never shows "no internet".
func (s *Service) hostOffline() bool {
	online, known := s.hostVerdict()
	return known && !online
}

// hostVerdict is the OS's connectivity verdict, except behind an armed kill switch:
// the OS proves internet by probing, which the lock blocks, so the route table decides instead.
func (s *Service) hostVerdict() (online bool, known bool) {
	if s.hostInternet == nil {
		return false, false
	}
	online, known = s.hostInternet()
	if !known || online || s.physicalRoute == nil || !s.killSwitch.Active() {
		return online, known
	}
	_, _, err := s.physicalRoute()
	switch {
	case err == nil:
		return true, true
	case errors.Is(err, platform.ErrNoDefaultRoute):
		return false, true
	}
	return false, false
}

// offlineHoldInterval is how long transport recovery backs off after a dial
// that had no route out, so an outage parks instead of hammering restart.
const offlineHoldInterval = 12 * time.Second

// enterOfflineHold marks the host offline after an attempt that began at netGen on startKey.
// Our own route writes fire network events too, so only a moved physical network skips the hold.
func (s *Service) enterOfflineHold(netGen uint64, startKey string) (armed bool) {
	key := s.currentNetworkKey()
	s.recoveryMu.Lock()
	s.offlineHeld = true
	moved := s.netChangeGen != netGen && key != "" && key != startKey
	armed = !moved
	if armed {
		s.offlineHoldUntil = time.Now().Add(offlineHoldInterval)
	}
	s.recoveryMu.Unlock()
	if !armed {
		s.kickHealthCheck()
	}
	return armed
}

// offlineHoldNote is the one log line for a dial that found no route, saying
// what enterOfflineHold did about it.
func offlineHoldNote(armed bool, what string) string {
	if armed {
		return fmt.Sprintf("no route to the network; holding %s until it returns", what)
	}
	return fmt.Sprintf("no route to the network, but it changed during the attempt; retrying %s now", what)
}

func (s *Service) networkChangeGen() uint64 {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return s.netChangeGen
}

func (s *Service) offlineHoldActive() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return time.Now().Before(s.offlineHoldUntil)
}

func (s *Service) clearOfflineHold() {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.offlineHoldUntil = time.Time{}
	s.offlineHeld = false
}

// offlineNow reports "no internet" from the dial and silent-network holds, or the
// OS oracle, which lags: it downgrades only once its own probes finally time out.
func (s *Service) offlineNow() bool {
	s.recoveryMu.Lock()
	held := s.offlineHeld || s.upstreamHoldProfile != ""
	s.recoveryMu.Unlock()
	return held || s.hostOffline()
}

func (s *Service) beginRecoveryAttempt() int {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.recoveryAttempts++
	return s.recoveryAttempts
}

// scheduleNextRecovery books the next attempt after a failure and reports the
// wait, so the error detail can say when the daemon will try again.
func (s *Service) scheduleNextRecovery(attempt int) time.Duration {
	network := s.currentNetworkKey()
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()

	delays := s.recoveryDelays
	if len(delays) == 0 {
		delays = defaultRecoveryDelays
	}
	index := min(max(attempt-1, 0), len(delays)-1)
	delay := delays[index]
	s.recoveryNextAt = time.Now().Add(delay)
	s.recoveryNetwork = network
	return delay
}

func (s *Service) recoveryDue() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return !time.Now().Before(s.recoveryNextAt)
}

// recoveryPending reports whether a dropped session is mid-recovery: at least
// one rebuild has been tried and the loop has not given the session back yet.
func (s *Service) recoveryPending() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return s.recoveryAttempts > 0
}

func (s *Service) resetRecovery() {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.recoveryAttempts = 0
	s.recoveryNextAt = time.Time{}
	s.offlineHoldUntil = time.Time{}
	s.offlineHeld = false
	s.clearUpstreamHoldLocked()
}

// holdHealthChecks pauses health evaluation for d and clears any backoff, so
// the first attempt after a resume is immediate once the pause expires.
func (s *Service) holdHealthChecks(d time.Duration) {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.healthHoldUntil = time.Now().Add(d)
	s.recoveryAttempts = 0
	s.recoveryNextAt = time.Time{}
	// Rounds that failed while the host was asleep say nothing about the network
	// it woke up on, and the first probe should land after it has settled.
	s.dnsProbeFailures = 0
	s.dnsProbeNextAt = time.Now().Add(d + nextDNSProbeDelay())
}

func (s *Service) healthHeld() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return time.Now().Before(s.healthHoldUntil)
}

// wireGuardHandshakeStaleAfter is how long a Connected tunnel may go without a
// completed handshake before it is treated as dead. WireGuard rekeys well inside this on a live link.
const wireGuardHandshakeStaleAfter = 180 * time.Second

// wireGuardHandshakeStale reports whether a Connected tunnel has gone silent:
// it handshaked at least once (so this isn't a still-connecting tunnel.
func (s *Service) wireGuardHandshakeStale(status state.WireGuardStatus) bool {
	if status.LastHandshakeUnix <= 0 {
		return false
	}
	return time.Since(time.Unix(status.LastHandshakeUnix, 0)) > wireGuardHandshakeStaleAfter
}

// rebuildSilentSession restarts the transport and WireGuard in place after the
// tunnel has gone silent.
func (s *Service) rebuildSilentSession(ctx context.Context, profile state.Profile) error {
	// Claimed before TryLock: Disconnect cancels first and only then takes opMu,
	// so a cancel that appears after TryLock is invisible to it.
	rebuildCtx, cancel := context.WithCancel(ctx)
	clearCancel := s.claimRecoveryCancel(cancel)
	if clearCancel == nil {
		cancel()
		return errRebuildBusy
	}

	if !s.opMu.TryLock() {
		cancel()
		clearCancel()
		return errRebuildBusy
	}
	defer s.kickSplitReconcileIfPending()
	defer s.opMu.Unlock()
	defer clearCancel()
	defer cancel()
	ctx = withHandshakeBudget(rebuildCtx, rebuildHandshakeTimeout)

	if currentState, _ := s.machine.Get(); currentState != state.StateConnected && currentState != state.StateError {
		return errors.New("state changed")
	}

	// Bring up from the stored profile, not the live copy: bring-up mutates the
	// live copy's transport LocalPort to whatever port the bridge bound.
	live := profile
	if stored, found := s.config.FindProfile(profile.ID); found {
		profile = stored
	}

	opts := s.getSessionOpts()
	wireGuardProfile, err := wireGuardProfileFor(profile, opts.AllowLAN, s.splitCIDRsFor(profile, opts.AllowLAN))
	if err != nil {
		return fmt.Errorf("allow-lan config transform failed: %w", err)
	}

	// Bring-up assumes the kill switch is already armed — true across a rebuild of a
	// live session, but not when a resume has taken the WFP session out from under us.
	s.syncDaemonEgress(ctx, daemonEgressHosts(profile))
	s.reassertKillSwitch(ctx)
	if !s.killSwitch.Active() {
		s.logs.Add(state.LogWarn, state.SourceDaemon, "rebuild: kill switch was not armed; re-arming before bring-up")
		if err := s.killSwitch.Enable(ctx, s.sessionKillSwitchPermits(profile, opts.AllowLAN), opts.AllowLAN, opts.Lockdown); err != nil {
			return fmt.Errorf("kill switch re-arm failed: %w", err)
		}
	}

	s.machine.Set(state.StateConnecting, "rebuilding silent tunnel")
	// In-place managers (Windows, macOS) keep the adapter up across a rebuild;
	// the reused device keeps its stale handshake, so require a newer one.
	keepDevice := false
	if _, inPlace := s.wg.(wgInPlaceSwitcher); inPlace {
		if prev, statusErr := s.wg.Status(ctx, wireGuardProfile); statusErr == nil {
			ctx = withKeepDeviceOnFailure(withMinHandshake(ctx, prev.LastHandshakeUnix))
			keepDevice = true
		}
	}
	if !keepDevice {
		if err := s.stopTunnel(ctx, withTransportBypassHosts(live)); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("rebuild: wireguard stop warning: %v", err))
		}
	}
	if active := s.activeTransport(); active != nil {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 4*time.Second)
		if err := active.Stop(stopCtx); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("rebuild: transport stop warning: %v", err))
		}
		stopCancel()
	}
	s.setActiveTransportKind("")
	if keepDevice {
		// Its routes are still there, and those around it may lead to a card that has gone since.
		s.ensureEndpointRoutes(ctx, live)
	}

	if err := s.bringUpAfterKillSwitch(ctx, profile, opts); err != nil {
		// Preempted means the interrupting operation owns the device: a Switch
		// re-points it in place, a Disconnect tears it down anyway.
		preempted := rebuildCtx.Err() != nil
		if keepDevice {
			if errors.Is(err, ErrHostOffline) || preempted {
				s.setKeptDeviceDead(true)
			} else {
				s.releaseKeptDevice(live)
			}
		}
		return err
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, "silent tunnel rebuilt")
	return nil
}

// deviceRunning reports whether profile's tunnel device is up right now; a
// session held through recovery may have none left to re-point.
func (s *Service) deviceRunning(ctx context.Context, profile state.Profile) bool {
	status, err := s.wg.Status(ctx, withTransportBypassHosts(profile))
	return err == nil && status.Running
}

func hasProfileID(profiles []state.Profile, id string) bool {
	for _, profile := range profiles {
		if profile.ID == id {
			return true
		}
	}
	return false
}

// releaseKeptDevice drops a device kept through a cascade that found no
// transport: the next connect must start clean, not adopt a dead tunnel.
func (s *Service) releaseKeptDevice(live state.Profile) {
	stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.stopTunnel(stopCtx, withTransportBypassHosts(live)); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("releasing the device kept for recovery: %v", err))
		return
	}
	s.setKeptDeviceDead(false)
}

func (s *Service) setKeptDeviceDead(dead bool) {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	s.keptDeviceDead = dead
}

func (s *Service) keptDeviceIsDead() bool {
	s.recoveryMu.Lock()
	defer s.recoveryMu.Unlock()
	return s.keptDeviceDead
}

// recoverActiveTransport restarts whichever transport is active in-place —
// v1 has no mid-session hot failover (design spec non-goal).
func (s *Service) recoverActiveTransport(ctx context.Context, profile state.Profile, activeKind string) error {
	if !s.opMu.TryLock() {
		return errRebuildBusy
	}
	defer s.opMu.Unlock()

	currentState, _ := s.machine.Get()
	if currentState != state.StateConnected {
		return errors.New("state changed")
	}

	restartCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var start func(context.Context) error
	var running func() bool
	var localPort int
	switch activeKind {
	case "cloak":
		if s.cloak.Status().Running {
			return nil
		}
		start = func(ctx context.Context) error { return s.cloak.Start(ctx, profile.Cloak) }
		running = func() bool { return s.cloak.Status().Running }
		localPort = profile.Cloak.LocalPort
	case "naive":
		if s.naive.Status().Running {
			return nil
		}
		if profile.Naive == nil {
			return errors.New("active transport is naive but profile has no naive config")
		}
		start = func(ctx context.Context) error { return s.naive.Start(ctx, *profile.Naive) }
		running = func() bool { return s.naive.Status().Running }
		localPort = profile.Naive.LocalPort
	case "reality":
		if s.reality.Status().Running {
			return nil
		}
		if profile.Reality == nil {
			return errors.New("active transport is reality but profile has no reality config")
		}
		start = func(ctx context.Context) error { return s.reality.Start(ctx, *profile.Reality) }
		running = func() bool { return s.reality.Status().Running }
		localPort = profile.Reality.LocalPort
	case "hysteria2":
		if s.hysteria2.Status().Running {
			return nil
		}
		if profile.Hysteria2 == nil {
			return errors.New("active transport is hysteria2 but profile has no hysteria2 config")
		}
		start = func(ctx context.Context) error { return s.hysteria2.Start(ctx, *profile.Hysteria2) }
		running = func() bool { return s.hysteria2.Status().Running }
		localPort = profile.Hysteria2.LocalPort
	case "shadowsocks":
		if s.shadowsocks.Status().Running {
			return nil
		}
		if profile.Shadowsocks == nil {
			return errors.New("active transport is shadowsocks but profile has no shadowsocks config")
		}
		start = func(ctx context.Context) error { return s.shadowsocks.Start(ctx, *profile.Shadowsocks) }
		running = func() bool { return s.shadowsocks.Status().Running }
		localPort = profile.Shadowsocks.LocalPort
	case "anytls":
		if s.anytls.Status().Running {
			return nil
		}
		if profile.AnyTLS == nil {
			return errors.New("active transport is anytls but profile has no anytls config")
		}
		start = func(ctx context.Context) error { return s.anytls.Start(ctx, *profile.AnyTLS) }
		running = func() bool { return s.anytls.Status().Running }
		localPort = profile.AnyTLS.LocalPort
	case "tectonic":
		if s.tectonic.Status().Running {
			return nil
		}
		if profile.Tectonic == nil {
			return errors.New("active transport is tectonic but profile has no tectonic config")
		}
		start = func(ctx context.Context) error { return s.tectonic.Start(ctx, *profile.Tectonic) }
		running = func() bool { return s.tectonic.Status().Running }
		localPort = profile.Tectonic.LocalPort
	case "tuic":
		if s.tuic.Status().Running {
			return nil
		}
		if profile.TUIC == nil {
			return errors.New("active transport is tuic but profile has no tuic config")
		}
		start = func(ctx context.Context) error { return s.tuic.Start(ctx, *profile.TUIC) }
		running = func() bool { return s.tuic.Status().Running }
		localPort = profile.TUIC.LocalPort
	case "cdn":
		if s.cdn.Status().Running {
			return nil
		}
		if profile.CDN == nil {
			return errors.New("active transport is cdn but profile has no cdn config")
		}
		start = func(ctx context.Context) error { return s.cdn.Start(ctx, s.cdnStart(*profile.CDN)) }
		running = func() bool { return s.cdn.Status().Running }
		localPort = profile.CDN.LocalPort
	case "cdnws":
		if s.cdnws.Status().Running {
			return nil
		}
		if profile.CDNWS == nil {
			return errors.New("active transport is cdnws but profile has no cdnws config")
		}
		start = func(ctx context.Context) error { return s.cdnws.Start(ctx, s.cdnStart(*profile.CDNWS)) }
		running = func() bool { return s.cdnws.Status().Running }
		localPort = profile.CDNWS.LocalPort
	case "wss":
		if s.wss.Status().Running {
			return nil
		}
		if profile.WSS == nil {
			return errors.New("active transport is wss but profile has no wss config")
		}
		start = func(ctx context.Context) error { return s.wss.Start(ctx, s.wssStart(*profile.WSS)) }
		running = func() bool { return s.wss.Status().Running }
		localPort = profile.WSS.LocalPort
	case "snowflake":
		if s.snowflake.Status().Running {
			return nil
		}
		if profile.Snowflake == nil {
			return errors.New("active transport is snowflake but profile has no snowflake config")
		}
		start = func(ctx context.Context) error { return s.snowflake.Start(ctx, *profile.Snowflake) }
		running = func() bool { return s.snowflake.Status().Running }
		localPort = profile.Snowflake.LocalPort
	default:
		return fmt.Errorf("unknown active transport kind: %q", activeKind)
	}

	s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("health check detected %s stopped; attempting restart", activeKind))
	if err := start(restartCtx); err != nil {
		return err
	}
	if err := s.waitForManagedTransportStable(restartCtx, running, localPort, 2*time.Second); err != nil {
		return err
	}
	// While the bridge was down, sends to its closed loopback port surfaced
	// WSAECONNRESET and killed the device's receive routines; rebind revives them.
	if rebinder, ok := s.wg.(wgSocketRebinder); ok {
		if rebound := rebinder.RebindDeviceSockets(restartCtx); rebound > 0 {
			s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("rebound %d wireguard device socket(s) after %s restart", rebound, activeKind))
		}
	}
	return nil
}

// resolveTunnelRef names the live tunnel for the kill switch. The LUID matters
// most, since a name can land on a same-named adapter a rebuild is still tearing down.
func (s *Service) resolveTunnelRef(ctx context.Context, profile state.WireGuardProfile) platform.TunnelRef {
	return platform.TunnelRef{
		Name:        s.resolveWireGuardInterfaceName(ctx, profile),
		WindowsLUID: s.resolveTunnelLUID(ctx, profile),
	}
}

func (s *Service) resolveTunnelLUID(ctx context.Context, profile state.WireGuardProfile) uint64 {
	reporter, ok := s.wg.(wgTunnelLUIDReporter)
	if !ok {
		return 0
	}

	luid, err := reporter.ActiveTunnelLUID(ctx, profile)
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("wireguard tunnel LUID lookup failed; the kill switch will resolve the interface by name: %v", err))
		return 0
	}
	return luid
}

func (s *Service) resolveWireGuardInterfaceName(ctx context.Context, profile state.WireGuardProfile) string {
	fallback := strings.TrimSpace(profile.TunnelName)

	reporter, ok := s.wg.(wgActiveInterfaceReporter)
	if !ok {
		return fallback
	}

	interfaceName, err := reporter.ActiveInterfaceName(ctx, profile)
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("wireguard interface lookup failed; falling back to configured tunnel name: %v", err))
		return fallback
	}

	interfaceName = strings.TrimSpace(interfaceName)
	if interfaceName == "" {
		return fallback
	}

	return interfaceName
}

func (s *Service) setError(detail string) {
	s.machine.Set(state.StateError, detail)
	s.logs.Add(state.LogError, state.SourceDaemon, detail)
}

// setErrorFromHealthCheck stamps StateError only if the machine is still
// StateConnected, so a concurrent Disconnect can't have its result overwritten.
func (s *Service) setErrorFromHealthCheck(detail string) {
	if !s.machine.CompareAndSet([]state.DaemonState{state.StateConnected}, state.StateError, detail) {
		return
	}
	s.logs.Add(state.LogError, state.SourceDaemon, detail)
}

func (s *Service) reconcileStartup(ctx context.Context) {
	reconcileStart := time.Now()
	s.opMu.Lock()
	defer s.opMu.Unlock()
	defer func() {
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("startup reconciliation completed in %dms", time.Since(reconcileStart).Milliseconds()))
	}()

	startupCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	runningProfiles := s.findRunningWireGuardProfiles(startupCtx)

	// Whatever lock the previous process left comes back first; only then is a
	// running tunnel adopted or a recorded session redialled.
	persisted := s.reconcilePersistedKillSwitch(startupCtx)
	if len(runningProfiles) == 0 {
		s.recoverRecordedSession(persisted)
	}

	// Clean up stale tunnel adapters from previous sessions using native APIs.
	allTunnelNames := s.allConfiguredTunnelNames()
	if len(allTunnelNames) > 0 {
		activeLUIDs := s.wg.ActiveLUIDs()
		if actions, err := platform.CleanupStaleTunnelArtifactsNative(allTunnelNames, activeLUIDs); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("startup stale tunnel cleanup failed: %v", err))
		} else {
			for _, action := range actions {
				s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("startup cleanup: %s", action))
			}
		}
	}

	if len(runningProfiles) == 0 {
		return
	}

	if len(runningProfiles) > 1 {
		names := make([]string, 0, len(runningProfiles))
		for _, profile := range runningProfiles {
			names = append(names, profile.WireGuard.TunnelName)
		}
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("multiple running WireGuard tunnels detected on startup; choosing first: %s", strings.Join(names, ", ")))
	}

	active := runningProfiles[0]
	// Nothing records which method built the tunnel we are adopting across a
	// restart, so this keeps the long-standing assumption: Cloak.
	adopted, err := s.attachToRunningSession(startupCtx, active, "")
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("startup tunnel recovery encountered an issue: %v", err))
		if adopted {
			// attachToRunningSession already stamped StateConnecting and
			// attached the profile; left alone that's a permanent stuck state with a live, unmanaged tunnel and no kill switch.
			s.setError(fmt.Sprintf("startup tunnel recovery failed: %v", err))
		}
		return
	}
	if adopted {
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("recovered active tunnel on startup: %s", active.WireGuard.TunnelName))
		s.reconcileKillSwitchForAdoptedTunnel(startupCtx, active)
	}
}

// reconcileKillSwitchForAdoptedTunnel arms the kill switch for a tunnel adopted on
// startup, which otherwise reaches Connected with the lock unarmed and Lockdown lost.
func (s *Service) reconcileKillSwitchForAdoptedTunnel(ctx context.Context, profile state.Profile) {
	persisted, err := loadKillSwitchState()
	locked := err == nil && persisted.Active && persisted.Locked
	allowLAN := err == nil && persisted.AllowLAN

	s.syncDaemonEgress(ctx, daemonEgressHosts(profile))
	if err := s.killSwitch.Enable(ctx, s.sessionKillSwitchPermits(profile, allowLAN), allowLAN, locked); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("could not arm kill switch for adopted tunnel: %v", err))
		return
	}
	tunnel := s.resolveTunnelRef(ctx, withTransportBypassHosts(profile))
	if err := s.killSwitch.Update(ctx, tunnel); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("could not update kill switch tunnel ref for adopted tunnel: %v", err))
	}
	s.applySplitLive(ctx, profile, allowLAN, true)
}

// reconcilePersistedKillSwitch re-arms the lock the previous process left, if
// any, and reports what it found. It never clears: only Disconnect does that.
func (s *Service) reconcilePersistedKillSwitch(ctx context.Context) platform.KillSwitchState {
	persisted, err := loadKillSwitchState()
	if err != nil {
		if s.lockRemains() {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch state file is unreadable but its rules are live; leaving them in place: %v", err))
			return platform.KillSwitchState{Active: true}
		}
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch state file is unreadable and no live rules found: %v", err))
		s.releaseOrphanedLockSettings()
		return platform.KillSwitchState{}
	}
	if !persisted.Active {
		if s.lockRemains() {
			s.logs.Add(state.LogWarn, state.SourceDaemon, "kill switch rules are live with no state file; leaving them in place")
			return platform.KillSwitchState{Active: true}
		}
		s.releaseOrphanedLockSettings()
		return persisted
	}

	// No DNS here: port 53 may already be blocked, so the persisted IPs and
	// the hub literal are all that can be permitted.
	endpoints := s.withoutHubProxyPermits(mergeUniqueSorted(s.persistedEndpoints(persisted), s.controlPlanePermits(s.storedControlPlaneHosts())))
	// The recorded session reconnects through its own node; a boot lock that could not vouch
	// for an older version's endpoints armed without it, and the rebuild keeps a live lock as is.
	if record, err := loadSessionRecord(); err == nil && record.ProfileID != "" {
		if recorded, ok := s.config.FindProfile(record.ProfileID); ok {
			endpoints = mergeUniqueSorted(endpoints, ipLiterals(killSwitchPermits(recorded)))
		}
	}
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("re-applying kill switch left by the previous process (lockdown=%v)", persisted.Locked))
	if err := enableWithRetries(ctx, s.killSwitch, endpoints, persisted.AllowLAN, persisted.Locked); err != nil {
		// Active asks the system, so this says what is true rather than what should be.
		holds := "nothing holds the lock now"
		if s.killSwitch.Active() {
			holds = "the rules it left still hold"
		} else if s.lockRemains() {
			holds = "only part of the lock holds"
		}
		s.logs.Add(state.LogError, state.SourceDaemon, fmt.Sprintf("kill switch re-apply failed after %d attempts; %s: %v", startupLockAttempts, holds, err))
	}
	return persisted
}

// recoverRecordedSession hands the session the previous process was running to
// the retry loop, or holds the lock in ERROR when nothing can be redialled.
func (s *Service) recoverRecordedSession(persisted platform.KillSwitchState) {
	if !persisted.Active {
		return
	}
	record, err := loadSessionRecord()
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("session record unreadable after restart: %v", err))
	}
	profile, found := state.Profile{}, false
	if record.ProfileID != "" {
		profile, found = s.config.FindProfile(record.ProfileID)
	}
	if !found {
		if persisted.Locked {
			// An idle Lockdown lock; the app shows it through killSwitchActive.
			return
		}
		s.holdOrphanedLock("daemon restarted with no session to rebuild")
		return
	}

	s.setCurrentProfile(profile)
	// Nothing saved before the restart is waiting on this session; its bring-up applies it.
	if store := s.splitTunnel.store; store != nil {
		s.updateAppliedSplit(func(a *appliedSplit) { a.gen = store.generation() })
	}
	s.setSessionOpts(ConnectOptions{
		AllowLAN:             record.AllowLAN || persisted.AllowLAN,
		Lockdown:             record.Lockdown || persisted.Locked,
		PreferredTransport:   record.PreferredTransport,
		DisableTransportRace: record.DisableTransportRace,
		GamingMode:           record.GamingMode,
	})
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("kill switch survived a daemon restart; keeping it armed and reconnecting to %s", profile.ID))
	s.machine.Set(state.StateError, "daemon restarted; reconnecting")
	s.kickHealthCheck()
}

// holdOrphanedLock keeps a lock nobody can redial armed and says so: the user
// gets Connect or Disconnect, never a silent unlock.
func (s *Service) holdOrphanedLock(cause string) {
	s.logs.Add(state.LogWarn, state.SourceDaemon, cause+"; the kill switch stays armed until Connect or Disconnect")
	s.machine.Set(state.StateError, orphanedLockDetail)
}

const orphanedLockDetail = "kill switch is holding traffic; press Connect or Disconnect"

func (s *Service) allConfiguredTunnelNames() []string {
	cfg := s.config.Get()
	names := make([]string, 0, len(cfg.Profiles))
	for _, p := range cfg.Profiles {
		if name := strings.TrimSpace(p.WireGuard.TunnelName); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// nonDisconnectingStates is every machine state a background/adoption path is
// allowed to stamp Connected over;
var nonDisconnectingStates = []state.DaemonState{
	state.StateDisconnected, state.StateConnecting, state.StateConnected, state.StateError,
}

// attachToRunningSession adopts a WireGuard tunnel already up rather than rebuilding
// it. preferredTransport decides what it's taken to run over; "" falls back to cloak.
func (s *Service) attachToRunningSession(ctx context.Context, profile state.Profile, preferredTransport string) (bool, error) {
	status, err := s.wg.Status(ctx, profile.WireGuard)
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("attach preflight status check failed for %s: %v", profile.WireGuard.TunnelName, err))
		return false, nil
	}
	if !status.Running {
		return false, nil
	}
	// Recovery or a switch kept this device for a session that is not up; the
	// hold timer alone lapses on any network change, so the sticky flag decides too.
	if s.offlineHoldActive() || s.keptDeviceIsDead() {
		held, ok := s.getCurrentProfile()
		if !ok {
			held = profile
		}
		s.releaseKeptDevice(held)
		return false, nil
	}

	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("adopting existing wireguard tunnel %s", profile.WireGuard.TunnelName))
	s.setCurrentProfile(profile)

	// Asked for plain WireGuard: adopt the tunnel as-is. Starting a bridge
	// transport here would run something the tunnel is not pointed at.
	if preferredTransport == transportKindWireGuard {
		s.fitTunnelTo(transportKindWireGuard)
		s.setActiveTransportKind(transportKindWireGuard)
		s.machine.CompareAndSet(nonDisconnectingStates, state.StateConnected, "recovered active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("adopted running tunnel %s", profile.WireGuard.TunnelName))
		return true, nil
	}

	kind := preferredTransport
	if kind == "" || kind == "auto" {
		kind = "cloak"
	}
	// A restored CDN transport dials at once, so its daemon-only permit must already be up.
	s.syncDaemonEgress(ctx, daemonEgressHosts(profile))
	if err := s.restoreTransportForAdoption(ctx, &profile, kind); err != nil {
		return true, err
	}

	s.fitTunnelTo(kind)
	s.setActiveTransportKind(kind)
	s.machine.CompareAndSet(nonDisconnectingStates, state.StateConnected, "recovered active tunnel")
	s.logs.Add(state.LogInfo, state.SourceDaemon, fmt.Sprintf("adopted running tunnel %s over %s", profile.WireGuard.TunnelName, kind))
	return true, nil
}

// restoreTransportForAdoption makes sure kind's bridge is actually live for a
// tunnel adopted from a previous session, starting it if the manager reports it down.
func (s *Service) restoreTransportForAdoption(ctx context.Context, profile *state.Profile, kind string) error {
	switch kind {
	case "cloak":
		if s.cloakStatusForProfile(ctx, *profile).Running {
			return nil
		}
		s.machine.Set(state.StateConnecting, "restoring cloak for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring cloak process")
		if err := s.cloak.Start(ctx, profile.Cloak); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but cloak restore failed: %w", err)
		}
		if !s.cloak.Status().Running {
			return errors.New("wireguard tunnel is already running but cloak failed to stay running")
		}
		s.rememberCloakRemote(profile.Cloak)
		return nil
	case "naive":
		if s.naive.Status().Running {
			return nil
		}
		if profile.Naive == nil {
			return errors.New("wireguard tunnel is already running but this profile has no naive configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring naive for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring naive process")
		if err := s.naive.Start(ctx, *profile.Naive); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but naive restore failed: %w", err)
		}
		return nil
	case "reality":
		if s.reality.Status().Running {
			return nil
		}
		if profile.Reality == nil {
			return errors.New("wireguard tunnel is already running but this profile has no reality configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring reality for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring reality process")
		if err := s.reality.Start(ctx, *profile.Reality); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but reality restore failed: %w", err)
		}
		return nil
	case "hysteria2":
		if s.hysteria2.Status().Running {
			return nil
		}
		if profile.Hysteria2 == nil {
			return errors.New("wireguard tunnel is already running but this profile has no hysteria2 configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring hysteria2 for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring hysteria2 process")
		if err := s.hysteria2.Start(ctx, *profile.Hysteria2); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but hysteria2 restore failed: %w", err)
		}
		return nil
	case "shadowsocks":
		if s.shadowsocks.Status().Running {
			return nil
		}
		if profile.Shadowsocks == nil {
			return errors.New("wireguard tunnel is already running but this profile has no shadowsocks configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring shadowsocks for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring shadowsocks process")
		if err := s.shadowsocks.Start(ctx, *profile.Shadowsocks); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but shadowsocks restore failed: %w", err)
		}
		return nil
	case "anytls":
		if s.anytls.Status().Running {
			return nil
		}
		if profile.AnyTLS == nil {
			return errors.New("wireguard tunnel is already running but this profile has no anytls configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring anytls for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring anytls process")
		if err := s.anytls.Start(ctx, *profile.AnyTLS); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but anytls restore failed: %w", err)
		}
		return nil
	case "tectonic":
		if s.tectonic.Status().Running {
			return nil
		}
		if profile.Tectonic == nil {
			return errors.New("wireguard tunnel is already running but this profile has no tectonic configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring tectonic for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring tectonic process")
		if err := s.tectonic.Start(ctx, *profile.Tectonic); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but tectonic restore failed: %w", err)
		}
		return nil
	case "tuic":
		if s.tuic.Status().Running {
			return nil
		}
		if profile.TUIC == nil {
			return errors.New("wireguard tunnel is already running but this profile has no tuic configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring tuic for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring tuic process")
		if err := s.tuic.Start(ctx, *profile.TUIC); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but tuic restore failed: %w", err)
		}
		return nil
	case "cdn":
		if s.cdn.Status().Running {
			return nil
		}
		if profile.CDN == nil {
			return errors.New("wireguard tunnel is already running but this profile has no cdn configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring cdn for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring cdn process")
		if err := s.cdn.Start(ctx, s.cdnStart(*profile.CDN)); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but cdn restore failed: %w", err)
		}
		return nil
	case "cdnws":
		if s.cdnws.Status().Running {
			return nil
		}
		if profile.CDNWS == nil {
			return errors.New("wireguard tunnel is already running but this profile has no cdnws configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring cdnws for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring cdnws process")
		if err := s.cdnws.Start(ctx, s.cdnStart(*profile.CDNWS)); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but cdnws restore failed: %w", err)
		}
		return nil
	case "wss":
		if s.wss.Status().Running {
			return nil
		}
		if profile.WSS == nil {
			return errors.New("wireguard tunnel is already running but this profile has no wss configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring wss for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring wss process")
		if err := s.wss.Start(ctx, s.wssStart(*profile.WSS)); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but wss restore failed: %w", err)
		}
		return nil
	case "snowflake":
		if snowflakeReleaseGated {
			return errors.New("snowflake transport is temporarily unavailable")
		}
		if s.snowflake.Status().Running {
			return nil
		}
		if profile.Snowflake == nil {
			return errors.New("wireguard tunnel is already running but this profile has no snowflake configuration to restore")
		}
		s.machine.Set(state.StateConnecting, "restoring snowflake for active tunnel")
		s.logs.Add(state.LogInfo, state.SourceDaemon, "wireguard was already running; restoring snowflake process")
		if err := s.snowflake.Start(ctx, *profile.Snowflake); err != nil {
			return fmt.Errorf("wireguard tunnel is already running but snowflake restore failed: %w", err)
		}
		return nil
	default:
		return fmt.Errorf("unknown transport %q for adopted tunnel", kind)
	}
}

func (s *Service) ensureNoOtherRunningWireGuard(ctx context.Context, requestedProfileID string) error {
	cfg := s.config.Get()
	for _, candidate := range cfg.Profiles {
		if candidate.ID == requestedProfileID {
			continue
		}
		status, err := s.wg.Status(ctx, candidate.WireGuard)
		if err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("wireguard preflight status check failed for %s: %v", candidate.WireGuard.TunnelName, err))
			continue
		}
		if status.Running {
			return fmt.Errorf("wireguard tunnel %s is already running; disconnect it before starting another profile", candidate.WireGuard.TunnelName)
		}
	}
	return nil
}

func (s *Service) ensureNoRunningWireGuard(ctx context.Context, profile state.Profile) error {
	status, err := s.wg.Status(ctx, profile.WireGuard)
	if err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("wireguard preflight status check failed: %v", err))
		return nil
	}
	if status.Running {
		return fmt.Errorf("wireguard tunnel %s is already running; disconnect it before starting a new session", profile.WireGuard.TunnelName)
	}
	return nil
}

func (s *Service) findRunningWireGuardProfiles(ctx context.Context) []state.Profile {
	cfg := s.config.Get()
	running := make([]state.Profile, 0, len(cfg.Profiles))

	for _, profile := range cfg.Profiles {
		status, err := s.wg.Status(ctx, profile.WireGuard)
		if err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("startup wireguard status check failed for %s: %v", profile.WireGuard.TunnelName, err))
			continue
		}
		if status.Running {
			running = append(running, profile)
		}
	}

	return running
}

func (s *Service) cloakStatusForProfile(ctx context.Context, profile state.Profile) state.CloakStatus {
	cloakStatus := s.cloak.Status()
	if cloakStatus.Running {
		return cloakStatus
	}

	if profile.Cloak.LocalPort <= 0 {
		return cloakStatus
	}

	owners, err := platform.UDPPortOwners(ctx, profile.Cloak.LocalPort, []int{os.Getpid()})
	if err != nil {
		if errors.Is(err, platform.ErrUDPPortOwnersUnsupported) {
			// Unknown, not "no owner": where the probe itself is unsupported this always
			// errors, and treating that as confirmed-dead could restart a still-live Cloak.
			cloakStatus.Running = true
			return cloakStatus
		}
		return cloakStatus
	}
	if len(owners) == 0 {
		return cloakStatus
	}

	pid := owners[0]
	cloakStatus.Running = true
	cloakStatus.PID = &pid
	return cloakStatus
}

// deepCopyProfile independently copies profile's slices and transport pointers, mirroring
// state's own cloneProfile so setCurrentProfile/getCurrentProfile never alias caller state.
func deepCopyProfile(profile state.Profile) state.Profile {
	out := profile
	out.WireGuard.DNS = append([]string(nil), profile.WireGuard.DNS...)
	out.WireGuard.BypassHosts = append([]string(nil), profile.WireGuard.BypassHosts...)
	out.TransportEndpointIPs = append([]string(nil), profile.TransportEndpointIPs...)
	if profile.Naive != nil {
		naiveCopy := *profile.Naive
		out.Naive = &naiveCopy
	}
	if profile.Reality != nil {
		realityCopy := *profile.Reality
		out.Reality = &realityCopy
	}
	if profile.Hysteria2 != nil {
		hysteria2Copy := *profile.Hysteria2
		out.Hysteria2 = &hysteria2Copy
	}
	if profile.Shadowsocks != nil {
		shadowsocksCopy := *profile.Shadowsocks
		out.Shadowsocks = &shadowsocksCopy
	}
	if profile.AnyTLS != nil {
		anytlsCopy := *profile.AnyTLS
		out.AnyTLS = &anytlsCopy
	}
	if profile.TUIC != nil {
		tuicCopy := *profile.TUIC
		out.TUIC = &tuicCopy
	}
	out.Tectonic = state.CloneTectonicProfile(profile.Tectonic)
	if profile.CDN != nil {
		cdnCopy := *profile.CDN
		out.CDN = &cdnCopy
	}
	if profile.CDNWS != nil {
		cdnwsCopy := *profile.CDNWS
		out.CDNWS = &cdnwsCopy
	}
	if profile.WSS != nil {
		wssCopy := *profile.WSS
		out.WSS = &wssCopy
	}
	if profile.Snowflake != nil {
		snowflakeCopy := *profile.Snowflake
		snowflakeCopy.FrontDomains = append([]string(nil), profile.Snowflake.FrontDomains...)
		snowflakeCopy.ICEServers = append([]string(nil), profile.Snowflake.ICEServers...)
		out.Snowflake = &snowflakeCopy
	}
	return out
}

func (s *Service) setCurrentProfile(profile state.Profile) {
	s.profileMu.Lock()
	copyProfile := deepCopyProfile(profile)
	s.currentProfile = &copyProfile
	s.profileMu.Unlock()

	s.resetDNSProbe()
	// A fresh session says nothing about the last server; a stale exhausted
	// flag would keep the app rotating away from a server that now works.
	s.setTransportsExhausted(false)
}

// clearCurrentProfile forgets the live session; keepRecord leaves the on-disk
// record for the next start, since only a user Disconnect ends a session.
func (s *Service) clearCurrentProfile(keepRecord bool) {
	s.profileMu.Lock()
	s.currentProfile = nil
	s.profileMu.Unlock()

	if !keepRecord {
		if err := removeSessionRecord(); err != nil {
			s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("could not remove session record: %v", err))
		}
	}

	s.endDNSProbeSession()
	s.setTransportsExhausted(false)
}

func (s *Service) setSessionOpts(opts ConnectOptions) {
	s.profileMu.Lock()
	s.sessionOpts = opts
	profileID := ""
	if s.currentProfile != nil {
		profileID = s.currentProfile.ID
	}
	s.profileMu.Unlock()

	if profileID == "" {
		return
	}
	// Persisted so a crashed daemon knows which session to rebuild on restart.
	record := sessionRecord{
		ProfileID:            profileID,
		AllowLAN:             opts.AllowLAN,
		Lockdown:             opts.Lockdown,
		PreferredTransport:   opts.PreferredTransport,
		DisableTransportRace: opts.DisableTransportRace,
		GamingMode:           opts.GamingMode,
	}
	if err := saveSessionRecord(record); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("could not persist session record: %v", err))
	}
}

func (s *Service) getSessionOpts() ConnectOptions {
	s.profileMu.RLock()
	defer s.profileMu.RUnlock()
	return s.sessionOpts
}

func (s *Service) getCurrentProfile() (state.Profile, bool) {
	s.profileMu.RLock()
	defer s.profileMu.RUnlock()

	if s.currentProfile == nil {
		return state.Profile{}, false
	}

	return deepCopyProfile(*s.currentProfile), true
}

func validateProfile(profile state.Profile) error {
	if profile.ID == "" {
		return errors.New("profile id is required")
	}
	// A half-specified hop would leave some transports pointed at the entry's
	// own WireGuard listener, quietly egressing one hop early.
	if err := state.ValidateHop(profile); err != nil {
		return err
	}
	if profile.Cloak.LocalPort <= 0 {
		return errors.New("cloak.localPort must be > 0")
	}
	if profile.Cloak.RemoteHost == "" {
		return errors.New("cloak.remoteHost is required")
	}
	if profile.Cloak.RemotePort <= 0 {
		return errors.New("cloak.remotePort must be > 0")
	}
	if listenPort, ok := parseWireGuardListenPort(profile.WireGuard.ConfigText); ok && listenPort == profile.Cloak.LocalPort {
		return fmt.Errorf("wireguard listenport %d conflicts with cloak.localPort %d; remove ListenPort from client config or choose a different cloak.localPort", listenPort, profile.Cloak.LocalPort)
	}
	if profile.WireGuard.TunnelName == "" {
		return errors.New("wireguard.tunnelName is required")
	}
	return wg.ValidateResolvers(wg.Resolvers(profile.WireGuard))
}

func parseWireGuardListenPort(configText string) (int, bool) {
	matches := wgListenPortPattern.FindAllStringSubmatch(configText, -1)
	if len(matches) == 0 {
		return 0, false
	}

	last := matches[len(matches)-1]
	if len(last) < 2 {
		return 0, false
	}

	port, err := strconv.Atoi(strings.TrimSpace(last[1]))
	if err != nil || port <= 0 {
		return 0, false
	}
	return port, true
}

// rewriteLoopbackEndpointPort replaces the port in "Endpoint = 127.0.0.1:<n>"
// lines of a WireGuard config. Returns the rewritten text and whether any replacement was made.
func rewriteLoopbackEndpointPort(configText string, newPort int) (string, bool) {
	if !wgLoopbackEndpointPattern.MatchString(configText) {
		return configText, false
	}
	replacement := fmt.Sprintf("${1}%d${2}", newPort)
	return wgLoopbackEndpointPattern.ReplaceAllString(configText, replacement), true
}

// rewriteWireGuardEndpoint repoints every "Endpoint =" line at endpoint.
// Returns the rewritten text and whether there was a line to rewrite.
func rewriteWireGuardEndpoint(configText, endpoint string) (string, bool) {
	if !wgEndpointPattern.MatchString(configText) {
		return configText, false
	}
	rewritten := wgEndpointPattern.ReplaceAllStringFunc(configText, func(line string) string {
		groups := wgEndpointPattern.FindStringSubmatch(line)
		if len(groups) != 3 {
			return line
		}
		return groups[1] + endpoint + groups[2]
	})
	return rewritten, true
}

// snowflakeHosts extracts the static hostnames Snowflake rendezvous touches directly:
// the broker (or its front domains), the AMP cache, and any STUN/TURN servers.
func snowflakeHosts(p *state.SnowflakeProfile) []string {
	if p == nil {
		return nil
	}
	out := make([]string, 0, 2+len(p.FrontDomains)+len(p.ICEServers))
	if host := urlHost(p.BrokerURL); host != "" {
		out = append(out, host)
	}
	if host := urlHost(p.AmpCacheURL); host != "" {
		out = append(out, host)
	}
	for _, front := range p.FrontDomains {
		if front = strings.TrimSpace(front); front != "" {
			out = append(out, front)
		}
	}
	for _, ice := range p.ICEServers {
		if host := stunHost(ice); host != "" {
			out = append(out, host)
		}
	}
	return out
}

// urlHost extracts the hostname (no port) from a URL string, tolerating a
// bare hostname with no scheme.
func urlHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Hostname() != "" {
		return parsed.Hostname()
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return host
	}
	return raw
}

// stunHost extracts the hostname from a "stun:host:port" / "turn:host:port"
// ICE server URL.
func stunHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.Index(raw, ":"); idx >= 0 {
		raw = raw[idx+1:]
	}
	if host, _, err := net.SplitHostPort(raw); err == nil {
		return host
	}
	return raw
}

// sessionKillSwitchPermits adds the running hub proxies' nodes to the profile's
// permits when a stored profile vouches for them, so the hub probe can leave by NIC.
func (s *Service) sessionKillSwitchPermits(profile state.Profile, allowLAN bool) []string {
	permits := killSwitchPermitsFor(profile, allowLAN)
	vouched := s.vouchedHosts()
	resolvers := ipLiterals(profile.WireGuard.DNS)
	var proxyOnly []string
	for _, remote := range s.hubProxyRemotes() {
		if vouched[remote] && !slices.Contains(resolvers, remote) && !slices.Contains(permits, remote) {
			permits = append(permits, remote)
			proxyOnly = append(proxyOnly, remote)
		}
	}
	s.recordHubProxyPermits(proxyOnly)
	return permits
}

func (s *Service) hubProxyRemotes() []string {
	var hosts []string
	if s.realityProxy != nil {
		hosts = append(hosts, s.realityProxy.HubRemote())
	}
	if s.shadowsocksProxy != nil {
		hosts = append(hosts, s.shadowsocksProxy.HubRemote())
	}
	return ipLiterals(hosts)
}

// killSwitchPermits is the dedicated transport endpoints and bypassHosts, open to every app;
// shared CDN edges are left to daemonEgressHosts.
func killSwitchPermitsFor(profile state.Profile, _ bool) []string {
	return killSwitchPermits(profile)
}

func killSwitchPermits(profile state.Profile) []string {
	out := make([]string, 0, 4+len(profile.WireGuard.BypassHosts))
	if host := strings.TrimSpace(profile.Cloak.RemoteHost); host != "" {
		out = append(out, host)
	}
	out = append(out, transportPermitHosts(profile)...)
	for _, h := range profile.WireGuard.BypassHosts {
		if h = strings.TrimSpace(h); h != "" {
			out = append(out, h)
		}
	}
	return permittableHosts(profile, out)
}

// sharedEdgeHosts are destinations on shared CDN infrastructure: their addresses serve
// unrelated sites too, so they get no route and no all-app permit, only daemonEgressHosts.
func sharedEdgeHosts(profile state.Profile) []string {
	return slices.Concat(cdnHosts(profile.CDN), cdnHosts(profile.CDNWS), tectonicCDNHosts(profile.Tectonic), snowflakeHosts(profile.Snowflake))
}

// daemonEgressHosts is what the lock permits to the daemon's own pinned sockets alone. Snowflake
// is left out: its sockets can't be pinned, so its shared hosts get no way out at all.
func daemonEgressHosts(profile state.Profile) []string {
	return slices.Concat(cdnHosts(profile.CDN), cdnHosts(profile.CDNWS), tectonicCDNHosts(profile.Tectonic))
}

// withoutSharedHosts drops every shared edge, by name or by address literal, whatever
// list it arrived in: the app has sent a CDN edge's IP as a transport endpoint before.
func withoutSharedHosts(profile state.Profile, hosts []string) []string {
	shared := map[string]bool{}
	for _, host := range sharedEdgeHosts(profile) {
		shared[hostKey(host)] = true
	}
	out := make([]string, 0, len(hosts))
	for _, host := range hosts {
		if !shared[hostKey(host)] {
			out = append(out, host)
		}
	}
	return out
}

// permittableHosts is what of hosts may get an all-app permit and a route
// around the tunnel. The hub names these addresses, so beyond the shared edges
// it also refuses an address literal no node has: a LAN or loopback one, or the
// session's own resolver, whose lookups would then leave in clear.
func permittableHosts(profile state.Profile, hosts []string) []string {
	resolvers := map[string]bool{}
	for _, server := range wg.Resolvers(profile.WireGuard) {
		resolvers[hostKey(server)] = true
	}
	out := withoutSharedHosts(profile, hosts)
	return slices.DeleteFunc(out, func(host string) bool {
		addr, err := netip.ParseAddr(hostKey(host))
		return err == nil && (!platform.DaemonEgressAddr(addr) || resolvers[hostKey(host)])
	})
}

func hostKey(host string) string {
	host = strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return strings.TrimSuffix(host, ".")
}

// sharedEdgePrefixes are the shared edges given as IPv4 literals, which must stay inside
// AllowedIPs: an edge carved out of the tunnel routes every site it serves around it.
func sharedEdgePrefixes(profile state.Profile) []netip.Prefix {
	var out []netip.Prefix
	for _, host := range sharedEdgeHosts(profile) {
		if addr, err := netip.ParseAddr(hostKey(host)); err == nil && addr.Unmap().Is4() {
			out = append(out, netip.PrefixFrom(addr.Unmap(), 32))
		}
	}
	return out
}

// transportPermitHosts is where each non-Cloak transport can be reached. Node hostnames
// are left out entirely, since resolving one leaks the node to the ISP.
func transportPermitHosts(profile state.Profile) []string {
	out := make([]string, 0, 4)
	for _, ip := range profile.TransportEndpointIPs {
		if ip = strings.TrimSpace(ip); ip != "" {
			out = append(out, ip)
		}
	}
	if len(out) > 0 {
		return out
	}
	if profile.Naive != nil {
		if host := strings.TrimSpace(profile.Naive.RemoteHost); host != "" {
			out = append(out, host)
		}
	}
	if profile.Reality != nil {
		if host := strings.TrimSpace(profile.Reality.RemoteHost); host != "" {
			out = append(out, host)
		}
	}
	if profile.Hysteria2 != nil {
		if host := strings.TrimSpace(profile.Hysteria2.RemoteHost); host != "" {
			out = append(out, host)
		}
	}
	if profile.Shadowsocks != nil {
		if host := strings.TrimSpace(profile.Shadowsocks.RemoteHost); host != "" {
			out = append(out, host)
		}
	}
	if profile.AnyTLS != nil {
		if host := strings.TrimSpace(profile.AnyTLS.RemoteHost); host != "" {
			out = append(out, host)
		}
	}
	if profile.TUIC != nil {
		if host := strings.TrimSpace(profile.TUIC.RemoteHost); host != "" {
			out = append(out, host)
		}
	}
	if profile.WSS != nil {
		if host := strings.TrimSpace(profile.WSS.RemoteHost); host != "" {
			out = append(out, host)
		}
	}
	if profile.Tectonic != nil {
		if host := profile.Tectonic.NodeHost(); host != "" {
			out = append(out, host)
		}
	}
	return out
}

// tectonicCDNHosts is Tectonic's CDN edge, which like cdnHosts is the CDN's address, never the node's.
func tectonicCDNHosts(p *state.TectonicProfile) []string {
	if p == nil {
		return nil
	}
	if host := p.CDNEdgeHost(); host != "" {
		return []string{host}
	}
	return nil
}

// cdnHosts is the CDN edge, which the node's endpoint IPs never cover. Each node
// has a hostname of its own there, so looking one up tells the resolver which
// node is meant: the app sends an address whenever it knows one.
func cdnHosts(p *state.CDNProfile) []string {
	if p == nil {
		return nil
	}
	if host := strings.TrimSpace(p.RemoteHost); host != "" {
		return []string{host}
	}
	return nil
}

// withTransportBypassHosts adds the dedicated transport endpoints to the bypass list. Shared CDN
// edges never get a route: their transports pin their own sockets instead (see edge_pin.go).
func withTransportBypassHosts(profile state.Profile) state.WireGuardProfile {
	copyProfile := profile.WireGuard
	copyProfile.DNS = append([]string(nil), profile.WireGuard.DNS...)
	// HubInTunnel drops the hub's own bypass route (it keeps its kill-switch
	// permit, which is what makes the hub reachable before the tunnel is up).
	copyProfile.BypassHosts = nil
	if !profile.WireGuard.HubInTunnel {
		copyProfile.BypassHosts = append(copyProfile.BypassHosts, profile.WireGuard.BypassHosts...)
	}
	if host := strings.TrimSpace(profile.Cloak.RemoteHost); host != "" {
		copyProfile.BypassHosts = append(copyProfile.BypassHosts, host)
	}
	// Same source as the kill-switch permits, and for the same reason: the
	// hub's addresses when it sent any, never a node hostname we would have to look up (see transportPermitHosts).
	copyProfile.BypassHosts = append(copyProfile.BypassHosts, transportPermitHosts(profile)...)
	copyProfile.BypassHosts = permittableHosts(profile, copyProfile.BypassHosts)
	return copyProfile
}

// tunnelPermitDropper retires the tunnel permit while the lock stays up. Asserted
// rather than part of KillSwitch so the noop switch and test fakes may omit it.
type tunnelPermitDropper interface {
	DropTunnelPermit(ctx context.Context) error
}

// stopTunnel stops the device, its permit first: with the lock still up, that would otherwise let
// out whatever interface gets the dead one's name or index next.
func (s *Service) stopTunnel(ctx context.Context, profile state.WireGuardProfile) error {
	s.dropTunnelPermit(ctx)
	return s.wg.Stop(ctx, profile)
}

// dropTunnelPermit must come before the device goes: macOS reuses utun numbers and
// Windows can reuse a LUID index, so the permit must not outlive it.
func (s *Service) dropTunnelPermit(ctx context.Context) {
	dropper, ok := s.killSwitch.(tunnelPermitDropper)
	if !ok {
		return
	}
	if err := dropper.DropTunnelPermit(ctx); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch: could not retire the tunnel permit: %v", err))
	}
}

// orphanedSettingsReleaser undoes host settings an armed lock changed, for a
// lock that went away without the Clear that normally restores them.
type orphanedSettingsReleaser interface {
	ReleaseOrphanedSettings() error
}

// releaseOrphanedLockSettings must only run once no lock is live.
func (s *Service) releaseOrphanedLockSettings() {
	releaser, ok := s.killSwitch.(orphanedSettingsReleaser)
	if !ok {
		return
	}
	if err := releaser.ReleaseOrphanedSettings(); err != nil {
		s.logs.Add(state.LogWarn, state.SourceDaemon, fmt.Sprintf("kill switch: could not restore host settings a previous lock changed: %v", err))
	}
}

// ErrPermitUnvouched refuses a control-plane permit for an address no stored
// profile carries while a session runs: the hub is reachable through the tunnel then.
var ErrPermitUnvouched = errors.New("kill switch permit refused: not a known hub or transport address while a session is active")

func unvouchedError(ips []string) error { return fmt.Errorf("%w: %v", ErrPermitUnvouched, ips) }

// vouchedHosts is every IPv4 literal the stored profiles name: hub bypass hosts,
// hub proxy nodes, and the transport remotes the hub itself handed out.
func (s *Service) vouchedHosts() map[string]bool {
	vouched := make(map[string]bool)
	for _, profile := range s.config.Get().Profiles {
		hosts := append([]string{profile.Cloak.RemoteHost}, profile.WireGuard.BypassHosts...)
		hosts = append(hosts, profile.TransportEndpointIPs...)
		hosts = append(hosts, profile.ControlPlaneHosts...)
		if profile.Naive != nil {
			hosts = append(hosts, profile.Naive.RemoteHost)
		}
		if profile.Reality != nil {
			hosts = append(hosts, profile.Reality.RemoteHost)
		}
		if profile.Hysteria2 != nil {
			hosts = append(hosts, profile.Hysteria2.RemoteHost)
		}
		if profile.Shadowsocks != nil {
			hosts = append(hosts, profile.Shadowsocks.RemoteHost)
		}
		if profile.AnyTLS != nil {
			hosts = append(hosts, profile.AnyTLS.RemoteHost)
		}
		if profile.TUIC != nil {
			hosts = append(hosts, profile.TUIC.RemoteHost)
		}
		if profile.WSS != nil {
			hosts = append(hosts, profile.WSS.RemoteHost)
		}
		if profile.Tectonic != nil {
			hosts = append(hosts, profile.Tectonic.NodeHost())
		}
		if host, _, err := net.SplitHostPort(profile.WireGuard.DirectEndpoint); err == nil {
			hosts = append(hosts, host)
		}
		// Shared CDN edges are never vouched: a permit for one would open it to every app.
		for _, ip := range ipLiterals(permittableHosts(profile, hosts)) {
			vouched[ip] = true
		}
	}
	return vouched
}

func (s *Service) unvouchedPermits(permits []string) []string {
	vouched := s.vouchedHosts()
	var unknown []string
	for _, ip := range permits {
		if !vouched[ip] {
			unknown = append(unknown, ip)
		}
	}
	return unknown
}

// sessionInProgress is narrower than sessionHeld: an orphaned lock has no session
// that could reach the hub through a tunnel, so it keeps the cold-start permit.
func (s *Service) sessionInProgress() bool {
	switch current, _ := s.machine.Get(); current {
	case state.StateConnecting, state.StateConnected, state.StateDisconnecting:
		return true
	}
	_, ok := s.getCurrentProfile()
	return ok
}
