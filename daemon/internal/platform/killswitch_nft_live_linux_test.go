//go:build linux

package platform

import (
	"context"
	"strings"
	"testing"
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
