//go:build linux

package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The table of a lock that another program emptied, or edited, is still there. The next health tick
// has to notice all the same: an emptied one blocks the VPN too, and an added rule can open it.
func TestLiveNFTReassertPutsTamperedRulesBack(t *testing.T) {
	requireScratchNetns(t)
	ctx := context.Background()
	if !hasNFT(ctx) {
		t.Skip("no nft")
	}
	isolateStateDir(t)
	ks := &linuxKillSwitch{}
	t.Cleanup(func() { _ = ks.Clear(context.Background()) })
	if err := ks.Enable(ctx, []string{"203.0.113.5"}, true, false); err != nil {
		t.Fatal(err)
	}
	if err := ks.Update(ctx, TunnelRef{Name: "kstun0"}); err != nil {
		t.Fatal(err)
	}
	if err := ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil {
		t.Fatal(err)
	}
	whole := func(after string) {
		t.Helper()
		if restored, err := ks.Reassert(ctx); err != nil || restored {
			t.Fatalf("%s: a whole lock was rendered again: restored=%v err=%v", after, restored, err)
		}
	}
	whole("as loaded")
	for _, disturb := range []string{
		"flush table inet pangeavpn_killswitch",
		"flush chain inet pangeavpn_killswitch host_rules",
		"insert rule inet pangeavpn_killswitch output accept",
		"insert rule inet pangeavpn_killswitch forward accept",
		"delete table inet pangeavpn_killswitch",
		"flush ruleset",
	} {
		mustRun(t, "nft", strings.Fields(disturb)...)
		if restored, err := ks.Reassert(ctx); err != nil || !restored {
			t.Errorf("%s: restored=%v err=%v", disturb, restored, err)
			continue
		}
		whole(disturb)
	}
}

// The user cancels the first connect after the kernel took the rules, but before nft is done.
func TestLiveNFTCancelledEnableLeavesNoLock(t *testing.T) {
	requireScratchNetns(t)
	nft, err := exec.LookPath("nft")
	if err != nil {
		t.Skip("no nft")
	}
	isolateStateDir(t)
	ks := &linuxKillSwitch{}
	t.Cleanup(func() { _ = ks.Clear(context.Background()) })

	dir := t.TempDir()
	slow := fmt.Sprintf("#!/bin/sh\n%s \"$@\" || exit\n[ \"$1\" = -f ] && exec sleep 20\nexit 0\n", nft)
	if err := os.WriteFile(filepath.Join(dir, "nft"), []byte(slow), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failed := make(chan error, 1)
	go func() { failed <- ks.Enable(ctx, []string{"203.0.113.5"}, false, false) }()
	for deadline := time.Now().Add(15 * time.Second); !nftTableLive(context.Background()); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the rules never landed")
		}
	}
	cancel()
	if err := <-failed; err == nil {
		t.Fatal("Enable succeeded")
	}
	if nftTableLive(context.Background()) {
		t.Error("the cancelled lock is still in the kernel")
	}
	if ks.Active() {
		t.Error("the lock counts as on")
	}
}
