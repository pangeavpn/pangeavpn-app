//go:build windows && (amd64 || arm64)

package platform

import (
	"errors"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.zx2c4.com/wireguard/windows/tunnel/winipcfg"
)

const (
	blockGuestsName = "PangeaVPN Block Guests"
	allowGuestsName = "PangeaVPN Allow Guests"
	ownCardName     = "PangeaVPN Allow Own Card"
	sharedCardName  = "PangeaVPN Block Shared Connection"
)

// assertGate checks that guests are held back by a lasting filter, and let through on top of it only when open.
func (h *windowsSplitHarness) assertGate(open bool) {
	h.t.Helper()
	bootKey, _ := bootTimeVariant(pangeaBlockGuestsFilterKey, 0)
	block, boot := h.bfe.byKey(pangeaBlockGuestsFilterKey), h.bfe.byKey(bootKey)
	if block == nil || block.flags != cFWPM_FILTER_FLAG_PERSISTENT || boot == nil || boot.flags != cFWPM_FILTER_FLAG_BOOTTIME || len(h.bfe.named(blockGuestsName)) != 2 {
		h.t.Fatalf("guests are held back by %+v, at boot by %+v", block, boot)
	}
	permits := h.bfe.named(allowGuestsName)
	if want := map[bool]int{true: 1}[open]; len(permits) != want {
		h.t.Fatalf("%d permits for guests, want %d", len(permits), want)
	}
	for _, p := range permits {
		if p.session == 0 || p.flags != 0 {
			h.t.Fatalf("the permit for guests would outlive this process: %+v", p)
		}
		if len(p.conditions) != 3 || !slices.EqualFunc(p.conditions, block.conditions[:3], func(a, b fakeCondition) bool { return a.field == b.field && a.value == b.value }) {
			h.t.Fatalf("the permit is for %+v, the block for %+v", p.conditions, block.conditions)
		}
		if p.layer != block.layer || p.weight <= block.weight || p.action != cFWP_ACTION_PERMIT {
			h.t.Fatalf("permit %+v does not overrule block %+v", p, block)
		}
	}
	if n := len(h.bfe.sessions); n != len(permits) {
		h.t.Fatalf("%d sessions are open for %d permits", n, len(permits))
	}
}

func (h *windowsSplitHarness) up() {
	h.t.Helper()
	if err := h.ks.Update(h.t.Context(), TunnelRef{Name: "wg0", WindowsLUID: 0x5001}); err != nil {
		h.t.Fatal(err)
	}
}

func TestWindowsGuestsAreMatchedByTheirFrames(t *testing.T) {
	h := newReassertHarness(t)
	h.arm(nil, false)
	f := h.bfe.byKey(pangeaBlockGuestsFilterKey)
	if f == nil || f.layer != cFWPM_LAYER_INBOUND_MAC_FRAME_ETHERNET || f.action != cFWP_ACTION_BLOCK {
		t.Fatalf("filter %+v", f)
	}
	var types []uint64
	seen := map[windows.GUID]int{}
	for _, c := range f.conditions {
		seen[c.field]++
		switch c.field {
		case cFWPM_CONDITION_INTERFACE_MAC_ADDRESS:
			if c.match != cFWP_MATCH_RANGE || c.low != [6]byte{0x00, 0x15, 0x5d} || c.high != [6]byte{0x00, 0x15, 0x5d, 0xff, 0xff, 0xff} {
				t.Errorf("adapters % x to % x, match %d", c.low, c.high, c.match)
			}
		case cFWPM_CONDITION_MAC_LOCAL_ADDRESS_TYPE:
			if c.match != cFWP_MATCH_EQUAL || c.kind != cFWP_UINT8 || c.value != 0 {
				t.Errorf("not just unicast: %+v", c)
			}
		case cFWPM_CONDITION_ETHER_TYPE:
			types = append(types, c.value)
		default:
			t.Errorf("unexpected condition %+v", c)
		}
	}
	if slices.Sort(types); !slices.Equal(types, []uint64{0x0800, 0x86dd}) || len(seen) != 3 {
		t.Errorf("frame types %x, conditions on %d fields", types, len(seen))
	}
}

