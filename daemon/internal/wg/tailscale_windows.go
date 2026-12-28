package wg

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/platform"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/state"
)

// The user's own Tailscale app sends its packets out of whichever interface but its own has the
// cheapest 0.0.0.0/0 route. With ranges carved out of AllowedIPs the tunnel has no such route, so
// Tailscale picks the NIC, where the lock drops everything. While it runs, the tunnel gets one:
// the anchor. A carved-out range that only the NIC's default route served needs a side route first.

var anchorPrefix = netip.PrefixFrom(netip.IPv4Unspecified(), 0)

// sideRouteMetric marks the side routes as ours, for a later pass or the next daemon after a crash.
// It also loses to every route the LAN, the user or Tailscale has for the same range.
const sideRouteMetric = 51820

// tailscaleAdapter is a seam for tests.
var tailscaleAdapter = platform.TailscaleLUID

type windowsSideRoute struct {
	luid        winipcfg.LUID
	destination netip.Prefix
	nextHop     netip.Addr
}

// followTailscale brings the anchor and side routes in line with Tailscale's adapter and the
// gateway, which both change mid-session. Run with guardMu held.
func (m *wireGuardGoManager) followTailscale(session *tunnelSession, tunnels map[uint64]struct{}) {
	if session.windowsLUID == 0 || len(session.windowsAllowedIPs) == 0 || (tailscaleAdapter() == 0 && !session.besideTailscale) {
		return
	}
	routes, settle := m.layTailscaleRoutes(session, session.windowsAllowedIPs, tunnels)
	luid := winipcfg.LUID(session.windowsLUID)
	wanted := slices.Contains(routes, anchorPrefix.String())
	present := windowsPrefixRouteIsPresent(luid, anchorPrefix, netip.IPv4Unspecified())
	var err error
	switch {
	case wanted && !present:
		if err = luid.AddRoute(anchorPrefix, netip.IPv4Unspecified(), 0); errors.Is(err, windows.ERROR_OBJECT_ALREADY_EXISTS) {
			err = nil
		}
		if err == nil {
			m.logs.Add(state.LogInfo, state.SourceWireGuard, "Tailscale is running: carrying its traffic through the tunnel")
		}
	case !wanted && present:
		if err = luid.DeleteRoute(anchorPrefix, netip.IPv4Unspecified()); errors.Is(err, windows.ERROR_NOT_FOUND) {
			err = nil
		}
	}
	settle(err)
}

// layTailscaleRoutes adds the side routes allowedIPs needs and returns what the tunnel must route:
// allowedIPs, and the anchor if Tailscale needs one. Call settle once the tunnel's routes are in;
// it drops side routes no longer wanted and logs what went wrong, once.
func (m *wireGuardGoManager) layTailscaleRoutes(session *tunnelSession, allowedIPs []string, tunnels map[uint64]struct{}) (routes []string, settle func(error)) {
	if tailscaleAdapter() == 0 && !session.besideTailscale {
		return allowedIPs, func(error) {}
	}
	anchored, side, err := planSideRoutes(allowedIPs, tunnels)
	if anchored {
		session.besideTailscale = true // also when the caller fails and never settles
		// Without all of them the anchor would take a carved-out range into the tunnel.
		if err = addSideRoutes(side); err != nil {
			anchored, side = false, nil
		}
	}
	routes = allowedIPs
	if anchored {
		routes = append(slices.Clone(allowedIPs), anchorPrefix.String())
	}
	return routes, func(routeErr error) {
		retireErr := retireSideRoutes(side)
		session.besideTailscale = anchored || routeErr != nil || retireErr != nil
		note := ""
		if all := errors.Join(err, routeErr, retireErr); all != nil {
			note = all.Error()
		}
		if note != "" && note != session.tailscaleNote {
			m.logs.Add(state.LogWarn, state.SourceWireGuard, "Tailscale may not work beside the VPN: "+note)
		}
		session.tailscaleNote = note
	}
}

