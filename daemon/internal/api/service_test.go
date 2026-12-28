package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// ---------------------------------------------------------------------------
// Fake implementations ---------------------------------------------------------------------------

type fakeCloakManager struct {
	mu             sync.Mutex
	running        bool
	startErr       error
	stopErr        error
	waitErr        error
	startCalled    bool
	startCount     int
	stopCount      int
	startLocalPort int
	boundLocalPort int
	// startHook runs inside Start with the caller's context, outside the lock,
	// so a test can park a bring-up exactly where a real dial would block.
	startHook func(ctx context.Context) error
}

func (f *fakeCloakManager) Start(ctx context.Context, profile state.CloakProfile) error {
	f.mu.Lock()
	f.startCalled = true
	f.startCount++
	f.startLocalPort = profile.LocalPort
	hook, startErr := f.startHook, f.startErr
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx); err != nil {
			return err
		}
	}
	if startErr != nil {
		return startErr
	}
	f.mu.Lock()
	f.running = true
	f.mu.Unlock()
	return nil
}

func (f *fakeCloakManager) BoundLocalPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.boundLocalPort
}

func (f *fakeCloakManager) Stop(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCount++
	if f.stopErr != nil {
		return f.stopErr
	}
	f.running = false
	return nil
}

func (f *fakeCloakManager) Status() state.CloakStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state.CloakStatus{Running: f.running}
}

func (f *fakeCloakManager) WaitForSession(_ context.Context, _ time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waitErr
}

type fakeNaiveManager struct {
	mu             sync.Mutex
	startCalled    bool
	startLocalPort int
	startErr       error
	stopCalled     bool
	running        bool

	// stayDown makes Start succeed without ever flipping running to true, simulating a
	// process that exits right after launch (waitForManagedTransportStable then times out).
	stayDown bool

	// waitErr, when set, is returned by WaitForSession — simulating a
	// transport whose process/session came up (Start + stability check both succeeded) but never completed its handshake.
	waitErr error

	// boundLocalPort, when non-zero, overrides the default BoundLocalPort
	// return value below.
	boundLocalPort int

	// startHook runs inside Start outside the lock, like fakeCloakManager's, so a
	// test can act while a dial is in flight.
	startHook func(ctx context.Context) error
}

func (f *fakeNaiveManager) Start(ctx context.Context, profile state.NaiveProfile) error {
	f.mu.Lock()
	f.startCalled = true
	f.startLocalPort = profile.LocalPort
	hook := f.startHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startErr != nil {
		return f.startErr
	}
	if !f.stayDown {
		f.running = true
	}
	return nil
}

func (f *fakeNaiveManager) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalled = true
	f.running = false
	return nil
}

func (f *fakeNaiveManager) Status() state.TransportStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state.TransportStatus{Running: f.running}
}

func (f *fakeNaiveManager) WaitForSession(ctx context.Context, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waitErr
}

func (f *fakeNaiveManager) BoundLocalPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.boundLocalPort != 0 {
		return f.boundLocalPort
	}
	return 51822
}

// fakeRealityManager mirrors fakeNaiveManager's shape for VLESS+REALITY.
type fakeRealityManager struct {
	mu             sync.Mutex
	startCalled    bool
	startLocalPort int
	startErr       error
	stopCalled     bool
	running        bool
	stayDown       bool
	waitErr        error
	boundLocalPort int
}

func (f *fakeRealityManager) Start(ctx context.Context, profile state.RealityProfile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalled = true
	f.startLocalPort = profile.LocalPort
	if f.startErr != nil {
		return f.startErr
	}
	if !f.stayDown {
		f.running = true
	}
	return nil
}

func (f *fakeRealityManager) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalled = true
	f.running = false
	return nil
}

func (f *fakeRealityManager) Status() state.TransportStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state.TransportStatus{Running: f.running}
}

func (f *fakeRealityManager) WaitForSession(ctx context.Context, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waitErr
}

func (f *fakeRealityManager) BoundLocalPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.boundLocalPort != 0 {
		return f.boundLocalPort
	}
	return 51823
}

// fakeHysteria2Manager mirrors fakeNaiveManager; see its fields for docs.
type fakeHysteria2Manager struct {
	mu             sync.Mutex
	startCalled    bool
	startLocalPort int
	startErr       error
	stopCalled     bool
	running        bool
	stayDown       bool
	waitErr        error
	boundLocalPort int
}

func (f *fakeHysteria2Manager) Start(ctx context.Context, profile state.Hysteria2Profile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalled = true
	f.startLocalPort = profile.LocalPort
	if f.startErr != nil {
		return f.startErr
	}
	if !f.stayDown {
		f.running = true
	}
	return nil
}

func (f *fakeHysteria2Manager) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalled = true
	f.running = false
	return nil
}

func (f *fakeHysteria2Manager) Status() state.TransportStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state.TransportStatus{Running: f.running}
}

func (f *fakeHysteria2Manager) WaitForSession(ctx context.Context, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waitErr
}

func (f *fakeHysteria2Manager) BoundLocalPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.boundLocalPort != 0 {
		return f.boundLocalPort
	}
	return 51823
}

// fakeShadowsocksManager mirrors fakeHysteria2Manager minus WaitForSession —
// the real manager implements no SessionWaiter (see shadowsocks.Manager.Start).
type fakeShadowsocksManager struct {
	mu             sync.Mutex
	startCalled    bool
	startLocalPort int
	startErr       error
	stopCalled     bool
	running        bool
	stayDown       bool
	boundLocalPort int
}

func (f *fakeShadowsocksManager) Start(ctx context.Context, profile state.ShadowsocksProfile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalled = true
	f.startLocalPort = profile.LocalPort
	if f.startErr != nil {
		return f.startErr
	}
	if !f.stayDown {
		f.running = true
	}
	return nil
}

func (f *fakeShadowsocksManager) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalled = true
	f.running = false
	return nil
}

func (f *fakeShadowsocksManager) Status() state.TransportStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state.TransportStatus{Running: f.running}
}

func (f *fakeShadowsocksManager) BoundLocalPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.boundLocalPort != 0 {
		return f.boundLocalPort
	}
	return 51824
}

// fakeAnyTLSManager mirrors fakeHysteria2Manager; WaitForSession only confirms
// the session Start already dialed is still up.
type fakeAnyTLSManager struct {
	mu             sync.Mutex
	startCalled    bool
	startLocalPort int
	startErr       error
	stopCalled     bool
	running        bool
	stayDown       bool
	waitErr        error
	boundLocalPort int
}

func (f *fakeAnyTLSManager) Start(ctx context.Context, profile state.AnyTLSProfile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalled = true
	f.startLocalPort = profile.LocalPort
	if f.startErr != nil {
		return f.startErr
	}
	if !f.stayDown {
		f.running = true
	}
	return nil
}

func (f *fakeAnyTLSManager) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalled = true
	f.running = false
	return nil
}

func (f *fakeAnyTLSManager) Status() state.TransportStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state.TransportStatus{Running: f.running}
}

func (f *fakeAnyTLSManager) WaitForSession(ctx context.Context, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waitErr
}

func (f *fakeAnyTLSManager) BoundLocalPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.boundLocalPort != 0 {
		return f.boundLocalPort
	}
	return 51825
}

// fakeSnowflakeManager mirrors fakeNaiveManager; see its fields for docs.
type fakeSnowflakeManager struct {
	mu             sync.Mutex
	startCalled    bool
	startLocalPort int
	startErr       error
	stopCalled     bool
	running        bool
	stayDown       bool
	waitErr        error
	boundLocalPort int
}

func (f *fakeSnowflakeManager) Start(ctx context.Context, profile state.SnowflakeProfile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.startCalled = true
	f.startLocalPort = profile.LocalPort
	if f.startErr != nil {
		return f.startErr
	}
	if !f.stayDown {
		f.running = true
	}
	return nil
}

func (f *fakeSnowflakeManager) Stop(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCalled = true
	f.running = false
	return nil
}

func (f *fakeSnowflakeManager) Status() state.TransportStatus {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state.TransportStatus{Running: f.running}
}

func (f *fakeSnowflakeManager) WaitForSession(ctx context.Context, timeout time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.waitErr
}

func (f *fakeSnowflakeManager) BoundLocalPort() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.boundLocalPort != 0 {
		return f.boundLocalPort
	}
	return 51824
}

type fakeWGManager struct {
	mu             sync.Mutex
	running        bool
	startErr       error
	stopErr        error
	statusErr      error
	preflightErr   error
	interfaceName  string
	interfaceErr   error
	startCount     int
	stopCount      int
	preflightCount int

	// Handshake modeling for the connection-readiness gate. Default (all zero) is a live
	// tunnel that handshakes as soon as running; noHandshake makes it never handshake.
	noHandshake      bool
	handshakeOnStart int
	handshakeUnix    int64

	// Data-path counter modeling: bytesIn moves only when a test drives it with
	// addBytesIn, so nothing fabricates traffic for a caller merely asking.
	bytesIn int64

	// Adapter readiness modeling (TunnelReady): not ready for the first
	// notReadyPolls polls, so the zero default is a host that is ready at once.
	notReadyPolls int
	readyPolls    int

	// lastStartConfig is the config text of the most recent Start, for
	// asserting the peer Endpoint the tunnel was actually brought up against.
	lastStartConfig string

	// DNS guard modeling. The method below is what makes fakeWGManager satisfy wgDNSGuard,
	// so every health tick exercises it; defaults model a host already using tunnel DNS.
	dnsGuardCorrected bool
	dnsGuardErr       error
	dnsGuardCalls     int

	// Endpoint route guard modeling, same shape as the DNS guard above: the method below
	// satisfies wgRouteGuard, and defaults model bypass routes still where bring-up left them.
	routeGuardRepaired bool
	routeGuardErr      error
	routeGuardCalls    int

	// tunnelLUID is the adapter the kill switch should be scoped to; luidErr
	// models a manager that cannot report one.
	tunnelLUID uint64
	luidErr    error

	// onStop runs as the device is about to go.
	onStop func()

	// rebindCount records post-resume socket rebinds (wgSocketRebinder).
	rebindCount int

	// In-place AllowedIPs moves (wgAllowedIPsApplier) for split-tunnel ranges.
	applyCount      int
	applyErr        error
	lastApplyConfig string
	// applyHook runs inside ApplyAllowedIPs outside the lock, so a test can hold an apply open.
	applyHook func(ctx context.Context) error
	events    *callLog

	// clampMTU is the live wgTCPClamper setting; startClamps is what it was at each Start.
	clampMTU    int
	startClamps []int
}

func (f *fakeWGManager) SetClampMTU(mtu int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clampMTU = mtu
}

func (f *fakeWGManager) ApplyAllowedIPs(ctx context.Context, profile state.WireGuardProfile) error {
	f.mu.Lock()
	f.applyCount++
	f.events.add("wg:apply")
	hook := f.applyHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(ctx); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.applyErr != nil {
		return f.applyErr
	}
	f.lastApplyConfig = profile.ConfigText
	return nil
}

func (f *fakeWGManager) RebindDeviceSockets(_ context.Context) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rebindCount++
	return 1
}

// EnsureDNS models the host's interface DNS being checked, and corrected when
// something else has taken it over.
func (f *fakeWGManager) EnsureDNS(_ context.Context, _ state.WireGuardProfile) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dnsGuardCalls++
	return f.dnsGuardCorrected, f.dnsGuardErr
}

// EnsureEndpointRoutes models the tunnel's bypass routes being checked, and
// re-pinned when the host's default route has moved or dropped them.
func (f *fakeWGManager) EnsureEndpointRoutes(_ context.Context, _ state.WireGuardProfile) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routeGuardCalls++
	return f.routeGuardRepaired, f.routeGuardErr
}

func (f *fakeWGManager) ActiveTunnelLUID(_ context.Context, _ state.WireGuardProfile) (uint64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.luidErr != nil {
		return 0, f.luidErr
	}
	return f.tunnelLUID, nil
}

func (f *fakeWGManager) Start(_ context.Context, profile state.WireGuardProfile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events.add("wg:start")
	f.startCount++
	f.lastStartConfig = profile.ConfigText
	f.startClamps = append(f.startClamps, f.clampMTU)
	if f.startErr != nil {
		return f.startErr
	}
	// A freshly created device has no prior handshake, so a stale one set by a
	// test does not survive a restart.
	f.handshakeUnix = 0
	f.running = true
	return nil
}

func (f *fakeWGManager) Stop(_ context.Context, _ state.WireGuardProfile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopCount++
	if f.onStop != nil {
		f.onStop()
	}
	if f.stopErr != nil {
		return f.stopErr
	}
	f.running = false
	return nil
}

func (f *fakeWGManager) Status(_ context.Context, _ state.WireGuardProfile) (state.WireGuardStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return state.WireGuardStatus{}, f.statusErr
	}
	return state.WireGuardStatus{Running: f.running, Detail: "fake", LastHandshakeUnix: f.lastHandshakeLocked(), BytesIn: f.bytesIn}, nil
}

// lastHandshakeLocked returns the handshake time the fake should report; caller
// holds f.mu.
func (f *fakeWGManager) lastHandshakeLocked() int64 {
	if f.handshakeUnix != 0 {
		return f.handshakeUnix
	}
	if !f.running || f.noHandshake {
		return 0
	}
	if f.handshakeOnStart > 0 && f.startCount < f.handshakeOnStart {
		return 0
	}
	return time.Now().Unix()
}

func (f *fakeWGManager) Preflight(_ context.Context, _ state.WireGuardProfile) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.preflightCount++
	return f.preflightErr
}

func (f *fakeWGManager) ActiveInterfaceName(_ context.Context, _ state.WireGuardProfile) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.interfaceErr != nil {
		return "", f.interfaceErr
	}
	return f.interfaceName, nil
}

// addBytesIn drives the peer's received-byte counter explicitly.
func (f *fakeWGManager) addBytesIn(n int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bytesIn += n
}

// TunnelReady models the host having published the adapter's address and routes.
func (f *fakeWGManager) TunnelReady(_ context.Context, _ state.WireGuardProfile) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.readyPolls++
	return f.readyPolls > f.notReadyPolls, nil
}

func (f *fakeWGManager) ActiveLUIDs() map[uint64]struct{} {
	return map[uint64]struct{}{}
}

// fakeTransportMemory is an in-memory transportMemory for tests.
type fakeTransportMemory struct {
	mu      sync.Mutex
	entries map[string]string
}

func (f *fakeTransportMemory) Lookup(networkKey string) (string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	transport, ok := f.entries[networkKey]
	return transport, ok && transport != ""
}

func (f *fakeTransportMemory) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = map[string]string{}
	return nil
}

func (f *fakeTransportMemory) Record(networkKey, transport string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.entries == nil {
		f.entries = map[string]string{}
	}
	f.entries[networkKey] = transport
	return nil
}

