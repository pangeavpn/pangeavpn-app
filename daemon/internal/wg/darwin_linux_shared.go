//go:build darwin || linux || windows

package wg

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/transport"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/tunclamp"
)

// wireGuardGoManager is the in-process WireGuard backend for supported OSes,
// using the imported wireguard-go packages to create the TUN and device.
type wireGuardGoManager struct {
	logs     *state.LogStore
	mu       sync.Mutex
	sessions map[string]*tunnelSession
	// guardMu serialises the exec-heavy repair guards against teardown, so
	// m.mu stays a map lock and /status never waits behind networksetup.
	guardMu   sync.Mutex
	splitHook atomic.Pointer[splitHookRef]
	// clampMTU is what TCP inside every tunnel is clamped to fit; see SetClampMTU.
	clampMTU atomic.Int32
	// beforeClose runs right before a running tunnel's adapter goes; see SetBeforeClose.
	beforeClose atomic.Pointer[func()]
}

// Seams for tests; production always points at the real repairs and the OS socket bind.
var (
	ensureSessionDNSFn            = ensureSessionDNS
	ensureSessionEndpointRoutesFn = ensureSessionEndpointRoutes
	newDeviceBind                 = deviceBind
	setTunnelPriorityFn           = platform.SetTunnelPriority
)

// tunnelSession holds state for an active in-process WireGuard tunnel.
type tunnelSession struct {
	interfaceName string
	device        *device.Device
	tunDevice     tun.Device
	// deviceMTU is the clamped MTU the TUN runs at; an in-place reconfigure must
	// resize the device (Windows) or decline when the new profile needs another.
	deviceMTU int

	// Networking state for cleanup.
	endpointRoutes   []routeSpec
	dnsOverrides     []darwinDNSOverride // macOS
	linuxDNSOverride *linuxDNSOverride   // Linux
	linuxAllowedIPs  []string            // Linux: for policy routing cleanup
	windowsLUID      uint64              // Windows
	windowsRoutes    []windowsRouteSpec  // Windows endpoint bypass routes

	// Windows: what the tunnel routes, and whether routes for Tailscale may be on the host beside
	// it; see tailscale_windows.go. tailscaleNote is the last problem logged about them.
	windowsAllowedIPs []string
	besideTailscale   bool
	tailscaleNote     string
}

type routeSpec struct {
	family      string // "inet" or "inet6"
	destination string
}

// darwinDNSOverride is populated only on macOS (see netconf_darwin.go).
// Declared here because tunnelSession embeds it unconditionally.
type darwinDNSOverride struct {
	service    string
	dnsServers []string
}

type windowsRouteSpec struct {
	interfaceLUID uint64
	destination   string // CIDR prefix
	nextHop       string // Gateway IP
}

type linuxDNSMode string

const (
	linuxDNSModeResolvedLink linuxDNSMode = "resolved_link"
	linuxDNSModeResolvConf   linuxDNSMode = "resolv_conf"
)

// linuxDNSOverride is populated only on Linux (see netconf_linux.go).
// Declared here because tunnelSession holds a pointer to it unconditionally.
type linuxDNSOverride struct {
	mode           linuxDNSMode
	interfaceName  string
	resolvConfPath string
	resolvConfData []byte
	resolvConfMode os.FileMode
	resolvConfHad  bool
	// tailscaleTold is set once remindTailscale has done its work for this file.
	tailscaleTold bool
}

type parsedUserlandConfig struct {
	wgConfig      string   // Stripped INI with only WireGuard keys.
	addresses     []string // CIDR addresses from [Interface] Address.
	dnsServers    []string // DNS servers from [Interface] DNS.
	mtu           int      // MTU from [Interface] MTU, 0 if unset.
	endpointHosts []string // Hostnames/IPs extracted from [Peer] Endpoint.
}

type tunFactory func(interfaceName string, mtu int) (tun.Device, error)

// Server-supplied MTU is clamped to this range; outside it, common values
// like 68 or 65536 either blackhole traffic or trigger fragmentation.
const (
	minWireGuardMTU = 1280
	maxWireGuardMTU = 1500
)

