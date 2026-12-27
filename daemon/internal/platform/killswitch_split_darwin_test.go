//go:build darwin

package platform

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

type pfRender struct {
	rules ksRules
	gid   int
}

type darwinSplitHarness struct {
	t           *testing.T
	ks          *darwinKillSwitch
	renders     []pfRender
	killed      []string
	killTunnels []string
	failNext    int
	splitFail   int
	flushes     int
	removals    int
	gid         int
	gidErr      error

	stateFlushes int
	lanKills     []string
	hooks        int
	addresses    map[string][]string
}

func newDarwinSplitHarness(t *testing.T) *darwinSplitHarness {
	t.Helper()
	isolateStateDir(t)
	t.Setenv("PANGEA_APP_SUPPORT_DIR", t.TempDir())
	h := &darwinSplitHarness{t: t, ks: &darwinKillSwitch{}, gid: 437}

	prevApply, prevEnable, prevIsEnabled, prevVerify := pfApply, pfEnable, pfIsEnabled, pfVerifyLive
	prevFlush, prevKill, prevDisable, prevRemove, prevGID := pfFlushStates, pfKillStates, pfDisable, pfRemoveAnchor, splitEgressGID
	prevFlushSplit, prevKillLAN, prevHook := pfFlushSplit, pfKillLAN, pfHook
	t.Cleanup(func() {
		pfApply, pfEnable, pfIsEnabled, pfVerifyLive = prevApply, prevEnable, prevIsEnabled, prevVerify
		pfFlushStates, pfKillStates, pfDisable, pfRemoveAnchor, splitEgressGID = prevFlush, prevKill, prevDisable, prevRemove, prevGID
		pfFlushSplit, pfKillLAN, pfHook = prevFlushSplit, prevKillLAN, prevHook
	})
	pfApply = func(_ context.Context, r ksRules, gid int) error {
		r.EndpointIPs = slices.Clone(r.EndpointIPs)
		r.Split = r.Split.clone()
		h.renders = append(h.renders, pfRender{rules: r, gid: gid})
		if h.failNext > 0 {
			h.failNext--
			return errors.New("pfctl: syntax error")
		}
		if h.splitFail > 0 {
			h.splitFail--
			return &pfSplitError{err: errors.New("load pf split anchor: resource busy")}
		}
		return nil
	}
	pfHook = func(context.Context) error {
		h.hooks++
		return nil
	}
	pfFlushSplit = func(context.Context) error {
		h.flushes++
		return nil
	}
	pfEnable = func(context.Context) (string, error) { return "4242", nil }
	pfIsEnabled = func(context.Context) bool { return true }
	pfVerifyLive = func(context.Context) error { return nil }
	pfFlushStates = func(context.Context) { h.stateFlushes++ }
	pfKillLAN = func(_ context.Context, tunnel string) { h.lanKills = append(h.lanKills, tunnel) }
	pfKillStates = func(_ context.Context, cidrs []string, tunnel string) {
		h.killed = append(h.killed, cidrs...)
		h.killTunnels = append(h.killTunnels, tunnel)
	}
	pfDisable = func(context.Context, string) error { return nil }
	pfRemoveAnchor = func(context.Context) error {
		h.removals++
		return nil
	}
	splitEgressGID = func() (int, error) { return h.gid, h.gidErr }
	prevFind, prevLoad := findTailscale, pfLoadTailscale
	t.Cleanup(func() { findTailscale, pfLoadTailscale = prevFind, prevLoad })
	findTailscale = func() (bool, string) { return false, "" }
	pfLoadTailscale = func(context.Context, pfTailscale) error { return nil }
	prevAddresses := tunnelAddresses
	t.Cleanup(func() { tunnelAddresses = prevAddresses })
	tunnelAddresses = func(name string) []string { return h.addresses[name] }
	return h
}