type fakeKillSwitch struct {
	mu              sync.Mutex
	active          bool
	enableEndpoints []string
	enableAllowLAN  bool
	enableLocked    bool
	updateTunnel    platform.TunnelRef
	enableCount     int
	updateCount     int
	clearCount      int
	dropTunnelCount int
	releaseCount    int
	enableErr       error
	enableFailures  int // that many calls fail before one succeeds
	updateErr       error
	clearErr        error
	releaseErr      error

	// Split-tunnel permits (platform.SplitTunnelPermitter); events, when set, records
	// every call in order alongside the other fakes sharing it.
	splitCIDRs       []string
	splitCIDRCalls   int
	splitCIDRErr     error
	splitEgress      bool
	splitEgressCalls int
	events           *callLog

	// daemonEgress is the last SetDaemonEgress set; daemonEgressAtEnable is how many
	// Enable calls had already run when it was set.
	daemonEgress         []string
	daemonEgressCalls    int
	daemonEgressAtEnable int
}

var (
	_ platform.SplitTunnelPermitter  = (*fakeKillSwitch)(nil)
	_ platform.DaemonEgressPermitter = (*fakeKillSwitch)(nil)
)

func (f *fakeKillSwitch) SetDaemonEgress(_ context.Context, hosts, _ []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.daemonEgressCalls++
	f.daemonEgress = append([]string(nil), hosts...)
	f.daemonEgressAtEnable = f.enableCount
	return nil
}

func (f *fakeKillSwitch) SetSplitCIDRs(_ context.Context, cidrs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.splitCIDRCalls++
	f.events.add("ks:cidrs " + strings.Join(cidrs, ","))
	if f.splitCIDRErr != nil {
		return f.splitCIDRErr
	}
	f.splitCIDRs = append([]string(nil), cidrs...)
	return nil
}

func (f *fakeKillSwitch) SetSplitEgress(_ context.Context, on bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.splitEgressCalls++
	f.splitEgress = on
	return nil
}

func (f *fakeKillSwitch) splitState() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.splitCIDRs...), f.splitCIDRCalls
}

func (f *fakeKillSwitch) ReleaseOrphanedSettings() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releaseCount++
	return f.releaseErr
}

func (f *fakeKillSwitch) DropTunnelPermit(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dropTunnelCount++
	f.updateTunnel = platform.TunnelRef{}
	return nil
}

func (f *fakeKillSwitch) Enable(_ context.Context, endpoints []string, allowLAN bool, locked bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events.add("ks:enable")
	f.enableCount++
	f.enableEndpoints = append(f.enableEndpoints[:0], endpoints...)
	f.enableAllowLAN = allowLAN
	f.enableLocked = locked
	if f.enableErr != nil {
		return f.enableErr
	}
	if f.enableCount <= f.enableFailures {
		return errors.New("not yet")
	}
	f.active = true
	return nil
}

func (f *fakeKillSwitch) Update(_ context.Context, tunnel platform.TunnelRef) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateCount++
	f.updateTunnel = tunnel
	if f.updateErr != nil {
		return f.updateErr
	}
	return nil
}

func (f *fakeKillSwitch) Clear(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clearCount++
	if f.clearErr != nil {
		return f.clearErr
	}
	f.active = false
	f.splitCIDRs, f.splitEgress = nil, false
	return nil
}

func (f *fakeKillSwitch) Active() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

// Verify fakeKillSwitch satisfies the interface.
var _ platform.KillSwitch = (*fakeKillSwitch)(nil)

// ---------------------------------------------------------------------------
// Test helpers ---------------------------------------------------------------------------

func testProfile() state.Profile {
	return state.Profile{
		ID:   "test-profile-1",
		Name: "Test",
		Cloak: state.CloakProfile{
			LocalPort:  51820,
			RemoteHost: "vpn.example.com",
			RemotePort: 443,
		},
		WireGuard: state.WireGuardProfile{
			ConfigText: "[Interface]\nPrivateKey = YWJjZGVmZw==\n\n[Peer]\nPublicKey = eHl6MTIzNDU=\nEndpoint = 10.0.0.1:51820\nAllowedIPs = 0.0.0.0/0\n",
			TunnelName: "PangeaVPN",
		},
	}
}

func testConfigStore(t *testing.T, profiles ...state.Profile) *state.ConfigStore {
	t.Helper()
	dir := t.TempDir()
	cs, err := state.NewConfigStore(dir + "/config.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) > 0 {
		if err := cs.Set(state.Config{Profiles: profiles}); err != nil {
			t.Fatal(err)
		}
	}
	return cs
}

// newTestService keeps its original signature (cloak + naive only) so the
// existing call sites below don't need touching; it wires in a no-op fakeRealityManager.
func newTestService(
	t *testing.T,
	cloak *fakeCloakManager,
	naive *fakeNaiveManager,
	wgMgr *fakeWGManager,
	ks *fakeKillSwitch,
	profiles ...state.Profile,
) *Service {
	t.Helper()
	return newTestServiceWithReality(t, cloak, naive, &fakeRealityManager{}, wgMgr, ks, profiles...)
}

func newTestServiceWithReality(
	t *testing.T,
	cloak *fakeCloakManager,
	naive *fakeNaiveManager,
	reality *fakeRealityManager,
	wgMgr *fakeWGManager,
	ks *fakeKillSwitch,
	profiles ...state.Profile,
) *Service {
	t.Helper()
	return newTestServiceFull(t, cloak, naive, reality, &fakeHysteria2Manager{}, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, wgMgr, ks, profiles...)
}

func newTestServiceFull(
	t *testing.T,
	cloak *fakeCloakManager,
	naive *fakeNaiveManager,
	reality *fakeRealityManager,
	hysteria2 *fakeHysteria2Manager,
	shadowsocks *fakeShadowsocksManager,
	anytls *fakeAnyTLSManager,
	snowflake *fakeSnowflakeManager,
	wgMgr *fakeWGManager,
	ks *fakeKillSwitch,
	profiles ...state.Profile,
) *Service {
	t.Helper()
	machine := state.NewMachine()
	logs := state.NewLogStore(100)
	config := testConfigStore(t, profiles...)
	svc := NewService(machine, logs, config, cloak, naive, reality, hysteria2, shadowsocks, anytls, snowflake, wgMgr, ks)
	stubSessionRecordStore(t)
	stubHubProxyPermits(t)
	// Keep handshake-gated failure paths fast in tests; a live fake tunnel
	// handshakes on the first status poll, so success paths are unaffected.
	svc.handshakeTimeout = 200 * time.Millisecond
	// Never let a unit test spawn the real netsh/powershell repair chain.
	svc.networkRepair = func(context.Context, []string) ([]string, error) { return nil, nil }
	svc.tailscaleDNS = nil
	// Pin the fingerprint so no test depends on the host machine's network.
	svc.networkKey = func() string { return "eth0:192.0.2.10" }
	// Default the OS connectivity oracle to "unknown" so networkLooksUsable
	// falls back to networkKey; offline tests override this explicitly.
	svc.hostInternet = func() (bool, bool) { return false, false }
	// Hub probes dial real sockets; tests that exercise them opt back in.
	svc.reachProbe = nil
	return svc
}

// ---------------------------------------------------------------------------
// Tests ---------------------------------------------------------------------------

func TestConnect_KillSwitchEnabledBeforeCloakAndWG(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{})
	if err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	ks.mu.Lock()
	defer ks.mu.Unlock()

	if ks.enableCount != 1 {
		t.Errorf("expected enable called once, got %d", ks.enableCount)
	}
	if len(ks.enableEndpoints) == 0 || ks.enableEndpoints[0] != profile.Cloak.RemoteHost {
		t.Errorf("expected enable endpoints[0]=%q, got %v", profile.Cloak.RemoteHost, ks.enableEndpoints)
	}
	if !ks.active {
		t.Error("expected kill switch to be active after connect")
	}
}

func TestConnect_UpdateCalledAfterWGSuccess(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{})
	if err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	ks.mu.Lock()
	defer ks.mu.Unlock()

	if ks.updateCount != 1 {
		t.Errorf("expected update called once, got %d", ks.updateCount)
	}
	if ks.updateTunnel.Name != profile.WireGuard.TunnelName {
		t.Errorf("expected update interface %q, got %q", profile.WireGuard.TunnelName, ks.updateTunnel.Name)
	}
}

func TestConnect_UsesReportedWireGuardInterfaceForKillSwitch(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{interfaceName: "PangeaVPN Tunnel"}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{})
	if err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	ks.mu.Lock()
	defer ks.mu.Unlock()

	if ks.updateCount != 1 {
		t.Errorf("expected update called once, got %d", ks.updateCount)
	}
	if ks.updateTunnel.Name != wgMgr.interfaceName {
		t.Errorf("expected update interface %q, got %q", wgMgr.interfaceName, ks.updateTunnel.Name)
	}
}

func TestConnect_WGFailure_KillSwitchStaysActive(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{startErr: errors.New("wg failed")}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{})
	if err == nil {
		t.Fatal("expected connect to fail")
	}

	ks.mu.Lock()
	defer ks.mu.Unlock()

	if ks.enableCount != 1 {
		t.Errorf("expected enable called once, got %d", ks.enableCount)
	}
	if ks.clearCount != 0 {
		t.Errorf("expected clear NOT called on failure, got %d", ks.clearCount)
	}
	if !ks.active {
		t.Error("expected kill switch to remain active after connect failure (fail-closed)")
	}
}

// TestConnect_KillSwitchIsScopedToTheReportedTunnelLUID proves the permit is scoped to
// the device the manager created, not a name a rebuild's adapter recreation can reuse.
func TestConnect_KillSwitchIsScopedToTheReportedTunnelLUID(t *testing.T) {
	profile := testProfile()
	wgMgr := &fakeWGManager{interfaceName: "PangeaVPN Tunnel", tunnelLUID: 1688849860263936}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	ks.mu.Lock()
	defer ks.mu.Unlock()
	if ks.updateTunnel.WindowsLUID != wgMgr.tunnelLUID {
		t.Errorf("kill switch tunnel LUID = %d, want %d", ks.updateTunnel.WindowsLUID, wgMgr.tunnelLUID)
	}
	if ks.updateTunnel.Name != wgMgr.interfaceName {
		t.Errorf("kill switch tunnel name = %q, want %q", ks.updateTunnel.Name, wgMgr.interfaceName)
	}
}

// TestConnect_KillSwitchUpdateFailureFailsTheConnect proves a session whose permit never
// landed is not reported connected, even though WireGuard goes on handshaking fine.
func TestConnect_KillSwitchUpdateFailureFailsTheConnect(t *testing.T) {
	profile := testProfile()
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{updateErr: errors.New("permit tunnel interface: no such interface")}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err == nil {
		t.Fatal("expected connect to fail when the tunnel permit could not be added")
	}
	if st := svc.Status(context.Background()).State; st != state.StateError {
		t.Errorf("state = %q, want ERROR", st)
	}
	if !ks.Active() {
		t.Error("expected the kill switch to stay armed — a failed connect must leave the device fail-closed")
	}

	// Left running, the tunnel belongs to nobody: no profile was ever recorded
	// for the health loop to recover, and the next Connect is refused outright by ensureNoRunningWireGuard.
	status, err := wgMgr.Status(context.Background(), profile.WireGuard)
	if err != nil {
		t.Fatalf("wireguard status failed: %v", err)
	}
	if status.Running {
		t.Error("expected the tunnel to be torn down after the permit could not be added")
	}
}

func TestConnect_CloakFailure_KillSwitchStaysActive(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{startErr: errors.New("cloak failed")}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{})
	if err == nil {
		t.Fatal("expected connect to fail")
	}

	ks.mu.Lock()
	defer ks.mu.Unlock()

	if !ks.active {
		t.Error("expected kill switch to remain active after cloak failure (fail-closed)")
	}
	if ks.clearCount != 0 {
		t.Errorf("expected clear NOT called on failure, got %d", ks.clearCount)
	}
}

func TestDisconnect_ClearsKillSwitch(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	// Connect first.
	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	// Disconnect should clear the kill switch.
	if err := svc.Disconnect(context.Background(), false); err != nil {
		t.Fatalf("disconnect failed: %v", err)
	}

	ks.mu.Lock()
	defer ks.mu.Unlock()

	if ks.clearCount != 1 {
		t.Errorf("expected clear called once, got %d", ks.clearCount)
	}
	if ks.active {
		t.Error("expected kill switch to be inactive after disconnect")
	}
}

func TestDisconnect_ClearsKillSwitchAfterFailedConnect(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{startErr: errors.New("wg failed")}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	// Connect fails — kill switch remains active.
	_ = svc.Connect(context.Background(), profile.ID, ConnectOptions{})
	if !ks.Active() {
		t.Fatal("expected kill switch active after failed connect")
	}

	// User calls disconnect to unlock.
	// Reset wg error so disconnect succeeds.
	wgMgr.mu.Lock()
	wgMgr.startErr = nil
	wgMgr.mu.Unlock()

	if err := svc.Disconnect(context.Background(), false); err != nil {
		t.Fatalf("disconnect failed: %v", err)
	}

	if ks.Active() {
		t.Error("expected kill switch cleared after disconnect")
	}
}

func TestShutdown_RetainsKillSwitchWhenPersistedStateIsUnreadable(t *testing.T) {
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	originalLoad := loadKillSwitchState
	loadKillSwitchState = func() (platform.KillSwitchState, error) {
		return platform.KillSwitchState{}, errors.New("state unavailable")
	}
	t.Cleanup(func() { loadKillSwitchState = originalLoad })

	if err := svc.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown failed: %v", err)
	}
	if ks.clearCount != 0 {
		t.Fatal("shutdown cleared the kill switch when persisted state was unreadable")
	}
}

func TestConnect_KillSwitchEnableError_ReturnsError(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{enableErr: errors.New("firewall error")}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{})
	if err == nil {
		t.Fatal("expected connect to fail when kill switch enable fails")
	}

	// Cloak and WG should not have been started.
	cloak.mu.Lock()
	cloakStarts := cloak.startCount
	cloak.mu.Unlock()

	wgMgr.mu.Lock()
	wgStarts := wgMgr.startCount
	wgMgr.mu.Unlock()

	if cloakStarts != 0 {
		t.Errorf("expected cloak not started, got %d starts", cloakStarts)
	}
	if wgStarts != 0 {
		t.Errorf("expected wg not started, got %d starts", wgStarts)
	}
}

func TestConnect_WGPreflightFailure_DoesNotEnableKillSwitch(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{preflightErr: errors.New("wireguard runtime unavailable")}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{})
	if err == nil {
		t.Fatal("expected connect to fail when wireguard preflight fails")
	}

	ks.mu.Lock()
	enableCount := ks.enableCount
	ks.mu.Unlock()
	if enableCount != 0 {
		t.Errorf("expected kill switch enable not called, got %d calls", enableCount)
	}

	cloak.mu.Lock()
	cloakStarts := cloak.startCount
	cloak.mu.Unlock()
	if cloakStarts != 0 {
		t.Errorf("expected cloak not started, got %d starts", cloakStarts)
	}
}

