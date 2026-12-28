//go:build windows && (amd64 || arm64)

package platform

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

// Windows' NAT sends out what WSL2, Hyper-V's machines and containers and the devices on a shared
// connection send, past every layer that knows addresses. Only as raw frames, coming in at this
// machine's adapter on their network, can it be stopped. There it says nothing of where it will
// go, so the lock holds back all of it, and guestGate lets it through while the tunnel leads out.
// A shared connection's NAT (ICS, Mobile hotspot) doesn't follow the routes, but what it sends is
// forwarded, and the lock's rules on that let it into the tunnel only.

// guestGate opens the lock for guests while whatever this machine sends to the internet goes into
// the tunnel. Its permit belongs to a session that ends with this process: a crash shuts the gate.
type guestGate struct {
	mu sync.Mutex
	// luid is the tunnel that the lock permits, 0 without one; beside is what may leave beside it.
	luid   uint64
	beside []netip.Prefix
	// session holds the permit; nil while the gate is shut, and then shut says why.
	session *wfpEngine
	shut    error
	// told is what tell said last.
	told string
}

// Seams for tests.
var (
	openGuestSession = wfpOpenDynamic
	tunnelLeadsOut   = checkRoutes
	findGuestCards   = listGuestCards
)

// set names the tunnel guests may use and opens or shuts the gate accordingly.
func (g *guestGate) set(luid uint64, beside []netip.Prefix) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.luid, g.beside = luid, beside
	g.followLocked()
}

// follow opens or shuts the gate for the routes as they are now. A tunnel's adapter can go, and
// another VPN can take the default route, without this program's doing.
func (g *guestGate) follow() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.followLocked()
}

func (g *guestGate) followLocked() {
	g.shut = nil
	open := g.luid != 0
	if open {
		g.shut = tunnelLeadsOut(g.luid, g.beside)
		open = g.shut == nil
	}
	if open == (g.session != nil) {
		return
	}
	if !open {
		_ = g.session.close() // it fails only if the filter engine is gone, and the permit with it
		g.session = nil
		return
	}
	session, err := openGuestSession()
	if err == nil {
		if _, err = session.addPermitGuests(); err != nil {
			_ = session.close()
		}
	}
	if err != nil {
		g.shut = err
		return
	}
	g.session = session
}

// tell says once why guests are offline beside a tunnel. It is for the health loop: while a tunnel
// is being built or changed, the gate is shut for a moment.
func (g *guestGate) tell() {
	g.mu.Lock()
	defer g.mu.Unlock()
	note := ""
	if g.shut != nil {
		note = g.shut.Error()
	}
	if note != "" && note != g.told {
		KillSwitchWarn("kill switch: WSL2 and Hyper-V guests stay offline: %s", note)
	}
	g.told = note
}

// publicSamples stand for the internet, two in each half of it.
var publicSamples = []netip.Addr{
	netip.AddrFrom4([4]byte{11, 1, 2, 3}), netip.AddrFrom4([4]byte{55, 1, 2, 3}),
	netip.AddrFrom4([4]byte{136, 1, 2, 3}), netip.AddrFrom4([4]byte{214, 1, 2, 3}),
}

// otherRoute is a route that isn't the tunnel's.
type otherRoute struct {
	to netip.Prefix
	// onLink is Windows' own route to the network an adapter is in.
	onLink bool
}

// routes is what checkRoutes asks Windows.
type routes interface {
	// uses returns the adapter that this machine would send to addr by.
	uses(addr netip.Addr) (luid uint64, err error)
	// others lists the IPv4 routes that aren't the tunnel's.
	others(tunnel uint64) ([]otherRoute, error)
}

func checkRoutes(tunnel uint64, beside []netip.Prefix) error {
	return leadInto(windowsRoutes{}, tunnel, beside)
}