// The gate is open only while there is a tunnel, the lock permits it and the routes lead into it.
func TestWindowsGuestsGetOutOnlyThroughTheTunnel(t *testing.T) {
	h := newReassertHarness(t)
	h.arm([]string{"203.0.113.5"}, false)
	h.assertGate(false)
	h.up()
	h.assertGate(true)

	h.leadsOut.Store(0x9999) // the tunnel's adapter has gone, or another VPN took the default route
	h.ks.gate.follow()
	h.assertGate(false)
	h.leadsOut.Store(0)
	h.reassert(false)
	h.assertGate(true)

	h.arm([]string{"203.0.113.9"}, true) // Allow LAN says nothing about guests
	h.assertGate(true)
	if err := h.ks.DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	h.assertGate(false)
	h.arm([]string{"203.0.113.9"}, false)
	h.reassert(false)
	h.assertGate(false)
	h.up()
	h.assertGate(true)
	if err := h.ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(h.bfe.installed) != 0 || len(h.bfe.sessions) != 0 || h.ks.HasRemnants() {
		t.Fatalf("%d filters and %d sessions after a Clear", len(h.bfe.installed), len(h.bfe.sessions))
	}
	h.ks.gate.follow()
	if len(h.bfe.installed) != 0 {
		t.Fatal("the gate opened after a Clear")
	}
}

// The permit goes before the tunnel's own, and another server's tunnel gets a new one.
func TestWindowsGateShutsBeforeTheTunnelGoes(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	h.bfe.ops = nil
	if err := h.ks.DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if shut, dropped := opIndex(h.bfe.ops, "end session"), opIndex(h.bfe.ops, "delete "+tunnelName); shut < 0 || dropped < shut {
		t.Fatalf("operations %q", h.bfe.ops)
	}
}

// Without the block, the forward layers alone would seem to be a whole lock.
func TestWindowsReassertPutsTheBlockForGuestsBack(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	h.bfe.filterDeleteByKey(0, &pangeaBlockGuestsFilterKey)
	h.reassert(true)
	h.assertConnected()
	h.reassert(false)
}

// Whatever Windows says to the filters for guests, the lock itself has to hold.
func TestWindowsLockHoldsWhenGuestsCannotBeHeldBack(t *testing.T) {
	for name, c := range map[string]struct {
		refused []string
		open    bool
	}{
		"block":   {[]string{blockGuestsName}, false},
		"permit":  {[]string{allowGuestsName}, false},
		"adapter": {[]string{ownCardName, sharedCardName}, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newReassertHarness(t)
			h.cards = guestCards{own: [][6]byte{ownMAC}, shared: []uint64{8}}
			h.bfe.failAdd = func(n string) bool { return slices.Contains(c.refused, n) }
			h.arm([]string{"203.0.113.5"}, false)
			h.up()
			for range 9 {
				h.reassert(false)
			}
			if open := len(h.bfe.named(allowGuestsName)) == 1; open != c.open {
				t.Errorf("the gate is open: %v", open)
			}
			told := 0
			for _, w := range h.warnings {
				if strings.Contains(w, "guests") {
					told++
				}
			}
			if told != 1 {
				t.Errorf("told %d times: %q", told, h.warnings)
			}
			h.bfe.failAdd = nil
			for range maxTicksOut {
				h.reassert(false)
			}
			h.assertGate(true) // it is tried again
			if len(h.bfe.named(ownCardName)) != 2 || len(h.bfe.named(sharedCardName)) != 2 {
				t.Error("the filters for single adapters were not tried again")
			}
			if err := h.ks.Clear(t.Context()); err != nil || len(h.bfe.installed) != 0 {
				t.Fatalf("Clear = %v with %d filters left", err, len(h.bfe.installed))
			}
		})
	}
}

// If the block can't be replaced, the one that is in still holds guests back, and they may use the tunnel.
func TestWindowsBlockFromBeforeStillCounts(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	h.ks.gate.set(0, nil) // as Windows ends the session of a process that dies
	h.ks = &windowsKillSwitch{}
	h.bfe.failAdd = func(n string) bool { return n == blockGuestsName }
	h.connect()
	h.assertGate(true)
}

var ownMAC, secondMAC = [6]byte{0x00, 0x15, 0x5d, 1, 2, 3}, [6]byte{0x00, 0x15, 0x5d, 1, 2, 4}