func TestRewriteLoopbackEndpointPort(t *testing.T) {
	tests := []struct {
		name       string
		in         string
		newPort    int
		wantSub    string
		wantRepl   bool
		mustNotSub string
	}{
		{
			name:     "rewrites loopback endpoint",
			in:       "[Interface]\nPrivateKey = x\n\n[Peer]\nPublicKey = y\nEndpoint = 127.0.0.1:51820\nAllowedIPs = 0.0.0.0/0\n",
			newPort:  54321,
			wantSub:  "Endpoint = 127.0.0.1:54321",
			wantRepl: true,
		},
		{
			name:       "ignores non-loopback endpoint",
			in:         "[Peer]\nEndpoint = 10.0.0.1:51820\n",
			newPort:    54321,
			wantRepl:   false,
			mustNotSub: "54321",
		},
		{
			name:     "preserves trailing whitespace",
			in:       "[Peer]\nEndpoint = 127.0.0.1:51820  \n",
			newPort:  9999,
			wantSub:  "Endpoint = 127.0.0.1:9999",
			wantRepl: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, replaced := rewriteLoopbackEndpointPort(tc.in, tc.newPort)
			if replaced != tc.wantRepl {
				t.Errorf("replaced = %v, want %v", replaced, tc.wantRepl)
			}
			if tc.wantSub != "" && !strings.Contains(got, tc.wantSub) {
				t.Errorf("output missing %q:\n%s", tc.wantSub, got)
			}
			if tc.mustNotSub != "" && strings.Contains(got, tc.mustNotSub) {
				t.Errorf("output should not contain %q:\n%s", tc.mustNotSub, got)
			}
		})
	}
}

func TestKillSwitchPermits_IncludesNaiveHostWhenPresent(t *testing.T) {
	profile := testProfile()
	profile.Naive = &state.NaiveProfile{
		RemoteHost: "naive.example.com",
		RemotePort: 8443,
		Username:   "u",
		Password:   "p",
	}

	permits := killSwitchPermits(profile)

	if !slices.Contains(permits, "vpn.example.com") {
		t.Errorf("killSwitchPermits() = %v, want to contain cloak host vpn.example.com", permits)
	}
	if !slices.Contains(permits, "naive.example.com") {
		t.Errorf("killSwitchPermits() = %v, want to contain naive host naive.example.com — otherwise the kill switch (armed before Connect knows which transport will succeed) blocks the Naive fallback's own connection attempt", permits)
	}
}

// Under a lockdown lock the daemon cannot resolve a transport's remote host —
// the lock blocks DNS — so the client hands over the IPs it resolved while the network was open.
func TestKillSwitchPermits_IncludesResolvedTransportIPs(t *testing.T) {
	profile := testProfile()
	profile.Naive = &state.NaiveProfile{RemoteHost: "naive.example.com", RemotePort: 8443, Username: "u", Password: "p"}
	profile.TransportEndpointIPs = []string{"203.0.113.40", "203.0.113.41"}

	permits := killSwitchPermits(profile)

	for _, want := range []string{"203.0.113.40", "203.0.113.41"} {
		if !slices.Contains(permits, want) {
			t.Errorf("killSwitchPermits() = %v, want to contain resolved transport IP %s — a hostname permit can't be resolved behind an engaged lock", permits, want)
		}
	}
}

// With the hub's addresses in hand the daemon must not ask a resolver where a
// node is: a system lookup goes out in cleartext and hands our node domains to the user's ISP.
func TestKillSwitchPermits_HubIPsReplaceNodeHostnames(t *testing.T) {
	profile := testProfile()
	profile.Cloak.RemoteHost = "192.0.2.50"
	profile.Naive = &state.NaiveProfile{RemoteHost: "naive.example.com", RemotePort: 8443, Username: "u", Password: "p"}
	profile.Reality = &state.RealityProfile{RemoteHost: "reality.example.com", RemotePort: 443, UUID: "u", PublicKey: "k", ShortID: "s"}
	profile.TransportEndpointIPs = []string{"192.0.2.50"}

	permits := killSwitchPermits(profile)

	for _, host := range permits {
		if net.ParseIP(host) == nil {
			t.Errorf("killSwitchPermits() = %v, want IP literals only; %q would need a cleartext DNS lookup", permits, host)
		}
	}
}

func TestWithTransportBypassHosts_HubIPsReplaceNodeHostnames(t *testing.T) {
	profile := testProfile()
	profile.Cloak.RemoteHost = "192.0.2.50"
	profile.Hysteria2 = &state.Hysteria2Profile{RemoteHost: "hy2.example.com", RemotePort: 443, Password: "p", ObfsPassword: "o"}
	profile.TransportEndpointIPs = []string{"192.0.2.50"}

	bypass := withTransportBypassHosts(profile)

	if slices.Contains(bypass.BypassHosts, "hy2.example.com") {
		t.Errorf("withTransportBypassHosts().BypassHosts = %v, want no node hostname — routing it would need a cleartext lookup", bypass.BypassHosts)
	}
}

func TestWithTransportBypassHosts_IncludesResolvedTransportIPs(t *testing.T) {
	profile := testProfile()
	profile.Reality = &state.RealityProfile{RemoteHost: "reality.example.com", RemotePort: 443, UUID: "u", PublicKey: "k", ShortID: "s"}
	profile.TransportEndpointIPs = []string{"203.0.113.40"}

	bypass := withTransportBypassHosts(profile)

	if !slices.Contains(bypass.BypassHosts, "203.0.113.40") {
		t.Errorf("withTransportBypassHosts().BypassHosts = %v, want the resolved transport IP so its route is installed without a lookup", bypass.BypassHosts)
	}
}

func TestWithTransportBypassHosts_HubInTunnelDropsHubRoute(t *testing.T) {
	profile := testProfile()
	profile.Cloak.RemoteHost = "192.0.2.50"
	profile.TransportEndpointIPs = []string{"192.0.2.50"}
	profile.WireGuard.BypassHosts = []string{"198.51.100.7"}
	profile.WireGuard.HubInTunnel = true

	bypass := withTransportBypassHosts(profile)

	if slices.Contains(bypass.BypassHosts, "198.51.100.7") {
		t.Errorf("withTransportBypassHosts().BypassHosts = %v, want no hub route when HubInTunnel is set", bypass.BypassHosts)
	}
	if !slices.Contains(bypass.BypassHosts, "192.0.2.50") {
		t.Errorf("withTransportBypassHosts().BypassHosts = %v, want the transport endpoint route regardless of HubInTunnel", bypass.BypassHosts)
	}
	if permits := killSwitchPermits(profile); !slices.Contains(permits, "198.51.100.7") {
		t.Errorf("killSwitchPermits() = %v, want the hub still permitted — HubInTunnel only moves its route", permits)
	}
}

func TestWithTransportBypassHosts_HubRoutedAroundTunnelByDefault(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.BypassHosts = []string{"198.51.100.7"}

	bypass := withTransportBypassHosts(profile)

	if !slices.Contains(bypass.BypassHosts, "198.51.100.7") {
		t.Errorf("withTransportBypassHosts().BypassHosts = %v, want the hub route by default", bypass.BypassHosts)
	}
}

func TestKillSwitchPermits_CloakOnlyProfileUnaffected(t *testing.T) {
	profile := testProfile()

	permits := killSwitchPermits(profile)

	if len(permits) != 1 || permits[0] != "vpn.example.com" {
		t.Errorf("killSwitchPermits() = %v, want exactly [vpn.example.com] for a Cloak-only profile", permits)
	}
}

// PermitHosts — control-plane hole in an engaged lockdown lock.

// sessionRecordStub keeps session-record persistence in memory so tests never
// touch the machine's real state directory.
type sessionRecordStub struct {
	mu  sync.Mutex
	rec sessionRecord
	has bool
}

func (s *sessionRecordStub) get() (sessionRecord, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rec, s.has
}

func (s *sessionRecordStub) set(rec sessionRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rec, s.has = rec, true
}

func stubSessionRecordStore(t *testing.T) *sessionRecordStub {
	t.Helper()
	stub := &sessionRecordStub{}
	origSave, origLoad, origRemove := saveSessionRecord, loadSessionRecord, removeSessionRecord
	saveSessionRecord = func(rec sessionRecord) error {
		stub.set(rec)
		return nil
	}
	loadSessionRecord = func() (sessionRecord, error) {
		rec, has := stub.get()
		if !has {
			return sessionRecord{}, nil
		}
		return rec, nil
	}
	removeSessionRecord = func() error {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		stub.has = false
		return nil
	}
	t.Cleanup(func() {
		saveSessionRecord, loadSessionRecord, removeSessionRecord = origSave, origLoad, origRemove
	})
	return stub
}

// stubKillSwitchState points the persisted-state reader at a fixed value for
// the duration of the test, saved by this version unless st names another.
func stubKillSwitchState(t *testing.T, st platform.KillSwitchState) {
	t.Helper()
	if st.Version == 0 {
		st.Version = platform.KillSwitchStateVersion
	}
	stubLegacyKillSwitchState(t, st)
}

// stubLegacyKillSwitchState serves st exactly, Version included.
func stubLegacyKillSwitchState(t *testing.T, st platform.KillSwitchState) {
	t.Helper()
	original := loadKillSwitchState
	loadKillSwitchState = func() (platform.KillSwitchState, error) { return st, nil }
	t.Cleanup(func() { loadKillSwitchState = original })
}

func TestPermitHosts_AddsControlPlaneIPToEngagedLock(t *testing.T) {
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubKillSwitchState(t, platform.KillSwitchState{
		Active:      true,
		AllowLAN:    true,
		EndpointIPs: []string{"198.51.100.9"},
		Locked:      true,
	})

	if err := svc.PermitHosts(context.Background(), []string{"203.0.113.7"}); err != nil {
		t.Fatalf("PermitHosts() error = %v", err)
	}

	want := []string{"198.51.100.9", "203.0.113.7"}
	if !slices.Equal(ks.enableEndpoints, want) {
		t.Errorf("Enable() endpoints = %v, want %v — the hub must be reachable through a lockdown lock or the app can never provision a profile", ks.enableEndpoints, want)
	}
	if !ks.enableAllowLAN {
		t.Error("Enable() allowLAN = false, want the persisted value (true) preserved")
	}
	if !ks.enableLocked {
		t.Error("Enable() locked = false, want the persisted lockdown flag preserved — otherwise the lock stops surviving daemon restarts")
	}
}

// Only IP literals: the lock blocks DNS, so a hostname could not be resolved
// while it is engaged, and resolving one is exactly what the lock prevents.
func TestPermitHosts_IgnoresHostnames(t *testing.T) {
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, EndpointIPs: []string{"198.51.100.9"}, Locked: true})

	err := svc.PermitHosts(context.Background(), []string{"hub.example.com"})

	if err == nil {
		t.Fatal("PermitHosts() error = nil, want an error when no permittable IP literal is known")
	}
	if ks.enableCount != 0 {
		t.Errorf("Enable() called %d times, want 0 — a hostname must never widen the lock", ks.enableCount)
	}
}

// The app only learns the hub's IP after it has talked to the hub, so on a cold
// start under lockdown it has none to send.
func TestPermitHosts_FallsBackToStoredBypassHosts(t *testing.T) {
	profile := testProfile()
	profile.Cloak.RemoteHost = "192.0.2.50"
	profile.WireGuard.BypassHosts = []string{"203.0.113.7"}
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true})

	if err := svc.PermitHosts(context.Background(), nil); err != nil {
		t.Fatalf("PermitHosts() error = %v", err)
	}

	if !slices.Equal(ks.enableEndpoints, []string{"203.0.113.7"}) {
		t.Errorf("Enable() endpoints = %v, want [203.0.113.7] from the stored profile's bypass hosts", ks.enableEndpoints)
	}
	if slices.Contains(ks.enableEndpoints, "192.0.2.50") {
		t.Error("Enable() permitted the VPN endpoint; the server's IP is only unblocked by Connect, not by a control-plane permit")
	}
}

func TestPermitHosts_NoopWhenNoLockEngaged(t *testing.T) {
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())

	if err := svc.PermitHosts(context.Background(), []string{"203.0.113.7"}); err != nil {
		t.Fatalf("PermitHosts() error = %v", err)
	}
	if ks.enableCount != 0 {
		t.Errorf("Enable() called %d times, want 0 — with no lock engaged there is nothing to open", ks.enableCount)
	}
}

func TestPermitHosts_SkipsWhenAlreadyPermitted(t *testing.T) {
	ks := &fakeKillSwitch{active: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, testProfile())
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, EndpointIPs: []string{"203.0.113.7"}, Locked: true})

	if err := svc.PermitHosts(context.Background(), []string{"203.0.113.7"}); err != nil {
		t.Fatalf("PermitHosts() error = %v", err)
	}
	if ks.enableCount != 0 {
		t.Errorf("Enable() called %d times, want 0 — the IP is already permitted", ks.enableCount)
	}
}

// Engaging a lock must not cut the app off from the hub: the server list, subscription
// state, and provisioning all run through it and can't re-resolve while the lock blocks DNS.
func TestEngageKillSwitch_PermitsStoredHubIPOnly(t *testing.T) {
	profile := testProfile()
	profile.Cloak.RemoteHost = "192.0.2.50"
	profile.WireGuard.BypassHosts = []string{"203.0.113.7"}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)

	if err := svc.EngageKillSwitch(context.Background(), profile.ID, false); err != nil {
		t.Fatalf("EngageKillSwitch() error = %v", err)
	}

	if !slices.Equal(ks.enableEndpoints, []string{"203.0.113.7"}) {
		t.Errorf("Enable() endpoints = %v, want just the hub IP [203.0.113.7]", ks.enableEndpoints)
	}
	if slices.Contains(ks.enableEndpoints, "192.0.2.50") {
		t.Error("Enable() permitted the VPN endpoint at engage time; a server's IP is only unblocked once that server is selected to connect")
	}
	if !ks.enableLocked {
		t.Error("Enable() locked = false, want a lock that survives daemon restarts")
	}
}

// Nothing provisioned yet means no hub IP is known — the lock still has to
// engage, as a pure block-all.
func TestEngageKillSwitch_BlocksAllWhenNoHubIPKnown(t *testing.T) {
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks)

	if err := svc.EngageKillSwitch(context.Background(), "", false); err != nil {
		t.Fatalf("EngageKillSwitch() error = %v", err)
	}

	if ks.enableCount != 1 {
		t.Fatalf("Enable() called %d times, want 1", ks.enableCount)
	}
	if len(ks.enableEndpoints) != 0 {
		t.Errorf("Enable() endpoints = %v, want none", ks.enableEndpoints)
	}
}

// A lock persisted by an older daemon carries no hub permit. Restarting into it
// must not leave the app unable to reach the hub — that is the state a stuck user upgrades from.
func TestReconcileStartup_ReAppliedLockdownLockRegainsHubPermit(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.BypassHosts = []string{"203.0.113.7"}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, Locked: true, EndpointIPs: nil})

	svc.reconcileStartup(context.Background())

	if !slices.Contains(ks.enableEndpoints, "203.0.113.7") {
		t.Errorf("Enable() endpoints = %v, want the hub IP re-permitted on restart", ks.enableEndpoints)
	}
	if !ks.enableLocked {
		t.Error("Enable() locked = false, want the lockdown lock re-applied as an intentional lock")
	}
}