// Every later render must hold the tunnel to the address it had when it was let through: by then its
// number can be another program's.
func TestDarwinTunnelPermitKeepsToItsAddress(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	h.addresses = map[string][]string{"utun9": {"10.10.0.2"}}
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	must("enable", h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false))
	must("update", h.ks.Update(ctx, TunnelRef{Name: "utun9"}))
	h.addresses["utun9"] = []string{"10.99.0.2"}
	must("enable with another server", h.ks.Enable(ctx, []string{"203.0.113.6"}, false, false))
	must("split", h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}))
	for _, r := range h.renders[1:] {
		if !slices.Equal(r.rules.TunnelAddrs, []string{"10.10.0.2"}) {
			t.Errorf("rendered with %q", r.rules.TunnelAddrs)
		}
	}
	must("drop", h.ks.DropTunnelPermit(ctx))
	if st, err := loadKillSwitchState(); err != nil || st.TunnelInterface != "" || st.TunnelAddresses != nil {
		t.Errorf("state after the drop: %+v, %v", st, err)
	}
	must("update again", h.ks.Update(ctx, TunnelRef{Name: "utun9"}))
	if got := h.renders[len(h.renders)-1].rules.TunnelAddrs; !slices.Equal(got, []string{"10.99.0.2"}) {
		t.Errorf("a new tunnel was let through with %q", got)
	}
}

// A split-anchor failure on a first arm (a daemon restart under a live lock) must keep the
// verified main lock and fail the permits closed, never unlock the host.
func TestDarwinSplitPermits_SplitFailureKeepsTheLock(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil {
		t.Fatal(err)
	}
	h.splitFail = 1
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatalf("Enable failed over the split anchor alone: %v", err)
	}
	if h.removals != 0 {
		t.Fatalf("the main anchor was removed %d times", h.removals)
	}
	if active, _ := h.ks.snapshotState(); !active {
		t.Fatal("the lock is not recorded as armed")
	}
	if h.flushes != 1 || !h.ks.pfSplit.equal(splitPermits{}) {
		t.Fatalf("split anchor flushed %d times, live permits %+v; want one flush and none", h.flushes, h.ks.pfSplit)
	}

	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil {
		t.Fatalf("retry after the failure: %v", err)
	}
	if !h.ks.pfSplit.equal(splitPermits{CIDRs: []string{"198.51.100.0/24"}}) {
		t.Fatalf("a retry did not restore the permits: %+v", h.ks.pfSplit)
	}
}

func TestDarwinSplitPermits_SplitFailureOnASetterIsRetried(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	h.splitFail = 1
	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err == nil {
		t.Fatal("a failed split render reported success, so nothing would retry it")
	}
	if h.removals != 0 {
		t.Fatalf("the main anchor was removed %d times", h.removals)
	}
}

func (h *darwinSplitHarness) last() pfRender {
	h.t.Helper()
	if len(h.renders) == 0 {
		h.t.Fatal("nothing rendered")
	}
	return h.renders[len(h.renders)-1]
}

func (h *darwinSplitHarness) assertRendersSince(from int, want splitPermits) {
	h.t.Helper()
	if from >= len(h.renders) {
		h.t.Fatalf("no render since #%d", from)
	}
	for i, r := range h.renders[from:] {
		if !r.rules.Split.equal(want) {
			h.t.Fatalf("render #%d carries split %+v, want %+v", from+i, r.rules.Split, want)
		}
		wantGID := 0
		if want.Egress {
			wantGID = 437
		}
		if r.gid != wantGID {
			h.t.Fatalf("render #%d has group %d, want %d", from+i, r.gid, wantGID)
		}
	}
}