// mergeSpecSet returns existing plus extra with duplicates dropped, first
// occurrence order preserved. Used to reconcile tracked route sets.
func mergeSpecSet[T comparable](existing, extra []T) []T {
	seen := make(map[T]struct{}, len(existing)+len(extra))
	merged := make([]T, 0, len(existing)+len(extra))
	for _, spec := range append(append([]T{}, existing...), extra...) {
		if _, dup := seen[spec]; dup {
			continue
		}
		seen[spec] = struct{}{}
		merged = append(merged, spec)
	}
	return merged
}

// subtractSpecSet returns the entries of from that are not in remove.
func subtractSpecSet[T comparable](from, remove []T) []T {
	drop := make(map[T]struct{}, len(remove))
	for _, spec := range remove {
		drop[spec] = struct{}{}
	}
	var out []T
	for _, spec := range from {
		if _, dropped := drop[spec]; !dropped {
			out = append(out, spec)
		}
	}
	return out
}

// clampWireGuardDeviceMTU is the MTU the TUN device is actually created with.
func clampWireGuardDeviceMTU(mtu int) int {
	switch {
	case mtu <= 0:
		return device.DefaultMTU
	case mtu < minWireGuardMTU:
		return minWireGuardMTU
	case mtu > maxWireGuardMTU:
		return maxWireGuardMTU
	}
	return mtu
}

func newWireGuardGoManager(logs *state.LogStore) *wireGuardGoManager {
	return &wireGuardGoManager{
		logs:     logs,
		sessions: make(map[string]*tunnelSession),
	}
}

func init() {
	newPlatformManager = func(logs *state.LogStore) Manager {
		return newWireGuardGoManager(logs)
	}
}

func (m *wireGuardGoManager) Preflight(_ context.Context, profile state.WireGuardProfile) error {
	if strings.TrimSpace(profile.ConfigText) == "" {
		return errors.New("wireguard configText is required")
	}

	parsed, err := parseUserlandConfig(profile.ConfigText)
	if err != nil {
		return err
	}
	parsed.dnsServers = mergeDNSServers(parsed.dnsServers, profile.DNS)

	if _, err := validateParsedIPv4Only(parsed); err != nil {
		return err
	}
	return nil
}

// In-process device lifecycle.

// createInProcessDeviceWithFactory creates a TUN and WireGuard device, applies
// the UAPI config, and brings it up; the caller handles address/route/DNS.
func (m *wireGuardGoManager) createInProcessDeviceWithFactory(
	interfaceName string,
	mtu int,
	wgConfig string,
	createTUN tunFactory,
	info TunnelInfo,
) (*device.Device, tun.Device, error) {
	mtu = clampWireGuardDeviceMTU(mtu)

	tunDev, err := createTUN(interfaceName, mtu)
	if err != nil {
		return nil, nil, fmt.Errorf("create tun device %s: %w", interfaceName, err)
	}
	// The wrapper is what wireguard-go reads and what the session keeps, so close paths reach it.
	tunDev = m.wrapTUN(tunDev, info)

	logger := newWGLogger(m.logs)
	// The clamp sits outside the split-tunnel wrapper, so it touches tunnel traffic alone, and
	// the session keeps the device under it, which carries ForceMTU, LUID and the rest.
	dev := device.NewDevice(tunclamp.WrapShared(tunDev, &m.clampMTU), newDeviceBind(wgConfig), logger)

	uapi, err := wgConfigToUAPI(wgConfig)
	if err != nil {
		dev.Close()
		return nil, nil, fmt.Errorf("translate config to uapi: %w", err)
	}

	if err := dev.IpcSet(uapi); err != nil {
		dev.Close()
		return nil, nil, fmt.Errorf("apply uapi config: %w", err)
	}

	if err := dev.Up(); err != nil {
		dev.Close()
		return nil, nil, fmt.Errorf("bring device up: %w", err)
	}

	return dev, tunDev, nil
}

