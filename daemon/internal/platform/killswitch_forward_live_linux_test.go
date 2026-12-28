//go:build linux

package platform

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// lockedBuffer collects a background command's output while the test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) count(s string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Count(b.buf.String(), s)
}

func mustRun(t *testing.T, name string, args ...string) {
	t.Helper()
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		t.Fatalf("%s %s: %v (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
}

func pingOnce(ns, dst string) bool {
	return exec.Command("ip", "netns", "exec", ns, "ping", "-n", "-c", "1", "-W", "1", dst).Run() == nil
}

// pingsAt counts the pings that reached ns. A lock that drops only the answers looks, to the one who
// pings, like a lock that holds.
func pingsAt(t *testing.T, ns string) int {
	t.Helper()
	out, err := exec.Command("ip", "netns", "exec", ns, "cat", "/proc/net/snmp").Output()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "Icmp:" {
			continue
		}
		if names == nil {
			names = f
			continue
		}
		n, err := strconv.Atoi(f[slices.Index(names, "InEchos")])
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	t.Fatal("no ICMP counters")
	return 0
}

// forwardTopology makes the current (scratch) netns a NAT host for a guest at
// 192.168.122.2, a routed guest at 10.0.3.2 and an uplink holding 8.8.8.8 and 198.51.100.7.
func forwardTopology(t *testing.T, useNFT bool) (guest, routed, inet string) {
	t.Helper()
	id := fmt.Sprintf("%d%t", os.Getpid(), useNFT)
	guest, routed, inet = "ksfg"+id, "ksfr"+id, "ksfi"+id
	for _, ns := range []string{guest, routed, inet} {
		mustRun(t, "ip", "netns", "add", ns)
		t.Cleanup(func() { _ = exec.Command("ip", "netns", "del", ns).Run() })
		mustRun(t, "ip", "-n", ns, "link", "set", "lo", "up")
	}
	link := func(host, ns, hostAddr, nsAddr string) {
		mustRun(t, "ip", "link", "add", host, "type", "veth", "peer", "name", "eth0", "netns", ns)
		t.Cleanup(func() { _ = exec.Command("ip", "link", "del", host).Run() })
		mustRun(t, "ip", "addr", "add", hostAddr, "dev", host)
		mustRun(t, "ip", "link", "set", host, "up")
		mustRun(t, "ip", "-n", ns, "addr", "add", nsAddr, "dev", "eth0")
		mustRun(t, "ip", "-n", ns, "link", "set", "eth0", "up")
	}
	link("ksfg0", guest, "192.168.122.1/24", "192.168.122.2/24")
	link("ksfr0", routed, "10.0.3.1/24", "10.0.3.2/24")
	link("ksfe0", inet, "198.18.0.1/24", "198.18.0.2/24")
	mustRun(t, "ip", "-n", guest, "route", "add", "default", "via", "192.168.122.1")
	mustRun(t, "ip", "-n", routed, "route", "add", "default", "via", "10.0.3.1")
	mustRun(t, "ip", "-n", inet, "addr", "add", "8.8.8.8/32", "dev", "lo")
	mustRun(t, "ip", "-n", inet, "addr", "add", "198.51.100.7/32", "dev", "lo")
	mustRun(t, "ip", "route", "replace", "default", "via", "198.18.0.2")
	const forwarding = "/proc/sys/net/ipv4/ip_forward"
	if prev, err := os.ReadFile(forwarding); err == nil {
		t.Cleanup(func() { _ = os.WriteFile(forwarding, prev, 0o644) })
	}
	if err := os.WriteFile(forwarding, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Masquerade like a Docker or libvirt host, which also has conntrack tracking
	// guest flows before the lock lands.
	if useNFT {
		mustRun(t, "nft", "add table ip ksf_nat; add chain ip ksf_nat post { type nat hook postrouting priority 100; }; add rule ip ksf_nat post oifname ksfe0 masquerade")
		t.Cleanup(func() { _ = exec.Command("nft", "delete", "table", "ip", "ksf_nat").Run() })
	} else {
		mustRun(t, "iptables", "-w", "5", "-t", "nat", "-A", "POSTROUTING", "-o", "ksfe0", "-j", "MASQUERADE")
		t.Cleanup(func() {
			_ = exec.Command("iptables", "-w", "5", "-t", "nat", "-D", "POSTROUTING", "-o", "ksfe0", "-j", "MASQUERADE").Run()
		})
	}
	return guest, routed, inet
}

// KS-R2-1: a forwarded guest whose own subnet lies in an excluded range must not
// leave off-tunnel while the lock holds no tunnel, on a new flow or one opened before.
func TestLiveForwardLockKeepsGuestsInAnExcludedRangeLocked(t *testing.T) {
	requireScratchNetns(t)
	for _, tool := range []string{"ip", "ping"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	for _, backend := range []string{"nft", "iptables"} {
		t.Run(backend, func(t *testing.T) {
			useNFT := backend == "nft"
			if useNFT && !hasNFT(context.Background()) {
				t.Skip("no nft")
			}
			if _, err := exec.LookPath("iptables"); !useNFT && err != nil {
				t.Skip("no iptables")
			}
			isolateStateDir(t)
			prevAvail := nftAvailable
			t.Cleanup(func() { nftAvailable = prevAvail })
			nftAvailable = func(context.Context) bool { return useNFT }

			guest, routed, inet := forwardTopology(t, useNFT)
			var replies lockedBuffer
			ping := exec.Command("ip", "netns", "exec", guest, "ping", "-n", "-i", "0.2", "-c", "60", "8.8.8.8")
			ping.Stdout = &replies
			if err := ping.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ping.Process.Kill(); _ = ping.Wait() })
			for deadline := time.Now().Add(5 * time.Second); replies.count("bytes from") < 3; time.Sleep(100 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the guest never reached 8.8.8.8 before the lock; the topology is broken")
				}
			}

			ks := &linuxKillSwitch{}
			ctx := context.Background()
			t.Cleanup(func() { _ = ks.Clear(context.Background()) })
			if err := ks.Enable(ctx, []string{"203.0.113.10"}, false, false); err != nil {
				t.Fatalf("Enable: %v", err)
			}
			if ks.useNFT != useNFT {
				t.Fatalf("armed with nft=%v, want %v", ks.useNFT, useNFT)
			}
			if err := ks.SetSplitCIDRs(ctx, []string{"192.168.0.0/16", "198.51.100.0/24"}); err != nil {
				t.Fatalf("SetSplitCIDRs: %v", err)
			}

			time.Sleep(500 * time.Millisecond)
			before, asked := replies.count("bytes from"), pingsAt(t, inet)
			time.Sleep(3 * time.Second)
			if leaked := replies.count("bytes from") - before; leaked > 0 {
				t.Errorf("a flow the guest opened before the lock got %d replies from 8.8.8.8 off-tunnel", leaked)
			}
			if pingOnce(guest, "8.8.8.8") {
				t.Error("a guest inside an excluded range opened a new flow to 8.8.8.8 off-tunnel")
			}
			if left := pingsAt(t, inet) - asked; left > 0 {
				t.Errorf("%d pings of the guest reached 8.8.8.8 off-tunnel", left)
			}
			if !pingOnce(routed, "198.51.100.7") {
				t.Error("a routed guest lost the excluded range: its replies were dropped")
			}
			if !pingOnce(guest, "198.51.100.7") {
				t.Error("a guest inside an excluded range lost the other excluded range")
			}
		})
	}
}

