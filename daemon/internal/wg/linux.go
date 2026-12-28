//go:build linux

package wg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"golang.zx2c4.com/wireguard/tun"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// linuxSessionExtra holds per-session linux state that tunnelSession (a type
// shared across platforms) has no field for.
type linuxSessionExtra struct {
	interfaceName          string
	dnsSymlinkBackup       linuxResolvSymlinkBackup
	endpointRouteOwnership map[string]routeOwnership
	resolvers              []string // with an ip rule each
}

var (
	linuxExtraMu sync.Mutex
	linuxExtra   = map[string]*linuxSessionExtra{}
)

func storeLinuxExtra(tunnelKey string, extra *linuxSessionExtra) {
	linuxExtraMu.Lock()
	defer linuxExtraMu.Unlock()
	linuxExtra[tunnelKey] = extra
}

func peekLinuxExtra(tunnelKey string) *linuxSessionExtra {
	linuxExtraMu.Lock()
	defer linuxExtraMu.Unlock()
	return linuxExtra[tunnelKey]
}

// linuxExtraOf finds a live session's by its interface.
func linuxExtraOf(interfaceName string) (tunnelKey string, extra *linuxSessionExtra) {
	linuxExtraMu.Lock()
	defer linuxExtraMu.Unlock()
	for key, extra := range linuxExtra {
		if extra.interfaceName == interfaceName {
			return key, extra
		}
	}
	return "", nil
}

func takeLinuxExtra(tunnelKey string) *linuxSessionExtra {
	linuxExtraMu.Lock()
	defer linuxExtraMu.Unlock()
	extra := linuxExtra[tunnelKey]
	delete(linuxExtra, tunnelKey)
	return extra
}

// RestoreOrphanedState undoes network state left by a crashed prior daemon.
// Callers invoke it explicitly at startup; it is no longer an import side effect.
func RestoreOrphanedState() {
	restoreOrphanedLinuxNetworkState()
}

func (m *wireGuardGoManager) Start(ctx context.Context, profile state.WireGuardProfile) error {
	return m.startLinux(ctx, profile)
}

func (m *wireGuardGoManager) Stop(ctx context.Context, profile state.WireGuardProfile) error {
	return m.stopLinux(ctx, profile)
}

func (m *wireGuardGoManager) Status(ctx context.Context, profile state.WireGuardProfile) (state.WireGuardStatus, error) {
	return m.statusLinux(ctx, profile)
}

