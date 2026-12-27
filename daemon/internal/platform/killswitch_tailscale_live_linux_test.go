//go:build linux

package platform

import (
	"context"
	"net"
	"os/exec"
	"testing"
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
