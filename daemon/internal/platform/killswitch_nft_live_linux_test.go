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

// fakeNFT puts a shell script ahead of the real nft, whose path it gets as $NFT.
func fakeNFT(t *testing.T, script string) {
	t.Helper()
	nft, err := exec.LookPath("nft")
	if err != nil {
		t.Skip("no nft")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nft"), []byte("#!/bin/sh\nNFT="+nft+"\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

// A kernel without the fib module refuses every script that names it, and with that the whole lock.
func TestLiveNFTLocksWithoutTheFIBModule(t *testing.T) {
	requireScratchNetns(t)
	isolateStateDir(t)
	fakeNFT(t, `case "$*" in *"-f -"*) ;; *) exec $NFT "$@";; esac
script=$(cat)
case "$script" in *"fib "*) echo "Error: Could not process rule: No such file or directory" >&2; exit 1;; esac
echo "$script" | $NFT "$@"
`)
	var said []string
	prev := KillSwitchWarnf
	t.Cleanup(func() { KillSwitchWarnf = prev })
	KillSwitchWarnf = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }

	ctx := context.Background()
	ks := &linuxKillSwitch{}
	t.Cleanup(func() { _ = ks.Clear(context.Background()) })
	if err := ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	rules, _ := listNFTTable(ctx)
	if !ks.useNFT || strings.Contains(rules, "fib") || !strings.Contains(rules, "goto host_rules") || !strings.Contains(rules, "hook postrouting") {
		t.Errorf("nft=%v with\n%s", ks.useNFT, rules)
	}
	if len(said) != 1 || !strings.Contains(said[0], "No such file or directory") {
		t.Errorf("said %q", said)
	}
	if restored, err := ks.Reassert(ctx); restored || err != nil || len(said) != 1 {
		t.Errorf("not whole: restored=%v err=%v said=%q", restored, err, said)
	}
}

// What is wrong with the rest of the rules is not put down to that module.
func TestLiveNFTRefusalIsNotBlamedOnTheFIBModule(t *testing.T) {
	requireScratchNetns(t)
	fakeNFT(t, `[ "$1" = -f ] && { echo "Error: Device or resource busy" >&2; exit 1; }
exec $NFT "$@"
`)
	if err := applyNFTRules(context.Background(), ksRules{}); err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("got %v", err)
	}
	if nftTableFound(context.Background()) {
		t.Error("a reduced lock was loaded")
	}
}

// The user cancels the first connect after the kernel took the rules, but before nft is done.
func TestLiveNFTCancelledEnableLeavesNoLock(t *testing.T) {
	requireScratchNetns(t)
	isolateStateDir(t)
	ks := &linuxKillSwitch{}
	t.Cleanup(func() { _ = ks.Clear(context.Background()) })
	fakeNFT(t, "$NFT \"$@\" || exit\n[ \"$1\" = -f ] && exec sleep 20\nexit 0\n")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	failed := make(chan error, 1)
	go func() { failed <- ks.Enable(ctx, []string{"203.0.113.5"}, false, false) }()
	for deadline := time.Now().Add(15 * time.Second); !nftTableFound(context.Background()); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the rules never landed")
		}
	}
	cancel()
	if err := <-failed; err == nil {
		t.Fatal("Enable succeeded")
	}
	if nftTableFound(context.Background()) {
		t.Error("the cancelled lock is still in the kernel")
	}
	if ks.Active() {
		t.Error("the lock counts as on")
	}
}

// A disconnect has three seconds, on slow machines too. What an nft host spends of them on iptables,
// which holds nothing of ours there, is one look per family; an old lock there still goes.
func TestLiveNFTClearSpendsLittleOnIPTables(t *testing.T) {
	requireScratchNetns(t)
	for _, tool := range []string{"nft", "iptables", "ip6tables"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	isolateStateDir(t)
	ctx := context.Background()
	t.Cleanup(func() { _ = removeIPTablesRules(context.Background()) })
	started := 0
	origRun, origRead := runIPTablesCommand, readIPTables
	t.Cleanup(func() { runIPTablesCommand, readIPTables = origRun, origRead })
	runIPTablesCommand = func(ctx context.Context, binary string, args ...string) error {
		started++
		return origRun(ctx, binary, args...)
	}
	readIPTables = func(ctx context.Context, binary string, args ...string) (string, error) {
		started++
		return origRead(ctx, binary, args...)
	}

	ks := &linuxKillSwitch{}
	if err := ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	started = 0
	if err := ks.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if started > 2 {
		t.Errorf("Clear started iptables %d times, want 2", started)
	}

	if err := applyIPTablesRules(ctx, lockRules([]string{"203.0.113.5"}, "", false)); err != nil {
		t.Fatal(err)
	}
	if err := ks.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	for _, binary := range []string{"iptables", "ip6tables"} {
		if rules, err := origRead(ctx, binary, "-w", "5", "-S"); err != nil || strings.Contains(rules, "PANGEAVPN") {
			t.Errorf("%s still holds an old lock (%v):\n%s", binary, err, rules)
		}
	}
}