// DL-2: Update, DropTunnelPermit, a merged re-arm and a rollback all rewrite the
// whole anchor, so each must carry the split permits or silently drop them.
func TestDarwinSplitPermits_EveryRenderCarriesTheSplitSet(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil {
		t.Fatal(err)
	}
	if len(h.renders) != 0 {
		t.Fatalf("an idle switch rendered %d times", len(h.renders))
	}
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	h.assertRendersSince(0, splitPermits{CIDRs: []string{"198.51.100.0/24"}})

	if err := h.ks.SetSplitEgress(ctx, true); err != nil {
		t.Fatalf("SetSplitEgress: %v", err)
	}
	want := splitPermits{Egress: true, CIDRs: []string{"198.51.100.0/24"}}
	from := len(h.renders) - 1
	if err := h.ks.Update(ctx, TunnelRef{Name: "utun7"}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	if h.last().rules.Tunnel != "utun7" {
		t.Fatalf("Update rendered tunnel %q", h.last().rules.Tunnel)
	}
	if err := h.ks.DropTunnelPermit(ctx); err != nil {
		t.Fatalf("DropTunnelPermit: %v", err)
	}
	if h.last().rules.Tunnel != "" {
		t.Fatalf("DropTunnelPermit rendered tunnel %q", h.last().rules.Tunnel)
	}
	if err := h.ks.Enable(ctx, []string{"203.0.113.5", "203.0.113.6"}, false, false); err != nil {
		t.Fatalf("Enable (merged): %v", err)
	}
	if got := h.last().rules.EndpointIPs; !slices.Equal(got, []string{"203.0.113.5", "203.0.113.6"}) {
		t.Fatalf("merged Enable rendered endpoints %v", got)
	}

	h.failNext = 1
	before := len(h.renders)
	if err := h.ks.Enable(ctx, []string{"203.0.113.9"}, false, false); err == nil {
		t.Fatal("Enable succeeded with pfctl failing")
	}
	if len(h.renders) != before+2 {
		t.Fatalf("failed Enable rendered %d times, want the attempt and its rollback", len(h.renders)-before)
	}
	if got := h.last().rules.EndpointIPs; !slices.Equal(got, []string{"203.0.113.5", "203.0.113.6"}) {
		t.Fatalf("rollback rendered endpoints %v, want the previous set", got)
	}
	h.assertRendersSince(from, want)
}

func TestDarwinSplitPermits_UnchangedReArmIsSkippedOnlyWhenTheAnchorMatches(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil {
		t.Fatal(err)
	}
	before := len(h.renders)
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if len(h.renders) != before {
		t.Fatal("an unchanged re-arm re-rendered a matching anchor")
	}

	// KS-12: a failed narrowing must be retried by the next arm.
	h.failNext = 1
	if err := h.ks.SetSplitCIDRs(ctx, nil); err == nil {
		t.Fatal("SetSplitCIDRs(nil) succeeded with pfctl failing")
	}
	if !h.ks.split.empty() {
		t.Fatalf("a failed removal kept %+v desired", h.ks.split)
	}
	h.killed = nil
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if !h.last().rules.Split.empty() {
		t.Fatalf("re-arm still renders %+v", h.last().rules.Split)
	}
	if !slices.Equal(h.killed, []string{"198.51.100.0/24"}) {
		t.Fatalf("killed states for %v, want the range the retry removed", h.killed)
	}
}

// KS-9: pf keeps established states across a reload, so a removed range's
// flows must be ended explicitly.
func TestDarwinSplitPermits_RemovedRangesLoseTheirStates(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24", "10.20.0.0/16"}); err != nil {
		t.Fatal(err)
	}
	if len(h.killed) != 0 {
		t.Fatalf("adding ranges killed states for %v", h.killed)
	}
	if err := h.ks.SetSplitCIDRs(ctx, []string{"10.20.0.0/16"}); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.Update(ctx, TunnelRef{Name: "utun7"}); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.SetSplitCIDRs(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(h.killed, []string{"198.51.100.0/24", "10.20.0.0/16"}) {
		t.Fatalf("killed states for %v, want each removed range once", h.killed)
	}
}

// KS-R2-2: only what the new anchor permits in no form loses its states, and the
// tunnel's own flows are spared.
func TestDarwinSplitPermits_KillsOnlyWhatIsNoLongerPermitted(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.Update(ctx, TunnelRef{Name: "utun7"}); err != nil {
		t.Fatal(err)
	}
	for _, step := range [][]string{{"10.1.0.0/16"}, {"10.0.0.0/8"}} {
		if err := h.ks.SetSplitCIDRs(ctx, step); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.killed) != 0 {
		t.Fatalf("widening 10.1.0.0/16 to 10.0.0.0/8 killed %v", h.killed)
	}
	if err := h.ks.SetSplitCIDRs(ctx, []string{"10.1.0.0/16"}); err != nil {
		t.Fatal(err)
	}
	if len(h.killed) != 8 || slices.Contains(h.killed, "10.1.0.0/16") || !slices.Equal(h.killTunnels, []string{"utun7"}) {
		t.Fatalf("narrowing to 10.1.0.0/16 killed %v (tunnels %v), want the 8 leftover pieces sparing utun7", h.killed, h.killTunnels)
	}

	h.killed = nil
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, true, false); err != nil {
		t.Fatal(err)
	}
	for _, step := range [][]string{{"192.168.1.0/24"}, nil} {
		if err := h.ks.SetSplitCIDRs(ctx, step); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.killed) != 0 {
		t.Fatalf("killed %v, though Allow LAN still permits every removed range", h.killed)
	}
}