// Between taking out the short-lived filters and the new ones, a hotspot's devices would get out.
func TestWindowsRebuildKeepsASharedConnectionBlocked(t *testing.T) {
	h := newReassertHarness(t)
	h.cards.shared = []uint64{8}
	h.arm([]string{"203.0.113.5"}, false)
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV4FilterKey)
	h.bfe.ops = nil
	h.reassert(true)
	gone, back := opIndex(h.bfe.ops, "delete "+sharedCardName), opIndex(h.bfe.ops, "add "+sharedCardName)
	if gone < 0 || back < gone || slices.Contains(h.bfe.ops[gone:back], "commit") {
		t.Fatalf("operations %q", h.bfe.ops)
	}
}

// assertCards checks the filters for single adapters: who has one, and that it does what it should.
func (h *windowsSplitHarness) assertCards(own [][6]byte, shared []uint64) {
	h.t.Helper()
	var gotOwn, bootOwn [][6]byte
	var gotShared, bootShared []uint64
	for _, f := range h.bfe.installed {
		c := f.conditions
		switch f.name {
		case ownCardName:
			if f.layer != cFWPM_LAYER_INBOUND_MAC_FRAME_ETHERNET || f.action != cFWP_ACTION_PERMIT || f.weight <= weightBlockAll || len(c) != 1 || c[0].field != cFWPM_CONDITION_INTERFACE_MAC_ADDRESS || c[0].match != cFWP_MATCH_EQUAL {
				h.t.Fatalf("permit for an own adapter %+v", f)
			}
			if f.flags == cFWPM_FILTER_FLAG_BOOTTIME {
				bootOwn = append(bootOwn, c[0].low)
			} else if f.flags == cFWPM_FILTER_FLAG_PERSISTENT {
				gotOwn = append(gotOwn, c[0].low)
			}
		case sharedCardName: // the gate's permit has to overrule it
			if f.layer != cFWPM_LAYER_INBOUND_MAC_FRAME_ETHERNET || f.action != cFWP_ACTION_BLOCK || f.weight != weightBlockAll || len(c) != 4 || c[3].field != cFWPM_CONDITION_IP_LOCAL_INTERFACE || c[3].match != cFWP_MATCH_EQUAL {
				h.t.Fatalf("block for a shared connection %+v", f)
			}
			if f.flags == cFWPM_FILTER_FLAG_BOOTTIME {
				bootShared = append(bootShared, c[3].value)
			} else if f.flags == cFWPM_FILTER_FLAG_PERSISTENT {
				gotShared = append(gotShared, c[3].value)
			}
		}
	}
	for _, macs := range [][][6]byte{gotOwn, bootOwn} {
		slices.SortFunc(macs, func(a, b [6]byte) int { return int(a[5]) - int(b[5]) })
		if !slices.Equal(macs, own) {
			h.t.Fatalf("own adapters % x, at boot % x, want % x", gotOwn, bootOwn, own)
		}
	}
	for _, luids := range [][]uint64{gotShared, bootShared} {
		if slices.Sort(luids); !slices.Equal(luids, shared) {
			h.t.Fatalf("shared connections %v, at boot %v, want %v", gotShared, bootShared, shared)
		}
	}
}

// Filters for single adapters follow the adapters there are, and one of this machine's own is
// let through before the block goes in.
func TestWindowsSingleAdaptersAreFollowed(t *testing.T) {
	h := newReassertHarness(t)
	h.cards.own = [][6]byte{ownMAC}
	h.arm([]string{"203.0.113.5"}, false)
	h.assertCards([][6]byte{ownMAC}, nil)
	if own, block := opIndex(h.bfe.ops, "add "+ownCardName), opIndex(h.bfe.ops, "add "+blockGuestsName); own < 0 || block < own {
		t.Fatalf("operations %q", h.bfe.ops)
	}
	h.cards = guestCards{own: [][6]byte{ownMAC, secondMAC}, shared: []uint64{8}} // a hotspot was switched on
	h.reassert(false)
	h.assertCards([][6]byte{ownMAC, secondMAC}, []uint64{8})
	h.bfe.ops = nil
	h.reassert(false)
	if len(h.bfe.ops) != 0 {
		t.Fatalf("the same adapters touched the engine: %q", h.bfe.ops)
	}
	h.up()
	h.assertGate(true)
	h.cards = guestCards{}
	h.reassert(false)
	h.assertCards(nil, nil)

	h.cards.shared = []uint64{8}
	h.reassert(false)
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV4FilterKey)
	h.reassert(true)
	h.assertCards(nil, []uint64{8}) // once, after a rebuild too

	h.cards = guestCards{}
	for i := range byte(maxLastingCards + 2) {
		h.cards.own = append(h.cards.own, [6]byte{0x00, 0x15, 0x5d, 0, 0, i})
	}
	h.reassert(false)
	if n := len(h.bfe.named(ownCardName)); n != 2*maxLastingCards+2 {
		t.Fatalf("%d filters for %d adapters", n, len(h.cards.own))
	}
}

