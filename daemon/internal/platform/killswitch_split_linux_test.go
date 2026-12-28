//go:build linux

package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

type linuxRender struct {
	backend string
	rules   ksRules
}

type linuxSplitHarness struct {
	t         *testing.T
	ks        *linuxKillSwitch
	renders   []linuxRender
	nft       bool
	failNFT   int
	failIPT   int
	removeErr error
	// What the kernel is said to hold, and which backends were swept.
	nftHeld, iptHeld bool
	listed           string // by either program
	bridges          []hostBridge
	removed          []string
}

func newLinuxSplitHarness(t *testing.T, nft bool) *linuxSplitHarness {
	t.Helper()
	isolateStateDir(t)
	h := &linuxSplitHarness{t: t, ks: &linuxKillSwitch{}, nft: nft}

	prevAvail, prevNFT, prevNFTRemove, prevIPT, prevIPTRemove := nftAvailable, nftApply, nftRemove, iptApply, iptRemove
	prevNFTLive, prevNFTRules, prevIPTLive, prevIPTRules, prevBridges := nftLive, nftRules, iptLive, iptRules, hostBridges
	t.Cleanup(func() {
		nftAvailable, nftApply, nftRemove, iptApply, iptRemove = prevAvail, prevNFT, prevNFTRemove, prevIPT, prevIPTRemove
		nftLive, nftRules, iptLive, iptRules, hostBridges = prevNFTLive, prevNFTRules, prevIPTLive, prevIPTRules, prevBridges
	})
	record := func(backend string, r ksRules, fail *int) error {
		r.EndpointIPs = slices.Clone(r.EndpointIPs)
		r.Split = r.Split.clone()
		h.renders = append(h.renders, linuxRender{backend: backend, rules: r})
		if *fail > 0 {
			*fail--
			return errors.New(backend + ": rejected")
		}
		return nil
	}
	nftAvailable = func(context.Context) bool { return h.nft }
	nftApply = func(_ context.Context, r ksRules) error { return record("nft", r, &h.failNFT) }
	iptApply = func(_ context.Context, r ksRules) error { return record("iptables", r, &h.failIPT) }
	nftRemove = func(context.Context) error { h.removed = append(h.removed, "nft"); return h.removeErr }
	iptRemove = func(context.Context) error { h.removed = append(h.removed, "iptables"); return nil }
	nftLive = func(context.Context) bool { return h.nftHeld }
	h.listed = "as loaded"
	nftRules = func(ctx context.Context) (string, bool) { return h.listed, nftLive(ctx) }
	iptLive = func(context.Context) bool { return h.iptHeld }
	iptRules = func(ctx context.Context) (string, bool) { return h.listed, iptLive(ctx) }
	hostBridges = func() []hostBridge { return slices.Clone(h.bridges) }
	return h
}

func (h *linuxSplitHarness) last() linuxRender {
	h.t.Helper()
	if len(h.renders) == 0 {
		h.t.Fatal("nothing rendered")
	}
	return h.renders[len(h.renders)-1]
}

func (h *linuxSplitHarness) assertRendersSince(from int, want splitPermits) {
	h.t.Helper()
	if from >= len(h.renders) {
		h.t.Fatalf("no render since #%d", from)
	}
	for i, r := range h.renders[from:] {
		if !r.rules.Split.equal(want) {
			h.t.Fatalf("render #%d (%s) carries split %+v, want %+v", from+i, r.backend, r.rules.Split, want)
		}
	}
}

