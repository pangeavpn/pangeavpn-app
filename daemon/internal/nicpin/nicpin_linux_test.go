//go:build linux && !android

package nicpin

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeHost struct {
	calls    []string
	nftFails bool
	sysctl   string
}

func stubRP(t *testing.T, h *fakeHost, strict bool) {
	t.Helper()
	origRP, origStrict := rp, strictReversePath
	t.Cleanup(func() { rp, strictReversePath = origRP, origStrict })
	strictReversePath = func() (bool, error) { return strict, nil }
	rp = &rpFix{
		run: func(stdin, name string, args ...string) error {
			call := name + " " + strings.Join(args, " ")
			h.calls = append(h.calls, call)
			if name == "nft" && h.nftFails {
				return errors.New("no nft")
			}
			return nil
		},
		readFile: func(string) ([]byte, error) { return []byte(h.sysctl + "\n"), nil },
		write:    func(_ string, b []byte) error { h.sysctl = string(b); return nil },
	}
}

func (h *fakeHost) saw(prefix string) bool {
	for _, c := range h.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

// Our mark has to skip the tunnel's rule and survive Tailscale, which keeps only its own bits of a
// connection's mark: with any of those set, replies would come back marked as something else.
func TestPinMarkSkipsTheTunnelAndIsNothingToTailscale(t *testing.T) {
	const tunnel, tailscale = 0xca6c, 0xff0000
	if pinMark&tunnel != tunnel || pinMark == tunnel || pinMark&tailscale != 0 {
		t.Fatalf("mark %#x", pinMark)
	}
}

func TestAcquire_LinuxLooseReversePathTouchesNothing(t *testing.T) {
	h := &fakeHost{sysctl: "0"}
	stubRP(t, h, false)
	pin, err := Acquire(context.Background(), "104.21.24.200")
	if err != nil || pin.Mark != pinMark || pin.Server != "104.21.24.200" {
		t.Fatalf("Acquire() = %+v, %v", pin, err)
	}
	pin.Release()
	if len(h.calls) != 0 || h.sysctl != "0" {
		t.Fatalf("a loose host was changed: calls %v, src_valid_mark %q", h.calls, h.sysctl)
	}
}

// Strict rp_filter: the connmark restore and src_valid_mark come with the first pin; the rules
// go with the last, and src_valid_mark stays 1 so no other tool's setting is undone.
func TestAcquire_LinuxStrictReversePathCarriesTheMarkOntoReplies(t *testing.T) {
	for _, nftFails := range []bool{false, true} {
		h := &fakeHost{sysctl: "0", nftFails: nftFails}
		stubRP(t, h, true)
		first, err := Acquire(context.Background(), "104.21.24.200")
		if err != nil {
			t.Fatal(err)
		}
		second, err := Acquire(context.Background(), "104.21.24.200")
		if err != nil {
			t.Fatal(err)
		}
		installed := h.saw("nft -f -")
		if nftFails {
			installed = h.saw("iptables -w 5 -t mangle -A PREROUTING")
		}
		if !installed || h.sysctl != "1" {
			t.Fatalf("nftFails=%v: restore installed %v, src_valid_mark %q: %v", nftFails, installed, h.sysctl, h.calls)
		}
		h.calls = nil
		first.Release()
		if len(h.calls) != 0 || h.sysctl != "1" {
			t.Fatalf("nftFails=%v: the first release tore down what the second pin needs: %v", nftFails, h.calls)
		}
		second.Release()
		removed := h.saw("nft delete table inet " + rpTable)
		if nftFails {
			removed = h.saw("iptables -w 5 -t mangle -D PREROUTING")
		}
		if !removed || h.sysctl != "1" {
			t.Fatalf("nftFails=%v: last release removed %v, src_valid_mark %q: %v", nftFails, removed, h.sysctl, h.calls)
		}
	}
}

func TestRemoveOrphansDropsLeftoverRulesButNotLiveOnes(t *testing.T) {
	h := &fakeHost{sysctl: "1"}
	stubRP(t, h, true)
	RemoveOrphans()
	if !h.saw("nft delete table inet " + rpTable) {
		t.Fatalf("leftovers not removed: %v", h.calls)
	}
	for _, mark := range []string{"0x100ca6c", "0x1ca6c"} { // the second is an older version's
		if !h.saw("iptables -w 5 -t mangle -D PREROUTING -m connmark --mark "+mark) || !h.saw("iptables -w 5 -t mangle -D OUTPUT -m mark --mark "+mark) {
			t.Fatalf("leftovers with mark %s not removed: %v", mark, h.calls)
		}
	}
	pin, err := Acquire(context.Background(), "104.21.24.200")
	if err != nil {
		t.Fatal(err)
	}
	defer pin.Release()
	h.calls = nil
	RemoveOrphans()
	if len(h.calls) != 0 {
		t.Fatalf("removed the rules a held pin needs: %v", h.calls)
	}
}
