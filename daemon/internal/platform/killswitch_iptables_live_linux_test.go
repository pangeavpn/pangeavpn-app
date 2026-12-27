//go:build linux

package platform

import (
	"context"
	"os/exec"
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

// Docker, libvirt, Tailscale and firewall scripts put rules ahead of ours or flush a table while the
// lock is on. The next health tick has to notice.
func TestLiveIPTablesReassertPutsOursBackFirst(t *testing.T) {
	ks := iptablesOnly(t)
	ctx := context.Background()
	if err := ks.Enable(ctx, []string{"203.0.113.5"}, true, false); err != nil {
		t.Fatal(err)
	}
	if restored, err := ks.Reassert(ctx); restored || err != nil {
		t.Fatalf("a whole lock was rendered again: restored=%v err=%v", restored, err)
	}
	for _, disturb := range [][]string{
		{"iptables", "-I", "FORWARD", "1", "-i", "docker0", "!", "-o", "docker0", "-j", "ACCEPT"},
		{"iptables", "-I", "OUTPUT", "1", "-j", "ACCEPT"},
		{"ip6tables", "-I", "FORWARD", "1", "-j", "ACCEPT"},
		{"ip6tables", "-F"},
		{"ip6tables", "-F", "OUTPUT"},
		{"iptables", "-F", "FORWARD"},
	} {
		mustRun(t, disturb[0], disturb[1:]...)
		if restored, err := ks.Reassert(ctx); err != nil || !restored {
			t.Errorf("%v: restored=%v err=%v", disturb, restored, err)
			continue
		}
		if again, err := ks.Reassert(ctx); err != nil || again {
			t.Fatalf("%v: not whole after it was put back: again=%v err=%v", disturb, again, err)
		}
	}
	if err := ks.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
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