// DL-2: every path that rewrites the ruleset (Update, DropTunnelPermit, a merged
// re-arm, the iptables fallback) must carry the split permits.
func TestLinuxSplitPermits_EveryRenderCarriesTheSplitSet(t *testing.T) {
	for _, backend := range []string{"nft", "iptables"} {
		t.Run(backend, func(t *testing.T) {
			h := newLinuxSplitHarness(t, backend == "nft")
			ctx := t.Context()
			if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil {
				t.Fatal(err)
			}
			if err := h.ks.SetSplitEgress(ctx, true); err != nil {
				t.Fatal(err)
			}
			if len(h.renders) != 0 {
				t.Fatalf("an idle switch rendered %d times", len(h.renders))
			}
			want := splitPermits{Egress: true, CIDRs: []string{"198.51.100.0/24"}}

			if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
				t.Fatalf("Enable: %v", err)
			}
			if h.last().backend != backend {
				t.Fatalf("rendered with %s, want %s", h.last().backend, backend)
			}
			if err := h.ks.Update(ctx, TunnelRef{Name: "wg0"}); err != nil {
				t.Fatalf("Update: %v", err)
			}
			if h.last().rules.Tunnel != "wg0" {
				t.Fatalf("Update rendered tunnel %q", h.last().rules.Tunnel)
			}
			if err := h.ks.DropTunnelPermit(ctx); err != nil {
				t.Fatalf("DropTunnelPermit: %v", err)
			}
			if h.last().rules.Tunnel != "" {
				t.Fatalf("DropTunnelPermit rendered tunnel %q", h.last().rules.Tunnel)
			}
			if err := h.ks.Enable(ctx, []string{"203.0.113.5", "203.0.113.6"}, true, false); err != nil {
				t.Fatalf("Enable (merged): %v", err)
			}
			if r := h.last(); !slices.Equal(r.rules.EndpointIPs, []string{"203.0.113.5", "203.0.113.6"}) || !r.rules.AllowLAN {
				t.Fatalf("merged Enable rendered %+v", r.rules)
			}
			if backend == "nft" {
				// A rejected nft script on a re-arm falls back to iptables, split and all.
				h.failNFT = 1
				if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, true, false); err != nil {
					t.Fatalf("Enable (iptables fallback): %v", err)
				}
				if h.last().backend != "iptables" {
					t.Fatalf("fallback rendered with %s", h.last().backend)
				}
			}
			h.failNFT, h.failIPT = 1, 1
			if err := h.ks.Enable(ctx, []string{"203.0.113.9"}, true, false); err == nil {
				t.Fatal("Enable succeeded with every backend failing")
			}
			if !h.ks.split.equal(want) {
				t.Fatalf("a failed re-arm changed the desired split to %+v", h.ks.split)
			}
			if err := h.ks.Enable(ctx, []string{"203.0.113.9"}, true, false); err != nil {
				t.Fatalf("Enable after the failure: %v", err)
			}
			h.assertRendersSince(0, want)
		})
	}
}

func TestLinuxSplitPermits_SettersRenderAnArmedLockAndNarrowOnFailure(t *testing.T) {
	h := newLinuxSplitHarness(t, true)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.Update(ctx, TunnelRef{Name: "wg0"}); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24", "10.20.0.0/16"}); err != nil {
		t.Fatal(err)
	}
	r := h.last()
	if r.rules.Tunnel != "wg0" || !slices.Equal(r.rules.EndpointIPs, []string{"203.0.113.5"}) {
		t.Fatalf("a split change dropped the lock's other inputs: %+v", r.rules)
	}
	if !slices.Equal(r.rules.Split.CIDRs, []string{"10.20.0.0/16", "198.51.100.0/24"}) {
		t.Fatalf("rendered ranges %v", r.rules.Split.CIDRs)
	}

	h.failNFT = 1
	if err := h.ks.SetSplitCIDRs(ctx, []string{"10.20.0.0/16", "203.0.113.0/24"}); err == nil {
		t.Fatal("SetSplitCIDRs succeeded with nft failing")
	}
	if !h.ks.split.equal(splitPermits{CIDRs: []string{"10.20.0.0/16"}}) {
		t.Fatalf("after a failed change desired = %+v, want only what was both live and asked for", h.ks.split)
	}
	if err := h.ks.SetSplitEgress(ctx, true); err != nil {
		t.Fatal(err)
	}
	if got := h.last().rules.Split; !got.equal(splitPermits{Egress: true, CIDRs: []string{"10.20.0.0/16"}}) {
		t.Fatalf("rendered %+v", got)
	}
	if err := h.ks.SetSplitCIDRs(ctx, []string{"bogus"}); err == nil {
		t.Fatal("an invalid range was accepted")
	}
}