// deviceBind is what the device sends through: a transport's session where it offers one, sockets
// otherwise. Plain WireGuard on Linux keeps wireguard-go's own bind, the only one whose remembered
// source address it drops on a route change; a device there is rebuilt for a switch anyway.
func deviceBind(wgConfig string) conn.Bind {
	if conn.StdNetSupportsStickySockets && !hasLoopbackEndpoint(wgConfig) {
		return conn.NewDefaultBind()
	}
	return transport.NewDirectBind()
}

func hasLoopbackEndpoint(wgConfig string) bool {
	for line := range strings.SplitSeq(wgConfig, "\n") {
		key, value, ok := parseKeyValue(strings.TrimSpace(line))
		if !ok || !strings.EqualFold(key, "Endpoint") {
			continue
		}
		if addr, err := netip.ParseAddr(parseEndpointHost(value)); err == nil && addr.IsLoopback() {
			return true
		}
	}
	return false
}

// SetClampMTU makes TCP inside the tunnel fit mtu from its next handshake on, without touching
// the interface's own MTU; 0 lifts the clamp. It covers the live device and any created later.
func (m *wireGuardGoManager) SetClampMTU(mtu int) {
	m.clampMTU.Store(int32(mtu))
}

// closeDevice safely shuts down a WireGuard device. Safe to call with nil.
func closeDevice(dev *device.Device) {
	if dev != nil {
		dev.Close()
	}
}

// SetBeforeClose has fn called right before the adapter of a running tunnel goes. Start replaces one
// by itself, and what the kill switch permits must not outlive it. fn must not call the manager.
func (m *wireGuardGoManager) SetBeforeClose(fn func()) {
	m.beforeClose.Store(&fn)
}

// closeSession shuts the device of a tunnel that was up.
func (m *wireGuardGoManager) closeSession(session *tunnelSession) {
	if fn := m.beforeClose.Load(); fn != nil && *fn != nil {
		(*fn)()
	}
	closeDevice(session.device)
}

// Session management.

func (m *wireGuardGoManager) session(tunnelKey string) (*tunnelSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[tunnelKey]
	return s, ok
}

// peerStats sums rx/tx bytes and the newest peer handshake time (Unix
// seconds; 0 if none) across all peers via UAPI. A failed read is an error.
func peerStats(dev *device.Device) (rxBytes, txBytes, lastHandshakeUnix int64, err error) {
	if dev == nil {
		return 0, 0, 0, nil
	}
	ipcData, err := dev.IpcGet()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("read wireguard device stats: %w", err)
	}
	for line := range strings.SplitSeq(ipcData, "\n") {
		switch {
		case strings.HasPrefix(line, "rx_bytes="):
			if v, err := strconv.ParseInt(line[len("rx_bytes="):], 10, 64); err == nil {
				rxBytes += v
			}
		case strings.HasPrefix(line, "tx_bytes="):
			if v, err := strconv.ParseInt(line[len("tx_bytes="):], 10, 64); err == nil {
				txBytes += v
			}
		case strings.HasPrefix(line, "last_handshake_time_sec="):
			if v, err := strconv.ParseInt(line[len("last_handshake_time_sec="):], 10, 64); err == nil && v > lastHandshakeUnix {
				lastHandshakeUnix = v
			}
		}
	}
	return rxBytes, txBytes, lastHandshakeUnix, nil
}

// sessionStats resolves the session and its peer stats under a single lock,
// so it can never race a concurrent Stop tearing the session down mid-read.
func (m *wireGuardGoManager) sessionStats(tunnelKey string) (rxBytes, txBytes, lastHandshakeUnix int64, active bool, err error) {
	m.mu.Lock()
	s, ok := m.sessions[tunnelKey]
	m.mu.Unlock()
	if !ok || s == nil || s.device == nil {
		return 0, 0, 0, false, nil
	}
	rxBytes, txBytes, lastHandshakeUnix, err = peerStats(s.device)
	return rxBytes, txBytes, lastHandshakeUnix, true, err
}