// planSideRoutes reports whether the tunnel needs the anchor now, and the side routes for it.
func planSideRoutes(allowedIPs []string, tunnels map[uint64]struct{}) (bool, []windowsSideRoute, error) {
	if tailscaleAdapter() == 0 {
		return false, nil, nil
	}
	allowed4, _, err := parseWindowsRoutePrefixes(allowedIPs)
	if err != nil {
		return false, nil, fmt.Errorf("parse allowed-ips: %w", err)
	}
	gaps := tunnelGaps(allowed4)
	if slices.Contains(allowed4, anchorPrefix) || slices.Contains(gaps, anchorPrefix) {
		return false, nil, nil
	}
	gateway, ok, err := bestWindowsDefaultRoute(windowsFamilyV4, tunnels)
	if err != nil || !ok {
		return false, nil, err
	}
	served, err := servedPrefixes(gateway, tunnels)
	if err != nil {
		return false, nil, err
	}
	gaps = unservedGaps(gaps, served)
	side := make([]windowsSideRoute, 0, len(gaps))
	for _, gap := range gaps {
		side = append(side, windowsSideRoute{gateway.interfaceLUID, gap, gateway.nextHop})
	}
	return true, side, nil
}

// errOtherVPN is why there is no anchor: it and the side routes would take the carved-out ranges
// off a VPN that serves them by its default route.
var errOtherVPN = errors.New("another VPN has the default route")

// servedPrefixes lists what the host's other routes serve, default routes and ours left out. A
// default route that beats the gateway's and has none itself is another VPN's: errOtherVPN.
func servedPrefixes(gateway windowsDefaultRoute, tunnels map[uint64]struct{}) ([]netip.Prefix, error) {
	table, err := winipcfg.GetIPForwardTable2(windowsFamilyV4)
	if err != nil {
		return nil, fmt.Errorf("read routing table: %w", err)
	}
	up := map[winipcfg.LUID]bool{}
	tailscale := winipcfg.LUID(tailscaleAdapter())
	var out []netip.Prefix
	for i := range table {
		row := &table[i]
		prefix := row.DestinationPrefix.Prefix()
		if _, ours := tunnels[uint64(row.InterfaceLUID)]; ours || isSideRoute(row) || !prefix.IsValid() {
			continue
		}
		if prefix.Bits() == 0 && (row.InterfaceLUID == tailscale || row.Loopback || !row.NextHop.Addr().IsUnspecified()) {
			continue
		}
		if _, known := up[row.InterfaceLUID]; !known {
			iface, err := row.InterfaceLUID.Interface()
			up[row.InterfaceLUID] = err != nil || iface.OperStatus == winipcfg.IfOperStatusUp
		}
		switch {
		case !up[row.InterfaceLUID]:
		case prefix.Bits() > 0:
			out = append(out, prefix)
		case windowsRouteMetric(row) <= gateway.metric:
			return nil, errOtherVPN
		}
	}
	return out, nil
}

func isSideRoute(row *winipcfg.MibIPforwardRow2) bool {
	return row.Metric == sideRouteMetric && row.Protocol == winipcfg.RouteProtocolNetMgmt
}

func addSideRoutes(side []windowsSideRoute) error {
	for _, r := range side {
		if err := r.luid.AddRoute(r.destination, r.nextHop, sideRouteMetric); err != nil && !errors.Is(err, windows.ERROR_OBJECT_ALREADY_EXISTS) {
			return fmt.Errorf("route %s by the gateway: %w", r.destination, err)
		}
	}
	return nil
}

// retireSideRoutes deletes every side route on the host but keep.
func retireSideRoutes(keep []windowsSideRoute) error {
	table, err := winipcfg.GetIPForwardTable2(windowsFamilyV4)
	if err != nil {
		return fmt.Errorf("read routing table: %w", err)
	}
	var errs []error
	for i := range table {
		row := &table[i]
		if !isSideRoute(row) ||
			slices.Contains(keep, windowsSideRoute{row.InterfaceLUID, row.DestinationPrefix.Prefix(), row.NextHop.Addr()}) {
			continue
		}
		if err := row.Delete(); err != nil && !errors.Is(err, windows.ERROR_NOT_FOUND) {
			errs = append(errs, fmt.Errorf("retire side route %s: %w", row.DestinationPrefix.Prefix(), err))
		}
	}
	return errors.Join(errs...)
}
