//go:build linux

package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// iptablesOnly makes ks use the iptables backend in a scratch network namespace.
func iptablesOnly(t *testing.T) *linuxKillSwitch {
	t.Helper()
	requireScratchNetns(t)
	for _, tool := range []string{"iptables", "ip6tables"} {
		if exec.Command(tool, "-w", "5", "-S", "FORWARD").Run() != nil {
			t.Skipf("no working %s", tool)
		}
	}
	isolateStateDir(t)
	prev := nftAvailable
	nftAvailable = func(context.Context) bool { return false }
	t.Cleanup(func() { nftAvailable = prev; _ = removeIPTablesRules(context.Background()) })
	return &linuxKillSwitch{}
}

// eachIPTables runs test with the iptables that keeps its rules in nftables, and with the older one.
func eachIPTables(t *testing.T, test func(t *testing.T, ks *linuxKillSwitch)) {
	for _, kind := range []string{"nft", "legacy"} {
		t.Run(kind, func(t *testing.T) {
			requireScratchNetns(t)
			dir := t.TempDir()
			for _, tool := range []string{"iptables", "ip6tables"} {
				for _, part := range []string{"", "-restore"} {
					path, err := exec.LookPath(tool + "-" + kind + part)
					if err != nil {
						t.Skip(err)
					}
					if err := os.Symlink(path, filepath.Join(dir, tool+part)); err != nil {
						t.Fatal(err)
					}
				}
			}
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			if out, err := exec.Command("iptables", "--version").Output(); err != nil || strings.Contains(string(out), "legacy") != (kind == "legacy") {
				t.Fatalf("not the iptables this is about: %s (%v)", out, err)
			}
			test(t, iptablesOnly(t))
		})
	}
}

// Docker, libvirt, Tailscale and firewall scripts put rules ahead of ours or flush a table while the
// lock is on, and any program can edit our chains. The next health tick has to notice.
func TestLiveIPTablesReassertPutsOursBackFirst(t *testing.T) {
	eachIPTables(t, func(t *testing.T, ks *linuxKillSwitch) {
		ctx := context.Background()
		if err := ks.Enable(ctx, []string{"203.0.113.5"}, true, false); err != nil {
			t.Fatal(err)
		}
		if restored, err := ks.Reassert(ctx); restored || err != nil {
			t.Fatalf("a whole lock was rendered again: restored=%v err=%v", restored, err)
		}
		for _, disturb := range []string{
			"iptables -I FORWARD 1 -i docker0 ! -o docker0 -j ACCEPT",
			"iptables -I OUTPUT 1 -j ACCEPT",
			"ip6tables -I FORWARD 1 -j ACCEPT",
			"ip6tables -F",
			"ip6tables -F OUTPUT",
			"iptables -F FORWARD",
			"iptables -I (OUTPUT) 1 -j ACCEPT",
			"iptables -I (OUTPUT) 3 -d 8.8.8.8 -j ACCEPT",
			"iptables -D (OUTPUT) -o lo -j ACCEPT",
			"iptables -I (FORWARD) 1 -j RETURN",
			"ip6tables -I (OUTPUT) 1 -p udp -j ACCEPT",
			"ip6tables -I (FORWARD) 1 -j ACCEPT",
			"iptables -F (OUTPUT)",
		} {
			words := strings.Fields(disturb)
			for i, word := range words {
				if hook, ours := strings.CutPrefix(word, "("); ours { // the chain of ours that hook leads to
					table, err := listIPTables(ctx, words[0])
					if err != nil {
						t.Fatal(err)
					}
					words[i] = strings.TrimPrefix(table[strings.TrimSuffix(hook, ")")][0], "-j ")
				}
			}
			mustRun(t, words[0], append([]string{"-w", "5"}, words[1:]...)...)
			if restored, err := ks.Reassert(ctx); err != nil || !restored {
				t.Errorf("%s: restored=%v err=%v", disturb, restored, err)
				continue
			}
			if again, err := ks.Reassert(ctx); err != nil || again {
				t.Fatalf("%s: not whole after it was put back: again=%v err=%v", disturb, again, err)
			}
		}
		if err := ks.Clear(ctx); err != nil {
			t.Fatalf("Clear: %v", err)
		}
	})
}

// A lock taken for changed is loaded again every few seconds, for as long as it is on. So whatever is
// in it, how much traffic it has counted, and whatever others do outside it, it has to look the same.
func TestLiveIPTablesReassertLeavesAWholeLockAlone(t *testing.T) {
	eachIPTables(t, func(t *testing.T, ks *linuxKillSwitch) {
		ctx := context.Background()
		loads := 0
		prev := iptApply
		t.Cleanup(func() { iptApply = prev })
		iptApply = func(ctx context.Context, r ksRules) error { loads++; return prev(ctx, r) }
		mustRun(t, "ip", "link", "set", "lo", "up")
		for _, state := range lockStates {
			if err := ks.Enable(ctx, state.rules.EndpointIPs, state.rules.AllowLAN, false); err != nil {
				t.Fatal(err)
			}
			ks.split = state.rules.Split
			if err := ks.Update(ctx, TunnelRef{Name: "utun9"}); err != nil {
				t.Fatal(err)
			}
			loads = 0
			_ = sendUDP(t, "127.0.0.1:9", 0)
			_ = sendUDP(t, "203.0.113.77:9", 0)
			mustRun(t, "iptables", "-w", "5", "-A", "OUTPUT", "-d", "192.0.2.1", "-j", "ACCEPT")
			mustRun(t, "ip6tables", "-w", "5", "-A", "INPUT", "-i", "lo", "-j", "ACCEPT")
			for range 2 {
				if restored, err := ks.Reassert(ctx); restored || err != nil || loads > 0 {
					t.Errorf("%s: restored=%v loads=%d err=%v", state.name, restored, loads, err)
				}
			}
		}
	})
}

// Where nft isn't installed, Disconnect has to work all the same.
func TestLiveClearWithoutNFTInstalled(t *testing.T) {
	ks := iptablesOnly(t)
	ctx := context.Background()
	prev := nftRemove
	t.Cleanup(func() { nftRemove = prev })
	nftRemove = func(ctx context.Context) error {
		t.Setenv("PATH", t.TempDir())
		return removeNFTRules(ctx)
	}
	if err := ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	prevIPT := iptRemove
	t.Cleanup(func() { iptRemove = prevIPT })
	iptRemove = func(context.Context) error { return nil } // its own binary is off the PATH as well by now
	if err := ks.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if ks.active {
		t.Fatal("still marked as armed")
	}
}