// leadInto returns an error unless this machine sends everything public into the tunnel, but for
// what lies in beside. The default route alone doesn't tell: a network's DHCP server can hand out
// routes for parts of the internet, and those win over it.
func leadInto(table routes, tunnel uint64, beside []netip.Prefix) error {
	excepted := func(a netip.Addr) bool {
		return !publicV4(a) || slices.ContainsFunc(beside, func(p netip.Prefix) bool { return p.Contains(a) })
	}
	asked := false
	for _, addr := range publicSamples {
		if excepted(addr) {
			continue
		}
		asked = true
		if luid, err := table.uses(addr); err != nil || luid != tunnel {
			return errors.New("the tunnel doesn't have the default route")
		}
	}
	if !asked {
		return errors.New("everything is excluded from the tunnel")
	}
	others, err := table.others(tunnel)
	if err != nil {
		return fmt.Errorf("read the routes: %w", err)
	}
	for _, r := range others {
		// Guests reach the network that this machine is in anyway. One that claims to be
		// a larger part of the internet than any network is gets no such trust.
		if r.to.Bits() == 0 || r.onLink && r.to.Bits() >= 16 {
			continue
		}
		for _, addr := range partsOf(r.to) {
			if excepted(addr) {
				continue
			}
			if luid, err := table.uses(addr); err != nil || luid != tunnel {
				return fmt.Errorf("the route to %s leads past the tunnel", r.to)
			}
		}
	}
	return nil
}

// partsOf returns an address from the start, the middle and the end of p: part of it can be private.
func partsOf(p netip.Prefix) [3]netip.Addr {
	first := p.Masked().Addr().As4()
	n, size := uint64(binary.BigEndian.Uint32(first[:])), uint64(1)<<(32-p.Bits())
	at := func(i uint64) (a netip.Addr) {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], uint32(n+i))
		return netip.AddrFrom4(b)
	}
	return [3]netip.Addr{at(min(1, size-1)), at(size / 2), at(size - 1 - min(1, size-1))}
}