func TestDarwinSplitPermits_EgressNeedsTheGroup(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	h.gidErr = errors.New("group _pangeasplit not found")
	before := len(h.renders)
	if err := h.ks.SetSplitEgress(ctx, true); err == nil {
		t.Fatal("SetSplitEgress(true) succeeded without the group")
	}
	if len(h.renders) != before || h.ks.split.Egress {
		t.Fatalf("a refused egress permit rendered %d times, desired %+v", len(h.renders)-before, h.ks.split)
	}

	h.gidErr = nil
	if err := h.ks.SetSplitEgress(ctx, true); err != nil {
		t.Fatal(err)
	}
	if r := h.last(); !r.rules.Split.Egress || r.gid != 437 {
		t.Fatalf("egress render = %+v", r)
	}
	h.gidErr = errors.New("group _pangeasplit has members")
	if err := h.ks.SetSplitEgress(ctx, true); err == nil {
		t.Fatal("re-asserting egress succeeded with the group no longer safe")
	}
	if r := h.last(); r.rules.Split.Egress || r.gid != 0 {
		t.Fatalf("an unsafe group kept its pass: %+v", r)
	}
}

func TestDarwinSplitPermits_ClearForgetsAndNothingIsPersisted(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, true, false); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.SetSplitEgress(ctx, true); err != nil {
		t.Fatal(err)
	}
	path, err := killSwitchStatePath()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "198.51.100.0") || strings.Contains(strings.ToLower(string(data)), "split") {
		t.Fatalf("split permits reached the state file a fresh process re-arms from:\n%s", data)
	}

	if err := h.ks.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if !h.ks.split.empty() {
		t.Fatalf("Clear kept %+v desired", h.ks.split)
	}
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if r := h.last(); !r.rules.Split.empty() || r.gid != 0 {
		t.Fatalf("Enable after Clear rendered %+v", r)
	}

	fresh := &darwinKillSwitch{}
	if !fresh.split.empty() {
		t.Fatal("a fresh switch starts with split permits")
	}
}

// pf goes by its states before its rules: whatever was opened while the lock was gone must not
// outlive its return.
func TestDarwinReassertEndsWhatWasOpenedWithoutTheLock(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	h.stateFlushes, h.renders = 0, nil
	if restored, err := h.ks.Reassert(ctx); restored || err != nil || h.stateFlushes != 0 {
		t.Fatalf("a live lock: restored %v (%v), states ended %d times", restored, err, h.stateFlushes)
	}
	pfVerifyLive = func(context.Context) error {
		if len(h.renders) == 0 {
			return errors.New("pf's main rules no longer call the anchor")
		}
		return nil
	}
	if restored, err := h.ks.Reassert(ctx); !restored || err != nil {
		t.Fatalf("restored %v (%v)", restored, err)
	}
	if len(h.renders) != 1 || h.stateFlushes != 1 {
		t.Fatalf("%d renders, states ended %d times, want one of each", len(h.renders), h.stateFlushes)
	}
}

func TestDarwinTurningAllowLANOffEndsLANFlows(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	arm := func(allowLAN bool) {
		t.Helper()
		if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, allowLAN, false); err != nil {
			t.Fatal(err)
		}
	}
	arm(true)
	if err := h.ks.Update(ctx, TunnelRef{Name: "utun7"}); err != nil {
		t.Fatal(err)
	}
	h.stateFlushes = 0
	arm(true)
	if len(h.lanKills) != 0 {
		t.Fatalf("Allow LAN still on, yet its flows were ended")
	}
	arm(false)
	arm(false)
	arm(true)
	if !slices.Equal(h.lanKills, []string{"utun7"}) || h.stateFlushes != 0 {
		t.Fatalf("LAN flows ended for %q and all flows %d times, want the LAN's once, sparing utun7", h.lanKills, h.stateFlushes)
	}
}