func (m *wireGuardGoManager) startLinux(ctx context.Context, profile state.WireGuardProfile) error {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return errors.New("wireguard tunnelName is required")
	}
	if strings.TrimSpace(profile.ConfigText) == "" {
		return errors.New("wireguard configText is required")
	}
	if os.Geteuid() != 0 {
		return errors.New("wireguard on Linux requires the daemon to run as root")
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

	tunnelKey := sanitizeTunnelName(profile.TunnelName)
	interfaceName := linuxInterfaceName(tunnelKey)

	if err := m.reserveSession(tunnelKey); err != nil {
		return err
	}

	// Mark the device's UDP socket so policy routing lets WireGuard's own
	// endpoint traffic bypass the tunnel and use the real default route.
	parsed.wgConfig = injectFwMark(parsed.wgConfig, policyRoutingFwmark)

	// Create in-process TUN device and WireGuard device.
	dev, tunDev, err := m.createInProcessDeviceWithFactory(interfaceName, parsed.mtu, parsed.wgConfig, tun.CreateTUN, tunnelInfoFor(interfaceName, parsed))
	if err != nil {
		m.removeSession(tunnelKey)
		return err
	}

	// Get the actual interface name assigned by the kernel.
	actualName, nameErr := tunDev.Name()
	if nameErr == nil && actualName != "" {
		interfaceName = actualName
	}
	m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("in-process wireguard device created on %s", interfaceName))

	// Configure addresses via netlink.
	if err := configureLinuxAddresses(interfaceName, parsed.addresses); err != nil {
		closeDevice(dev)
		m.removeSession(tunnelKey)
		return fmt.Errorf("configure addresses: %w", err)
	}

	// Bring the interface up via netlink.
	if err := bringLinuxInterfaceUp(interfaceName); err != nil {
		closeDevice(dev)
		m.removeSession(tunnelKey)
		return fmt.Errorf("bring interface up: %w", err)
	}

	// Add endpoint bypass routes via netlink; ownership tracks which table(s)
	// we actually created so teardown never deletes a route we don't own.
	endpointRoutes, routeOwnership, epErr := addLinuxEndpointRoutes(ctx, parsed.endpointHosts)
	if epErr != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("endpoint bypass routes incomplete: %v", epErr))
	}

	// Custom table + ip rules so all traffic, including SO_BINDTODEVICE
	// probes from NetworkManager, goes through the tunnel.
	if err := addLinuxPolicyRouting(interfaceName, allowedIPs); err != nil {
		removeLinuxEndpointRoutes(endpointRoutes, routeOwnership)
		closeDevice(dev)
		m.removeSession(tunnelKey)
		return fmt.Errorf("add policy routing: %w", err)
	}

	if err := holdLinuxResolverRules(parsed.dnsServers); err != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("a Tailscale subnet route could take name lookups: %v", err))
	}

	persist := func(dns *linuxDNSOverride, backup linuxResolvSymlinkBackup) {
		persisted := newLinuxPersistedSession(interfaceName, allowedIPs, endpointRoutes, routeOwnership, dns, backup)
		if perr := persistLinuxSessionState(tunnelKey, persisted); perr != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("persist network pre-state failed: %v", perr))
		}
	}

	// Configure DNS via D-Bus (systemd-resolved) or resolv.conf fallback. What resolv.conf held is on
	// disk before it changes: a daemon that dies in between would leave the machine without a resolver.
	var linuxDNS *linuxDNSOverride
	var symlinkBackup linuxResolvSymlinkBackup
	if len(parsed.dnsServers) > 0 {
		override, backup, dnsErr := applyLinuxDNSServers(interfaceName, parsed.dnsServers, persist)
		if dnsErr != nil {
			clearLinuxSessionState(tunnelKey)
			releaseLinuxResolverRules(parsed.dnsServers)
			removeLinuxPolicyRouting(interfaceName, allowedIPs, endpointRoutes)
			removeLinuxEndpointRoutes(endpointRoutes, routeOwnership)
			closeDevice(dev)
			m.removeSession(tunnelKey)
			return fmt.Errorf("apply DNS: %w", dnsErr)
		}
		linuxDNS = override
		symlinkBackup = backup
		m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("applied DNS servers %s via %s", strings.Join(parsed.dnsServers, ", "), override.mode))
		if override.mode == linuxDNSModeResolvedLink && !resolvedAnswersLookups() {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("%s can't be changed and names other resolvers: lookups go to those, through the tunnel", resolvConfPath))
		}
	}

	m.storeSession(tunnelKey, &tunnelSession{
		interfaceName:    interfaceName,
		device:           dev,
		tunDevice:        tunDev,
		endpointRoutes:   endpointRoutes,
		linuxDNSOverride: linuxDNS,
		linuxAllowedIPs:  allowedIPs,
	})
	storeLinuxExtra(tunnelKey, &linuxSessionExtra{
		interfaceName:          interfaceName,
		dnsSymlinkBackup:       symlinkBackup,
		endpointRouteOwnership: routeOwnership,
		resolvers:              parsed.dnsServers,
	})

	persist(linuxDNS, symlinkBackup)

	m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("wireguard started for %s on %s (in-process)", profile.TunnelName, interfaceName))
	return nil
}

func (m *wireGuardGoManager) stopLinux(ctx context.Context, profile state.WireGuardProfile) error {
	_ = ctx
	if strings.TrimSpace(profile.TunnelName) == "" {
		return nil
	}

	tunnelKey := sanitizeTunnelName(profile.TunnelName)
	session, hasSession := m.takeSession(tunnelKey)
	extra := takeLinuxExtra(tunnelKey)
	if !hasSession || session == nil {
		clearLinuxSessionState(tunnelKey)
		return nil
	}

	// Wait out any in-flight repair guard before undoing its work.
	m.guardMu.Lock()
	defer m.guardMu.Unlock()

	interfaceName := session.interfaceName

	// Restore DNS.
	if session.linuxDNSOverride != nil {
		var backup linuxResolvSymlinkBackup
		if extra != nil {
			backup = extra.dnsSymlinkBackup
		}
		if err := restoreLinuxDNSServers(session.linuxDNSOverride, backup); err != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("restore DNS failed: %v", err))
		} else {
			m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("restored DNS settings (%s)", session.linuxDNSOverride.mode))
		}
	}

	if extra != nil {
		releaseLinuxResolverRules(extra.resolvers)
	}

	// Remove policy routing (ip rules + custom table routes), scoped so a
	// still-running second session keeps its own share.
	removeLinuxPolicyRouting(interfaceName, session.linuxAllowedIPs, session.endpointRoutes)

	// Remove endpoint routes we own.
	var ownership map[string]routeOwnership
	if extra != nil {
		ownership = extra.endpointRouteOwnership
	}
	removeLinuxEndpointRoutes(session.endpointRoutes, ownership)

	// Close the WireGuard device (also closes TUN).
	m.closeSession(session)

	// The TUN device removal should also remove the interface, but ensure cleanup.
	_ = deleteLinuxInterface(interfaceName)

	clearLinuxSessionState(tunnelKey)

	m.logs.Add(state.LogInfo, state.SourceWireGuard, fmt.Sprintf("wireguard stopped for %s (%s)", profile.TunnelName, interfaceName))
	return nil
}