// A crash while connected must stay fail-closed: the kill switch is re-armed
// from persisted IPs and the recorded session is handed to the retry loop.
func TestReconcileStartup_CrashKeepsKillSwitchAndReconnects(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)
	stub := stubSessionRecordStore(t)
	stub.set(sessionRecord{ProfileID: profile.ID, AllowLAN: true, PreferredTransport: "cloak"})
	stubKillSwitchState(t, platform.KillSwitchState{Active: true, AllowLAN: true, EndpointIPs: []string{"198.51.100.9"}})

	svc.reconcileStartup(context.Background())

	if ks.clearCount != 0 {
		t.Errorf("Clear() called %d times, want 0 — a crash must not drop the kill switch", ks.clearCount)
	}
	if ks.enableCount != 1 {
		t.Fatalf("Enable() called %d times, want 1 (re-arm from persisted state)", ks.enableCount)
	}
	if !slices.Contains(ks.enableEndpoints, "198.51.100.9") {
		t.Errorf("Enable() endpoints = %v, want the persisted endpoint kept permitted", ks.enableEndpoints)
	}
	if ks.enableLocked {
		t.Error("Enable() locked = true, want a non-lockdown re-arm")
	}
	current, ok := svc.getCurrentProfile()
	if !ok || current.ID != profile.ID {
		t.Errorf("current profile = %v (ok=%v), want the recorded session's profile so recovery can rebuild it", current.ID, ok)
	}
	if opts := svc.getSessionOpts(); !opts.AllowLAN || opts.PreferredTransport != "cloak" {
		t.Errorf("session opts = %+v, want the recorded AllowLAN/transport restored", opts)
	}
	if currentState, _ := svc.machine.Get(); currentState != state.StateError {
		t.Errorf("state = %v, want StateError so the health loop redials the session", currentState)
	}
}

func TestSessionRecord_SavedWithSessionAndRemovedOnClear(t *testing.T) {
	profile := testProfile()
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)
	stub := stubSessionRecordStore(t)

	svc.setCurrentProfile(profile)
	svc.setSessionOpts(ConnectOptions{AllowLAN: true, PreferredTransport: "naive"})

	rec, has := stub.get()
	if !has {
		t.Fatal("session record not saved after setCurrentProfile+setSessionOpts")
	}
	if rec.ProfileID != profile.ID || !rec.AllowLAN || rec.PreferredTransport != "naive" {
		t.Errorf("session record = %+v, want the live session's profile and options", rec)
	}

	svc.clearCurrentProfile(false)
	if _, has := stub.get(); has {
		t.Error("session record still present after clearCurrentProfile; a clean disconnect must not be redialled after a crash")
	}
}

func TestWithTransportBypassHosts_IncludesNaiveHostWhenPresent(t *testing.T) {
	profile := testProfile()
	profile.Naive = &state.NaiveProfile{
		RemoteHost: "naive.example.com",
		RemotePort: 8443,
		Username:   "u",
		Password:   "p",
	}

	wgProfile := withTransportBypassHosts(profile)

	if !slices.Contains(wgProfile.BypassHosts, "vpn.example.com") {
		t.Errorf("BypassHosts = %v, want to contain cloak host vpn.example.com", wgProfile.BypassHosts)
	}
	if !slices.Contains(wgProfile.BypassHosts, "naive.example.com") {
		t.Errorf("BypassHosts = %v, want to contain naive host naive.example.com", wgProfile.BypassHosts)
	}
}

func TestWithTransportBypassHosts_CloakOnlyProfileUnaffected(t *testing.T) {
	profile := testProfile()

	wgProfile := withTransportBypassHosts(profile)

	if len(wgProfile.BypassHosts) != 1 || wgProfile.BypassHosts[0] != "vpn.example.com" {
		t.Errorf("BypassHosts = %v, want exactly [vpn.example.com] for a Cloak-only profile", wgProfile.BypassHosts)
	}
}

func TestKillSwitchPermitsAndBypassHosts_SkipEmptyNaiveRemoteHost(t *testing.T) {
	profile := testProfile()
	profile.Naive = &state.NaiveProfile{
		RemoteHost: "   ", // whitespace-only, same as "unset" per strings.TrimSpace
		RemotePort: 8443,
		Username:   "u",
		Password:   "p",
	}

	permits := killSwitchPermits(profile)
	if len(permits) != 1 || permits[0] != "vpn.example.com" {
		t.Errorf("killSwitchPermits() = %v, want exactly [vpn.example.com] when Naive.RemoteHost is blank", permits)
	}

	wgProfile := withTransportBypassHosts(profile)
	if len(wgProfile.BypassHosts) != 1 || wgProfile.BypassHosts[0] != "vpn.example.com" {
		t.Errorf("BypassHosts = %v, want exactly [vpn.example.com] when Naive.RemoteHost is blank", wgProfile.BypassHosts)
	}
}

func TestConnect_UsesEphemeralCloakPortAndRewritesEndpoint(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.ConfigText = "[Interface]\nPrivateKey = YWJjZGVmZw==\n\n[Peer]\nPublicKey = eHl6MTIzNDU=\nEndpoint = 127.0.0.1:51820\nAllowedIPs = 0.0.0.0/0\n"

	cloak := &fakeCloakManager{boundLocalPort: 61234}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	cloak.mu.Lock()
	if cloak.startLocalPort != 0 {
		t.Errorf("cloak.Start should receive LocalPort=0 to request ephemeral; got %d", cloak.startLocalPort)
	}
	cloak.mu.Unlock()

	stored, ok := svc.getCurrentProfile()
	if !ok {
		t.Fatal("expected current profile to be set after connect")
	}
	if stored.Cloak.LocalPort != 61234 {
		t.Errorf("stored profile Cloak.LocalPort = %d, want 61234 (bound port)", stored.Cloak.LocalPort)
	}
}

func TestConnect_UsesEphemeralNaivePortAndRewritesEndpoint(t *testing.T) {
	profile := testProfile()
	profile.Naive = &state.NaiveProfile{
		RemoteHost: "naive.example.com",
		RemotePort: 8443,
		LocalPort:  51823,
		Username:   "u",
		Password:   "p",
	}
	profile.WireGuard.ConfigText = "[Interface]\nPrivateKey = YWJjZGVmZw==\n\n[Peer]\nPublicKey = eHl6MTIzNDU=\nEndpoint = 127.0.0.1:51823\nAllowedIPs = 0.0.0.0/0\n"

	cloak := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naive := &fakeNaiveManager{boundLocalPort: 61235}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, naive, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	naive.mu.Lock()
	if naive.startLocalPort != 0 {
		t.Errorf("naive.Start should receive LocalPort=0 to request ephemeral (same Windows Hyper-V exclusion-range reasoning as Cloak); got %d", naive.startLocalPort)
	}
	naive.mu.Unlock()

	stored, ok := svc.getCurrentProfile()
	if !ok {
		t.Fatal("expected current profile to be set after connect")
	}
	if stored.Naive == nil {
		t.Fatal("expected stored profile to carry Naive config")
	}
	if stored.Naive.LocalPort != 61235 {
		t.Errorf("stored profile Naive.LocalPort = %d, want 61235 (bound port)", stored.Naive.LocalPort)
	}
}

func TestConnect_CloakOnlyProfile_DoesNotAttemptNaive(t *testing.T) {
	profile := state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
	cloakMgr := &fakeCloakManager{}
	naiveMgr := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if !cloakMgr.startCalled {
		t.Fatalf("expected cloak.Start to be called")
	}
	if naiveMgr.startCalled {
		t.Fatalf("naive.Start should not be called when profile.Naive is nil")
	}
	status := svc.Status(context.Background())
	if status.ActiveTransport != "cloak" {
		t.Fatalf("ActiveTransport = %q, want cloak", status.ActiveTransport)
	}
}

func TestConnect_CloakFails_FallsBackToNaive(t *testing.T) {
	profile := state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Naive: &state.NaiveProfile{RemoteHost: "example.com", RemotePort: 443, Username: "u", Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if !cloakMgr.startCalled {
		t.Fatalf("expected cloak.Start to be attempted first")
	}
	if !naiveMgr.startCalled {
		t.Fatalf("expected naive.Start to be attempted after cloak failed")
	}
	status := svc.Status(context.Background())
	if status.ActiveTransport != "naive" {
		t.Fatalf("ActiveTransport = %q, want naive", status.ActiveTransport)
	}
}

func TestConnect_PreferredTransportCloak_DoesNotFallBackOnFailure(t *testing.T) {
	profile := state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Naive: &state.NaiveProfile{RemoteHost: "example.com", RemotePort: 443, Username: "u", Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "cloak"})
	if err == nil {
		t.Fatal("expected Connect to fail — cloak failed and cloak-only mode should not fall back")
	}
	if naiveMgr.startCalled {
		t.Fatal("naive.Start should not be called when PreferredTransport is cloak")
	}
}

func TestConnect_PreferredTransportNaive_SkipsCloakEntirely(t *testing.T) {
	profile := state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Naive: &state.NaiveProfile{RemoteHost: "naive.example.com", RemotePort: 8443, Username: "u", Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
	cloakMgr := &fakeCloakManager{}
	naiveMgr := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if cloakMgr.startCalled {
		t.Fatal("cloak.Start should not be called when PreferredTransport is naive")
	}
	if !naiveMgr.startCalled {
		t.Fatal("expected naive.Start to be called")
	}
	status := svc.Status(context.Background())
	if status.ActiveTransport != "naive" {
		t.Fatalf("ActiveTransport = %q, want naive", status.ActiveTransport)
	}
}

func TestConnect_PreferredTransportNaive_ErrorsWhenProfileHasNoNaiveConfig(t *testing.T) {
	profile := state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
	cloakMgr := &fakeCloakManager{}
	naiveMgr := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "naive"})
	if err == nil {
		t.Fatal("expected Connect to fail — profile has no naive configuration")
	}
	if cloakMgr.startCalled || naiveMgr.startCalled {
		t.Fatal("neither transport should be started when naive is requested but unconfigured")
	}
}

// TestConnect_NoWireGuardHandshake_DoesNotConnect proves the readiness gate: a transport
// whose process starts but never handshakes doesn't count as connected, and WireGuard is torn down.
func TestConnect_NoWireGuardHandshake_DoesNotConnect(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{noHandshake: true}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{PreferredTransport: "cloak"})
	if err == nil {
		t.Fatal("expected connect to fail when WireGuard never handshakes")
	}
	if st := svc.Status(context.Background()).State; st == state.StateConnected {
		t.Fatalf("state = %q, want not CONNECTED", st)
	}
	wgMgr.mu.Lock()
	running := wgMgr.running
	wgMgr.mu.Unlock()
	if running {
		t.Error("expected WireGuard to be stopped after handshake failure")
	}
}

// TestConnect_FallsBackWhenTransportStartsButHandshakeNeverCompletes proves handshake is
// the fallback trigger: cloak starts cleanly but never lands one, so the daemon tries naive.
func TestConnect_FallsBackWhenTransportStartsButHandshakeNeverCompletes(t *testing.T) {
	profile := state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Naive: &state.NaiveProfile{RemoteHost: "example.com", RemotePort: 443, Username: "u", Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
	cloak := &fakeCloakManager{}
	naive := &fakeNaiveManager{}
	// Handshake only completes once the second transport (naive) brings WG up.
	wgMgr := &fakeWGManager{handshakeOnStart: 2}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, naive, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	status := svc.Status(context.Background())
	if status.State != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED", status.State)
	}
	if status.ActiveTransport != "naive" {
		t.Fatalf("ActiveTransport = %q, want naive (cloak started but carried no handshake)", status.ActiveTransport)
	}
	if cloak.stopCount == 0 {
		t.Error("expected cloak to be stopped after its tunnel failed to handshake")
	}
	if !naive.startCalled {
		t.Error("expected naive to be attempted after cloak")
	}
}

// TestConnect_ConnectedReportsWireGuardHandshake proves the successful path
// surfaces the handshake time in status.
func TestConnect_ConnectedReportsWireGuardHandshake(t *testing.T) {
	profile := testProfile()
	cloak := &fakeCloakManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, &fakeNaiveManager{}, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	status := svc.Status(context.Background())
	if status.State != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED", status.State)
	}
	if status.WireGuard.LastHandshakeUnix <= 0 {
		t.Fatal("expected a non-zero WireGuard handshake time once connected")
	}
}

// silentTunnelProfile builds a cloak + naive profile for the silent-tunnel
// health-check tests.
func silentTunnelProfile() state.Profile {
	return state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Naive: &state.NaiveProfile{RemoteHost: "example.com", RemotePort: 443, Username: "u", Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
}

// goSilent makes the tunnel look silent: the newest handshake is well past the
// stale window, as after a suspend/resume that killed the transport's session.
func goSilent(wgMgr *fakeWGManager) {
	wgMgr.mu.Lock()
	defer wgMgr.mu.Unlock()
	wgMgr.handshakeUnix = time.Now().Add(-(wireGuardHandshakeStaleAfter + time.Minute)).Unix()
}

// TestHealthCheck_SilentTunnelRebuildsSession proves the health check recovers a tunnel
// that goes silent mid-session: dead even though the transport and interface still report running.
func TestHealthCheck_SilentTunnelRebuildsSession(t *testing.T) {
	profile := silentTunnelProfile()
	cloak := &fakeCloakManager{}
	naive := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, naive, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	wgMgr.mu.Lock()
	startsAfterConnect := wgMgr.startCount
	wgMgr.mu.Unlock()

	goSilent(wgMgr)
	svc.runHealthCheck(context.Background())

	status := svc.Status(context.Background())
	if status.State != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED after the silent tunnel was rebuilt", status.State)
	}
	if status.ActiveTransport != "naive" {
		t.Errorf("ActiveTransport = %q, want naive (the rebuild reuses the session's transport)", status.ActiveTransport)
	}
	naive.mu.Lock()
	naiveStopped := naive.stopCalled
	naive.mu.Unlock()
	if !naiveStopped {
		t.Error("expected the transport to be stopped during the rebuild; a restart is the only thing that re-dials its session")
	}
	wgMgr.mu.Lock()
	restarts := wgMgr.startCount - startsAfterConnect
	wgMgr.mu.Unlock()
	if restarts != 1 {
		t.Errorf("wireguard restarts during rebuild = %d, want 1", restarts)
	}
	if !ks.Active() {
		t.Error("expected the kill switch to stay armed across the rebuild — the device must be fail-closed while the tunnel is down")
	}
	if ks.clearCount != 0 {
		t.Errorf("kill switch clear count = %d, want 0 across a rebuild", ks.clearCount)
	}
}

// TestHealthCheck_SilentTunnelRebuildFailureMarksError proves a silent tunnel
// that cannot be rebuilt still surfaces as an error rather than sitting there reporting connected.
func TestHealthCheck_SilentTunnelRebuildFailureMarksError(t *testing.T) {
	profile := silentTunnelProfile()
	cloak := &fakeCloakManager{}
	naive := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, naive, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	// The transport now refuses to come back — e.g. its server is unreachable
	// on the network the host woke up on.
	naive.mu.Lock()
	naive.startErr = errors.New("boom")
	naive.mu.Unlock()

	goSilent(wgMgr)
	svc.runHealthCheck(context.Background())

	if st := svc.Status(context.Background()).State; st != state.StateError {
		t.Fatalf("state = %q, want ERROR after a failed rebuild", st)
	}
	if !ks.Active() {
		t.Error("expected the kill switch to stay armed after a failed rebuild")
	}
}

