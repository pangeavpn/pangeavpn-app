//go:build linux

package platform

import (
	"context"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func sendUDP6(t *testing.T, dst string) error {
	t.Helper()
	conn, err := net.Dial("udp6", dst)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, err = conn.Write([]byte("x"))
	return err
}

// With a tailscale0 that holds the default route, as under a Tailscale exit node, the kernel
// must let tailnet and private destinations into it and nothing else, whatever Allow LAN says.
func TestLiveTailscaleInterfaceCarriesOnlyTheTailnet(t *testing.T) {
	requireScratchNetns(t)
	for _, args := range [][]string{
		{"link", "add", TailscaleInterface, "type", "dummy"},
		{"addr", "add", "100.101.102.103/32", "dev", TailscaleInterface},
		{"-6", "addr", "add", "fd7a:115c:a1e0::1/128", "dev", TailscaleInterface, "nodad"},
		{"link", "set", TailscaleInterface, "up"},
		{"route", "add", "default", "dev", TailscaleInterface},
		{"-6", "route", "add", "default", "dev", TailscaleInterface},
	} {
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Skipf("ip %v: %v (%s)", args, err, out)
		}
	}
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", TailscaleInterface).Run() })

	backends := map[string]struct {
		apply  func(context.Context, ksRules) error
		remove func(context.Context) error
	}{
		"nft":      {applyNFTRules, removeNFTRules},
		"iptables": {applyIPTablesRules, removeIPTablesRules},
	}
	ctx := context.Background()
	ran := 0
	for name, b := range backends {
		if _, err := exec.LookPath(name); err != nil {
			continue
		}
		ran++
		for _, allowLAN := range []bool{false, true} {
			if err := b.apply(ctx, lockRules([]string{"203.0.113.5"}, "wg-test", allowLAN)); err != nil {
				t.Fatalf("%s: lock rejected: %v", name, err)
			}
			for _, dst := range []string{"100.100.100.100:53", "100.64.0.9:443", "10.1.2.3:443", "172.16.0.9:443", "192.168.9.9:443"} {
				if err := sendUDP(t, dst, 0); err != nil {
					t.Errorf("%s, allowLAN=%v: %s blocked on Tailscale's interface: %v", name, allowLAN, dst, err)
				}
			}
			for _, dst := range []string{"1.1.1.1:443", "1.1.1.1:53", "203.0.113.5:443"} {
				if err := sendUDP(t, dst, 0); err == nil {
					t.Errorf("%s, allowLAN=%v: %s left through Tailscale's interface", name, allowLAN, dst)
				}
			}
			if err := sendUDP6(t, "[fd7a:115c:a1e0::2]:443"); err != nil {
				t.Errorf("%s, allowLAN=%v: IPv6 tailnet blocked: %v", name, allowLAN, err)
			}
			if err := sendUDP6(t, "[2606:4700::1111]:443"); err == nil {
				t.Errorf("%s, allowLAN=%v: public IPv6 left through Tailscale's interface", name, allowLAN)
			}
		}
		if err := b.remove(ctx); err != nil {
			t.Fatalf("%s: remove: %v", name, err)
		}
	}
	if ran == 0 {
		t.Skip("neither nft nor iptables is installed")
	}
}

// Guests of this machine (containers, VMs) are held to the same: with an excluded range or Allow
// LAN open, what they send there must not leave through a Tailscale exit node.
func TestLiveTailscaleInterfaceCarriesOnlyTheTailnetForGuests(t *testing.T) {
	requireScratchNetns(t)
	const guest, uplink = "ksts-guest", "ksts0"
	mustRun(t, "ip", "netns", "add", guest)
	t.Cleanup(func() { _ = exec.Command("ip", "netns", "del", guest).Run() })
	mustRun(t, "ip", "link", "add", uplink, "type", "veth", "peer", "name", "eth0", "netns", guest)
	mustRun(t, "ip", "addr", "add", "192.168.122.1/24", "dev", uplink)
	mustRun(t, "ip", "link", "set", uplink, "up")
	mustRun(t, "ip", "-n", guest, "addr", "add", "192.168.122.2/24", "dev", "eth0")
	mustRun(t, "ip", "-n", guest, "link", "set", "eth0", "up")
	mustRun(t, "ip", "-n", guest, "route", "add", "default", "via", "192.168.122.1")
	mustRun(t, "ip", "link", "add", TailscaleInterface, "type", "dummy")
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", TailscaleInterface).Run() })
	mustRun(t, "ip", "link", "set", TailscaleInterface, "addrgenmode", "none", "up") // sends nothing by itself
	mustRun(t, "ip", "route", "add", "default", "dev", TailscaleInterface)
	const forwarding = "/proc/sys/net/ipv4/ip_forward"
	if err := os.WriteFile(forwarding, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(forwarding, []byte("0"), 0o644) })

	// sent counts what tailscale0 carried of three packets of the guest to dst.
	sent := func(dst string) int {
		t.Helper()
		before := sentPackets(t, TailscaleInterface)
		_ = exec.Command("ip", "netns", "exec", guest, "ping", "-n", "-c", "3", "-i", "0.2", "-W", "1", dst).Run()
		return sentPackets(t, TailscaleInterface) - before
	}
	const excluded = "198.51.100.7"
	if n := sent(excluded); n == 0 {
		t.Fatal("without the lock the guest's packets don't reach tailscale0 either: the test proves nothing")
	}

	ctx := context.Background()
	for _, b := range []struct {
		name   string
		apply  func(context.Context, ksRules) error
		remove func(context.Context) error
	}{
		{"nft", applyNFTRules, removeNFTRules},
		{"iptables", applyIPTablesRules, removeIPTablesRules},
	} {
		t.Run(b.name, func(t *testing.T) {
			if _, err := exec.LookPath(b.name); err != nil {
				t.Skipf("no %s", b.name)
			}
			t.Cleanup(func() { _ = b.remove(ctx) })
			if err := b.apply(ctx, splitRules([]string{"203.0.113.5"}, "wg-test", true, splitPermits{CIDRs: []string{"198.51.100.0/24"}})); err != nil {
				t.Fatal(err)
			}
			for _, dst := range []string{"100.64.0.9", "10.1.2.3"} {
				if sent(dst) == 0 {
					t.Errorf("a guest can't reach %s through Tailscale", dst)
				}
			}
			for _, dst := range []string{excluded, "1.1.1.1", "203.0.113.5", "169.254.169.254"} {
				if n := sent(dst); n > 0 {
					t.Errorf("%d packets of a guest to %s left through Tailscale", n, dst)
				}
			}
		})
	}
}