// uplinkIntoBridge makes forwardTopology's uplink a port of a new bridge, which gets its address and route.
func uplinkIntoBridge(t *testing.T) {
	t.Helper()
	mustRun(t, "ip", "link", "add", "ksfbr0", "type", "bridge")
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", "ksfbr0").Run() })
	if _, err := os.Stat("/sys/class/net/ksfbr0"); err != nil {
		t.Fatal("/sys shows another namespace's interfaces, and the lock finds bridges there: run under unshare -mn with sysfs mounted anew")
	}
	mustRun(t, "ip", "addr", "flush", "dev", "ksfe0")
	mustRun(t, "ip", "link", "set", "ksfe0", "master", "ksfbr0")
	mustRun(t, "ip", "addr", "add", "198.18.0.1/24", "dev", "ksfbr0")
	mustRun(t, "ip", "link", "set", "ksfbr0", "up")
	mustRun(t, "ip", "route", "replace", "default", "via", "198.18.0.2")
	mustRun(t, "nft", "add rule ip ksf_nat post oifname ksfbr0 masquerade")
}

// At boot the lock stands before the network has made its bridges, and nothing looks at it again
// until the daemon starts. A bridge can also be made, or made anew, while the lock is on.
func TestLiveForwardLockHoldsForABridgeMadeLater(t *testing.T) {
	requireScratchNetns(t)
	for _, tool := range []string{"ip", "ping"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	if !hasNFT(context.Background()) {
		t.Skip("no nft")
	}
	isolateStateDir(t)
	guest, routed, inet := forwardTopology(t, true)
	ks := &linuxKillSwitch{}
	ctx := context.Background()
	t.Cleanup(func() { _ = ks.Clear(context.Background()) })
	if err := ks.Enable(ctx, nil, false, true); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	uplinkIntoBridge(t)
	leaves := func() int {
		asked := pingsAt(t, inet)
		for range 3 {
			_, _ = pingOnce(guest, "8.8.8.8"), pingOnce(routed, "8.8.8.8")
		}
		return pingsAt(t, inet) - asked
	}
	if left := leaves(); left > 0 {
		t.Errorf("%d pings left by a bridge made after the lock, before the first look at it", left)
	}
	if _, err := ks.Reassert(ctx); err != nil {
		t.Fatal(err)
	}
	if left := leaves(); left > 0 {
		t.Errorf("%d pings left after the look", left)
	}

	// Guests on new bridges of their own reach each other once the lock has been looked at.
	for _, own := range []struct{ bridge, port, addr string }{{"ksfbr1", "ksfg0", "192.168.122.1/24"}, {"ksfbr2", "ksfr0", "10.0.3.1/24"}} {
		mustRun(t, "ip", "link", "add", own.bridge, "type", "bridge")
		t.Cleanup(func() { _ = exec.Command("ip", "link", "del", own.bridge).Run() })
		mustRun(t, "ip", "addr", "flush", "dev", own.port)
		mustRun(t, "ip", "link", "set", own.port, "master", own.bridge)
		mustRun(t, "ip", "addr", "add", own.addr, "dev", own.bridge)
		mustRun(t, "ip", "link", "set", own.bridge, "up")
	}
	if _, err := ks.Reassert(ctx); err != nil {
		t.Fatal(err)
	}
	if !pingOnce(routed, "192.168.122.2") && !pingOnce(routed, "192.168.122.2") {
		t.Error("one guest can't reach another over bridges that lead nowhere else")
	}
	if left := leaves(); left > 0 {
		t.Errorf("%d pings of a guest on a bridge left", left)
	}
	if err := ks.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if left := leaves(); left == 0 {
		t.Error("the guests can't reach 8.8.8.8 without the lock either; the test proves nothing")
	}
}

// The usual setup of a machine with VMs: its network card is a port of br0, which has the address
// and the default route. What it routes for a guest then leaves by a bridge.
func TestLiveForwardLockHoldsWhenTheUplinkIsABridge(t *testing.T) {
	requireScratchNetns(t)
	for _, tool := range []string{"ip", "ping"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	if !hasNFT(context.Background()) {
		t.Skip("no nft")
	}
	isolateStateDir(t)
	guest, routed, inet := forwardTopology(t, true)
	uplinkIntoBridge(t)
	reach := func(ns, dst string) bool { return pingOnce(ns, dst) || pingOnce(ns, dst) }
	for deadline := time.Now().Add(8 * time.Second); !reach(guest, "8.8.8.8"); {
		if time.Now().After(deadline) {
			t.Fatal("the guest can't reach 8.8.8.8 without the lock; the topology is broken")
		}
	}

	ks := &linuxKillSwitch{}
	ctx := context.Background()
	t.Cleanup(func() { _ = ks.Clear(context.Background()) })
	if err := ks.Enable(ctx, []string{"203.0.113.10"}, false, false); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	locked := func(when, dst string) {
		t.Helper()
		asked := pingsAt(t, inet)
		answered := pingOnce(guest, dst) || pingOnce(routed, dst)
		if left := pingsAt(t, inet) - asked; answered || left > 0 {
			t.Errorf("%s: %d pings to %s left by the bridge the host uses for the internet; answered: %v", when, left, dst, answered)
		}
	}
	locked("as loaded", "8.8.8.8")

	// The port is a veth, so nothing but its default route shows that this bridge leads outside. With a
	// new lease that is away for a moment, in which the health tick comes by.
	mustRun(t, "ip", "route", "del", "default")
	if _, err := ks.Reassert(ctx); err != nil {
		t.Fatal(err)
	}
	locked("without a default route", "198.18.0.2")
	mustRun(t, "ip", "route", "replace", "default", "via", "198.18.0.2")
	locked("the route just back", "8.8.8.8")
}