// recoveryTestService is a connected naive session wired for deterministic
// recovery: no backoff to wait out and a network that always looks usable.
func recoveryTestService(t *testing.T) (*Service, *fakeNaiveManager, *fakeWGManager, *fakeKillSwitch) {
	t.Helper()
	naive := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, naive, wgMgr, ks, silentTunnelProfile())
	svc.recoveryDelays = []time.Duration{0}
	svc.networkKey = func() string { return "eth0:192.0.2.10" }

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	return svc, naive, wgMgr, ks
}

// dropSession makes the tunnel go silent with a transport that refuses to come
// back — the laptop that woke up before its network did.
func dropSession(naive *fakeNaiveManager, wgMgr *fakeWGManager) {
	naive.mu.Lock()
	naive.startErr = errors.New("dial udp 192.0.2.1:8488: connect: network is unreachable")
	naive.mu.Unlock()
	goSilent(wgMgr)
}

// restoreNetwork lets the transport dial again and forgets the previous start
// so the next one is observable.
func restoreNetwork(naive *fakeNaiveManager) {
	naive.mu.Lock()
	naive.startErr = nil
	naive.startCalled = false
	naive.mu.Unlock()
}

func transportStarted(naive *fakeNaiveManager) bool {
	naive.mu.Lock()
	defer naive.mu.Unlock()
	return naive.startCalled
}

// Laptop-wake case: a rebuild that finds no route out is a hold (kill switch
// armed, no backoff burnt), and the session comes back on its own with the link.
func TestHealthCheck_RetriesAfterFailedRebuild(t *testing.T) {
	svc, naive, wgMgr, ks := recoveryTestService(t)

	dropSession(naive, wgMgr)
	svc.runHealthCheck(context.Background())

	status := svc.Status(context.Background())
	if status.State != state.StateError {
		t.Fatalf("state = %q, want ERROR after the first rebuild failed", status.State)
	}
	if status.Detail != offlineHoldDetail {
		t.Errorf("detail = %q, want %q", status.Detail, offlineHoldDetail)
	}
	if !status.Offline {
		t.Error("Offline = false, want the unreachable rebuild reported as no internet")
	}
	if status.Reconnecting {
		t.Error("Reconnecting = true, want a hold rather than a booked attempt while offline")
	}

	restoreNetwork(naive)
	svc.onNetworkChanged()
	svc.runHealthCheck(context.Background())

	status = svc.Status(context.Background())
	if status.State != state.StateConnected {
		t.Fatalf("state = %q (%s), want CONNECTED after the retry", status.State, status.Detail)
	}
	if status.Reconnecting || status.Offline {
		t.Errorf("Reconnecting = %v, Offline = %v after the session came back", status.Reconnecting, status.Offline)
	}
	if !transportStarted(naive) {
		t.Error("expected the retry to restart the transport")
	}
	if !ks.Active() {
		t.Error("expected the kill switch to stay armed across the failed rebuild and the retry")
	}
}

// TestHealthCheck_RecoveryWaitsOutTheBackoff proves the retries are paced. An
// unreachable server would otherwise be re-dialled on every 3s tick forever.
func TestHealthCheck_RecoveryWaitsOutTheBackoff(t *testing.T) {
	svc, naive, wgMgr, _ := recoveryTestService(t)
	svc.recoveryDelays = []time.Duration{time.Hour}

	dropSession(naive, wgMgr)
	svc.runHealthCheck(context.Background())

	restoreNetwork(naive)
	svc.runHealthCheck(context.Background())

	if transportStarted(naive) {
		t.Error("expected no second attempt while the backoff is still running")
	}
	if st := svc.Status(context.Background()).State; st != state.StateError {
		t.Fatalf("state = %q, want ERROR while waiting for the next attempt", st)
	}
}

// TestHealthCheck_RecoveryWaitsForUsableNetwork proves a host with no address
// to dial from is waited on rather than retried against while the WiFi re-associates.
func TestHealthCheck_RecoveryWaitsForUsableNetwork(t *testing.T) {
	svc, naive, wgMgr, _ := recoveryTestService(t)

	var networkKeyMu sync.Mutex
	networkKey := ""
	svc.networkKey = func() string {
		networkKeyMu.Lock()
		defer networkKeyMu.Unlock()
		return networkKey
	}

	dropSession(naive, wgMgr)
	svc.runHealthCheck(context.Background())

	restoreNetwork(naive)
	svc.runHealthCheck(context.Background())
	if transportStarted(naive) {
		t.Fatal("expected no reconnect attempt while the host has no usable network")
	}

	networkKeyMu.Lock()
	networkKey = "wlan0:192.0.2.55"
	networkKeyMu.Unlock()

	svc.runHealthCheck(context.Background())
	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED once the network is back", st)
	}
}

// TestDisconnect_DoesNotBlockOnNetworkRepair proves the post-disconnect route
// repair cannot hold the user in DISCONNECTING; it runs after the state flip.
func TestDisconnect_DoesNotBlockOnNetworkRepair(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)

	started := make(chan []string, 1)
	release := make(chan struct{})
	svc.networkRepair = func(ctx context.Context, tunnelNames []string) ([]string, error) {
		started <- tunnelNames
		<-release
		return []string{"repaired"}, nil
	}

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- svc.Disconnect(context.Background(), false) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("disconnect failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("disconnect blocked on the network repair")
	}

	if st, _ := svc.machine.Get(); st != state.StateDisconnected {
		t.Fatalf("state = %q, want DISCONNECTED while repair is still running", st)
	}
	select {
	case names := <-started:
		if len(names) == 0 || names[0] != profile.WireGuard.TunnelName {
			t.Fatalf("repair got tunnel names %v, want [%s]", names, profile.WireGuard.TunnelName)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("network repair was never started")
	}
	close(release)
}

// TestConnect_CancelsPendingNetworkRepair proves a reconnect cannot race a
// still-running repair that would renew adapters under the new tunnel.
func TestConnect_CancelsPendingNetworkRepair(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)

	cancelled := make(chan struct{})
	svc.networkRepair = func(ctx context.Context, tunnelNames []string) ([]string, error) {
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	}

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	if err := svc.Disconnect(context.Background(), false); err != nil {
		t.Fatalf("disconnect failed: %v", err)
	}
	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("reconnect failed: %v", err)
	}

	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("reconnect did not cancel the pending network repair")
	}
}

// TestConnect_TunnelPermittedBeforeDataPathProbe proves the kill switch opens
// for the tunnel adapter before the bring-up probe, or the probe hits the lock.
func TestConnect_TunnelPermittedBeforeDataPathProbe(t *testing.T) {
	profile := testProfile()
	// The gate only probes when the session has resolvers to ask.
	profile.WireGuard.ConfigText = strings.Replace(profile.WireGuard.ConfigText, "[Interface]\n", "[Interface]\nDNS = 10.0.0.53\n", 1)
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)

	probed := make(chan int, 1)
	svc.probeResolver = func(context.Context, string, string) error {
		ks.mu.Lock()
		updates := ks.updateCount
		ks.mu.Unlock()
		probed <- updates
		return nil
	}

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	select {
	case updates := <-probed:
		if updates == 0 {
			t.Fatal("data-path probe ran before the kill switch permitted the tunnel")
		}
	default:
		t.Fatal("data-path probe never ran")
	}
}

// TestStatus_ReportsTransportBeingTriedWhileConnecting proves /status names
// the candidate under trial mid-connect, and clears it once one wins.
func TestStatus_ReportsTransportBeingTriedWhileConnecting(t *testing.T) {
	profile := testProfile()
	profile.WireGuard.ConfigText = strings.Replace(profile.WireGuard.ConfigText, "[Interface]\n", "[Interface]\nDNS = 10.0.0.53\n", 1)
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)

	seen := make(chan string, 1)
	svc.probeResolver = func(context.Context, string, string) error {
		seen <- svc.Status(context.Background()).ConnectingTransport
		return nil
	}

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	select {
	case kind := <-seen:
		if kind != "cloak" {
			t.Errorf("mid-connect ConnectingTransport = %q, want %q", kind, "cloak")
		}
	default:
		t.Fatal("data-path probe never ran")
	}
	status := svc.Status(context.Background())
	if status.ConnectingTransport != "" {
		t.Errorf("post-connect ConnectingTransport = %q, want empty", status.ConnectingTransport)
	}
	if status.ActiveTransport != "cloak" {
		t.Errorf("post-connect ActiveTransport = %q, want %q", status.ActiveTransport, "cloak")
	}
}

// TestConnect_FailedReconnectRestartsNetworkRepair proves a reconnect that
// cancels the repair but then fails cannot strand a broken host network.
func TestConnect_FailedReconnectRestartsNetworkRepair(t *testing.T) {
	profile := testProfile()
	wgMgr := &fakeWGManager{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, &fakeKillSwitch{}, profile)

	var calls int
	var callsMu sync.Mutex
	restarted := make(chan struct{}, 1)
	svc.networkRepair = func(ctx context.Context, tunnelNames []string) ([]string, error) {
		callsMu.Lock()
		calls++
		first := calls == 1
		callsMu.Unlock()
		if first {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		restarted <- struct{}{}
		return nil, nil
	}

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	if err := svc.Disconnect(context.Background(), false); err != nil {
		t.Fatalf("disconnect failed: %v", err)
	}

	wgMgr.mu.Lock()
	wgMgr.startErr = errors.New("wg refuses to start")
	wgMgr.mu.Unlock()
	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err == nil {
		t.Fatal("expected reconnect to fail")
	}

	select {
	case <-restarted:
	case <-time.After(3 * time.Second):
		t.Fatal("failed reconnect did not restart the cancelled network repair")
	}
}

// TestHealthCheck_DisconnectEndsRecovery proves the retry loop is the user's to
// stop: a session they tore down themselves must never be dialled again.
func TestHealthCheck_DisconnectEndsRecovery(t *testing.T) {
	svc, naive, wgMgr, _ := recoveryTestService(t)

	dropSession(naive, wgMgr)
	svc.runHealthCheck(context.Background())

	if err := svc.Disconnect(context.Background(), false); err != nil {
		t.Fatalf("disconnect after a failed rebuild: %v", err)
	}

	restoreNetwork(naive)
	svc.runHealthCheck(context.Background())

	if transportStarted(naive) {
		t.Error("expected no reconnect attempt after the user disconnected")
	}
	if st := svc.Status(context.Background()).State; st != state.StateDisconnected {
		t.Fatalf("state = %q, want DISCONNECTED to stay put", st)
	}
}

// TestHealthCheck_RecoveryLeavesALiveTunnelAlone proves recovery only rebuilds broken
// sessions: tearing down one still carrying traffic just because Connect was refused is the bug.
func TestHealthCheck_RecoveryLeavesALiveTunnelAlone(t *testing.T) {
	svc, naive, wgMgr, _ := recoveryTestService(t)

	wgMgr.mu.Lock()
	stopsBefore := wgMgr.stopCount
	wgMgr.mu.Unlock()

	svc.setError("profile p2 is active; disconnect before connecting profile p1")
	restoreNetwork(naive)
	svc.runHealthCheck(context.Background())

	wgMgr.mu.Lock()
	stopsAfter := wgMgr.stopCount
	wgMgr.mu.Unlock()
	if stopsAfter != stopsBefore {
		t.Errorf("wireguard was torn down (%d -> %d stops) for a session that was never broken", stopsBefore, stopsAfter)
	}
	if transportStarted(naive) {
		t.Error("expected no transport restart while the tunnel is still handshaking")
	}
	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED restored on a live tunnel", st)
	}
}

// TestHealthCheck_HeldWhileTheHostResumes proves the grace period after a
// detected resume holds off rebuilding into a network that has not come back yet.
func TestHealthCheck_HeldWhileTheHostResumes(t *testing.T) {
	svc, _, wgMgr, _ := recoveryTestService(t)

	wgMgr.mu.Lock()
	stopsBefore := wgMgr.stopCount
	wgMgr.mu.Unlock()

	goSilent(wgMgr)
	svc.holdHealthChecks(time.Minute)
	svc.runHealthCheck(context.Background())

	wgMgr.mu.Lock()
	stopsAfter := wgMgr.stopCount
	wgMgr.mu.Unlock()
	if stopsAfter != stopsBefore {
		t.Errorf("wireguard was torn down (%d -> %d stops) during the resume grace period", stopsBefore, stopsAfter)
	}
	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED while health checks are held", st)
	}
}

// TestHealthCheck_SilentTunnelWaitsForNetwork proves a silent tunnel is left
// alone while the host has no network to rebuild on (mid-resume, AP change).
func TestHealthCheck_SilentTunnelWaitsForNetwork(t *testing.T) {
	svc, naive, wgMgr, _ := recoveryTestService(t)
	svc.networkKey = func() string { return "" }

	wgMgr.mu.Lock()
	stopsBefore := wgMgr.stopCount
	wgMgr.mu.Unlock()

	goSilent(wgMgr)
	restoreNetwork(naive)
	svc.runHealthCheck(context.Background())

	wgMgr.mu.Lock()
	stopsAfter := wgMgr.stopCount
	wgMgr.mu.Unlock()
	if stopsAfter != stopsBefore {
		t.Errorf("wireguard was torn down (%d -> %d stops) while the host had no network", stopsBefore, stopsAfter)
	}
	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED while waiting for the network to come back", st)
	}

	svc.networkKey = func() string { return "eth0:192.0.2.10" }
	svc.runHealthCheck(context.Background())
	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED after the rebuild once the network is back", st)
	}
	if !transportStarted(naive) {
		t.Error("expected the rebuild to run once the network came back")
	}
}

// TestHealthCheck_SilentTunnelRebuildRepointsEndpoint proves the rebuilt tunnel is aimed
// at the *new* bridge's bound port, not the stale one mutated into the live profile.
func TestHealthCheck_SilentTunnelRebuildRepointsEndpoint(t *testing.T) {
	profile := silentTunnelProfile()
	profile.Naive.LocalPort = 51821
	cloak := &fakeCloakManager{}
	naive := &fakeNaiveManager{boundLocalPort: 61235}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, naive, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	// The second bridge binds the same ephemeral port as the first — the case that catches
	// a rebuild seeded from the mutated profile, where bound == configured and nothing rewrites.
	goSilent(wgMgr)
	svc.runHealthCheck(context.Background())

	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED after rebuild", st)
	}
	wgMgr.mu.Lock()
	config := wgMgr.lastStartConfig
	wgMgr.mu.Unlock()
	if !strings.Contains(config, "Endpoint=127.0.0.1:61235") {
		t.Errorf("rebuilt wireguard config = %q, want the bridge port 61235", config)
	}
}