// A PC that is a virtual machine needs its network before the daemon is back, and also when the
// next process can't list the adapters at first.
func TestWindowsOwnAdapterOutlivesTheProcess(t *testing.T) {
	h := newReassertHarness(t)
	h.cards.own = [][6]byte{ownMAC}
	h.arm([]string{"203.0.113.5"}, false)
	h.bfe.restart()
	h.assertCards([][6]byte{ownMAC}, nil)

	list := findGuestCards
	findGuestCards = func() (guestCards, error) { return guestCards{}, errors.New("no table") }
	h.ks = &windowsKillSwitch{}
	h.arm([]string{"203.0.113.5"}, false)
	h.reassert(false)
	h.assertCards([][6]byte{ownMAC}, nil)

	findGuestCards, h.cards = list, guestCards{} // it is another PC's disk now
	h.reassert(false)
	h.assertCards(nil, nil)
}

// Its devices go online for one kind of sharing only, so the log says that once.
func TestWindowsASharedConnectionIsToldOnce(t *testing.T) {
	h := newReassertHarness(t)
	h.cards.shared = []uint64{8}
	h.arm([]string{"203.0.113.5"}, false)
	h.reassert(false)
	if len(h.warnings) != 0 {
		t.Fatalf("told without a tunnel: %q", h.warnings)
	}
	h.up()
	h.reassert(false)
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV4FilterKey)
	h.reassert(true)
	h.reassert(false)
	if len(h.warnings) != 2 || !strings.Contains(h.warnings[0], "only if it is the VPN's connection that is shared") {
		t.Fatalf("told %q, want that and the rebuild", h.warnings)
	}
}

// While the adapters can't be listed, the filters stay as they are.
func TestWindowsAdaptersThatCannotBeListedChangeNothing(t *testing.T) {
	h := newReassertHarness(t)
	h.cards = guestCards{own: [][6]byte{ownMAC}, shared: []uint64{8}}
	h.arm(nil, false)
	findGuestCards = func() (guestCards, error) { return guestCards{}, errors.New("no table") }
	h.reassert(false)
	h.reassert(false)
	h.bfe.filterDeleteByKey(0, &pangeaBlockAllOutboundV4FilterKey)
	h.reassert(true)
	h.assertCards([][6]byte{ownMAC}, []uint64{8})
	if len(h.warnings) != 2 { // the second is about the rebuild
		t.Fatalf("told more than once: %q", h.warnings)
	}
}

// The gate must not wait for a lock that somebody holds, as a connect does while it looks up names.
func TestWindowsGateShutsWhileTheLockIsBusy(t *testing.T) {
	h := newReassertHarness(t)
	h.connect()
	news, ended := make(chan struct{}), make(chan struct{})
	go func() { h.ks.watchGuests(news); close(ended) }()
	h.ks.mu.Lock()
	news <- struct{}{} // the adapters now wait for the lock
	news <- struct{}{}
	h.leadsOut.Store(0x9999)
	news <- struct{}{}
	news <- struct{}{} // taken only once the one before is done
	h.assertGate(false)
	h.leadsOut.Store(0)
	news <- struct{}{}
	news <- struct{}{}
	h.assertGate(true)
	h.cards = guestCards{shared: []uint64{8}}
	h.ks.mu.Unlock()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		h.ks.mu.Lock()
		followed := h.ks.guestCards.equal(h.cards)
		h.ks.mu.Unlock()
		if followed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the adapters are not followed")
		}
	}
	close(news)
	<-ended
}