func TestLinuxSplitPermits_ClearForgetsAndNothingIsPersisted(t *testing.T) {
	h := newLinuxSplitHarness(t, true)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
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

	h.removeErr = errors.New("nft: busy")
	if err := h.ks.Clear(ctx); err == nil {
		t.Fatal("Clear succeeded with the removal failing")
	}
	if !h.ks.split.empty() {
		t.Fatalf("a failed Clear kept %+v desired", h.ks.split)
	}
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if got := h.last().rules.Split; !got.empty() {
		t.Fatalf("re-arm after Clear rendered %+v", got)
	}
	h.removeErr = nil
	if err := h.ks.Clear(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestStrictReversePathFilterReadsTheHost(t *testing.T) {
	strict, err := StrictReversePathFilter()
	if err != nil {
		t.Fatalf("StrictReversePathFilter: %v", err)
	}
	t.Logf("strict reverse-path filtering: %v", strict)
}

// Rules another tool removed are put back, and a cleared lock stays cleared.
func TestLinuxReassertRestoresRemovedRules(t *testing.T) {
	for _, backend := range []string{"nft", "iptables"} {
		t.Run(backend, func(t *testing.T) {
			h := newLinuxSplitHarness(t, backend == "nft")
			ctx := t.Context()
			live := true
			nftLive = func(context.Context) bool { return live }
			iptLive = nftLive

			if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
				t.Fatal(err)
			}
			renders := len(h.renders)
			if restored, err := h.ks.Reassert(ctx); err != nil || restored || len(h.renders) != renders {
				t.Fatalf("live rules: restored=%v err=%v", restored, err)
			}
			live = false
			if restored, err := h.ks.Reassert(ctx); err != nil || !restored {
				t.Fatalf("removed rules: restored=%v err=%v", restored, err)
			}
			if got := h.last(); got.backend != backend || !slices.Contains(got.rules.EndpointIPs, "203.0.113.5") {
				t.Fatalf("restored %+v", got)
			}
			// A Clear that failed half way is not undone behind the user's back.
			prevNFTRemove, prevIPTRemove := nftRemove, iptRemove
			t.Cleanup(func() { nftRemove, iptRemove = prevNFTRemove, prevIPTRemove })
			nftRemove = func(context.Context) error { return errors.New("busy") }
			iptRemove = nftRemove
			if err := h.ks.Clear(ctx); err == nil {
				t.Fatal("Clear succeeded with a failing backend")
			}
			renders = len(h.renders)
			if restored, err := h.ks.Reassert(ctx); err != nil || restored || len(h.renders) != renders {
				t.Fatalf("after a failed Clear: restored=%v err=%v", restored, err)
			}
			nftRemove, iptRemove = prevNFTRemove, prevIPTRemove
			if err := h.ks.Clear(ctx); err != nil {
				t.Fatal(err)
			}
			renders = len(h.renders)
			if restored, err := h.ks.Reassert(ctx); err != nil || restored || len(h.renders) != renders {
				t.Fatalf("after Clear: restored=%v err=%v", restored, err)
			}
		})
	}
}

// Rules that differ from what was loaded are replaced. When they could not be listed right after the
// load there is nothing to compare with: they are loaded once more, but nobody is blamed for it.
func TestLinuxReassertComparesWithWhatWasLoaded(t *testing.T) {
	for _, backend := range []string{"nft", "iptables"} {
		t.Run(backend, func(t *testing.T) {
			h := newLinuxSplitHarness(t, backend == "nft")
			h.nftHeld, h.iptHeld = backend == "nft", backend == "iptables"
			ctx := t.Context()
			h.listed = ""
			if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
				t.Fatal(err)
			}
			h.listed = "as loaded"
			for i, step := range []struct {
				listed   string
				renders  int
				restored bool
			}{{"as loaded", 1, false}, {"as loaded", 0, false}, {"changed", 1, true}} {
				h.listed = step.listed
				before := len(h.renders)
				restored, err := h.ks.Reassert(ctx)
				if err != nil || restored != step.restored || len(h.renders)-before != step.renders {
					t.Fatalf("step %d (%s): restored=%v err=%v renders=%d", i, step.listed, restored, err, len(h.renders)-before)
				}
			}
		})
	}
}