// notPublicV4 is what no router on the internet passes on.
var notPublicV4 = func() (out []netip.Prefix) {
	for _, s := range []string{"0.0.0.0/8", "127.0.0.0/8", "240.0.0.0/4"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	for _, s := range LANAllowPrefixes {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

func publicV4(a netip.Addr) bool {
	return !slices.ContainsFunc(notPublicV4, func(p netip.Prefix) bool { return p.Contains(a) })
}

type windowsRoutes struct{}

func (windowsRoutes) uses(addr netip.Addr) (uint64, error) {
	var index uint32
	if err := windows.GetBestInterfaceEx(&windows.SockaddrInet4{Addr: addr.As4()}, &index); err != nil {
		return 0, err
	}
	luid, err := winipcfg.LUIDFromIndex(index)
	return uint64(luid), err
}

func (windowsRoutes) others(tunnel uint64) (out []otherRoute, err error) {
	table, err := winipcfg.GetIPForwardTable2(windows.AF_INET)
	for i := range table {
		row := &table[i]
		if to := row.DestinationPrefix.Prefix(); uint64(row.InterfaceLUID) != tunnel && !row.Loopback && to.IsValid() {
			out = append(out, otherRoute{to, row.Protocol == winipcfg.RouteProtocolLocal})
		}
	}
	return out, err
}

// followGuests brings what the lock does about guests in line with the tunnel and the adapters there are. ks.mu held.
func (ks *windowsKillSwitch) followGuests() {
	var luid uint64
	if ks.active && ks.guestsBlocked && ks.engine != nil && len(ks.tunnelFilterIds) > 0 {
		luid = ks.tunnelLUID
	}
	ks.gate.set(luid, ks.besideTheTunnel())
	ks.followGuestCards()
}

// besideTheTunnel is what has a route of ours beside the tunnel: the excluded ranges and the VPN's
// servers. A CDN's address never gets one, as other sites are there too.
func (ks *windowsKillSwitch) besideTheTunnel() (out []netip.Prefix) {
	for _, cidr := range ks.appliedSplit.CIDRs {
		if p, err := netip.ParsePrefix(cidr); err == nil {
			out = append(out, p)
		}
	}
	for _, ip := range ks.lastEndpointIPs {
		if a, err := netip.ParseAddr(ip); err == nil {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
		}
	}
	return out
}

// watchGuests keeps the gate and the adapters current between the health loop's ticks: a guest must
// not go on sending for seconds after the tunnel's adapter has gone. The gate waits for nobody
// here, while ks.mu can be held for seconds.
func (ks *windowsKillSwitch) watchGuests(changed <-chan struct{}) {
	cards := make(chan struct{}, 1)
	defer close(cards)
	go func() {
		for range cards {
			ks.mu.Lock()
			ks.followGuestCards()
			ks.mu.Unlock()
		}
	}()
	for range changed {
		ks.gate.follow()
		select {
		case cards <- struct{}{}:
		default:
		}
	}
}

// blockGuests installs the lasting filter that holds guests back. The lock goes on without it,
// as this machine's own traffic doesn't depend on it, and the health loop tries again. ks.mu held.
func (ks *windowsKillSwitch) blockGuests() {
	err := ks.engine.transact(func(unit func(func() error) error) error {
		return unit(func() error {
			if err := ks.engine.deleteFilterByKey(pangeaBlockGuestsFilterKey); err != nil {
				return err
			}
			_, err := ks.engine.addBlockGuests()
			return err
		})
	})
	ks.guestsBlocked = err == nil
	if err != nil {
		// The one from before may still be in, and does the same.
		ks.guestsBlocked, _ = ks.engine.filterExistsByKey(pangeaBlockGuestsFilterKey)
	}
	ks.guestsRetry.done(err == nil)
	if note := fmt.Sprint(err); err != nil && note != ks.guestsWarned {
		KillSwitchWarn("kill switch: the filter that holds WSL2 and Hyper-V guests back could not be installed: %s", note)
		ks.guestsWarned = note
	}
	if err != nil {
		return
	}
	ks.guestsWarned = ""
	bootKey, _ := bootTimeVariant(pangeaBlockGuestsFilterKey, 0)
	err = ks.engine.transact(func(unit func(func() error) error) error {
		return unit(func() error {
			if err := ks.engine.deleteFilterByKey(bootKey); err != nil {
				return err
			}
			_, err := ks.engine.bootTimeView().addBlockGuests()
			return err
		})
	})
	if err != nil {
		KillSwitchWarn("kill switch: guests are not held back until the filter engine starts at boot: %v", err)
	}
}

// guestCards are the adapters that addBlockGuests gets wrong by going by the address.
type guestCards struct {
	// own are the addresses of adapters that look like Hyper-V's but are this machine's way out: a PC
	// that is itself a virtual machine, or a host whose own network goes through a virtual switch.
	own [][6]byte
	// shared are the LUIDs of those where Windows shares its connection (ICS, Mobile hotspot).
	shared []uint64
}

func (c guestCards) equal(other guestCards) bool {
	return slices.Equal(c.own, other.own) && slices.Equal(c.shared, other.shared)
}

// addGuestCards puts the filters for cards in place of those another process, or this one, left.
// They last like the block, or a PC that is a virtual machine would get no address at boot. It
// returns what it could add also when it fails.
func (e *wfpEngine) addGuestCards(cards guestCards) (ids []uint64, err error) {
	keys := make([]windows.GUID, maxLastingCards)
	for i := range keys {
		keys[i] = pangeaGuestCardFilterKey
		keys[i].Data4[7] += byte(i)
		bootKey, _ := bootTimeVariant(keys[i], 0)
		if err := errors.Join(e.deleteFilterByKey(keys[i]), e.deleteFilterByKey(bootKey)); err != nil {
			return nil, err
		}
	}
	add := func(one func(e *wfpEngine, key windows.GUID) (uint64, error)) error {
		var key windows.GUID // without one it goes at the next start of Windows
		if len(keys) > 0 {
			key, keys = keys[0], keys[1:]
		}
		id, err := one(e, key)
		if err != nil {
			return err
		}
		ids = append(ids, id)
		if key != (windows.GUID{}) {
			if id, err := one(e.bootTimeView(), key); err == nil { // a matter of seconds, so not worth a word
				ids = append(ids, id)
			}
		}
		return nil
	}
	for _, mac := range cards.own {
		if err := add(func(e *wfpEngine, key windows.GUID) (uint64, error) { return e.addPermitOwnCard(key, mac) }); err != nil {
			return ids, fmt.Errorf("adapter % x: %w", mac, err)
		}
	}
	for _, luid := range cards.shared {
		if err := add(func(e *wfpEngine, key windows.GUID) (uint64, error) { return e.addBlockGuestsAt(key, luid) }); err != nil {
			return ids, fmt.Errorf("adapter %d: %w", luid, err)
		}
	}
	return ids, nil
}

// maxLastingCards is more than any PC has; each needs a key that the next process knows.
const maxLastingCards = 8

// followGuestCards swaps the filters for single adapters when those have changed. ks.mu held.
func (ks *windowsKillSwitch) followGuestCards() {
	if !ks.active || ks.engine == nil || ks.clearing {
		return
	}
	cards, err := findGuestCards()
	if err == nil && !(ks.guestCardsKnown && cards.equal(ks.guestCards)) {
		var ids []uint64
		ids, err = ks.swapFilters(ks.guestCardFilterIds, func() ([]uint64, error) { return ks.engine.addGuestCards(cards) })
		if ks.guestCardsKnown = err == nil; err == nil {
			ks.guestCards, ks.guestCardFilterIds = cards, ids
		}
	}
	tunnel := len(ks.tunnelFilterIds) > 0
	note := ""
	if err != nil {
		note = "the adapters that lead to guests could not be told apart: " + err.Error()
	} else if tunnel && len(cards.shared) > 0 {
		note = "devices on the shared connection or hotspot are online only if it is the VPN's connection that is shared, and Allow LAN is on"
	}
	if note != "" && note != ks.guestCardsWarned {
		KillSwitchWarn("kill switch: %s", note)
	}
	if note != "" || tunnel { // a rebuild has none for a moment, and that is no news
		ks.guestCardsWarned = note
	}
}

// cardFacts is what tells an adapter that leads to guests from one of this machine's own.
type cardFacts struct {
	luid uint64
	mac  []byte
	// device is the id of the hardware behind it. Hyper-V's adapters for the host have none, or a ROOT\VMS_ one.
	device string
	ip4    []netip.Addr
	// Whether it has an IPv4 router, may ask the network for an address, and has a fixed one.
	router, dhcp, fixed bool
}

// uplink: Windows gives itself a fixed address on the networks it makes for guests, and no router.
// An adapter that is still waiting for its address counts too.
func (c cardFacts) uplink() bool { return c.router || c.dhcp && !c.fixed }

func isHyperVMAC(mac []byte) bool { return bytes.HasPrefix(mac, hyperVMACs[0].byteArray6[:3]) }

func sortGuestCards(cards []cardFacts, shared netip.Addr) (out guestCards) {
	for _, c := range cards {
		switch {
		case !c.uplink() && slices.Contains(c.ip4, shared):
			out.shared = append(out.shared, c.luid)
		case isHyperVMAC(c.mac) && (c.uplink() || c.device != "" && !strings.HasPrefix(strings.ToUpper(c.device), `ROOT\VMS_`)):
			out.own = append(out.own, [6]byte(c.mac))
		}
	}
	slices.SortFunc(out.own, func(a, b [6]byte) int { return bytes.Compare(a[:], b[:]) })
	out.own = slices.Compact(out.own) // a virtual switch gives its own adapter the address of the card
	slices.Sort(out.shared)
	return out
}

func listGuestCards() (guestCards, error) {
	const flags = winipcfg.GAAFlagIncludeGateways | winipcfg.GAAFlagSkipAnycast | winipcfg.GAAFlagSkipMulticast | winipcfg.GAAFlagSkipDNSServer
	adapters, err := winipcfg.GetAdaptersAddresses(windows.AF_UNSPEC, flags)
	if err != nil {
		return guestCards{}, err
	}
	var cards []cardFacts
	for _, a := range adapters {
		if len(a.PhysicalAddress()) != 6 {
			continue
		}
		card := cardFacts{luid: uint64(a.LUID), mac: a.PhysicalAddress(), dhcp: a.Flags&winipcfg.IPAAFlagDhcpv4Enabled != 0}
		for u := a.FirstUnicastAddress; u != nil; u = u.Next {
			if ip, ok := netip.AddrFromSlice(u.Address.IP()); ok && ip.Unmap().Is4() {
				card.ip4 = append(card.ip4, ip.Unmap())
				card.fixed = card.fixed || u.PrefixOrigin == windows.IpPrefixOriginManual
			}
		}
		// Not one of IPv6's: a guest can announce itself as such a router.
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			card.router = card.router || g.Address.IP().To4() != nil
		}
		if isHyperVMAC(card.mac) {
			card.device = adapterDevice(a.AdapterName())
		}
		cards = append(cards, card)
	}
	return sortGuestCards(cards, sharedConnectionAddress()), nil
}

// adapterDevice is the id of the device behind an adapter, "" if it has none.
func adapterDevice(guid string) string {
	const adapters = `SYSTEM\CurrentControlSet\Control\Network\{4D36E972-E325-11CE-BFC1-08002BE10318}\`
	return registryString(adapters+guid+`\Connection`, "PnpInstanceID")
}

// sharedConnectionAddress is the one Windows gives itself where it shares its connection.
func sharedConnectionAddress() netip.Addr {
	addr, err := netip.ParseAddr(registryString(`SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters`, "ScopeAddress"))
	if err != nil {
		return netip.AddrFrom4([4]byte{192, 168, 137, 1})
	}
	return addr
}

func registryString(path, name string) string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	value, _, err := key.GetStringValue(name)
	if err != nil {
		return ""
	}
	return value
}
