package app

import (
	"math"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	big := strings.Repeat("9", 400)
	cases := []struct {
		a, b string
		want float64
	}{
		{"0.8.0", "0.8.0-rc.1", 2}, // the prerelease part count, as the TS returns
		{"0.8.0-rc.1", "0.8.0", -2},
		{"0.8.0-rc.1", "0.7.5", 1},
		{" v0.8.0+build", "0.8.0", 0},
		{"0.8.0-rc.10", "0.8.0-rc.9", 1},
		{"0.8.0-rc.1.1", "0.8.0-rc.1", 1},
		{"0.8.0-1", "0.8.0-alpha", -1},
		{"0.8.0-rc", "0.8.0-beta", 1},
		{"0.10.0", "0.9.9", 1},
		{"0.8", "0.8.0", 0},
		{"1.x.3", "1.0.3", 0},
		{"0.8.0-", "0.8.0", 0},
		// The TS returns the raw differences.
		{"3.0.0", "1.0.0", 2},
		{"0.8.0-rc.7", "0.8.0-rc.2", 5},
	}
	for _, c := range cases {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("CompareVersions(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
	// Two numeric identifiers that both overflow: Infinity - Infinity.
	if got := CompareVersions("1.0.0-"+big, "1.0.0-"+big); !math.IsNaN(got) {
		t.Errorf("overflowing identifiers: got %v, want NaN", got)
	}
}

func TestShouldOfferUpdate(t *testing.T) {
	if !ShouldOfferUpdate("0.8.0", false, "0.8.0-rc.1") || ShouldOfferUpdate("0.9.0", true, "0.8.0") || ShouldOfferUpdate("0.8.0-rc.1", false, "0.7.5") {
		t.Fatal("offer policy")
	}
	if LatestReleaseRoute("/r", "0.8.2-rc.1") != "/r?channel=prerelease" || LatestReleaseRoute("/r", "0.8.2") != "/r" {
		t.Fatal("route")
	}
}
