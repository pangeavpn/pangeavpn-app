// Package netwatch is a port of apps/desktop/src/main/networkWatcher.ts: it
// polls the machine's network addresses every three seconds and tells its
// listeners the new signature when they change, so a connected tunnel can
// be re-established after a Wi-Fi switch or a cable pull.
package netwatch

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// PollInterval is POLL_INTERVAL_MS.
const PollInterval = 3000 * time.Millisecond

// Address is one entry of Node's os.networkInterfaces()[name].
type Address struct {
	// Family is "IPv4" or "IPv6".
	Family string
	// Address is the address as Node prints it (no zone, no prefix).
	Address string
	// Internal is true for a loopback interface.
	Internal bool
}

// Interfaces is os.networkInterfaces(): addresses by interface name.
type Interfaces map[string][]Address

// expandIPv6Groups expands an IPv6 address (which may use "::" shorthand)
// into its 8 groups.
func expandIPv6Groups(address string) []string {
	withoutZone := strings.Split(address, "%")[0]
	halves := strings.Split(withoutZone, "::")
	head := halves[0]
	tail := ""
	if len(halves) > 1 {
		tail = halves[1]
	}
	var headParts, tailParts []string
	if head != "" {
		headParts = strings.Split(head, ":")
	}
	if tail != "" {
		tailParts = strings.Split(tail, ":")
	}
	missing := 8 - len(headParts) - len(tailParts)
	var zeros []string
	if strings.Contains(withoutZone, "::") {
		for i := 0; i < max(missing, 0); i++ {
			zeros = append(zeros, "0")
		}
	}
	return slices.Concat(headParts, zeros, tailParts)
}

// ipv6NetworkPrefix masks to the /64 prefix so SLAAC privacy-address
// rotation (which only changes the low 64 bits) doesn't look like a network
// change.
func ipv6NetworkPrefix(address string) string {
	groups := expandIPv6Groups(address)
	return strings.Join(groups[:min(4, len(groups))], ":")
}

func isLinkLocalOrMulticast(addr Address) bool {
	lower := clientkit.JSToLower(addr.Address)
	if addr.Family == "IPv6" {
		return strings.HasPrefix(lower, "fe80") || strings.HasPrefix(lower, "ff")
	}
	return strings.HasPrefix(lower, "169.254.")
}

// ComputeSignature is computeSignature: every external, non-tunnel,
// non-link-local address as name:address (IPv6 as its /64), interfaces in
// JavaScript's default sort order, joined by "|".
func ComputeSignature(ifaces Interfaces) string {
	names := make([]string, 0, len(ifaces))
	for name := range ifaces {
		names = append(names, name)
	}
	slices.SortStableFunc(names, clientkit.JSCompareStrings)

	var parts []string
	for _, name := range names {
		for _, addr := range ifaces[name] {
			if addr.Internal {
				continue
			}
			if addr.Family != "IPv4" && addr.Family != "IPv6" {
				continue
			}
			// Skip tunnel-like interfaces so VPN bring-up/tear-down doesn't itself
			// count as a network change (would cause reconnect loops).
			lower := clientkit.JSToLower(name)
			if strings.HasPrefix(lower, "tun") || strings.HasPrefix(lower, "utun") || strings.HasPrefix(lower, "wg") || strings.HasPrefix(lower, "pangea") {
				continue
			}
			if isLinkLocalOrMulticast(addr) {
				continue
			}
			token := addr.Address
			if addr.Family == "IPv6" {
				token = ipv6NetworkPrefix(addr.Address)
			}
			parts = append(parts, name+":"+token)
		}
	}
	return strings.Join(parts, "|")
}

// Ticker is the part of *time.Ticker the watcher uses, so tests can drive
// the clock.
type Ticker interface {
	C() <-chan time.Time
	Stop()
}

type realTicker struct{ *time.Ticker }

func (t realTicker) C() <-chan time.Time { return t.Ticker.C }

// Options configure a Watcher; zero values are the real system.
type Options struct {
	// Interfaces is os.networkInterfaces(); nil is SystemInterfaces.
	Interfaces func() Interfaces
	// NewTicker is setInterval's clock; nil is time.NewTicker.
	NewTicker func(time.Duration) Ticker
	// Warnf is console.warn; nil drops the message.
	Warnf func(format string, args ...any)
}

type listener struct {
	seq uint64
	fn  func(signature string)
}

// Watcher is the module's state: one per process in the TS (see Default).
type Watcher struct {
	opts Options

	mu            sync.Mutex
	stop          chan struct{} // non-nil while started (the TS timer)
	lastSignature string
	listeners     []listener
	nextSeq       uint64
}

// New returns a stopped watcher.
func New(opts Options) *Watcher {
	if opts.Interfaces == nil {
		opts.Interfaces = SystemInterfaces
	}
	if opts.NewTicker == nil {
		opts.NewTicker = func(d time.Duration) Ticker { return realTicker{time.NewTicker(d)} }
	}
	return &Watcher{opts: opts}
}

// Default is the process-wide watcher, as the TS module was.
var Default = New(Options{})

// Start is startNetworkWatcher: a no-op while running. The current
// signature becomes the baseline, so only a later change is reported.
func (w *Watcher) Start() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stop != nil {
		return
	}
	w.lastSignature = ComputeSignature(w.opts.Interfaces())
	stop := make(chan struct{})
	w.stop = stop
	ticker := w.opts.NewTicker(PollInterval)
	go w.run(ticker, stop)
}

func (w *Watcher) run(ticker Ticker, stop chan struct{}) {
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C():
			w.tick(stop)
		}
	}
}

func (w *Watcher) tick(stop chan struct{}) {
	sig := ComputeSignature(w.opts.Interfaces())
	w.mu.Lock()
	if w.stop != stop || sig == w.lastSignature {
		w.mu.Unlock()
		return
	}
	w.lastSignature = sig
	w.mu.Unlock()
	w.notify(sig)
}

// notify calls each listener in subscription order, as iterating a JS Set
// does: one subscribed meanwhile is called too, one unsubscribed before its
// turn is not.
func (w *Watcher) notify(sig string) {
	var last uint64
	for {
		w.mu.Lock()
		var next *listener
		for i := range w.listeners {
			if w.listeners[i].seq > last {
				next = &listener{seq: w.listeners[i].seq, fn: w.listeners[i].fn}
				break
			}
		}
		w.mu.Unlock()
		if next == nil {
			return
		}
		last = next.seq
		w.call(next.fn, sig)
	}
}

func (w *Watcher) call(fn func(string), sig string) {
	defer func() {
		if err := recover(); err != nil && w.opts.Warnf != nil {
			w.opts.Warnf("network watcher listener failed %v", fmt.Sprint(err))
		}
	}()
	fn(sig)
}

// Stop is stopNetworkWatcher. Listeners stay subscribed.
func (w *Watcher) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stop == nil {
		return
	}
	close(w.stop)
	w.stop = nil
}

// OnChange is onNetworkChange: fn gets each new signature. The returned
// function unsubscribes it. Unlike a JS Set, subscribing the same function
// twice makes two subscriptions (Go functions cannot be compared).
func (w *Watcher) OnChange(fn func(signature string)) (unsubscribe func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.nextSeq++
	seq := w.nextSeq
	w.listeners = append(w.listeners, listener{seq: seq, fn: fn})
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.listeners = slices.DeleteFunc(slices.Clone(w.listeners), func(l listener) bool { return l.seq == seq })
	}
}