// TestHealthCheck_SilentTunnelRebuildKeepsAllowLAN proves the rebuild restores
// the session the user asked for: AllowLAN shapes both the WireGuard AllowedIPs and the kill switch.
func TestHealthCheck_SilentTunnelRebuildKeepsAllowLAN(t *testing.T) {
	profile := silentTunnelProfile()
	cloak := &fakeCloakManager{}
	naive := &fakeNaiveManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloak, naive, wgMgr, ks, profile)

	opts := ConnectOptions{PreferredTransport: "naive", AllowLAN: true, Lockdown: true}
	if err := svc.Connect(context.Background(), "p1", opts); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	goSilent(wgMgr)
	svc.runHealthCheck(context.Background())

	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED after rebuild", st)
	}
	if got := svc.getSessionOpts(); got != opts {
		t.Errorf("session options after rebuild = %+v, want %+v", got, opts)
	}
}

// TestHealthCheck_SilentTunnelInPlaceRebuildKeepsDevice proves an in-place
// manager (Windows, macOS) recovers a silent tunnel without dropping the adapter.
func TestHealthCheck_SilentTunnelInPlaceRebuildKeepsDevice(t *testing.T) {
	profile := silentTunnelProfile()
	naive := &fakeNaiveManager{}
	wgMgr := &fakeInPlaceWGManager{}
	ks := &fakeKillSwitch{}
	machine := state.NewMachine()
	logs := state.NewLogStore(100)
	config := testConfigStore(t, profile)
	svc := NewService(machine, logs, config, &fakeCloakManager{}, naive, &fakeRealityManager{}, &fakeHysteria2Manager{}, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, wgMgr, ks)
	stubSessionRecordStore(t)
	svc.handshakeTimeout = 200 * time.Millisecond
	svc.networkRepair = func(context.Context, []string) ([]string, error) { return nil, nil }
	svc.networkKey = func() string { return "eth0:192.0.2.10" }
	svc.hostInternet = func() (bool, bool) { return false, false }

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "naive"}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	wgMgr.mu.Lock()
	stopsBefore, startsBefore := wgMgr.stopCount, wgMgr.startCount
	wgMgr.mu.Unlock()

	goSilent(&wgMgr.fakeWGManager)
	svc.runHealthCheck(context.Background())

	if st := svc.Status(context.Background()).State; st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED after an in-place rebuild", st)
	}
	wgMgr.mu.Lock()
	defer wgMgr.mu.Unlock()
	if wgMgr.stopCount != stopsBefore {
		t.Errorf("in-place rebuild tore the device down (%d -> %d stops); the adapter should stay up", stopsBefore, wgMgr.stopCount)
	}
	if wgMgr.startCount != startsBefore+1 {
		t.Errorf("wireguard starts during in-place rebuild = %d, want 1 (re-point over the restarted transport)", wgMgr.startCount-startsBefore)
	}
	if !naive.stopCalled {
		t.Error("expected the transport to be restarted during the rebuild")
	}
	if !ks.Active() {
		t.Error("kill switch must stay armed across the rebuild")
	}
}

// TestWaitForWireGuardHandshake_MinHandshakeRejectsStaleReuse proves a device
// reused in place is judged on a fresh handshake, not its pre-sleep one.
func TestWaitForWireGuardHandshake_MinHandshakeRejectsStaleReuse(t *testing.T) {
	wgMgr := &fakeWGManager{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, &fakeKillSwitch{})
	svc.handshakeTimeout = 120 * time.Millisecond
	profile := silentTunnelProfile().WireGuard

	stale := time.Now().Add(-5 * time.Minute).Unix()
	wgMgr.mu.Lock()
	wgMgr.running = true
	wgMgr.handshakeUnix = stale
	wgMgr.mu.Unlock()

	if err := svc.waitForWireGuardHandshake(withMinHandshake(context.Background(), stale), profile); err == nil {
		t.Fatal("stale reused handshake was accepted; want a timeout waiting for a newer one")
	}
	if err := svc.waitForWireGuardHandshake(context.Background(), profile); err != nil {
		t.Fatalf("non-zero handshake rejected without a minimum: %v", err)
	}

	wgMgr.mu.Lock()
	wgMgr.handshakeUnix = stale + 60
	wgMgr.mu.Unlock()
	if err := svc.waitForWireGuardHandshake(withMinHandshake(context.Background(), stale), profile); err != nil {
		t.Fatalf("fresh handshake past the minimum rejected: %v", err)
	}
}

// TestWaitForWireGuardHandshake_NoticesItAtOnce: whatever the poll adds, every
// connect, switch and rebuild waits for it.
func TestWaitForWireGuardHandshake_NoticesItAtOnce(t *testing.T) {
	wgMgr := &fakeWGManager{noHandshake: true}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, &fakeKillSwitch{})
	svc.handshakeTimeout = 10 * time.Second
	profile := silentTunnelProfile().WireGuard
	synctest.Test(t, func(t *testing.T) {
		wgMgr.mu.Lock()
		wgMgr.running = true
		wgMgr.mu.Unlock()
		const roundTrip = 210 * time.Millisecond
		start := time.Now()
		go func() {
			time.Sleep(roundTrip)
			wgMgr.mu.Lock()
			wgMgr.noHandshake = false
			wgMgr.mu.Unlock()
		}()
		if err := svc.waitForWireGuardHandshake(context.Background(), profile); err != nil {
			t.Fatal(err)
		}
		if late := time.Since(start) - roundTrip; late > 25*time.Millisecond {
			t.Fatalf("noticed %v after the handshake", late)
		}
	})
}

// transportMemoryProfile builds a profile with cloak + naive + reality all
// configured, for the per-network transport-memory tests.
func transportMemoryProfile() state.Profile {
	return state.Profile{
		ID:      "p1",
		Name:    "p1",
		Cloak:   state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Naive:   &state.NaiveProfile{RemoteHost: "example.com", RemotePort: 443, Username: "u", Password: "p"},
		Reality: &state.RealityProfile{RemoteHost: "reality.example.com", RemotePort: 8443, UUID: "u", PublicKey: "k", ShortID: "ab12"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
}

// TestConnect_RecordsLastGoodTransportForNetwork proves the daemon remembers which
// transport established the tunnel, keyed by network: cloak fails, naive succeeds and is recorded.
func TestConnect_RecordsLastGoodTransportForNetwork(t *testing.T) {
	// cloak + naive only, so the second transport attempted is deterministically
	// naive regardless of the wider cascade order.
	profile := state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Naive: &state.NaiveProfile{RemoteHost: "example.com", RemotePort: 443, Username: "u", Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
	cloak := &fakeCloakManager{}
	naive := &fakeNaiveManager{}
	// Handshake only completes on the second transport's WG bring-up (naive).
	wgMgr := &fakeWGManager{handshakeOnStart: 2}
	ks := &fakeKillSwitch{}
	mem := &fakeTransportMemory{}
	svc := newTestService(t, cloak, naive, wgMgr, ks, profile)
	svc.transportMemory = mem
	svc.networkKey = func() string { return "wifi-home" }

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	if got := svc.Status(context.Background()).ActiveTransport; got != "naive" {
		t.Fatalf("ActiveTransport = %q, want naive", got)
	}
	if got, _ := mem.Lookup("wifi-home"); got != "naive" {
		t.Fatalf("remembered transport = %q, want naive", got)
	}
}

// TestConnect_TriesRememberedTransportFirst proves the remembered transport is attempted
// before the rest of the cascade: naive works, so neither reality nor cloak ever starts.
// Racing is off so "never starts" holds; TestConnect_Race_RememberedTransportStillWins covers it on.
func TestConnect_TriesRememberedTransportFirst(t *testing.T) {
	profile := transportMemoryProfile()
	cloak := &fakeCloakManager{}
	naive := &fakeNaiveManager{}
	reality := &fakeRealityManager{}
	wgMgr := &fakeWGManager{} // live tunnel: whichever transport is tried first handshakes
	ks := &fakeKillSwitch{}
	mem := &fakeTransportMemory{entries: map[string]string{"wifi-home": "naive"}}
	svc := newTestServiceWithReality(t, cloak, naive, reality, wgMgr, ks, profile)
	svc.transportMemory = mem
	svc.networkKey = func() string { return "wifi-home" }

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{DisableTransportRace: true}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	if svc.Status(context.Background()).ActiveTransport != "naive" {
		t.Fatalf("ActiveTransport = %q, want naive (remembered)", svc.Status(context.Background()).ActiveTransport)
	}
	reality.mu.Lock()
	realityStarted := reality.startCalled
	reality.mu.Unlock()
	if realityStarted || cloak.startCalled {
		t.Error("no cascade transport should start when the remembered transport works first")
	}
	naive.mu.Lock()
	naiveStarted := naive.startCalled
	naive.mu.Unlock()
	if !naiveStarted {
		t.Error("naive (remembered) should have been tried first")
	}
}

// TestConnect_RememberedTransportFailsNow_FallsBackAndRerecords proves a stale
// memory doesn't strand the connection: naive is remembered but no longer handshakes.
func TestConnect_RememberedTransportFailsNow_FallsBackAndRerecords(t *testing.T) {
	profile := transportMemoryProfile()
	cloak := &fakeCloakManager{}
	naive := &fakeNaiveManager{}
	reality := &fakeRealityManager{}
	// Reordered cascade is [naive, reality, cloak]; only the 2nd WG bring-up
	// (reality) handshakes, so naive fails and reality becomes the new winner.
	wgMgr := &fakeWGManager{handshakeOnStart: 2}
	ks := &fakeKillSwitch{}
	mem := &fakeTransportMemory{entries: map[string]string{"wifi-home": "naive"}}
	svc := newTestServiceWithReality(t, cloak, naive, reality, wgMgr, ks, profile)
	svc.transportMemory = mem
	svc.networkKey = func() string { return "wifi-home" }

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}
	active := svc.Status(context.Background()).ActiveTransport
	if active == "naive" {
		t.Fatal("expected to fall back off the stale remembered transport")
	}
	if active != "reality" {
		t.Fatalf("ActiveTransport = %q, want reality (next in reordered cascade)", active)
	}
	if got, _ := mem.Lookup("wifi-home"); got != "reality" {
		t.Fatalf("remembered transport = %q, want reality after re-record", got)
	}
}

// naiveFallbackProfile builds a profile that falls back to naive (cloak
// always fails to start) for the fallbackToNaive regression tests below.
func naiveFallbackProfile(origNaiveLocalPort int) state.Profile {
	return state.Profile{
		ID:   "p1",
		Name: "p1",
		Cloak: state.CloakProfile{
			RemoteHost: "example.com",
			RemotePort: 443,
			LocalPort:  51810,
		},
		Naive: &state.NaiveProfile{
			RemoteHost: "example.com",
			RemotePort: 443,
			Username:   "u",
			Password:   "p",
			LocalPort:  origNaiveLocalPort,
		},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: fmt.Sprintf("[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:%d\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n", origNaiveLocalPort),
		},
	}
}

// TestFallbackToNaive_DoesNotMutateConfigStoreProfile guards against config-store aliasing:
// cloneProfile's shallow Naive pointer copy let fallbackToNaive mutate the store's own profile.
func TestFallbackToNaive_DoesNotMutateConfigStoreProfile(t *testing.T) {
	const origNaiveLocalPort = 51821
	profile := naiveFallbackProfile(origNaiveLocalPort)

	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{boundLocalPort: 61822} // different from origNaiveLocalPort
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	status := svc.Status(context.Background())
	if status.ActiveTransport != "naive" {
		t.Fatalf("ActiveTransport = %q, want naive", status.ActiveTransport)
	}

	// Sanity check: the in-flight session's profile really did get rebound
	// to the fake's bound port (otherwise this test wouldn't be exercising the aliasing path at all).
	active, ok := svc.getCurrentProfile()
	if !ok {
		t.Fatal("expected an active profile after connect")
	}
	if active.Naive == nil || active.Naive.LocalPort != 61822 {
		t.Fatalf("expected in-flight profile Naive.LocalPort rebound to 61822, got %+v", active.Naive)
	}

	// The regression check: the config store's own copy must be untouched.
	stored, found := svc.config.FindProfile("p1")
	if !found {
		t.Fatal("expected profile p1 to still be found in config store")
	}
	if stored.Naive == nil {
		t.Fatal("expected stored profile to still have a Naive config")
	}
	if stored.Naive.LocalPort != origNaiveLocalPort {
		t.Errorf("config store's Naive.LocalPort was mutated by fallbackToNaive: got %d, want original %d",
			stored.Naive.LocalPort, origNaiveLocalPort)
	}
}

// TestFallbackToNaive_StopsNaiveWhenStabilityCheckFails guards against a leaked naive process:
// Start succeeds but stability never reports Running, so fallbackToNaive must Stop it anyway.
func TestFallbackToNaive_StopsNaiveWhenStabilityCheckFails(t *testing.T) {
	profile := naiveFallbackProfile(51821)

	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{stayDown: true}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), "p1", ConnectOptions{})
	if err == nil {
		t.Fatal("expected connect to fail when naive never reports running after Start")
	}

	naiveMgr.mu.Lock()
	startCalled := naiveMgr.startCalled
	stopCalled := naiveMgr.stopCalled
	naiveMgr.mu.Unlock()

	if !startCalled {
		t.Fatal("expected naive.Start to have been called")
	}
	if !stopCalled {
		t.Error("expected naive.Stop to be called after naive failed to stabilize post-Start, to avoid leaking the naive transport")
	}
}

// TestFallbackToNaive_StopsNaiveWhenSessionWaitFails covers the other leaked-process path:
// Start and the stability check both succeed, but WaitForSession fails.
func TestFallbackToNaive_StopsNaiveWhenSessionWaitFails(t *testing.T) {
	profile := naiveFallbackProfile(51821)

	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{waitErr: errors.New("session handshake timed out")}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, cloakMgr, naiveMgr, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), "p1", ConnectOptions{})
	if err == nil {
		t.Fatal("expected connect to fail when naive session wait fails")
	}

	naiveMgr.mu.Lock()
	startCalled := naiveMgr.startCalled
	stopCalled := naiveMgr.stopCalled
	naiveMgr.mu.Unlock()

	if !startCalled {
		t.Fatal("expected naive.Start to have been called")
	}
	if !stopCalled {
		t.Error("expected naive.Stop to be called after naive session wait failed, to avoid leaking the naive transport")
	}
}

// ---------------------------------------------------------------------------
// Reality tests ---------------------------------------------------------------------------