// Another tool's pfctl -d voids our reference to pf. A Clear that fails over it leaves the state
// file, and the next start arms the lock again.
func TestDarwinClearSurvivesAVoidPFReference(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	pfDisable = func(context.Context, string) error { return errors.New("pfctl: pf: token invalid") }
	if err := h.ks.Clear(ctx); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	if st, err := loadKillSwitchState(); err != nil || st.Active {
		t.Fatalf("the state file still says %+v (%v)", st, err)
	}
	if token, err := loadPFToken(); token != "" || err != nil {
		t.Fatalf("token %q left (%v)", token, err)
	}
}

// A daemon that crashed leaves its rules in pf. Failing to take them over must not remove them:
// there is no other lock.
func TestDarwinEnableLeavesALockItFoundStanding(t *testing.T) {
	for _, held := range []bool{true, false} {
		h := newDarwinSplitHarness(t)
		pfVerifyLive = func(context.Context) error {
			if !held {
				return errors.New("block rule not found")
			}
			return nil
		}
		h.failNext = 1
		if err := h.ks.Enable(t.Context(), []string{"203.0.113.5"}, false, true); err == nil {
			t.Fatal("Enable succeeded with rules that do not load")
		}
		if want := map[bool]int{true: 0, false: 1}[held]; h.removals != want {
			t.Errorf("a lock there before: %v; its anchor was emptied %d times, want %d", held, h.removals, want)
		}
		if err := h.ks.Enable(t.Context(), []string{"203.0.113.5"}, false, true); err != nil || h.stateFlushes != 1 {
			t.Errorf("a lock there before: %v; taken over with %v, states ended %d times, want once", held, err, h.stateFlushes)
		}
	}
}

func TestDarwinReassertTakesOverASavedLock(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if restored, err := h.ks.Reassert(ctx); restored || err != nil || len(h.renders) != 0 {
		t.Fatalf("nothing saved: restored %v (%v)", restored, err)
	}
	if err := saveKillSwitchState(KillSwitchState{Active: true, Locked: true, AllowLAN: true, Version: KillSwitchStateVersion, EndpointIPs: []string{"203.0.113.5"}, TunnelInterface: "utun7"}); err != nil {
		t.Fatal(err)
	}
	if restored, err := h.ks.Reassert(ctx); err != nil || !restored {
		t.Fatalf("restored %v (%v)", restored, err)
	}
	if got := h.last().rules; !slices.Equal(got.EndpointIPs, []string{"203.0.113.5"}) || !got.AllowLAN || got.Tunnel != "" {
		t.Fatalf("rendered %+v; a tunnel from before this process is gone", got)
	}
	if st, err := loadKillSwitchState(); err != nil || !st.Locked {
		t.Fatalf("saved %+v (%v)", st, err)
	}
	if err := h.ks.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	renders := len(h.renders)
	if restored, err := h.ks.Reassert(ctx); restored || err != nil || len(h.renders) != renders {
		t.Fatalf("a cleared lock came back: restored %v (%v)", restored, err)
	}
}

// Disconnect first takes the lock off and then the permits. If the first fails half way, the second
// must not load the lock again.
func TestDarwinSplitPermitsDoNotUndoAClear(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	pfRemoveAnchor = func(context.Context) error { return errors.New("pfctl: resource busy") }
	if err := h.ks.Clear(ctx); err == nil {
		t.Fatal("Clear hid the failure")
	}
	renders := len(h.renders)
	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil || len(h.renders) != renders {
		t.Fatalf("a permit loaded the lock again (%v)", err)
	}
}

func TestDarwinPrepareLeavesAnArmedLockAlone(t *testing.T) {
	h := newDarwinSplitHarness(t)
	ctx := t.Context()
	if err := h.ks.Prepare(ctx); err != nil || h.hooks != 1 || len(h.renders) != 0 {
		t.Fatalf("hooked %d times, rendered %d (%v); want the hook alone", h.hooks, len(h.renders), err)
	}
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.Prepare(ctx); err != nil || h.hooks != 1 {
		t.Fatalf("hooked %d times (%v)", h.hooks, err)
	}
}
