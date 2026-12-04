package app

import (
	"slices"
	"testing"
)

func TestShouldRotateServers(t *testing.T) {
	base := RotationDecision{TransportsExhausted: true, NowMs: 10_000_000}
	if !ShouldRotateServers(base) {
		t.Fatal("base should rotate")
	}
	d := base
	d.LastRotationAtMs = d.NowMs - ServerRotationCooldownMs
	if ShouldRotateServers(d) {
		t.Fatal("exactly the cooldown is not past it")
	}
	d.RotationInFlight = true
	d.LastRotationAtMs = 0
	if ShouldRotateServers(d) {
		t.Fatal("rotation in flight")
	}
}

func TestPlanAfterServerExhausted(t *testing.T) {
	s := func(v string) *string { return &v }
	cases := []struct {
		order  []string
		failed *string
		want   []string
	}{
		{[]string{"de-1", "us-1", "sg-1"}, s("us-1"), []string{"us-1", "de-1", "sg-1"}},
		{[]string{"us-1", "us-1", "de-1"}, s("us-1"), []string{"us-1", "de-1"}},
		{[]string{"us-1", "de-1"}, nil, []string{"us-1", "de-1"}},
		{[]string{"us-1", "de-1"}, s("gone-1"), []string{"us-1", "de-1"}},
		// "" is falsy: it is filtered out but not put first.
		{[]string{"", "us-1"}, s(""), []string{"us-1"}},
		{[]string{}, s("us-1"), []string{}},
	}
	for i, c := range cases {
		if got := PlanAfterServerExhausted(c.order, c.failed); !slices.Equal(got, c.want) || got == nil {
			t.Errorf("case %d: got %q, want %q", i, got, c.want)
		}
	}
}