// RebindDeviceSockets reopens every live device's UDP bind (same port), for
// sockets a host resume left tied to a pre-sleep address. Returns the count.
func (m *wireGuardGoManager) RebindDeviceSockets(_ context.Context) int {
	m.mu.Lock()
	sessions := make([]*tunnelSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		if s != nil && s.device != nil {
			sessions = append(sessions, s)
		}
	}
	m.mu.Unlock()

	rebound := 0
	for _, s := range sessions {
		if err := s.device.BindUpdate(); err != nil {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("resume socket rebind failed on %s: %v", s.interfaceName, err))
			continue
		}
		rebound++
	}
	return rebound
}

// reserveSession claims tunnelKey with a placeholder so two concurrent Starts
// can't both pass; follow with storeSession or removeSession to release it.
func (m *wireGuardGoManager) reserveSession(tunnelKey string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[tunnelKey]; ok && s != nil {
		return fmt.Errorf("wireguard tunnel %s is already running", tunnelKey)
	}
	m.sessions[tunnelKey] = &tunnelSession{}
	return nil
}

func (m *wireGuardGoManager) storeSession(tunnelKey string, s *tunnelSession) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sessions[tunnelKey] = s
	m.setPriorityLocked()
}

func (m *wireGuardGoManager) removeSession(tunnelKey string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, tunnelKey)
	m.setPriorityLocked()
}

// setPriorityLocked raises the process's priority while any tunnel device is up. mu must be held.
func (m *wireGuardGoManager) setPriorityLocked() {
	up := false
	for _, s := range m.sessions {
		up = up || s != nil && s.device != nil
	}
	if err := setTunnelPriorityFn(up); err != nil {
		m.logs.Add(state.LogWarn, state.SourceWireGuard, fmt.Sprintf("process priority not changed: %v", err))
	}
}

// takeSession claims a session for teardown, dropping it from the map in the
// same step, so a repair guard sharing the lock never redoes what teardown just removed.
func (m *wireGuardGoManager) takeSession(tunnelKey string) (*tunnelSession, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[tunnelKey]
	if ok {
		delete(m.sessions, tunnelKey)
		m.setPriorityLocked()
	}
	return s, ok
}

func (m *wireGuardGoManager) hasActiveDevice(tunnelKey string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[tunnelKey]
	return ok && s != nil && s.device != nil
}

func (m *wireGuardGoManager) ActiveLUIDs() map[uint64]struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	result := make(map[uint64]struct{}, len(m.sessions))
	for _, s := range m.sessions {
		if s != nil && s.windowsLUID != 0 {
			result[s.windowsLUID] = struct{}{}
		}
	}
	return result
}

func (m *wireGuardGoManager) ActiveInterfaceName(_ context.Context, profile state.WireGuardProfile) (string, error) {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return "", errors.New("wireguard tunnelName is required")
	}

	tunnelKey := sanitizeTunnelName(profile.TunnelName)
	session, ok := m.session(tunnelKey)
	if !ok || session == nil {
		return "", fmt.Errorf("wireguard tunnel %s is not running", profile.TunnelName)
	}

	interfaceName := strings.TrimSpace(session.interfaceName)
	if interfaceName == "" {
		return "", fmt.Errorf("wireguard tunnel %s has no active interface name", profile.TunnelName)
	}

	return interfaceName, nil
}

// ActiveTunnelLUID reports the Windows interface LUID of the live tunnel device, naming the
// adapter exactly where a rebuilt name still resolves to the old one. Zero on other platforms.
func (m *wireGuardGoManager) ActiveTunnelLUID(_ context.Context, profile state.WireGuardProfile) (uint64, error) {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return 0, errors.New("wireguard tunnelName is required")
	}

	session, ok := m.session(sanitizeTunnelName(profile.TunnelName))
	if !ok || session == nil {
		return 0, fmt.Errorf("wireguard tunnel %s is not running", profile.TunnelName)
	}
	return session.windowsLUID, nil
}

