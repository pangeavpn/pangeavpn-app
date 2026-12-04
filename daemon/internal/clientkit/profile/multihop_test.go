package profile

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit"
)

// The behaviour is specified by src/shared/multihop.test.ts, run against
// this package by apps/desktop/conformance; these cover the Go API.

func load(f float64) *float64 { return &f }

func TestEntryCandidates(t *testing.T) {
	servers := []HopServer{
		{ID: "eu-west-1", Load: load(40), Multihop: true},
		{ID: "us-east-1", Load: load(20), Multihop: true},
		{ID: "ap-south-1", Multihop: true},
		{ID: "ap-east-1", Load: load(math.NaN()), Multihop: true},
		{ID: "sa-1", Load: load(20), Multihop: true},
		{ID: "eu-central-2", Load: load(5)},
	}
	var ids []string
	for _, s := range EntryCandidates(servers, "eu-west-9") {
		ids = append(ids, s.ID)
	}
	// Stable: unknown loads count as 100 and keep hub order, as do equal ones.
	if want := []string{"us-east-1", "sa-1", "ap-south-1", "ap-east-1"}; !slices.Equal(ids, want) {
		t.Errorf("candidates = %v, want %v", ids, want)
	}
	if got, ok := ResolveEntry(servers, "eu-west-9", "ap-south-1"); !ok || got.ID != "ap-south-1" {
		t.Errorf("resolve chosen = %+v, %v", got, ok)
	}
	if _, ok := ResolveEntry([]HopServer{{ID: "x-1", Multihop: true}}, "x-2", ""); ok {
		t.Error("no candidate must resolve to none")
	}
	if got := EntryCandidates([]HopServer{}, "x"); got == nil {
		t.Error("candidates must be an empty slice, not nil")
	}
}

func TestNormalizeEntryServer(t *testing.T) {
	for _, v := range []any{clientkit.Undefined, nil, ""} {
		if _, ok, err := NormalizeEntryServer(v); ok || err != nil {
			t.Errorf("%#v = %v, %v; want absent", v, ok, err)
		}
	}
	if id, ok, err := NormalizeEntryServer(" us-east-1 "); !ok || err != nil || id != "us-east-1" {
		t.Errorf("id = %q, %v, %v", id, ok, err)
	}
	// 64 emoji are 128 UTF-16 units (allowed); 65 are 130.
	if _, _, err := NormalizeEntryServer(strings.Repeat("😀", 64)); err != nil {
		t.Errorf("128 UTF-16 units must pass: %v", err)
	}
	for _, v := range []any{42.0, "   ", strings.Repeat("😀", 65), false} {
		if _, _, err := NormalizeEntryServer(v); !errors.Is(err, ErrInvalidEntryServer) {
			t.Errorf("%#v: err = %v, want ErrInvalidEntryServer", v, err)
		}
	}
}

func TestNormalizeMultihopPrefs(t *testing.T) {
	if p := NormalizeMultihopPrefs([]any{}); p.Enabled || p.EntryServerID != nil {
		t.Errorf("array = %+v", p)
	}
	p := NormalizeMultihopPrefs(map[string]any{"enabled": true, "entryServerId": " eu-west-1 "})
	if !p.Enabled || p.EntryServerID == nil || *p.EntryServerID != "eu-west-1" {
		t.Errorf("prefs = %+v", p)
	}
}

func TestRegionKeyOf(t *testing.T) {
	for in, want := range map[string]string{"eu-west-1": "eu-west", "eu-west-1-2": "eu-west-1", "eu-west": "eu-west", "-1": ""} {
		if got := RegionKeyOf(in); got != want {
			t.Errorf("RegionKeyOf(%q) = %q, want %q", in, got, want)
		}
	}
}
