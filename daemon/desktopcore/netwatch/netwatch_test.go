package netwatch

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSignatureKeepsOnlyRealNetworkChanges(t *testing.T) {
	cases := []struct {
		name   string
		ifaces Interfaces
		want   string
	}{
		{"empty", Interfaces{}, ""},
		{
			"names sorted by UTF-16 code unit, addresses in OS order",
			Interfaces{
				"eth0":   {{Family: "IPv4", Address: "192.168.1.5"}, {Family: "IPv6", Address: "2001:db8:1:2:aaaa:bbbb:cccc:dddd"}},
				"Wi-Fi":  {{Family: "IPv4", Address: "10.0.0.2"}},
				"Ethern": {{Family: "IPv4", Address: "10.0.0.3"}},
			},
			"Ethern:10.0.0.3|Wi-Fi:10.0.0.2|eth0:192.168.1.5|eth0:2001:db8:1:2",
		},
		{
			"internal, link-local, multicast and other families are skipped",
			Interfaces{"en0": {
				{Family: "IPv4", Address: "127.0.0.1", Internal: true},
				{Family: "IPv4", Address: "169.254.3.4"},
				{Family: "IPv6", Address: "fe80::1%en0"},
				{Family: "IPv6", Address: "FE80::2"},
				{Family: "IPv6", Address: "ff02::1"},
				{Family: "IPv4", Address: "169.254"},
				{Family: "4", Address: "1.2.3.4"},
				{Family: "IPv4", Address: "8.8.8.8"},
			}},
			"en0:169.254|en0:8.8.8.8",
		},
		{
			"tunnels never count, in any case",
			Interfaces{
				"tun0":      {{Family: "IPv4", Address: "10.8.0.2"}},
				"utun4":     {{Family: "IPv4", Address: "10.8.0.3"}},
				"WG0":       {{Family: "IPv4", Address: "10.8.0.4"}},
				"PangeaTun": {{Family: "IPv4", Address: "10.8.0.5"}},
				"Tunnel":    {{Family: "IPv4", Address: "10.8.0.6"}},
				"eth1":      {{Family: "IPv4", Address: "10.8.0.7"}},
			},
			"eth1:10.8.0.7",
		},
		{
			"IPv6 shorthand expands to its /64",
			Interfaces{"a": {
				{Family: "IPv6", Address: "2001:db8::1"},
				{Family: "IPv6", Address: "::"},
				{Family: "IPv6", Address: "::ffff:1.2.3.4"},
				{Family: "IPv6", Address: "2001:db8:0:0:1::"},
				{Family: "IPv6", Address: "1::2::3"},
				{Family: "IPv6", Address: "1:2:3"},
				{Family: "IPv6", Address: "2001:db8::%7"},
			}},
			"a:2001:db8:0:0|a:0:0:0:0|a:0:0:0:0|a:2001:db8:0:0|a:1:0:0:0|a:1:2:3|a:2001:db8:0:0",
		},
	}
	for _, tc := range cases {
		if got := ComputeSignature(tc.ifaces); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
	// SLAAC privacy-address rotation changes the low 64 bits only.
	a := ComputeSignature(Interfaces{"en0": {{Family: "IPv6", Address: "2001:db8:1:2:1111:2222:3333:4444"}}})
	b := ComputeSignature(Interfaces{"en0": {{Family: "IPv6", Address: "2001:db8:1:2:5555:6666:7777:8888"}}})
	if a != b {
		t.Errorf("privacy rotation changed the signature: %q vs %q", a, b)
	}
}

type fakeTicker struct{ c chan time.Time }

func (f *fakeTicker) C() <-chan time.Time { return f.c }
func (f *fakeTicker) Stop()               {}

type harness struct {
	mu      sync.Mutex
	current Interfaces
	tickers []*fakeTicker
	periods []time.Duration
	got     chan string
	w       *Watcher
}

func newHarness() *harness {
	h := &harness{current: Interfaces{}, got: make(chan string, 16)}
	h.w = New(Options{
		Interfaces: func() Interfaces {
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.current
		},
		NewTicker: func(d time.Duration) Ticker {
			h.mu.Lock()
			defer h.mu.Unlock()
			tk := &fakeTicker{c: make(chan time.Time)}
			h.tickers = append(h.tickers, tk)
			h.periods = append(h.periods, d)
			return tk
		},
	})
	return h
}

func (h *harness) set(ifaces Interfaces) {
	h.mu.Lock()
	h.current = ifaces
	h.mu.Unlock()
}

// tick fires the latest ticker and waits until the watcher has handled it:
// the unbuffered send returns once the loop received it, and a second send
// once it has finished with the first.
func (h *harness) tick() {
	h.mu.Lock()
	tk := h.tickers[len(h.tickers)-1]
	h.mu.Unlock()
	tk.c <- time.Time{}
	select {
	case tk.c <- time.Time{}:
	case <-time.After(time.Second):
	}
}

func (h *harness) expectNone(t *testing.T) {
	t.Helper()
	select {
	case s := <-h.got:
		t.Fatalf("unexpected change %q", s)
	default:
	}
}

func TestTheWatcherReportsEachChangeOnce(t *testing.T) {
	h := newHarness()
	h.w.OnChange(func(sig string) { h.got <- sig })
	h.set(Interfaces{"en0": {{Family: "IPv4", Address: "10.0.0.1"}}})
	h.w.Start()
	defer h.w.Stop()
	if !reflect.DeepEqual(h.periods, []time.Duration{3 * time.Second}) {
		t.Fatalf("poll periods = %v", h.periods)
	}

	// The address at Start is the baseline, not a change.
	h.tick()
	h.expectNone(t)

	h.set(Interfaces{"en0": {{Family: "IPv4", Address: "10.0.0.2"}}})
	h.tick()
	if got := <-h.got; got != "en0:10.0.0.2" {
		t.Fatalf("change = %q", got)
	}
	h.tick()
	h.expectNone(t)

	// A tunnel coming up is not a change.
	h.set(Interfaces{"en0": {{Family: "IPv4", Address: "10.0.0.2"}}, "utun3": {{Family: "IPv4", Address: "10.8.0.2"}}})
	h.tick()
	h.expectNone(t)

	// Losing every address is.
	h.set(Interfaces{})
	h.tick()
	if got := <-h.got; got != "" {
		t.Fatalf("change = %q", got)
	}
}

func TestStartTwiceIsOneTimerAndStopKeepsListeners(t *testing.T) {
	h := newHarness()
	calls := 0
	h.w.OnChange(func(string) { calls++; h.got <- "x" })
	h.w.Start()
	h.w.Start()
	if len(h.tickers) != 1 {
		t.Fatalf("%d timers", len(h.tickers))
	}
	h.w.Stop()
	h.w.Stop()

	// Restarting takes a fresh baseline: what changed while stopped is not reported.
	h.set(Interfaces{"en0": {{Family: "IPv4", Address: "10.0.0.9"}}})
	h.w.Start()
	defer h.w.Stop()
	h.tick()
	h.expectNone(t)
	h.set(Interfaces{"en0": {{Family: "IPv4", Address: "10.0.0.10"}}})
	h.tick()
	<-h.got
	if calls != 1 {
		t.Fatalf("listener called %d times", calls)
	}
}

func TestListenersRunInOrderAndAFailingOneDoesNotStopTheRest(t *testing.T) {
	h := newHarness()
	var order []string
	var warned []string
	h.w.opts.Warnf = func(f string, a ...any) { warned = append(warned, f) }
	var unsubB func()
	h.w.OnChange(func(string) {
		order = append(order, "a")
		unsubB() // removed before its turn: not called, as in a JS Set
		h.w.OnChange(func(string) { order = append(order, "late") })
	})
	unsubB = h.w.OnChange(func(string) { order = append(order, "b") })
	h.w.OnChange(func(string) { order = append(order, "c"); panic("boom") })
	h.w.OnChange(func(sig string) { order = append(order, "d"); h.got <- sig })

	h.w.Start()
	defer h.w.Stop()
	h.set(Interfaces{"en0": {{Family: "IPv4", Address: "1.1.1.1"}}})
	h.tick()
	<-h.got
	if want := []string{"a", "c", "d", "late"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	if len(warned) != 1 || !strings.HasPrefix(warned[0], "network watcher listener failed") {
		t.Fatalf("warned = %q", warned)
	}

	unsub := h.w.OnChange(func(string) { order = append(order, "gone") })
	unsub()
	order = nil
	h.set(Interfaces{"en0": {{Family: "IPv4", Address: "2.2.2.2"}}})
	h.tick()
	<-h.got
	for _, o := range order {
		if o == "gone" {
			t.Fatal("an unsubscribed listener was called")
		}
	}
}

func TestSystemInterfacesAreNodeShaped(t *testing.T) {
	for name, addrs := range SystemInterfaces() {
		for _, a := range addrs {
			if a.Family != "IPv4" && a.Family != "IPv6" {
				t.Errorf("%s: family %q", name, a.Family)
			}
			if strings.Contains(a.Address, "%") || strings.Contains(a.Address, "/") {
				t.Errorf("%s: address %q", name, a.Address)
			}
		}
	}
}