// TunnelReady reports whether the host has made the tunnel's adapter usable.
// Windows publishes the address and its routes well after Start returns.
func (m *wireGuardGoManager) TunnelReady(_ context.Context, profile state.WireGuardProfile) (bool, error) {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return false, errors.New("wireguard tunnelName is required")
	}

	session, ok := m.session(sanitizeTunnelName(profile.TunnelName))
	if !ok || session == nil {
		return false, fmt.Errorf("wireguard tunnel %s is not running", profile.TunnelName)
	}
	return tunnelSessionReady(session, profile)
}

// EnsureEndpointRoutes re-pins the session's endpoint bypass routes to the host's current default
// route. The lock is held throughout so the repair cannot race a teardown of the same session.
func (m *wireGuardGoManager) EnsureEndpointRoutes(ctx context.Context, profile state.WireGuardProfile) (bool, error) {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return false, nil
	}

	// guardMu, not m.mu, fences the repair against teardown: a Stop waits on
	// it before restoring state, and a repair sees no session after a Stop.
	m.guardMu.Lock()
	defer m.guardMu.Unlock()

	m.mu.Lock()
	session, ok := m.sessions[sanitizeTunnelName(profile.TunnelName)]
	excludeLUIDs := make(map[uint64]struct{}, len(m.sessions))
	for _, s := range m.sessions {
		if s != nil && s.windowsLUID != 0 {
			excludeLUIDs[s.windowsLUID] = struct{}{}
		}
	}
	m.mu.Unlock()
	if !ok || session == nil {
		return false, nil
	}

	// Kept out of the result: trouble with Tailscale must never read as trouble with the tunnel.
	m.followTailscale(session, excludeLUIDs)
	rulesErr := m.keepPolicyRules()
	repaired, err := ensureSessionEndpointRoutesFn(ctx, session, excludeLUIDs)
	return repaired, errors.Join(rulesErr, err)
}

// Config parsing.

func parseUserlandConfig(input string) (parsedUserlandConfig, error) {
	scanner := bufio.NewScanner(strings.NewReader(input))
	scanner.Buffer(make([]byte, 0, 1024), 1024*1024)

	outLines := make([]string, 0, 64)
	addresses := make([]string, 0, 4)
	dnsServers := make([]string, 0, 4)
	endpointSet := map[string]struct{}{}
	mtu := 0
	section := ""

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section = strings.ToLower(strings.TrimSpace(trimmed[1 : len(trimmed)-1]))
			outLines = append(outLines, line)
			continue
		}

		key, value, ok := parseKeyValue(trimmed)
		if ok && section == "interface" {
			switch strings.ToLower(key) {
			case "address":
				addresses = append(addresses, splitCSV(value)...)
				continue
			case "dns":
				dnsServers = append(dnsServers, splitCSV(value)...)
				continue
			case "table", "preup", "predown", "postup", "postdown", "saveconfig":
				continue
			case "mtu":
				if parsed, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && parsed > 0 {
					mtu = parsed
				}
				continue
			}
		}
		if ok && section == "peer" && strings.EqualFold(key, "Endpoint") {
			host := parseEndpointHost(value)
			if host != "" {
				endpointSet[strings.ToLower(host)] = struct{}{}
			}
		}

		outLines = append(outLines, line)
	}

	if err := scanner.Err(); err != nil {
		return parsedUserlandConfig{}, fmt.Errorf("parse wireguard config failed: %w", err)
	}

	stripped := strings.TrimSpace(strings.Join(outLines, "\n"))
	if stripped == "" {
		return parsedUserlandConfig{}, errors.New("wireguard config is empty")
	}

	endpointHosts := make([]string, 0, len(endpointSet))
	for host := range endpointSet {
		endpointHosts = append(endpointHosts, host)
	}
	sort.Strings(endpointHosts)

	return parsedUserlandConfig{
		wgConfig:      stripped + "\n",
		addresses:     normalizeStrings(addresses),
		dnsServers:    uniqueStringsPreserveOrder(dnsServers),
		mtu:           mtu,
		endpointHosts: endpointHosts,
	}, nil
}