// Windows tells of new routes on a channel that the lock listens to.
func TestWindowsRouteChangesReachTheGate(t *testing.T) {
	select {
	case <-routesChanged:
	default:
	}
	netChangeCallback(0, 0, 0)
	netChangeCallback(0, 0, 0) // must not wait for a reader
	select {
	case <-routesChanged:
	default:
		t.Fatal("no news of a change")
	}
}

type fakeRoute struct {
	to     string
	luid   uint64
	onLink bool
}

type fakeRoutes []fakeRoute

func (f fakeRoutes) uses(addr netip.Addr) (uint64, error) {
	best, luid := -1, uint64(0)
	for _, r := range f { // of two alike, the first one has the better metric
		if p := netip.MustParsePrefix(r.to); p.Contains(addr) && p.Bits() > best {
			best, luid = p.Bits(), r.luid
		}
	}
	if best < 0 {
		return 0, errors.New("unreachable")
	}
	return luid, nil
}

func (f fakeRoutes) others(tunnel uint64) (out []otherRoute, err error) {
	for _, r := range f {
		if r.luid != tunnel {
			out = append(out, otherRoute{netip.MustParsePrefix(r.to), r.onLink})
		}
	}
	return out, nil
}

func TestRoutesThatLeadPastTheTunnel(t *testing.T) {
	const tunnel, card, other = 1, 2, 3
	home := fakeRoutes{{"0.0.0.0/0", tunnel, false}, {"0.0.0.0/0", card, false}, {"192.168.1.0/24", card, true}, {"192.168.1.20/32", card, true}, {"224.0.0.0/4", card, true}, {"255.255.255.255/32", card, true}, {"203.0.113.5/32", card, false}}
	beside := []netip.Prefix{netip.MustParsePrefix("203.0.113.5/32"), netip.MustParsePrefix("11.0.0.0/8")}
	for name, c := range map[string]struct {
		more fakeRoutes
		want bool
	}{
		"at home":                                           {nil, true},
		"in a network with public addresses":                {fakeRoutes{{"198.51.100.0/22", card, true}}, true},
		"a company's private network":                       {fakeRoutes{{"10.0.0.0/8", other, false}, {"172.20.0.0/14", other, false}}, true},
		"an excluded range, and the private one next to it": {fakeRoutes{{"10.0.0.0/7", card, false}}, true},
		"the tailnet":                                       {fakeRoutes{{"100.64.0.0/10", other, false}, {"100.100.100.100/32", other, false}}, true},
		"halves that lose to ours":                          {fakeRoutes{{"0.0.0.0/1", tunnel, false}, {"128.0.0.0/1", tunnel, false}, {"0.0.0.0/1", other, false}, {"128.0.0.0/1", other, false}}, true},
		"halves that win":                                   {fakeRoutes{{"0.0.0.0/1", other, false}, {"128.0.0.0/1", other, false}}, false},
		"one address by the network's own say":              {fakeRoutes{{"8.8.8.8/32", card, false}}, false},
		"two addresses":                                     {fakeRoutes{{"8.8.8.8/31", card, false}}, false},
		"a part of the internet":                            {fakeRoutes{{"64.0.0.0/3", card, false}}, false},
		"one that begins in a private range":                {fakeRoutes{{"172.24.0.0/5", card, false}}, false},
		"a network that claims a lot":                       {fakeRoutes{{"96.0.0.0/4", card, true}}, false},
		"a server of somebody else's":                       {fakeRoutes{{"203.0.113.6/32", card, false}}, false},
	} {
		if err := leadInto(append(slices.Clone(home), c.more...), tunnel, beside); (err == nil) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if leadInto(home[1:], tunnel, beside) == nil || leadInto(home, tunnel, []netip.Prefix{netip.MustParsePrefix("0.0.0.0/0")}) == nil {
		t.Error("without a default route of the tunnel's, or with everything excluded, guests got out")
	}
}

func TestSortGuestCards(t *testing.T) {
	hyperV := func(n byte) []byte { return []byte{0x00, 0x15, 0x5d, 0, 0, n} }
	wifi := []byte{0x3c, 0x5a, 0xb4, 1, 2, 3}
	sharing := netip.MustParseAddr("192.168.137.1")
	at := func(s string) []netip.Addr { return []netip.Addr{netip.MustParseAddr(s)} }
	const vmbus = `VMBUS\{f8615163-df3e-46c5-913f-f2d2f965ed0e}\{7c1e5281}`
	got := sortGuestCards([]cardFacts{
		// Networks for guests.
		{luid: 1, mac: hyperV(1), ip4: at("172.20.0.1"), fixed: true},
		{luid: 2, mac: hyperV(2), device: `ROOT\VMS_MP\0001`, ip4: at("172.21.0.1"), fixed: true}, // on older Windows
		{luid: 3, mac: hyperV(3), ip4: at("172.22.0.1"), dhcp: true, fixed: true},
		// A shared connection, whatever the adapter.
		{luid: 4, mac: wifi, device: `{5d624f94-8850-40c3-a3fa-a4fd2080baf3}\vwifimp`, ip4: at("192.168.137.1"), fixed: true},
		{luid: 5, mac: hyperV(5), ip4: at("192.168.137.1"), fixed: true},
		{luid: 6, mac: hyperV(6), device: vmbus, ip4: at("192.168.137.1"), fixed: true},
		// This machine's own.
		{luid: 10, mac: hyperV(10), device: vmbus},                                                       // it is a virtual machine
		{luid: 11, mac: hyperV(11), ip4: at("192.168.1.20"), dhcp: true, router: true},                   // its network goes through a virtual switch
		{luid: 12, mac: hyperV(12), dhcp: true},                                                          // the same, no address yet
		{luid: 13, mac: hyperV(13), ip4: at("192.168.1.30"), fixed: true, router: true},                  // the same, with a fixed one
		{luid: 14, mac: hyperV(13), ip4: at("169.254.3.4"), dhcp: true},                                  // the card behind it
		{luid: 20, mac: wifi, device: `PCI\VEN_8086`, ip4: at("192.168.1.21"), dhcp: true, router: true}, // needs no exception
		{luid: 21, mac: wifi, device: `PCI\VEN_10EC`, ip4: at("192.168.137.1"), fixed: true, router: true},
		{luid: 22, mac: wifi, device: `PCI\VEN_10EC`, ip4: at("10.0.0.1"), fixed: true},
	}, sharing)
	want := guestCards{own: [][6]byte{[6]byte(hyperV(10)), [6]byte(hyperV(11)), [6]byte(hyperV(12)), [6]byte(hyperV(13))}, shared: []uint64{4, 5, 6}}
	if !got.equal(want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// liveFilterNames counts the filters in the lock's sublayer by name.
func liveFilterNames(t *testing.T, e *wfpEngine) map[string]int {
	t.Helper()
	filters, err := e.sys().filters(e.handle)
	if err != nil {
		t.Fatal(err)
	}
	getByID := modFwpuclnt.NewProc("FwpmFilterGetById0")
	out := map[string]int{}
	for _, f := range filters {
		if f.subLayerKey != pangeaVPNSublayerKey {
			continue
		}
		var full *wtFwpmFilter0
		if r, _, _ := getByID.Call(uintptr(e.handle), uintptr(f.filterID), uintptr(unsafe.Pointer(&full))); r != 0 {
			t.Fatalf("filter %d: %v", f.filterID, windows.Errno(r))
		}
		out[windows.UTF16PtrToString(full.displayData.name)]++
		procFwpmFreeMemory0.Call(uintptr(unsafe.Pointer(&full)))
	}
	return out
}

// The real filter engine has to take each of these filters, end the permit with its session, and let
// a lock be rebuilt and cleared with the gate open. Whether guests are stopped takes guests to tell.
func TestLiveWFPGateForGuests(t *testing.T) {
	requireLive(t)
	isolateStateDir(t)
	var warned []string
	prevWarn, prevLeadsOut, prevCards := KillSwitchWarnf, tunnelLeadsOut, findGuestCards
	t.Cleanup(func() { KillSwitchWarnf, tunnelLeadsOut, findGuestCards = prevWarn, prevLeadsOut, prevCards })
	KillSwitchWarnf = func(format string, args ...any) { warned = append(warned, format); t.Logf(format, args...) }

	cards, err := listGuestCards()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("adapters told apart: %+v", cards)
	var index uint32
	if err := windows.GetBestInterfaceEx(&windows.SockaddrInet4{Addr: [4]byte{1, 1, 1, 1}}, &index); err != nil {
		t.Fatal(err)
	}
	best, err := winipcfg.LUIDFromIndex(index)
	if err != nil {
		t.Fatal(err)
	}
	card := uint64(best)
	if err := checkRoutes(card, nil); err != nil {
		t.Errorf("the routes don't seem to use the card with the default route, %d: %v", card, err)
	}
	if err := checkRoutes(card+1, nil); err == nil {
		t.Error("the routes seem to use an adapter that doesn't exist")
	}
	others, err := windowsRoutes{}.others(card + 1)
	if err != nil || !slices.ContainsFunc(others, func(r otherRoute) bool { return r.to.Bits() == 0 && !r.onLink }) ||
		!slices.ContainsFunc(others, func(r otherRoute) bool { return r.to.Bits() >= 16 && r.to.Bits() < 32 && r.onLink }) {
		t.Errorf("no default route, or none to the card's own network, in %v (%v)", others, err)
	}
	if slices.Contains(cards.shared, card) {
		t.Errorf("the card with the default route is taken for one that leads to guests")
	}

	tunnelLeadsOut = func(uint64, []netip.Prefix) error { return nil }
	findGuestCards = func() (guestCards, error) {
		return guestCards{own: [][6]byte{ownMAC}, shared: []uint64{card + 1}}, nil
	}
	ks := &windowsKillSwitch{}
	defer func() {
		if err := ks.Clear(t.Context()); err != nil {
			t.Error(err)
		}
	}()
	named := func() map[string]int {
		other, err := wfpOpen()
		if err != nil {
			t.Fatal(err)
		}
		defer other.close()
		return liveFilterNames(t, other)
	}
	expect := func(state string, want map[string]int) {
		t.Helper()
		got := named()
		for _, name := range []string{blockGuestsName, allowGuestsName, ownCardName, sharedCardName} {
			if got[name] != want[name] {
				t.Errorf("%s: %d × %q, want %d", state, got[name], name, want[name])
			}
		}
	}
	held := map[string]int{blockGuestsName: 2, ownCardName: 2, sharedCardName: 2} // each with its twin for the boot
	open := maps.Clone(held)
	open[allowGuestsName] = 1
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, true, false); err != nil {
		t.Fatal(err)
	}
	expect("locked", held)
	if err := ks.Update(t.Context(), TunnelRef{WindowsLUID: card}); err != nil {
		t.Fatal(err)
	}
	expect("with a tunnel", open)
	if err := ks.engine.deleteFilterByKey(pangeaBlockAllOutboundV6FilterKey); err != nil {
		t.Fatal(err)
	}
	if restored, err := ks.Reassert(t.Context()); err != nil || !restored {
		t.Fatalf("Reassert = %v, %v", restored, err)
	}
	expect("rebuilt with the gate open", open)
	if err := ks.DropTunnelPermit(t.Context()); err != nil {
		t.Fatal(err)
	}
	expect("without the tunnel", held)
	if err := ks.Update(t.Context(), TunnelRef{WindowsLUID: card}); err != nil {
		t.Fatal(err)
	}
	if err := ks.Clear(t.Context()); err != nil {
		t.Fatal(err)
	}
	expect("cleared with the gate open", nil)

	// Another process's open gate, as when an update starts the new daemon while the old one ends.
	if err := ks.Enable(t.Context(), []string{"198.51.100.5"}, true, false); err != nil {
		t.Fatal(err)
	}
	other, err := wfpOpenDynamic()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.addPermitGuests(); err != nil {
		t.Fatal(err)
	}
	next := &windowsKillSwitch{}
	if err := next.Enable(t.Context(), []string{"198.51.100.5"}, true, false); err != nil {
		t.Errorf("a second daemon can't take over the lock while the first one is ending: %v", err)
	}
	expect("taken over", held)
	if err := other.close(); err != nil {
		t.Error(err)
	}
	ks = next
	if len(warned) != 2 { // about the filter that was taken away, and once about the shared connection
		t.Errorf("warnings: %q", warned)
	}
}
