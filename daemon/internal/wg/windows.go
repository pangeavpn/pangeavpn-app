//go:build windows

package wg

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// Seams for the in-place switch tests; production always configures the real interface.
var (
	configureWindowsInterfaceFn  = configureWindowsInterface
	syncWindowsAllowedIPRoutesFn = syncWindowsAllowedIPRoutes
)

// RestoreOrphanedState undoes network state left by a crashed prior daemon. The tunnel's own routes
// went with its adapter, but side routes sit on the network card.
func RestoreOrphanedState() {
	if err := retireSideRoutes(nil); err != nil {
		log.Printf("could not remove the routes a crashed session left: %v", err)
	}
}

func (m *wireGuardGoManager) Start(ctx context.Context, profile state.WireGuardProfile) error {
	return m.startWindows(ctx, profile)
}

func (m *wireGuardGoManager) Stop(ctx context.Context, profile state.WireGuardProfile) error {
	return m.stopWindows(ctx, profile)
}

func (m *wireGuardGoManager) Status(ctx context.Context, profile state.WireGuardProfile) (state.WireGuardStatus, error) {
	return m.statusWindows(ctx, profile)
}

func (m *wireGuardGoManager) startWindows(ctx context.Context, profile state.WireGuardProfile) error {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return errors.New("wireguard tunnelName is required")
	}
	if strings.TrimSpace(profile.ConfigText) == "" {
		return errors.New("wireguard configText is required")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("wireguard on Windows requires administrator privileges")
	}

	parsed, err := parseUserlandConfig(profile.ConfigText)
	if err != nil {
		return err
	}
	parsed.endpointHosts = mergeEndpointHosts(parsed.endpointHosts, profile.BypassHosts)
	parsed.dnsServers = mergeDNSServers(parsed.dnsServers, profile.DNS)
	allowedIPs, err := validateParsedIPv4Only(parsed)
	if err != nil {
		return err
	}
	m.logs.Add(
		state.LogDebug,
		state.SourceWireGuard,
		fmt.Sprintf(
			// Never the tunnel address: the hub can map it to the account, and
			// this log goes into diagnostics reports.
			"wireguard profile summary: tunnel=%s addresses=%d dns=%s endpoints=%s",
			profile.TunnelName,
			len(parsed.addresses),
			formatDebugStringList(parsed.dnsServers),
			formatDebugStringList(parsed.endpointHosts),
		),
	)
	m.logs.Add(state.LogDebug, state.SourceWireGuard, fmt.Sprintf("wireguard allowed IPv4 route entries: %d", len(allowedIPs)))

	tunnelKey := sanitizeTunnelName(profile.TunnelName)
	if m.hasActiveDevice(tunnelKey) {
		if m.trySwitchInPlace(ctx, tunnelKey, parsed, allowedIPs) {
			return nil
		}
		if stopErr := m.stopWindows(ctx, profile); stopErr != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("teardown before device rebuild: %v", stopErr))
		}
	}
	if err := m.reserveSession(tunnelKey); err != nil {
		return err
	}

	requestedName := strings.TrimSpace(profile.TunnelName)
	requestedGUID := requestedWindowsTunnelGUID(requestedName)
	dev, tunDev, err := m.createInProcessDeviceWithFactory(
		requestedName,
		parsed.mtu,
		parsed.wgConfig,
		func(interfaceName string, mtu int) (tun.Device, error) {
			return tun.CreateTUNWithRequestedGUID(interfaceName, requestedGUID, mtu)
		},
		tunnelInfoFor(requestedName, parsed),
	)
	if err != nil {
		m.removeSession(tunnelKey)
		return err
	}

	interfaceName := requestedName
	if name, nameErr := tunDev.Name(); nameErr == nil && strings.TrimSpace(name) != "" {
		interfaceName = strings.TrimSpace(name)
	}
	m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("in-process wireguard device created on %s", interfaceName))

	tunnelLUID, err := windowsInterfaceLUID(tunDev, interfaceName)
	if err != nil {
		closeDevice(dev)
		m.removeSession(tunnelKey)
		return err
	}
	// Wintun renames the adapter "name 2" when a leftover holds the name and
	// never says so; wireguard-go echoes the request, so read the live alias.
	if alias := windowsInterfaceAlias(tunnelLUID); alias != "" && alias != interfaceName {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("wintun named the adapter %q, not the requested %q; using the live name", alias, interfaceName))
		interfaceName = alias
	}

	// Every tunnel on the box is off limits as a next hop for the bypass, not
	// just this one: routing WireGuard through any of them is a loop.
	excludeLUIDs := m.ActiveLUIDs()
	excludeLUIDs[tunnelLUID] = struct{}{}

	// Best-effort: a partial/failed resolve doesn't abort the connect, since an
	// unusable path still fails the downstream WireGuard handshake.
	routesStart := time.Now()
	endpointRoutes, endpointErr := addWindowsEndpointRoutes(ctx, excludeLUIDs, parsed.endpointHosts)
	if endpointErr != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("endpoint bypass route setup warning: %v", endpointErr))
	}
	configureStart := time.Now()

	if err := configureWindowsInterface(tunnelLUID, parsed.addresses, allowedIPs, parsed.dnsServers, clampWireGuardDeviceMTU(parsed.mtu)); err != nil {
		_ = removeWindowsEndpointRoutes(endpointRoutes)
		closeDevice(dev)
		m.removeSession(tunnelKey)
		return fmt.Errorf("configure windows interface: %w", err)
	}
	if len(parsed.dnsServers) > 0 {
		m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("applied Windows DNS servers %s", strings.Join(parsed.dnsServers, ", ")))
	}
	m.logs.Add(state.LogDebug, state.SourceWireGuard, fmt.Sprintf("windows interface set up: endpoint routes %dms, addresses/routes/DNS %dms",
		configureStart.Sub(routesStart).Milliseconds(), time.Since(configureStart).Milliseconds()))

	session := &tunnelSession{
		interfaceName:     interfaceName,
		device:            dev,
		tunDevice:         tunDev,
		deviceMTU:         clampWireGuardDeviceMTU(parsed.mtu),
		windowsLUID:       tunnelLUID,
		windowsRoutes:     endpointRoutes,
		windowsAllowedIPs: allowedIPs,
		besideTailscale:   true, // A crashed daemon may have left side routes.
	}
	m.guardMu.Lock()
	m.followTailscale(session, excludeLUIDs)
	m.guardMu.Unlock()
	m.storeSession(tunnelKey, session)

	m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("wireguard started for %s on %s (in-process)", profile.TunnelName, interfaceName))
	return nil
}

