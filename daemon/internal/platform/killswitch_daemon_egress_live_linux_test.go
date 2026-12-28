//go:build linux

package platform

import (
	"context"
	"net"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

const liveEdge = "104.21.24.200"

// sendUDP reports whether the output hook let one datagram to dst out, the socket marked or not.
func sendUDP(t *testing.T, dst string, mark int) error {
	t.Helper()
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		if mark == 0 {
			return nil
		}
		var serr error
		if err := c.Control(func(fd uintptr) { serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_MARK, mark) }); err != nil {
			return err
		}
		return serr
	}}
	conn, err := lc.ListenPacket(context.Background(), "udp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	addr, err := net.ResolveUDPAddr("udp4", dst)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.WriteTo([]byte("x"), addr)
	return err
}

// liveDefaultRoute adds a dummy link carrying the default route, so every send reaches the output hook.
func liveDefaultRoute(t *testing.T) {
	t.Helper()
	for _, args := range [][]string{
		{"link", "add", "pgdummy0", "type", "dummy"},
		{"addr", "add", "10.99.0.1/24", "dev", "pgdummy0"},
		{"link", "set", "pgdummy0", "up"},
		{"route", "add", "default", "dev", "pgdummy0"},
	} {
		if out, err := exec.Command("ip", args...).CombinedOutput(); err != nil {
			t.Skipf("ip %v: %v (%s)", args, err, out)
		}
	}
	t.Cleanup(func() { _ = exec.Command("ip", "link", "del", "pgdummy0").Run() })
}

// The lock must let the daemon's marked sockets reach a shared edge and nothing else:
// an unmarked app socket to the same address, any other address, and port 53 all drop.
func TestLiveDaemonEgressPassesOnlyMarkedSocketsToTheEdge(t *testing.T) {
	requireScratchNetns(t)
	liveDefaultRoute(t)

	r := ksRules{EndpointIPs: []string{"203.0.113.5"}, Split: splitPermits{DaemonIPs: []string{liveEdge}}}
	backends := map[string]struct {
		apply, remove func(context.Context) error
		present       func() bool
	}{
		"nft": {
			apply:   func(ctx context.Context) error { return applyNFTRules(ctx, r) },
			remove:  removeNFTRules,
			present: func() bool { return hasNFT(context.Background()) },
		},
		"iptables": {
			apply:  func(ctx context.Context) error { return applyIPTablesRules(ctx, r) },
			remove: removeIPTablesRules,
			present: func() bool {
				_, err := exec.LookPath("iptables")
				return err == nil
			},
		},
	}
	ran := 0
	for name, b := range backends {
		if !b.present() {
			continue
		}
		ran++
		ctx := context.Background()
		if err := b.apply(ctx); err != nil {
			t.Fatalf("%s: lock rejected: %v", name, err)
		}
		mark := 0x100ca6c
		if err := sendUDP(t, liveEdge+":443", mark); err != nil {
			t.Errorf("%s: the daemon's marked socket could not reach the edge: %v", name, err)
		}
		if err := sendUDP(t, liveEdge+":443", 0); err == nil {
			t.Errorf("%s: an unmarked socket reached the shared edge off-tunnel", name)
		}
		if err := sendUDP(t, "104.21.24.201:443", mark); err == nil {
			t.Errorf("%s: the mark opened an address that is not a daemon-only edge", name)
		}
		if err := sendUDP(t, liveEdge+":53", mark); err == nil {
			t.Errorf("%s: the marked socket sent DNS to the edge off-tunnel", name)
		}
		if err := sendUDP(t, "203.0.113.5:443", 0); err != nil {
			t.Errorf("%s: a dedicated endpoint lost its all-app permit: %v", name, err)
		}
		if err := b.remove(ctx); err != nil {
			t.Fatalf("%s: remove: %v", name, err)
		}
	}
	if ran == 0 {
		t.Skip("neither nft nor iptables is installed")
	}
}

// An update restarts the daemon over the lock its older version left, whose rules know only the
// mark that one used. Taking that lock over must let the new daemon's sockets out, and only those.
func TestLiveRestartOverAnOlderVersionsLockMovesToTheNewMark(t *testing.T) {
	requireScratchNetns(t)
	liveDefaultRoute(t)
	const mark, oldMark, oldText = 0x100ca6c, 0x1ca6c, "0x1ca6c"
	ctx := context.Background()
	old := ksRules{EndpointIPs: []string{"203.0.113.5"}, Split: splitPermits{DaemonIPs: []string{liveEdge}}}
	for name, installOld := range map[string]func() error{
		killSwitchBackendNFT: func() error {
			cmd := exec.Command("nft", "-f", "-")
			cmd.Stdin = strings.NewReader(strings.ReplaceAll(nftScript(old), splitEgressMark, oldText))
			return cmd.Run()
		},
		killSwitchBackendIPTables: func() error {
			run := runIPTablesCommand
			defer func() { runIPTablesCommand = run }()
			runIPTablesCommand = func(ctx context.Context, binary string, args ...string) error {
				args = append([]string{}, args...)
				for i := range args {
					args[i] = strings.ReplaceAll(args[i], splitEgressMark, oldText)
				}
				return run(ctx, binary, args...)
			}
			return applyIPTablesRulesSingly(ctx, old)
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, tool := range []string{"nft", "iptables"} {
				if _, err := exec.LookPath(tool); err != nil {
					t.Skip("no " + tool)
				}
			}
			t.Setenv("PANGEA_APP_SUPPORT_DIR", t.TempDir())
			probe := nftAvailable
			t.Cleanup(func() { nftAvailable = probe })
			nftAvailable = func(context.Context) bool { return name == killSwitchBackendNFT }

			if err := installOld(); err != nil {
				t.Fatal(err)
			}
			ks := &linuxKillSwitch{}
			t.Cleanup(func() { _ = ks.Clear(context.Background()) })
			if err := saveKillSwitchState(KillSwitchState{Active: true, EndpointIPs: old.EndpointIPs, Version: KillSwitchStateVersion, Backend: name}); err != nil {
				t.Fatal(err)
			}
			if sendUDP(t, liveEdge+":443", oldMark) != nil || sendUDP(t, liveEdge+":443", mark) == nil {
				t.Fatal("this is not the older version's lock; the test would prove nothing")
			}

			if err := ks.SetDaemonEgress(ctx, []string{liveEdge}, nil); err != nil {
				t.Fatal(err)
			}
			if restored, err := ks.Reassert(ctx); err != nil || !restored {
				t.Fatalf("takeover: %t, %v", restored, err)
			}
			if err := sendUDP(t, liveEdge+":443", mark); err != nil {
				t.Errorf("the new daemon's marked socket is still locked in: %v", err)
			}
			if sendUDP(t, liveEdge+":443", oldMark) == nil || sendUDP(t, liveEdge+":443", 0) == nil {
				t.Error("the old mark, or none at all, still gets out")
			}
			if err := sendUDP(t, "203.0.113.5:443", 0); err != nil {
				t.Errorf("the VPN server's own permit is gone: %v", err)
			}
		})
	}
}