// keepPolicyRules runs on every health tick. Without the rules apps are routed to the network
// card, where only the lock stops them, and the tunnel itself still tests as healthy.
func (m *wireGuardGoManager) keepPolicyRules() error {
	restored, err := ensureLinuxPolicyRules()
	if restored {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, "another program had removed the rules that send apps into the tunnel; put them back")
	}
	if err != nil {
		return fmt.Errorf("keep the policy rules: %w", err)
	}
	return nil
}

func (m *wireGuardGoManager) statusLinux(_ context.Context, profile state.WireGuardProfile) (state.WireGuardStatus, error) {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return state.WireGuardStatus{Running: false, Detail: "missing tunnelName"}, nil
	}

	tunnelKey := sanitizeTunnelName(profile.TunnelName)
	if session, ok := m.session(tunnelKey); ok && session != nil && session.device != nil {
		rxBytes, txBytes, lastHandshake, statsErr := peerStats(session.device)
		if statsErr != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("read wireguard stats failed: %v", statsErr))
		}
		return state.WireGuardStatus{
			Running:           true,
			Detail:            fmt.Sprintf("interface %s running (in-process)", session.interfaceName),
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

// syncAllowedIPRoutes moves the session's table-51820 routes to allowedIPs for ApplyAllowedIPs and
// re-persists the session, whose tracked list always matches the route refs it holds.
func (m *wireGuardGoManager) syncAllowedIPRoutes(_ context.Context, tunnelKey string, session *tunnelSession, _ parsedUserlandConfig, allowedIPs []string) error {
	tracked, err := syncLinuxPolicyRoutes(session.interfaceName, session.linuxAllowedIPs, allowedIPs)
	session.linuxAllowedIPs = tracked

	extra := peekLinuxExtra(tunnelKey)
	var ownership map[string]routeOwnership
	var backup linuxResolvSymlinkBackup
	if extra != nil {
		ownership = extra.endpointRouteOwnership
		backup = extra.dnsSymlinkBackup
	}
	persisted := newLinuxPersistedSession(session.interfaceName, tracked, session.endpointRoutes, ownership, session.linuxDNSOverride, backup)
	if perr := persistLinuxSessionState(tunnelKey, persisted); perr != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("persist network pre-state failed: %v", perr))
	}
	return err
}

// injectFwMark adds a FwMark line to the [Interface] section if not already
// present, so policy routing can identify and bypass WireGuard's own packets.
func injectFwMark(wgConfig string, mark uint32) string {
	lines := strings.Split(wgConfig, "\n")
	out := make([]string, 0, len(lines)+1)
	injected := false
	inInterface := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		// Track which section we're in.
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			// Leaving [Interface] without having injected — insert before new section.
			if inInterface && !injected {
				out = append(out, fmt.Sprintf("FwMark = %d", mark))
				injected = true
			}
			section := strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			inInterface = section == "interface"
		}

		// Skip any existing FwMark line.
		if inInterface {
			key, _, ok := parseKeyValue(trimmed)
			if ok && strings.EqualFold(key, "fwmark") {
				continue
			}
		}

		out = append(out, line)
	}

	// If config ended while still in [Interface].
	if inInterface && !injected {
		out = append(out, fmt.Sprintf("FwMark = %d", mark))
	}

	return strings.Join(out, "\n")
}

func linuxInterfaceName(tunnelKey string) string {
	name := strings.TrimSpace(tunnelKey)
	if name == "" {
		return "wg0"
	}
	if len(name) <= 15 {
		return name
	}
	return name[:15]
}