// PinEndpointRoutes installs bypass routes so a switch's new transport can
// dial out before the device is re-pointed. No-op without a live session.
func (m *wireGuardGoManager) PinEndpointRoutes(ctx context.Context, profile state.WireGuardProfile) error {
	parsed, err := parseUserlandConfig(profile.ConfigText)
	if err != nil {
		return err
	}
	parsed.endpointHosts = mergeEndpointHosts(parsed.endpointHosts, profile.BypassHosts)

	tunnelKey := sanitizeTunnelName(profile.TunnelName)
	m.guardMu.Lock()
	defer m.guardMu.Unlock()
	session, ok := m.session(tunnelKey)
	if !ok || session == nil || session.windowsLUID == 0 {
		return nil
	}

	added, err := addWindowsEndpointRoutes(ctx, m.ActiveLUIDs(), parsed.endpointHosts)
	// Track what landed even on partial failure, so teardown cleans it up.
	session.windowsRoutes = mergeSpecSet(session.windowsRoutes, added)
	return err
}

// trySwitchInPlace re-points the live device at a new server. Not
// transactional: a failure after IpcSet is bounded by the caller's rebuild.
func (m *wireGuardGoManager) trySwitchInPlace(ctx context.Context, tunnelKey string, parsed parsedUserlandConfig, allowedIPs []string) bool {
	m.guardMu.Lock()
	defer m.guardMu.Unlock()

	session, ok := m.session(tunnelKey)
	if !ok || session == nil || session.device == nil || session.windowsLUID == 0 {
		return false
	}
	if tunnelAddrChanged(session.tunDevice, parsed.addresses) {
		m.logs.Add(state.LogInfo, state.SourceWireGuard, "tunnel address changed; rebuilding the device instead of reconfiguring in place")
		return false
	}
	mtu := clampWireGuardDeviceMTU(parsed.mtu)
	if !m.matchDeviceMTU(session, mtu) {
		return false
	}

	uapi, err := wgConfigToUAPI(stripListenPort(parsed.wgConfig))
	if err != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("in-place reconfigure: uapi translation failed: %v", err))
		return false
	}
	if err := session.device.IpcSet(uapi); err != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("in-place reconfigure: uapi apply failed: %v", err))
		return false
	}
	// One WSAECONNRESET from a send to the old transport's closed port kills a
	// receive routine for good; rebind after IpcSet, when no dead port remains.
	if err := session.device.BindUpdate(); err != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("in-place reconfigure: socket rebind failed: %v", err))
		return false
	}

	repointStart := time.Now()
	newRoutes, routeErr := addWindowsEndpointRoutes(ctx, m.ActiveLUIDs(), parsed.endpointHosts)
	routesMs := time.Since(repointStart).Milliseconds()
	if routeErr != nil {
		// A failed resolve must not drop tracking of installed routes: the
		// guard only re-pins what is tracked, so keep the union and no stale removal.
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("in-place reconfigure: endpoint route warning: %v", routeErr))
		session.windowsRoutes = mergeSpecSet(session.windowsRoutes, newRoutes)
	} else {
		stale := subtractSpecSet(session.windowsRoutes, newRoutes)
		if err := removeWindowsEndpointRoutes(stale); err != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("in-place reconfigure: stale route cleanup warning: %v", err))
			newRoutes = mergeSpecSet(newRoutes, stale)
		}
		session.windowsRoutes = newRoutes
	}

	tunnelRoutes, settleTailscale := m.layTailscaleRoutes(session, allowedIPs, m.ActiveLUIDs())
	if err := configureWindowsInterfaceFn(session.windowsLUID, parsed.addresses, tunnelRoutes, parsed.dnsServers, mtu); err != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("in-place reconfigure: interface config failed: %v", err))
		return false
	}
	session.windowsAllowedIPs = allowedIPs
	settleTailscale(nil)
	updateWrappedTunnelInfo(session, parsed)

	m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("wireguard re-pointed in place on %s (%dms: endpoint routes %dms)",
		session.interfaceName, time.Since(repointStart).Milliseconds(), routesMs))
	return true
}