// Cancelling a connect kills nft or iptables, perhaps after the kernel took the rules. What they
// leave has to go by a context of its own; the caller's is dead by then.
func TestLinuxEnableCleansUpAfterACancel(t *testing.T) {
	for _, backend := range []string{"nft", "iptables"} {
		t.Run(backend, func(t *testing.T) {
			h := newLinuxSplitHarness(t, backend == "nft")
			ctx, cancel := context.WithCancel(t.Context())
			held := false
			h.ks.liveAt, h.ks.live = time.Now(), false // a poll just before found no lock
			load := func(context.Context, ksRules) error { held = true; cancel(); return errors.New("signal: killed") }
			remove := func(ctx context.Context) error {
				if ctx.Err() == nil {
					held = false
				}
				return ctx.Err()
			}
			nftApply, iptApply, nftRemove, iptRemove = load, load, remove, remove
			if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err == nil {
				t.Fatal("Enable succeeded")
			}
			if held {
				t.Error("the rules of a cancelled attempt stayed")
			}
			if !h.ks.liveAt.IsZero() {
				t.Error("Active still answers from before the attempt")
			}
		})
	}
	t.Run("cancelled before it looked", func(t *testing.T) {
		h := newLinuxSplitHarness(t, true)
		h.nftHeld = true // which a dead context can't find out
		nftLive = func(ctx context.Context) bool { return ctx.Err() == nil }
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := h.ks.Enable(ctx, nil, false, false); !errors.Is(err, context.Canceled) {
			t.Fatalf("Enable: %v", err)
		}
		if len(h.renders)+len(h.removed) > 0 {
			t.Fatalf("touched the lock that was there: %v %v", h.renders, h.removed)
		}
	})
}

// A load the kernel refuses must cost a restarted daemon nothing: what it found there still holds.
func TestLinuxEnableLeavesALockItFoundStanding(t *testing.T) {
	for _, held := range []string{"nft", "iptables", ""} {
		t.Run("held by "+held, func(t *testing.T) {
			h := newLinuxSplitHarness(t, true)
			h.nftHeld, h.iptHeld = held == "nft", held == "iptables"
			h.failNFT, h.failIPT = 1, 1
			if err := h.ks.Enable(t.Context(), []string{"203.0.113.5"}, false, true); err == nil {
				t.Fatal("Enable succeeded with every backend failing")
			}
			want := slices.DeleteFunc([]string{"nft", "iptables"}, func(backend string) bool { return backend == held })
			if !slices.Equal(h.removed, want) {
				t.Fatalf("swept %v after a load that failed half way, want %v", h.removed, want)
			}
		})
	}
}

// Another program can hold the lock of the old iptables for longer than ours waits, just when a
// restarted daemon looks for what the last one left. Then a load that fails must take nothing away.
func TestLinuxEnableSparesALockItCouldNotLookFor(t *testing.T) {
	for name, tc := range map[string]struct {
		answer func(t *testing.T) error
		swept  bool
	}{
		"another program holds its lock":     {xtablesBusy, false},
		"the kernel doesn't answer":          {func(t *testing.T) error { return exitCodeError(t, 3) }, false},
		"no iptables, so none it could hold": {func(*testing.T) error { return &exec.Error{Name: "iptables", Err: exec.ErrNotFound} }, true},
	} {
		t.Run(name, func(t *testing.T) {
			look := iptLive
			h := newLinuxSplitHarness(t, false)
			iptLive = look
			answer := tc.answer(t)
			prevRun, prevRead := runIPTablesCommand, readIPTables
			t.Cleanup(func() { runIPTablesCommand, readIPTables = prevRun, prevRead })
			runIPTablesCommand = func(context.Context, string, ...string) error { return answer }
			readIPTables = func(context.Context, string, ...string) (string, error) { return "", answer }
			h.failIPT = 1
			if err := h.ks.Enable(t.Context(), []string{"203.0.113.5"}, false, true); err == nil {
				t.Fatal("Enable succeeded with a failing load")
			}
			if swept := slices.Contains(h.removed, "iptables"); swept != tc.swept {
				t.Errorf("swept what iptables holds: %v, want %v", swept, tc.swept)
			}
		})
	}
}

// Whether there is a lock decides if a clear has anything to do and if Lockdown still has to load
// one. While the system can't say, the saved state does.
func TestLinuxActiveGoesByTheSavedStateWhileNobodyAnswers(t *testing.T) {
	h := newLinuxSplitHarness(t, false)
	answer, answerErr := "", xtablesBusy(t)
	t.Setenv("PATH", t.TempDir()) // no nft
	prevRun, prevRead := runIPTablesCommand, readIPTables
	t.Cleanup(func() { runIPTablesCommand, readIPTables = prevRun, prevRead })
	runIPTablesCommand = func(context.Context, string, ...string) error { return answerErr }
	readIPTables = func(context.Context, string, ...string) (string, error) { return answer, answerErr }
	active := func() bool { h.ks.liveAt = time.Time{}; return h.ks.Active() }
	if active() {
		t.Error("a lock nobody knows of")
	}
	if err := saveKillSwitchState(KillSwitchState{Active: true, Version: KillSwitchStateVersion}); err != nil {
		t.Fatal(err)
	}
	if !active() {
		t.Error("the lock an earlier process left is not seen")
	}
	answer, answerErr = "-P OUTPUT ACCEPT\n", nil
	if active() {
		t.Error("a lock that iptables says is not there")
	}
	answer = "-N PANGEAVPN_KS\n-A OUTPUT -j PANGEAVPN_KS\n-A PANGEAVPN_KS -j DROP\n"
	if !active() {
		t.Error("the lock iptables shows is not seen")
	}
}