// sentPackets counts what this namespace has sent by an interface.
func sentPackets(t *testing.T, iface string) int {
	t.Helper()
	raw, err := os.ReadFile("/proc/self/net/dev")
	if err != nil {
		t.Fatal(err)
	}
	_, line, _ := strings.Cut(string(raw), iface+":")
	fields := strings.Fields(line)
	if len(fields) < 16 {
		t.Fatalf("no counters of %s", iface)
	}
	n, err := strconv.Atoi(fields[9])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// What tailscaled sends to a router to have a port opened must not leave, whatever opened the LAN,
// or it publishes the user's real address. Its packets to a peer in the house must.
func TestLiveTailscaleGetsNoPortMapping(t *testing.T) {
	requireScratchNetns(t)
	const nic, router = "kspm0", "192.168.50.1"
	mustRun(t, "ip", "link", "add", nic, "type", "dummy")
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", nic).Run() })
	mustRun(t, "ip", "addr", "add", "192.168.50.2/24", "dev", nic)
	mustRun(t, "ip", "link", "set", nic, "addrgenmode", "none", "up") // sends nothing by itself
	mustRun(t, "ip", "route", "add", "default", "via", router, "dev", nic)

	sent := func(network, dst string, mark int) int {
		t.Helper()
		before := sentPackets(t, nic)
		dialer := net.Dialer{Timeout: 300 * time.Millisecond, Control: func(_, _ string, c syscall.RawConn) error {
			var err error
			if ctlErr := c.Control(func(fd uintptr) { err = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, mark) }); ctlErr != nil {
				return ctlErr
			}
			return err
		}}
		if conn, err := dialer.Dial(network, dst); err == nil {
			_, _ = conn.Write([]byte("x"))
			_ = conn.Close()
		}
		return sentPackets(t, nic) - before
	}
	const tailscale, app = 0x80000, 0
	questions := [][2]string{{"udp4", router + ":5351"}, {"udp4", router + ":1900"}, {"udp4", "239.255.255.250:1900"}, {"tcp4", router + ":5000"}}
	for _, q := range questions {
		if sent(q[0], q[1], tailscale) == 0 {
			t.Fatalf("%v doesn't leave without the lock either: the test proves nothing", q)
		}
	}

	ctx := context.Background()
	for _, b := range []struct {
		name   string
		apply  func(context.Context, ksRules) error
		remove func(context.Context) error
	}{
		{"nft", applyNFTRules, removeNFTRules},
		{"iptables", applyIPTablesRules, removeIPTablesRules},
	} {
		if _, err := exec.LookPath(b.name); err != nil {
			t.Logf("no %s", b.name)
			continue
		}
		for name, r := range map[string]ksRules{
			"allow LAN": lockRules([]string{"203.0.113.5"}, "wg-test", true),
			"ranges":    splitRules([]string{"203.0.113.5"}, "wg-test", false, splitPermits{CIDRs: []string{"192.168.0.0/16", "239.0.0.0/8"}}),
		} {
			t.Run(b.name+", "+name, func(t *testing.T) {
				t.Cleanup(func() { _ = b.remove(ctx) })
				if err := b.apply(ctx, r); err != nil {
					t.Fatal(err)
				}
				for _, q := range questions {
					if n := sent(q[0], q[1], tailscale); n > 0 {
						t.Errorf("Tailscale sent %d packets to %v", n, q)
					}
					if sent(q[0], q[1], app) == 0 {
						t.Errorf("an app of the user can't reach %v", q)
					}
				}
				if sent("udp4", "192.168.50.9:41641", tailscale) == 0 {
					t.Error("Tailscale can't reach a peer in the house directly")
				}
			})
		}
	}
}