func parseKeyValue(line string) (string, string, bool) {
	if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
		return "", "", false
	}
	rawKey, rawValue, ok := strings.Cut(line, "=")
	if !ok {
		return "", "", false
	}

	key := strings.TrimSpace(rawKey)
	value := stripInlineComment(rawValue)
	if key == "" {
		return "", "", false
	}
	return key, strings.TrimSpace(value), true
}

func stripInlineComment(value string) string {
	for i, r := range value {
		if r == '#' || r == ';' {
			return value[:i]
		}
	}
	return value
}

func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func parseEndpointHost(value string) string {
	cleaned := strings.TrimSpace(value)
	if cleaned == "" {
		return ""
	}

	if strings.HasPrefix(cleaned, "[") {
		end := strings.Index(cleaned, "]")
		if end > 1 {
			return strings.TrimSpace(cleaned[1:end])
		}
	}

	if host, _, err := net.SplitHostPort(cleaned); err == nil {
		return strings.TrimSpace(strings.Trim(host, "[]"))
	}

	if strings.Count(cleaned, ":") == 1 {
		parts := strings.SplitN(cleaned, ":", 2)
		return strings.TrimSpace(parts[0])
	}

	return strings.TrimSpace(strings.Trim(cleaned, "[]"))
}

// Merge and normalize utilities.

func mergeEndpointHosts(endpointHosts []string, bypassHosts []string) []string {
	if len(bypassHosts) == 0 {
		return endpointHosts
	}

	merged := make([]string, 0, len(endpointHosts)+len(bypassHosts))
	merged = append(merged, endpointHosts...)
	for _, host := range bypassHosts {
		parsed := parseEndpointHost(host)
		if parsed == "" {
			continue
		}
		merged = append(merged, strings.ToLower(parsed))
	}
	return normalizeStrings(merged)
}

func mergeDNSServers(configDNS []string, profileDNS []string) []string {
	merged := make([]string, 0, len(configDNS)+len(profileDNS))
	merged = append(merged, configDNS...)
	merged = append(merged, profileDNS...)
	return uniqueStringsPreserveOrder(merged)
}

// EnsureDNS re-asserts the live session's resolvers on the host: a tunnel can
// carry traffic fine while the host silently stops pointing at those resolvers.
func (m *wireGuardGoManager) EnsureDNS(_ context.Context, profile state.WireGuardProfile) (bool, error) {
	if strings.TrimSpace(profile.TunnelName) == "" {
		return false, nil
	}
	want := Resolvers(profile)
	if len(want) == 0 {
		return false, nil
	}

	// Same contract as EnsureEndpointRoutes: guardMu fences the repair
	// against a Disconnect re-installing stale DNS mid-teardown.
	m.guardMu.Lock()
	defer m.guardMu.Unlock()

	m.mu.Lock()
	session, ok := m.sessions[sanitizeTunnelName(profile.TunnelName)]
	m.mu.Unlock()
	if !ok || session == nil {
		return false, nil
	}
	return ensureSessionDNSFn(session, want)
}

// Resolvers reports the DNS servers a session brings the interface up with,
// applying the same config-then-profile merge Start does; an unparseable config falls back to the profile's own list.
func Resolvers(profile state.WireGuardProfile) []string {
	parsed, err := parseUserlandConfig(profile.ConfigText)
	if err != nil {
		return uniqueStringsPreserveOrder(profile.DNS)
	}
	return mergeDNSServers(parsed.dnsServers, profile.DNS)
}

// ProbeResolvers is Resolvers without loopback: a local DNS proxy answers the
// host fine but can never be reached from a socket pinned to the tunnel.
func ProbeResolvers(profile state.WireGuardProfile) []string {
	var out []string
	for _, server := range Resolvers(profile) {
		if addr, err := netip.ParseAddr(strings.TrimSpace(server)); err == nil && addr.IsLoopback() {
			continue
		}
		out = append(out, server)
	}
	return out
}