// The saved lock is taken over as soon as the kernel lets it, not only at the start.
func TestLinuxReassertTakesOverASavedLock(t *testing.T) {
	h := newLinuxSplitHarness(t, true)
	ctx := t.Context()
	if restored, err := h.ks.Reassert(ctx); restored || err != nil || len(h.renders) != 0 {
		t.Fatalf("nothing saved: restored=%v err=%v", restored, err)
	}
	if err := saveKillSwitchState(KillSwitchState{Active: true, Locked: true, AllowLAN: true, Version: KillSwitchStateVersion, EndpointIPs: []string{"203.0.113.5"}}); err != nil {
		t.Fatal(err)
	}
	if restored, err := h.ks.Reassert(ctx); err != nil || !restored {
		t.Fatalf("restored=%v err=%v", restored, err)
	}
	if got := h.last().rules; !slices.Equal(got.EndpointIPs, []string{"203.0.113.5"}) || !got.AllowLAN {
		t.Fatalf("rendered %+v", got)
	}
	if st, err := loadKillSwitchState(); err != nil || !st.Locked || st.Backend != killSwitchBackendNFT {
		t.Fatalf("saved %+v, %v", st, err)
	}
	if err := h.ks.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	renders := len(h.renders)
	if restored, err := h.ks.Reassert(ctx); restored || err != nil || len(h.renders) != renders {
		t.Fatalf("a cleared lock came back: restored=%v err=%v", restored, err)
	}
}

// A lock that moves to the other backend takes its old rules with it: both have to pass a packet.
func TestLinuxEnableSweepsTheBackendItLeft(t *testing.T) {
	for _, nft := range []bool{true, false} {
		h := newLinuxSplitHarness(t, nft)
		h.nftHeld, h.iptHeld = !nft, nft
		if err := h.ks.Enable(t.Context(), []string{"203.0.113.5"}, false, false); err != nil {
			t.Fatal(err)
		}
		if want := map[bool]string{true: "iptables", false: "nft"}[nft]; !slices.Equal(h.removed, []string{want}) {
			t.Errorf("nft=%v swept %v, want %s", nft, h.removed, want)
		}
	}
}

// Without a working nft its table can't be deleted, and unless nft made the lock there is none.
func TestLinuxClearWithoutNFT(t *testing.T) {
	h := newLinuxSplitHarness(t, false)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	h.removeErr = errNFTUnusable
	if err := h.ks.Clear(ctx); err != nil {
		t.Fatalf("a lock made by iptables: %v", err)
	}

	h.nft, h.removeErr = true, nil
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	h.removeErr = errNFTUnusable
	if err := (&linuxKillSwitch{}).Clear(ctx); err == nil {
		t.Fatal("a lock made by nft was called gone, with nothing there to remove it")
	}
}

// A fallback is a lock with one look less, so it has to be said, and when both fail the first reason
// is the one that matters.
func TestLinuxEnableSaysWhyNFTRefused(t *testing.T) {
	h := newLinuxSplitHarness(t, true)
	var said []string
	prev := KillSwitchWarnf
	t.Cleanup(func() { KillSwitchWarnf = prev })
	KillSwitchWarnf = func(format string, args ...any) { said = append(said, fmt.Sprintf(format, args...)) }

	h.failNFT = 1
	if err := h.ks.Enable(t.Context(), nil, false, false); err != nil {
		t.Fatal(err)
	}
	if len(said) != 1 || !strings.Contains(said[0], "nft: rejected") {
		t.Errorf("said %q", said)
	}
	h.failNFT, h.failIPT = 1, 1
	if err := h.ks.Enable(t.Context(), nil, false, false); err == nil || !strings.Contains(err.Error(), "nft: rejected") || !strings.Contains(err.Error(), "iptables: rejected") {
		t.Errorf("both refused: %v", err)
	}
	said, h.nft = nil, false
	if err := h.ks.Enable(t.Context(), nil, false, false); err != nil || len(said) > 0 {
		t.Errorf("a host without nft: %v, %q", err, said)
	}
}