// syncAllowedIPRoutes moves the tunnel's on-link routes to allowedIPs for ApplyAllowedIPs.
func (m *wireGuardGoManager) syncAllowedIPRoutes(_ context.Context, _ string, session *tunnelSession, parsed parsedUserlandConfig, allowedIPs []string) error {
	if session.windowsLUID == 0 {
		return errors.New("tunnel has no interface LUID")
	}
	tunnelRoutes, settleTailscale := m.layTailscaleRoutes(session, allowedIPs, m.ActiveLUIDs())
	if err := syncWindowsAllowedIPRoutesFn(session.windowsLUID, parsed.addresses, tunnelRoutes); err != nil {
		return err // The old side routes stay, for whatever tunnel routes did.
	}
	session.windowsAllowedIPs = allowedIPs
	settleTailscale(nil)
	return nil
}

type mtuForcer interface {
	ForceMTU(mtu int)
}

// Fails the build if wireguard-go drops ForceMTU, which would silently turn every resize back into a rebuild.
var _ mtuForcer = (*tun.NativeTun)(nil)

// matchDeviceMTU resizes the live device rather than recreating the adapter, which Windows would
// re-identify as a new network. The interface NLMTU follows in configureWindowsInterface.
func (m *wireGuardGoManager) matchDeviceMTU(session *tunnelSession, mtu int) bool {
	if mtu == session.deviceMTU {
		return true
	}
	forcer, ok := session.tunDevice.(mtuForcer)
	if !ok || deviceClosed(session.device) {
		m.logs.Add(state.LogInfo, state.SourceWireGuard, "mtu changed; rebuilding the device instead of reconfiguring in place")
		return false
	}
	if err := forceMTU(forcer, mtu); err != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("mtu resize failed, rebuilding the device instead: %v", err))
		return false
	}
	session.deviceMTU = mtu
	m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("mtu changed to %d; resized the device in place", mtu))
	return true
}

// ForceMTU checks for Close and then sends on the channel Close shuts; wireguard-go closing
// the tun itself in between panics, and on the health loop that would kill the daemon.
func forceMTU(forcer mtuForcer, mtu int) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("tun closed mid-resize: %v", r)
		}
	}()
	forcer.ForceMTU(mtu)
	return nil
}

func deviceClosed(dev *device.Device) bool {
	if dev == nil {
		return true
	}
	select {
	case <-dev.Wait():
		return true
	default:
		return false
	}
}

func (m *wireGuardGoManager) stopWindows(_ context.Context, profile state.WireGuardProfile) error {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return nil
	}

	tunnelKey := sanitizeTunnelName(profile.TunnelName)
	session, hasSession := m.takeSession(tunnelKey)
	if !hasSession || session == nil {
		return nil
	}

	// Wait out any in-flight repair guard before undoing its work.
	m.guardMu.Lock()
	defer m.guardMu.Unlock()

	if len(session.windowsRoutes) > 0 {
		if err := removeWindowsEndpointRoutes(session.windowsRoutes); err != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("endpoint route cleanup warning: %v", err))
		}
	}

	if session.windowsLUID != 0 {
		if err := clearWindowsInterfaceConfig(session.windowsLUID); err != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("windows interface cleanup warning: %v", err))
		}
	}
	if session.besideTailscale {
		if err := retireSideRoutes(nil); err != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("route cleanup warning: %v", err))
		}
	}

	closeDevice(session.device)
	m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("wireguard stopped for %s (%s)", profile.TunnelName, session.interfaceName))
	return nil
}

func (m *wireGuardGoManager) statusWindows(_ context.Context, profile state.WireGuardProfile) (state.WireGuardStatus, error) {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return state.WireGuardStatus{Running: false, Detail: "missing tunnelName"}, nil
	}

	tunnelKey := sanitizeTunnelName(profile.TunnelName)
	rxBytes, txBytes, lastHandshake, active, err := m.sessionStats(tunnelKey)
	if err != nil {
		return state.WireGuardStatus{}, fmt.Errorf("read wireguard status: %w", err)
	}
	if active {
		interfaceName := profile.TunnelName
		if session, ok := m.session(tunnelKey); ok && session != nil {
			interfaceName = session.interfaceName
		}
		return state.WireGuardStatus{
			Running:           true,
			Detail:            fmt.Sprintf("interface %s running (in-process)", interfaceName),
			BytesIn:           rxBytes,
			BytesOut:          txBytes,
			LastHandshakeUnix: lastHandshake,
		}, nil
	}

	return state.WireGuardStatus{
		Running: false,
		Detail:  "not running",
	}, nil
}