// ValidateResolvers rejects DNS servers no tunnel session could ever use.
func ValidateResolvers(servers []string) error {
	return validateIPv4DNSServers(servers)
}

func validateParsedIPv4Only(parsed parsedUserlandConfig) ([]string, error) {
	if err := validateIPv4InterfaceAddresses(parsed.addresses); err != nil {
		return nil, err
	}
	if err := validateIPv4DNSServers(parsed.dnsServers); err != nil {
		return nil, err
	}

	allowedIPs, err := extractAllowedIPsFromConfig(parsed.wgConfig)
	if err != nil {
		return nil, err
	}
	return allowedIPs, nil
}

func validateIPv4InterfaceAddresses(addresses []string) error {
	for _, raw := range addresses {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}

		prefix, err := netip.ParsePrefix(trimmed)
		if err != nil {
			return fmt.Errorf("invalid [Interface] address %q: %w", trimmed, err)
		}
		if !prefix.Addr().Is4() {
			return fmt.Errorf("IPv6 [Interface] address is not supported: %s", trimmed)
		}
	}
	return nil
}

func validateIPv4DNSServers(dnsServers []string) error {
	for _, raw := range dnsServers {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}

		addr, err := netip.ParseAddr(trimmed)
		if err != nil {
			return fmt.Errorf("invalid DNS server %q: %w", trimmed, err)
		}
		if !addr.Is4() {
			return fmt.Errorf("IPv6 DNS server is not supported: %s", trimmed)
		}
		if addr.IsUnspecified() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			return fmt.Errorf("DNS server %s cannot be reached through the tunnel", trimmed)
		}
	}
	return nil
}

func normalizeStrings(values []string) []string {
	unique := map[string]struct{}{}
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		unique[trimmed] = struct{}{}
	}
	if len(unique) == 0 {
		return nil
	}

	out := make([]string, 0, len(unique))
	for value := range unique {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func uniqueStringsPreserveOrder(values []string) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// Endpoint route resolution (shared logic, platform apply/remove is separate).

func resolveEndpointRoutes(ctx context.Context, endpointHosts []string) ([]routeSpec, error) {
	if len(endpointHosts) == 0 {
		return nil, nil
	}

	results := make([][]net.IP, len(endpointHosts))
	errs := make([]error, len(endpointHosts))
	var wg sync.WaitGroup
	for i, host := range endpointHosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = resolveHostIPs(ctx, host)
		}()
	}
	wg.Wait()

	unique := map[string]routeSpec{}
	var lastErr error
	for i := range endpointHosts {
		ips, err := results[i], errs[i]
		if err != nil {
			lastErr = err
			continue
		}
		for _, ip := range ips {
			if shouldSkipEndpointRouteIP(ip) {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				route := routeSpec{family: "inet", destination: v4.String()}
				unique["inet:"+route.destination] = route
				continue
			}
			route := routeSpec{family: "inet6", destination: ip.String()}
			unique["inet6:"+route.destination] = route
		}
	}

	routes := make([]routeSpec, 0, len(unique))
	for _, route := range unique {
		routes = append(routes, route)
	}
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].family == routes[j].family {
			return routes[i].destination < routes[j].destination
		}
		return routes[i].family < routes[j].family
	})

	// Only surface the error when it left us with nothing to bypass with;
	// a partial resolution still protects the endpoints that did resolve.
	if len(routes) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return routes, nil
}

func shouldSkipEndpointRouteIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	return ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalMulticast() || ip.IsLinkLocalUnicast()
}

// hostResolveTimeout caps a lookup whose context has no deadline: mid-switch
// it would otherwise hang on a tunnel that is already a black hole.
const hostResolveTimeout = 5 * time.Second

var lookupHostIPs = platform.CachedLookupIP

func resolveHostIPs(ctx context.Context, host string) ([]net.IP, error) {
	if host == "" {
		return nil, nil
	}
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, hostResolveTimeout)
		defer cancel()
	}
	ips, err := lookupHostIPs(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve endpoint host %q: %w", host, err)
	}
	return ips, nil
}