// Removing the nftables package leaves the lock's rules in the kernel, or flushes them with all others.
// Either way iptables has to hold the same lock at the next look or switch, and the old rules have to
// go: a disconnect would leave them, and with them a machine without a network.
func TestLinuxNFTGoesWhileLocked(t *testing.T) {
	for name, act := range map[string]func(ks *linuxKillSwitch) error{
		"the next look": func(ks *linuxKillSwitch) error {
			restored, err := ks.Reassert(context.Background())
			if err == nil && !restored {
				err = errors.New("nothing restored")
			}
			return err
		},
		"a switch": func(ks *linuxKillSwitch) error {
			return ks.Enable(context.Background(), []string{"203.0.113.5"}, true, false)
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newLinuxSplitHarness(t, true)
			ctx := t.Context()
			if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, true, true); err != nil {
				t.Fatal(err)
			}
			if err := h.ks.Update(ctx, TunnelRef{Name: "wg0"}); err != nil {
				t.Fatal(err)
			}
			if err := h.ks.SetSplitCIDRs(ctx, []string{"198.51.100.0/24"}); err != nil {
				t.Fatal(err)
			}
			h.nft, h.nftHeld = false, false // it can't be asked any more
			if err := act(h.ks); err != nil {
				t.Fatal(err)
			}
			got := h.last()
			if got.backend != "iptables" || !slices.Equal(got.rules.EndpointIPs, []string{"203.0.113.5"}) || got.rules.Tunnel != "wg0" || !got.rules.AllowLAN || len(got.rules.Split.CIDRs) != 1 {
				t.Errorf("moved to %+v", got)
			}
			if !slices.Equal(h.removed, []string{"nft"}) {
				t.Errorf("removed %v", h.removed)
			}
			if st, err := loadKillSwitchState(); err != nil || !st.Locked || st.Backend != killSwitchBackendIPTables {
				t.Errorf("saved %+v, %v", st, err)
			}
			h.iptHeld = true
			if restored, err := h.ks.Reassert(ctx); restored || err != nil {
				t.Errorf("and again: restored=%v err=%v", restored, err)
			}
		})
	}
}

// --clear-killswitch run beside the daemon takes the rules and the state file. The daemon still holds a
// lock, and one rendered from nothing would let not even the VPN through.
func TestLinuxLockOutlivesItsStateFile(t *testing.T) {
	path := func(t *testing.T) string {
		t.Helper()
		p, err := killSwitchStatePath()
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for spoilt, spoil := range map[string]func(t *testing.T) error{
		"removed":    func(t *testing.T) error { return os.Remove(path(t)) },
		"unreadable": func(t *testing.T) error { return os.WriteFile(path(t), []byte("{"), 0o600) },
		"set to off": func(t *testing.T) error { return os.WriteFile(path(t), []byte("{}"), 0o600) },
	} {
		for act, do := range map[string]func(ks *linuxKillSwitch) error{
			"look":   func(ks *linuxKillSwitch) error { _, err := ks.Reassert(context.Background()); return err },
			"update": func(ks *linuxKillSwitch) error { return ks.Update(context.Background(), TunnelRef{Name: "wg0"}) },
			"split":  func(ks *linuxKillSwitch) error { return ks.SetSplitEgress(context.Background(), true) },
			"re-arm": func(ks *linuxKillSwitch) error {
				return ks.Enable(context.Background(), []string{"203.0.113.5"}, true, false)
			},
		} {
			for _, flushed := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s, %s, rules gone %v", spoilt, act, flushed), func(t *testing.T) {
					h := newLinuxSplitHarness(t, true)
					h.nftHeld = true
					ctx := t.Context()
					if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, true, true); err != nil {
						t.Fatal(err)
					}
					if err := h.ks.Update(ctx, TunnelRef{Name: "wg0"}); err != nil {
						t.Fatal(err)
					}
					if err := spoil(t); err != nil {
						t.Fatal(err)
					}
					h.nftHeld = !flushed
					if err := do(h.ks); err != nil {
						t.Fatal(err)
					}
					if got := h.last().rules; !slices.Equal(got.EndpointIPs, []string{"203.0.113.5"}) || got.Tunnel != "wg0" || !got.AllowLAN {
						t.Errorf("rendered %+v", got)
					}
					st, err := loadKillSwitchState()
					if err != nil || !st.Active || !st.Locked || !st.AllowLAN || st.TunnelInterface != "wg0" || st.Version != KillSwitchStateVersion || !slices.Equal(st.EndpointIPs, []string{"203.0.113.5"}) {
						t.Errorf("saved %+v, %v", st, err)
					}
				})
			}
		}
	}

	// Nor is a shared address handed to every app that way.
	h := newLinuxSplitHarness(t, true)
	h.nftHeld = true
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"104.21.24.200", "203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	if err := h.ks.SetDaemonEgress(ctx, []string{"104.21.24.200"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ks.Reassert(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := loadKillSwitchState(); err != nil || !slices.Equal(st.EndpointIPs, []string{"203.0.113.5"}) {
		t.Errorf("saved %+v, %v", st, err)
	}

	// A lock that was cleared is not brought back by its memory.
	if err := h.ks.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ks.Reassert(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := loadKillSwitchState(); err != nil || st.Active {
		t.Errorf("after a disconnect: %+v, %v", st, err)
	}
}

