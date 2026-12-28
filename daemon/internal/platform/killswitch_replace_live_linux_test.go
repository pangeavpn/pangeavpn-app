//go:build linux

package platform

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

// sentBy reads how many packets left by iface.
func sentBy(t *testing.T, iface string) int {
	t.Helper()
	data, err := os.ReadFile("/proc/self/net/dev")
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(data)) {
		if name, stats, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(name) == iface {
			n, err := strconv.Atoi(strings.Fields(stats)[9])
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
	}
	t.Fatalf("no interface %s", iface)
	return 0
}

// The lock is rendered anew on every connect, switch and settings change, with apps sending all along.
func TestLiveNFTReplacingTheRulesLetsNothingOut(t *testing.T) {
	requireScratchNetns(t)
	ctx := context.Background()
	if !hasNFT(ctx) {
		t.Skip("no nft")
	}
	mustRun(t, "ip", "link", "add", "ksrace0", "type", "dummy")
	t.Cleanup(func() { _ = removeNFTRules(context.Background()); mustRun(t, "ip", "link", "del", "ksrace0") })
	mustRun(t, "ip", "addr", "add", "198.18.9.1/24", "dev", "ksrace0")
	mustRun(t, "ip", "link", "set", "ksrace0", "up")

	conn, err := net.Dial("udp4", "198.18.9.2:443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	before := sentBy(t, "ksrace0")
	if _, err := conn.Write([]byte("x")); err != nil || sentBy(t, "ksrace0") == before {
		t.Fatalf("nothing leaves without the lock either (%v); the test would prove nothing", err)
	}

	// This one passes the output hook as loopback traffic, and another program's NAT rule then sends
	// it out: only the look at where a packet leaves stops it.
	mustRun(t, "ip", "link", "set", "lo", "up")
	mustRun(t, "nft", "add table ip ksrace; add chain ip ksrace o { type nat hook output priority -100; }; add rule ip ksrace o udp dport 4000 dnat to 198.18.9.3:4001")
	t.Cleanup(func() { mustRun(t, "nft", "delete", "table", "ip", "ksrace") })
	turned, err := net.Dial("udp4", "198.18.9.1:4000")
	if err != nil {
		t.Fatal(err)
	}
	defer turned.Close()
	before = sentBy(t, "ksrace0")
	if _, err := turned.Write([]byte("x")); err != nil || sentBy(t, "ksrace0") == before {
		t.Fatalf("the NAT rule doesn't send it out without the lock (%v); the test would prove nothing", err)
	}

	rules := ksRules{EndpointIPs: []string{"203.0.113.5"}, Tunnel: "pangeavpn0"}
	if err := applyNFTRules(ctx, rules); err != nil {
		t.Fatal(err)
	}
	var tried atomic.Int64
	stop := make(chan struct{})
	defer close(stop)
	for _, conn := range []net.Conn{conn, turned} {
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = conn.Write([]byte("x"))
					tried.Add(1)
				}
			}
		}()
	}
	before = sentBy(t, "ksrace0")
	for range 500 {
		if err := applyNFTRules(ctx, rules); err != nil {
			t.Fatal(err)
		}
	}
	if out := sentBy(t, "ksrace0") - before; out > 0 {
		t.Errorf("%d of %d packets got out while the rules were replaced", out, tried.Load())
	}
	if tried.Load() < 10000 {
		t.Errorf("only %d packets tried", tried.Load())
	}
}

// The same for iptables, by one script and by single commands.
func TestLiveIPTablesReplacingTheRulesLetsNothingOut(t *testing.T) {
	eachIPTables(t, func(t *testing.T, _ *linuxKillSwitch) {
		ctx := context.Background()
		mustRun(t, "ip", "link", "add", "ksrace0", "type", "dummy")
		t.Cleanup(func() { mustRun(t, "ip", "link", "del", "ksrace0") })
		mustRun(t, "ip", "addr", "add", "198.18.9.1/24", "dev", "ksrace0")
		mustRun(t, "ip", "link", "set", "ksrace0", "up")
		conn, err := net.Dial("udp4", "198.18.9.2:443")
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		before := sentBy(t, "ksrace0")
		if _, err := conn.Write([]byte("x")); err != nil || sentBy(t, "ksrace0") == before {
			t.Fatalf("nothing leaves without the lock either (%v); the test would prove nothing", err)
		}

		commands := 0
		prevRun := runIPTablesCommand
		t.Cleanup(func() { runIPTablesCommand = prevRun })
		runIPTablesCommand = func(ctx context.Context, binary string, args ...string) error {
			commands++
			return prevRun(ctx, binary, args...)
		}
		rules := ksRules{EndpointIPs: []string{"203.0.113.5"}, Tunnel: "pangeavpn0"}
		if err := applyIPTablesRules(ctx, rules); err != nil {
			t.Fatal(err)
		}
		if commands > 0 {
			t.Fatal("iptables-restore didn't take the rules")
		}
		var tried atomic.Int64
		stop := make(chan struct{})
		defer close(stop)
		go func() {
			for {
				select {
				case <-stop:
					return
				default:
					_, _ = conn.Write([]byte("x"))
					tried.Add(1)
				}
			}
		}()
		before = sentBy(t, "ksrace0")
		for i := range 40 {
			apply := applyIPTablesRules
			if i%10 == 9 { // and from one way to the other
				apply = applyIPTablesRulesSingly
			}
			if err := apply(ctx, rules); err != nil {
				t.Fatal(err)
			}
		}
		if out := sentBy(t, "ksrace0") - before; out > 0 {
			t.Errorf("%d of %d packets got out while the rules were replaced", out, tried.Load())
		}
		if tried.Load() < 1000 {
			t.Errorf("only %d packets tried", tried.Load())
		}
	})
}