func realityProfile() state.Profile {
	return state.Profile{
		ID:      "p1",
		Name:    "p1",
		Cloak:   state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Reality: &state.RealityProfile{RemoteHost: "reality.example.com", RemotePort: 8443, UUID: "u", PublicKey: "k", ShortID: "ab12"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
}

func TestConnect_PreferredTransportReality_SkipsCloakAndNaive(t *testing.T) {
	profile := realityProfile()

	cloakMgr := &fakeCloakManager{}
	naiveMgr := &fakeNaiveManager{}
	realityMgr := &fakeRealityManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestServiceWithReality(t, cloakMgr, naiveMgr, realityMgr, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "reality"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if cloakMgr.startCalled {
		t.Fatal("cloak.Start should not be called when PreferredTransport is reality")
	}
	if naiveMgr.startCalled {
		t.Fatal("naive.Start should not be called when PreferredTransport is reality")
	}
	realityMgr.mu.Lock()
	startCalled := realityMgr.startCalled
	realityMgr.mu.Unlock()
	if !startCalled {
		t.Fatal("expected reality.Start to be called")
	}

	status := svc.Status(context.Background())
	if status.ActiveTransport != "reality" {
		t.Fatalf("ActiveTransport = %q, want reality", status.ActiveTransport)
	}
}

func TestConnect_PreferredTransportReality_ErrorsWhenProfileHasNoRealityConfig(t *testing.T) {
	profile := testProfile() // no Reality configured

	cloakMgr := &fakeCloakManager{}
	naiveMgr := &fakeNaiveManager{}
	realityMgr := &fakeRealityManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestServiceWithReality(t, cloakMgr, naiveMgr, realityMgr, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{PreferredTransport: "reality"})
	if err == nil {
		t.Fatal("expected Connect to fail: profile has no reality configuration")
	}
	realityMgr.mu.Lock()
	startCalled := realityMgr.startCalled
	realityMgr.mu.Unlock()
	if startCalled {
		t.Fatal("reality.Start should not be called when profile.Reality is nil")
	}
}

func TestConnect_RealityFails_FallsBackToCloakBeforeNaive(t *testing.T) {
	// REALITY leads the censorship-resistance cascade and Cloak backs it up, so
	// a reality failure falls through to cloak and naive is never reached.
	profile := realityProfile()
	profile.Naive = &state.NaiveProfile{RemoteHost: "naive.example.com", RemotePort: 8443, Username: "u", Password: "p"}

	cloakMgr := &fakeCloakManager{}
	naiveMgr := &fakeNaiveManager{}
	realityMgr := &fakeRealityManager{startErr: errors.New("reality boom")}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestServiceWithReality(t, cloakMgr, naiveMgr, realityMgr, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{DisableTransportRace: true}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	realityMgr.mu.Lock()
	realityStarted := realityMgr.startCalled
	realityMgr.mu.Unlock()
	if !realityStarted {
		t.Fatal("expected reality.Start to be attempted first")
	}
	status := svc.Status(context.Background())
	if status.ActiveTransport != "cloak" {
		t.Fatalf("ActiveTransport = %q, want cloak", status.ActiveTransport)
	}
	if !cloakMgr.startCalled {
		t.Fatal("expected cloak.Start to be attempted after reality failed")
	}
	naiveMgr.mu.Lock()
	naiveStarted := naiveMgr.startCalled
	naiveMgr.mu.Unlock()
	if naiveStarted {
		t.Fatal("naive should not be reached — cloak precedes it in the cascade")
	}
}

// TestConnect_AutoCascadeAttemptsTransportsInCensorshipOrder pins the auto-mode
// order: reality, cloak, shadowsocks, hysteria2, then naive (snowflake is gated off).
func TestConnect_AutoCascadeAttemptsTransportsInCensorshipOrder(t *testing.T) {
	profile := state.Profile{
		ID:          "p1",
		Name:        "p1",
		Cloak:       state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Naive:       &state.NaiveProfile{RemoteHost: "n.example.com", RemotePort: 443, Username: "u", Password: "p"},
		Reality:     &state.RealityProfile{RemoteHost: "r.example.com", RemotePort: 8443, UUID: "u", PublicKey: "k", ShortID: "ab12"},
		Hysteria2:   &state.Hysteria2Profile{RemoteHost: "h.example.com", RemotePort: 8443, Password: "p", ObfsPassword: "o"},
		Shadowsocks: &state.ShadowsocksProfile{RemoteHost: "s.example.com", RemotePort: 8488, Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
	wgMgr := &fakeWGManager{noHandshake: true} // every transport starts but no tunnel handshakes
	ks := &fakeKillSwitch{}
	svc := newTestServiceFull(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{}, &fakeHysteria2Manager{}, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, wgMgr, ks, profile)

	err := svc.Connect(context.Background(), "p1", ConnectOptions{})
	if err == nil {
		t.Fatal("expected connect to fail when nothing handshakes")
	}
	if !errors.Is(err, ErrTransportExhausted) {
		t.Fatalf("Connect error = %v, want ErrTransportExhausted", err)
	}
	msg := err.Error()
	lastIdx := -1
	for _, kind := range []string{"reality", "cloak", "shadowsocks", "hysteria2", "naive"} {
		idx := strings.Index(msg, kind+":")
		if idx < 0 {
			t.Fatalf("error missing %s attempt: %v", kind, msg)
		}
		if idx < lastIdx {
			t.Fatalf("%s attempted out of cascade order in: %v", kind, msg)
		}
		lastIdx = idx
	}
	if strings.Contains(msg, "snowflake:") {
		t.Fatalf("snowflake is gated and must not be attempted in auto mode: %v", msg)
	}
}

func TestConnect_ExplicitTransportFailureIsNotAutoExhaustion(t *testing.T) {
	profile := testProfile()
	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	svc := newTestService(t, cloakMgr, &fakeNaiveManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{PreferredTransport: "cloak"})
	if err == nil {
		t.Fatal("expected explicit cloak connect to fail")
	}
	if errors.Is(err, ErrTransportExhausted) {
		t.Fatalf("explicit transport error must not be retryable across servers: %v", err)
	}
}

func hysteria2Profile() state.Profile {
	return state.Profile{
		ID:        "p1",
		Name:      "p1",
		Cloak:     state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Hysteria2: &state.Hysteria2Profile{RemoteHost: "hysteria2.example.com", RemotePort: 8443, Password: "p", ObfsPassword: "o"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
}

func TestConnect_CloakNaiveRealityFail_FallsBackToHysteria2(t *testing.T) {
	profile := hysteria2Profile()
	profile.Naive = &state.NaiveProfile{RemoteHost: "naive.example.com", RemotePort: 8443, Username: "u", Password: "p"}
	profile.Reality = &state.RealityProfile{RemoteHost: "reality.example.com", RemotePort: 8443, UUID: "u", PublicKey: "k", ShortID: "ab12"}

	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{startErr: errors.New("naive boom")}
	realityMgr := &fakeRealityManager{startErr: errors.New("reality boom")}
	hysteria2Mgr := &fakeHysteria2Manager{}
	snowflakeMgr := &fakeSnowflakeManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestServiceFull(t, cloakMgr, naiveMgr, realityMgr, hysteria2Mgr, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, snowflakeMgr, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	hysteria2Mgr.mu.Lock()
	startCalled := hysteria2Mgr.startCalled
	hysteria2Mgr.mu.Unlock()
	if !startCalled {
		t.Fatal("expected hysteria2.Start to be attempted after cloak, naive, and reality failed")
	}

	status := svc.Status(context.Background())
	if status.ActiveTransport != "hysteria2" {
		t.Fatalf("ActiveTransport = %q, want hysteria2", status.ActiveTransport)
	}
}

func snowflakeProfile() state.Profile {
	return state.Profile{
		ID:    "p1",
		Name:  "p1",
		Cloak: state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Snowflake: &state.SnowflakeProfile{
			BrokerURL:         "https://broker.example.com/",
			BridgeFingerprint: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
		},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
}

func TestConnect_CloakNaiveRealityHysteria2Fail_DoesNotFallBackToSnowflake_WhenGated(t *testing.T) {
	profile := snowflakeProfile()
	profile.Naive = &state.NaiveProfile{RemoteHost: "naive.example.com", RemotePort: 8443, Username: "u", Password: "p"}
	profile.Reality = &state.RealityProfile{RemoteHost: "reality.example.com", RemotePort: 8443, UUID: "u", PublicKey: "k", ShortID: "ab12"}
	profile.Hysteria2 = &state.Hysteria2Profile{RemoteHost: "hysteria2.example.com", RemotePort: 8443, Password: "p", ObfsPassword: "o"}

	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{startErr: errors.New("naive boom")}
	realityMgr := &fakeRealityManager{startErr: errors.New("reality boom")}
	hysteria2Mgr := &fakeHysteria2Manager{startErr: errors.New("hysteria2 boom")}
	snowflakeMgr := &fakeSnowflakeManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestServiceFull(t, cloakMgr, naiveMgr, realityMgr, hysteria2Mgr, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, snowflakeMgr, wgMgr, ks, profile)

	// Snowflake is gated off this release (see snowflakeReleaseGated in
	// service.go): AUTO mode must fail once the other transports fail rather than fall back to snowflake.
	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err == nil {
		t.Fatal("expected Connect to fail: all non-snowflake transports failed and snowflake is gated")
	}

	snowflakeMgr.mu.Lock()
	startCalled := snowflakeMgr.startCalled
	snowflakeMgr.mu.Unlock()
	if startCalled {
		t.Fatal("snowflake.Start must not be called while snowflake is gated off")
	}

	if status := svc.Status(context.Background()); status.ActiveTransport == "snowflake" {
		t.Fatalf("ActiveTransport = %q, want anything but snowflake", status.ActiveTransport)
	}
}

// TestConnect_PreferredTransportSnowflake_IsGated also covers the former
// no-snowflake-config case: the gate precedes the config check.
func TestConnect_PreferredTransportSnowflake_IsGated(t *testing.T) {
	tests := []struct {
		name    string
		profile state.Profile
	}{
		{name: "with snowflake config", profile: snowflakeProfile()},
		{name: "without snowflake config", profile: testProfile()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cloakMgr := &fakeCloakManager{}
			naiveMgr := &fakeNaiveManager{}
			realityMgr := &fakeRealityManager{}
			hysteria2Mgr := &fakeHysteria2Manager{}
			snowflakeMgr := &fakeSnowflakeManager{}
			wgMgr := &fakeWGManager{}
			ks := &fakeKillSwitch{}
			svc := newTestServiceFull(t, cloakMgr, naiveMgr, realityMgr, hysteria2Mgr, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, snowflakeMgr, wgMgr, ks, tt.profile)

			if err := svc.Connect(context.Background(), tt.profile.ID, ConnectOptions{PreferredTransport: "snowflake"}); err == nil {
				t.Fatal("expected Connect to fail: snowflake transport is gated off")
			}

			snowflakeMgr.mu.Lock()
			snowflakeStarted := snowflakeMgr.startCalled
			snowflakeMgr.mu.Unlock()
			if cloakMgr.startCalled || naiveMgr.startCalled || realityMgr.startCalled || hysteria2Mgr.startCalled || snowflakeStarted {
				t.Fatal("no transport should start when snowflake is gated and explicitly requested")
			}

			if status := svc.Status(context.Background()); status.ActiveTransport == "snowflake" {
				t.Fatalf("ActiveTransport = %q, want anything but snowflake", status.ActiveTransport)
			}
		})
	}
}

func TestKillSwitchPermits_IncludesRealityHostWhenPresent(t *testing.T) {
	profile := realityProfile()
	permits := killSwitchPermits(profile)
	if !slices.Contains(permits, "reality.example.com") {
		t.Errorf("killSwitchPermits() = %v, want to contain reality host reality.example.com", permits)
	}
}

func TestWithTransportBypassHosts_IncludesRealityHostWhenPresent(t *testing.T) {
	profile := realityProfile()
	wgProfile := withTransportBypassHosts(profile)
	if !slices.Contains(wgProfile.BypassHosts, "reality.example.com") {
		t.Errorf("withTransportBypassHosts().BypassHosts = %v, want to contain reality.example.com", wgProfile.BypassHosts)
	}
}

func shadowsocksProfile() state.Profile {
	return state.Profile{
		ID:          "p1",
		Name:        "p1",
		Cloak:       state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		Shadowsocks: &state.ShadowsocksProfile{RemoteHost: "ss.example.com", RemotePort: 8488, Method: "chacha20-ietf-poly1305", Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
}

func TestConnect_AllOthersFail_FallsBackToShadowsocks(t *testing.T) {
	profile := shadowsocksProfile()
	profile.Naive = &state.NaiveProfile{RemoteHost: "naive.example.com", RemotePort: 8443, Username: "u", Password: "p"}
	profile.Reality = &state.RealityProfile{RemoteHost: "reality.example.com", RemotePort: 8443, UUID: "u", PublicKey: "k", ShortID: "ab12"}
	profile.Hysteria2 = &state.Hysteria2Profile{RemoteHost: "hysteria2.example.com", RemotePort: 8443, Password: "p", ObfsPassword: "o"}

	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{startErr: errors.New("naive boom")}
	realityMgr := &fakeRealityManager{startErr: errors.New("reality boom")}
	hysteria2Mgr := &fakeHysteria2Manager{startErr: errors.New("hysteria2 boom")}
	shadowsocksMgr := &fakeShadowsocksManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestServiceFull(t, cloakMgr, naiveMgr, realityMgr, hysteria2Mgr, shadowsocksMgr, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	shadowsocksMgr.mu.Lock()
	startCalled := shadowsocksMgr.startCalled
	shadowsocksMgr.mu.Unlock()
	if !startCalled {
		t.Fatal("expected shadowsocks.Start after cloak and reality failed")
	}

	status := svc.Status(context.Background())
	if status.ActiveTransport != "shadowsocks" {
		t.Fatalf("ActiveTransport = %q, want shadowsocks", status.ActiveTransport)
	}
	if !status.Shadowsocks.Running {
		t.Fatal("Status().Shadowsocks.Running = false, want true")
	}
}

// Shadowsocks must never pre-empt the transports ahead of it: with cloak
// healthy the cascade stops there and shadowsocks is never touched.
func TestConnect_AutoMode_DoesNotReachShadowsocksWhenCloakWorks(t *testing.T) {
	profile := shadowsocksProfile()
	shadowsocksMgr := &fakeShadowsocksManager{}
	svc := newTestServiceFull(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{},
		&fakeHysteria2Manager{}, shadowsocksMgr, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	shadowsocksMgr.mu.Lock()
	startCalled := shadowsocksMgr.startCalled
	shadowsocksMgr.mu.Unlock()
	if startCalled {
		t.Fatal("shadowsocks must sit behind cloak in the cascade, not run alongside it")
	}
}

func TestConnect_PreferredTransportShadowsocks_WithoutConfigErrors(t *testing.T) {
	profile := testProfile()
	shadowsocksMgr := &fakeShadowsocksManager{}
	svc := newTestServiceFull(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{},
		&fakeHysteria2Manager{}, shadowsocksMgr, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{PreferredTransport: "shadowsocks"})
	if err == nil {
		t.Fatal("expected Connect to fail: profile has no shadowsocks configuration")
	}
	if !strings.Contains(err.Error(), "no shadowsocks configuration") {
		t.Fatalf("Connect error = %v, want it to name the missing shadowsocks configuration", err)
	}
	shadowsocksMgr.mu.Lock()
	startCalled := shadowsocksMgr.startCalled
	shadowsocksMgr.mu.Unlock()
	if startCalled {
		t.Fatal("shadowsocks.Start must not run without a profile")
	}
}

// The health check restarts a stopped shadowsocks rather than falling through
// to recoverActiveTransport's unknown-kind error arm.
func TestRecoverActiveTransport_RestartsShadowsocks(t *testing.T) {
	profile := shadowsocksProfile()
	shadowsocksMgr := &fakeShadowsocksManager{}
	svc := newTestServiceFull(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{},
		&fakeHysteria2Manager{}, shadowsocksMgr, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "shadowsocks"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	shadowsocksMgr.mu.Lock()
	shadowsocksMgr.running = false
	shadowsocksMgr.startCalled = false
	shadowsocksMgr.mu.Unlock()

	live, _ := svc.getCurrentProfile()
	if err := svc.recoverActiveTransport(context.Background(), live, "shadowsocks"); err != nil {
		t.Fatalf("recoverActiveTransport: %v", err)
	}
	shadowsocksMgr.mu.Lock()
	restarted := shadowsocksMgr.startCalled
	shadowsocksMgr.mu.Unlock()
	if !restarted {
		t.Fatal("expected shadowsocks.Start on recovery")
	}
}

// sing-box closes a QUIC session when the host's default route changes; the health check
// must bring Hysteria2 back on the port the live WireGuard device still points at.
func TestHealthCheck_RestartsHysteria2OnItsPort(t *testing.T) {
	profile, _ := switchProfilePair()
	hy2 := &fakeHysteria2Manager{boundLocalPort: 51777}
	wgMgr := &fakeWGManager{}
	svc := newTestServiceFull(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{},
		hy2, &fakeShadowsocksManager{}, &fakeAnyTLSManager{}, &fakeSnowflakeManager{}, wgMgr, &fakeKillSwitch{}, profile)
	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{PreferredTransport: "hysteria2"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	hy2.mu.Lock()
	hy2.running = false
	hy2.mu.Unlock()
	svc.runHealthCheck(context.Background())

	hy2.mu.Lock()
	running, port := hy2.running, hy2.startLocalPort
	hy2.mu.Unlock()
	if !running || port != 51777 {
		t.Fatalf("after the health check: running=%t on port %d, want it restarted on 51777", running, port)
	}
	if got := svc.Status(context.Background()); got.State != state.StateConnected || wgMgr.startCount != 1 {
		t.Fatalf("state = %s with %d device starts, want the session kept on its device", got.State, wgMgr.startCount)
	}
}

func TestKillSwitchPermits_IncludesShadowsocksHostWhenPresent(t *testing.T) {
	profile := shadowsocksProfile()
	permits := killSwitchPermits(profile)
	if !slices.Contains(permits, "ss.example.com") {
		t.Errorf("killSwitchPermits() = %v, want to contain shadowsocks host ss.example.com", permits)
	}
}

func TestWithTransportBypassHosts_IncludesShadowsocksHostWhenPresent(t *testing.T) {
	profile := shadowsocksProfile()
	wgProfile := withTransportBypassHosts(profile)
	if !slices.Contains(wgProfile.BypassHosts, "ss.example.com") {
		t.Errorf("withTransportBypassHosts().BypassHosts = %v, want to contain ss.example.com", wgProfile.BypassHosts)
	}
}

// Hub-supplied TransportEndpointIPs short-circuit transportPermitHosts, so the
// shadowsocks hostname must not leak into the permit list alongside them.
func TestTransportPermitHosts_HubIPsSupersedeShadowsocksHostname(t *testing.T) {
	profile := shadowsocksProfile()
	profile.TransportEndpointIPs = []string{"203.0.113.7"}
	permits := transportPermitHosts(profile)
	if !slices.Contains(permits, "203.0.113.7") {
		t.Errorf("transportPermitHosts() = %v, want to contain the hub-supplied IP", permits)
	}
	if slices.Contains(permits, "ss.example.com") {
		t.Errorf("transportPermitHosts() = %v, must not resolve a node hostname when the hub sent IPs", permits)
	}
}

func anytlsProfile() state.Profile {
	return state.Profile{
		ID:     "p1",
		Name:   "p1",
		Cloak:  state.CloakProfile{RemoteHost: "example.com", RemotePort: 443, LocalPort: 51821},
		AnyTLS: &state.AnyTLSProfile{RemoteHost: "at.example.com", RemotePort: 8443, Password: "p"},
		WireGuard: state.WireGuardProfile{
			TunnelName: "pangea0",
			ConfigText: "[Interface]\nPrivateKey=x\n[Peer]\nEndpoint=127.0.0.1:51821\nPublicKey=y\nAllowedIPs=0.0.0.0/0\n",
		},
	}
}

func TestConnect_AllOthersFail_FallsBackToAnyTLS(t *testing.T) {
	profile := anytlsProfile()
	profile.Naive = &state.NaiveProfile{RemoteHost: "naive.example.com", RemotePort: 8443, Username: "u", Password: "p"}
	profile.Reality = &state.RealityProfile{RemoteHost: "reality.example.com", RemotePort: 8443, UUID: "u", PublicKey: "k", ShortID: "ab12"}
	profile.Hysteria2 = &state.Hysteria2Profile{RemoteHost: "hysteria2.example.com", RemotePort: 8443, Password: "p", ObfsPassword: "o"}
	profile.Shadowsocks = &state.ShadowsocksProfile{RemoteHost: "ss.example.com", RemotePort: 8488, Method: "chacha20-ietf-poly1305", Password: "p"}

	cloakMgr := &fakeCloakManager{startErr: errors.New("cloak boom")}
	naiveMgr := &fakeNaiveManager{startErr: errors.New("naive boom")}
	realityMgr := &fakeRealityManager{startErr: errors.New("reality boom")}
	hysteria2Mgr := &fakeHysteria2Manager{startErr: errors.New("hysteria2 boom")}
	shadowsocksMgr := &fakeShadowsocksManager{startErr: errors.New("shadowsocks boom")}
	anytlsMgr := &fakeAnyTLSManager{}
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestServiceFull(t, cloakMgr, naiveMgr, realityMgr, hysteria2Mgr, shadowsocksMgr, anytlsMgr, &fakeSnowflakeManager{}, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	anytlsMgr.mu.Lock()
	startCalled := anytlsMgr.startCalled
	anytlsMgr.mu.Unlock()
	if !startCalled {
		t.Fatal("expected anytls.Start after every earlier transport failed")
	}

	status := svc.Status(context.Background())
	if status.ActiveTransport != "anytls" {
		t.Fatalf("ActiveTransport = %q, want anytls", status.ActiveTransport)
	}
	if !status.AnyTLS.Running {
		t.Fatal("Status().AnyTLS.Running = false, want true")
	}
}

// AnyTLS sits at the tail of the cascade: with cloak healthy the cascade stops
// there and anytls is never touched (with racing off; racing may dial it ahead).
func TestConnect_AutoMode_DoesNotReachAnyTLSWhenCloakWorks(t *testing.T) {
	profile := anytlsProfile()
	anytlsMgr := &fakeAnyTLSManager{}
	svc := newTestServiceFull(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{},
		&fakeHysteria2Manager{}, &fakeShadowsocksManager{}, anytlsMgr, &fakeSnowflakeManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{DisableTransportRace: true}); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	anytlsMgr.mu.Lock()
	startCalled := anytlsMgr.startCalled
	anytlsMgr.mu.Unlock()
	if startCalled {
		t.Fatal("anytls must sit behind cloak in the cascade, not run alongside it")
	}
}

func TestConnect_PreferredTransportAnyTLS_WithoutConfigErrors(t *testing.T) {
	profile := testProfile()
	anytlsMgr := &fakeAnyTLSManager{}
	svc := newTestServiceFull(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{},
		&fakeHysteria2Manager{}, &fakeShadowsocksManager{}, anytlsMgr, &fakeSnowflakeManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)

	err := svc.Connect(context.Background(), profile.ID, ConnectOptions{PreferredTransport: "anytls"})
	if err == nil {
		t.Fatal("expected Connect to fail: profile has no anytls configuration")
	}
	if !strings.Contains(err.Error(), "no anytls configuration") {
		t.Fatalf("Connect error = %v, want it to name the missing anytls configuration", err)
	}
	anytlsMgr.mu.Lock()
	startCalled := anytlsMgr.startCalled
	anytlsMgr.mu.Unlock()
	if startCalled {
		t.Fatal("anytls.Start must not run without a profile")
	}
}

// The health check restarts a stopped anytls rather than falling through to
// recoverActiveTransport's unknown-kind error arm.
func TestRecoverActiveTransport_RestartsAnyTLS(t *testing.T) {
	profile := anytlsProfile()
	anytlsMgr := &fakeAnyTLSManager{}
	svc := newTestServiceFull(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeRealityManager{},
		&fakeHysteria2Manager{}, &fakeShadowsocksManager{}, anytlsMgr, &fakeSnowflakeManager{}, &fakeWGManager{}, &fakeKillSwitch{}, profile)

	if err := svc.Connect(context.Background(), "p1", ConnectOptions{PreferredTransport: "anytls"}); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	anytlsMgr.mu.Lock()
	anytlsMgr.running = false
	anytlsMgr.startCalled = false
	anytlsMgr.mu.Unlock()

	live, _ := svc.getCurrentProfile()
	if err := svc.recoverActiveTransport(context.Background(), live, "anytls"); err != nil {
		t.Fatalf("recoverActiveTransport: %v", err)
	}
	anytlsMgr.mu.Lock()
	restarted := anytlsMgr.startCalled
	anytlsMgr.mu.Unlock()
	if !restarted {
		t.Fatal("expected anytls.Start on recovery")
	}
}

func TestKillSwitchPermits_IncludesAnyTLSHostWhenPresent(t *testing.T) {
	profile := anytlsProfile()
	permits := killSwitchPermits(profile)
	if !slices.Contains(permits, "at.example.com") {
		t.Errorf("killSwitchPermits() = %v, want to contain anytls host at.example.com", permits)
	}
}

func TestWithTransportBypassHosts_IncludesAnyTLSHostWhenPresent(t *testing.T) {
	profile := anytlsProfile()
	wgProfile := withTransportBypassHosts(profile)
	if !slices.Contains(wgProfile.BypassHosts, "at.example.com") {
		t.Errorf("withTransportBypassHosts().BypassHosts = %v, want to contain at.example.com", wgProfile.BypassHosts)
	}
}

func snowflakeProfileWithFronting() state.Profile {
	profile := snowflakeProfile()
	profile.Snowflake.FrontDomains = []string{"front.example.com"}
	profile.Snowflake.AmpCacheURL = "https://amp.example.com/cache"
	profile.Snowflake.ICEServers = []string{"stun:stun.example.com:3478"}
	return profile
}

// Snowflake's broker, fronts, AMP cache and STUN servers are shared infrastructure, and its
// sockets can't be pinned: no route, no all-app permit, and no daemon-only permit either.
func TestSnowflakeHostsGetNoWayOut(t *testing.T) {
	profile := snowflakeProfileWithFronting()
	permits := killSwitchPermits(profile)
	bypass := withTransportBypassHosts(profile).BypassHosts
	daemonOnly := daemonEgressHosts(profile)
	for _, host := range []string{"broker.example.com", "front.example.com", "amp.example.com", "stun.example.com"} {
		if slices.Contains(permits, host) {
			t.Errorf("killSwitchPermits() = %v, want no all-app permit for shared host %s", permits, host)
		}
		if slices.Contains(bypass, host) {
			t.Errorf("withTransportBypassHosts().BypassHosts = %v, want no route for shared host %s", bypass, host)
		}
		if slices.Contains(daemonOnly, host) {
			t.Errorf("daemonEgressHosts() = %v, want no daemon-only permit for unpinnable %s", daemonOnly, host)
		}
	}
}

// Sends to the dead bridge's closed port killed the device's receive routines
// (WSAECONNRESET), so a restarted transport must rebind to be heard again.
func TestHealthCheck_TransportRestartRebindsDeviceSockets(t *testing.T) {
	svc, naive, wgMgr, _ := recoveryTestService(t)

	wgMgr.mu.Lock()
	baseline := wgMgr.rebindCount
	wgMgr.mu.Unlock()

	naive.mu.Lock()
	naive.running = false
	naive.mu.Unlock()

	svc.runHealthCheck(context.Background())

	if st, _ := svc.machine.Get(); st != state.StateConnected {
		t.Fatalf("state = %q, want CONNECTED after the transport restart", st)
	}
	wgMgr.mu.Lock()
	rebinds := wgMgr.rebindCount - baseline
	wgMgr.mu.Unlock()
	if rebinds != 1 {
		t.Fatalf("RebindDeviceSockets called %d times after the restart, want 1", rebinds)
	}
}

// Every imperfect cleanup step used to become a 500, so the app reported a
// failed disconnect for one that had worked. These pin the warning/failure split.

func TestDisconnect_CosmeticCleanupFailureStillSucceeds(t *testing.T) {
	profile := testProfile()
	wgMgr := &fakeWGManager{}
	ks := &fakeKillSwitch{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, ks, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	// The tunnel comes down; only the verification probe is broken.
	wgMgr.mu.Lock()
	wgMgr.statusErr = errors.New("status probe unavailable")
	wgMgr.mu.Unlock()

	if err := svc.Disconnect(context.Background(), false); err != nil {
		t.Fatalf("disconnect reported failure for a warning-only teardown: %v", err)
	}
	if got, _ := svc.machine.Get(); got != state.StateDisconnected {
		t.Errorf("state = %v, want %v", got, state.StateDisconnected)
	}
}

func TestDisconnect_KillSwitchStuckIsAFailure(t *testing.T) {
	profile := testProfile()
	ks := &fakeKillSwitch{clearErr: errors.New("nft delete table: permission denied")}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, &fakeWGManager{}, ks, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	err := svc.Disconnect(context.Background(), false)
	if !errors.Is(err, ErrDisconnectIncomplete) {
		t.Fatalf("error = %v, want one wrapping ErrDisconnectIncomplete", err)
	}
	// The reason has to survive out to the caller.
	if !strings.Contains(err.Error(), "permission denied") {
		t.Errorf("error = %q, want the underlying kill switch reason", err)
	}
	// Still disconnected: the failure is about the firewall, not the session.
	if got, _ := svc.machine.Get(); got != state.StateDisconnected {
		t.Errorf("state = %v, want %v", got, state.StateDisconnected)
	}
}

func TestDisconnect_SurvivingTunnelIsAFailure(t *testing.T) {
	profile := testProfile()
	wgMgr := &fakeWGManager{}
	svc := newTestService(t, &fakeCloakManager{}, &fakeNaiveManager{}, wgMgr, &fakeKillSwitch{}, profile)

	if err := svc.Connect(context.Background(), profile.ID, ConnectOptions{}); err != nil {
		t.Fatalf("connect failed: %v", err)
	}

	// Stop fails and the tunnel keeps reporting up, so traffic may still leave.
	wgMgr.mu.Lock()
	wgMgr.stopErr = errors.New("device busy")
	wgMgr.mu.Unlock()

	err := svc.Disconnect(context.Background(), false)
	if !errors.Is(err, ErrDisconnectIncomplete) {
		t.Fatalf("error = %v, want one wrapping ErrDisconnectIncomplete", err)
	}
	if !strings.Contains(err.Error(), "still running") {
		t.Errorf("error = %q, want it to name the surviving tunnel", err)
	}
}
