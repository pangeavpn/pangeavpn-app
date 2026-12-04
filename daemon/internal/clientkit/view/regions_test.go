package view

import (
	"slices"
	"testing"
)

// Expected values are what the TypeScript expressions return in Node 24;
// the old regions.test.ts does not reach these edges.

func TestStripNodeOrdinalMatchesTheRegex(t *testing.T) {
	cases := map[string]string{ // name.replace(/\s+\d+$/, "")
		"Amsterdam 1":     "Amsterdam",
		"Amsterdam":       "Amsterdam",
		"A1":              "A1",
		"A 1 2":           "A 1",
		"A\u00a012":       "A",
		"A \t 7":          "A",
		"12":              "12",
		" 3":              "",
		"A 1b":            "A 1b",
		"Zürich\u2003 04": "Zürich",
	}
	for in, want := range cases {
		if got := stripNodeOrdinal(in); got != want {
			t.Errorf("stripNodeOrdinal(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPromoteRecentSlicesLikeJavaScript(t *testing.T) {
	cases := []struct {
		recent []string
		limit  int
		want   []string
	}{
		{[]string{"a", "b", "c"}, -1, []string{"z", "a", "b"}},
		{[]string{"a", "b"}, 0, []string{}},
		{[]string{"a"}, -5, []string{}},
	}
	for _, c := range cases {
		if got := PromoteRecent(c.recent, "z", c.limit); !slices.Equal(got, c.want) {
			t.Errorf("PromoteRecent(%v, z, %d) = %v, want %v", c.recent, c.limit, got, c.want)
		}
	}
}