// Taking away the excluded ranges is the service's answer to a failed Clear; it must not lock the
// machine again.
func TestLinuxSplitPermitsDoNotUndoAClear(t *testing.T) {
	h := newLinuxSplitHarness(t, true)
	ctx := t.Context()
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	h.removeErr = errors.New("nft: busy")
	if err := h.ks.Clear(ctx); err == nil {
		t.Fatal("Clear succeeded with the removal failing")
	}
	renders := len(h.renders)
	if err := h.ks.SetSplitCIDRs(ctx, nil); err != nil || len(h.renders) != renders {
		t.Fatalf("rendered %d times while clearing, %v", len(h.renders)-renders, err)
	}
}

// A new bridge has to be let through or not, and a card added to one turns what stayed on the host into
// a way out. What a guest changes about its bridge as it comes and goes is no reason to load the lock again.
func TestLinuxReassertFollowsTheBridges(t *testing.T) {
	h := newLinuxSplitHarness(t, true)
	ctx := t.Context()
	h.bridges = []hostBridge{{Name: "br0", MAC: "52:54:00:12:34:56"}}
	if err := h.ks.Enable(ctx, []string{"203.0.113.5"}, false, false); err != nil {
		t.Fatal(err)
	}
	h.nftHeld = true
	for _, step := range []struct {
		what    string
		bridges []hostBridge
		renders int
	}{
		{"nothing", h.bridges, 0},
		{"a guest joins", []hostBridge{{Name: "br0", MAC: "52:54:00:12:34:01"}}, 0},
		{"the card joins", []hostBridge{{Name: "br0", MAC: "52:54:00:12:34:01", Outside: true}}, 1},
		{"it gets the card's address", []hostBridge{{Name: "br0", MAC: "00:11:22:33:44:55", Outside: true}}, 1},
		{"its default route is away", []hostBridge{{Name: "br0", MAC: "00:11:22:33:44:55"}}, 0},
		{"another bridge, the route still away", []hostBridge{{Name: "br0", MAC: "00:11:22:33:44:55"}, {Name: "docker0"}}, 1},
		{"the route is back", []hostBridge{{Name: "br0", MAC: "00:11:22:33:44:55", Outside: true}, {Name: "docker0"}}, 0},
		{"no bridge left", nil, 1},
		{"one of the same name that leads nowhere", []hostBridge{{Name: "br0"}}, 1},
	} {
		h.bridges = step.bridges
		for i := range 2 {
			renders := len(h.renders)
			if restored, err := h.ks.Reassert(ctx); restored || err != nil {
				t.Fatalf("%s: restored=%v err=%v; the rules were never gone", step.what, restored, err)
			}
			if got := len(h.renders) - renders; got != step.renders*(1-i) {
				t.Fatalf("%s: tick %d rendered %d times", step.what, i, got)
			}
		}
		want := slices.Clone(h.bridges)
		if step.what == "another bridge, the route still away" {
			want[0].Outside = true
		}
		if got := h.last().rules.Bridges; step.renders > 0 && !slices.Equal(got, want) {
			t.Fatalf("%s: rendered bridges %v", step.what, got)
		}
	}
}
