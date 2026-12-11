package ui

import (
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/clientkit/view"
)

// With servers=many the mock's us-west has two nodes: us-west-1 at 42 and us-west-2 at 81.
func TestRegionRowNamesTheSelectedNodeNotTheLightest(t *testing.T) {
	cases := []struct {
		name     string
		selected string
		pinned   string
		want     string
	}{
		{"on the lightest", "us-west-1", "", "us-west-1 · best of 2"},
		{"on a node that is no longer the lightest", "us-west-2", "", "us-west-2"},
		{"pinned to the heavier node", "us-west-2", "us-west-2", "us-west-2 · pinned"},
		{"selected elsewhere", "ca-east-1", "", "2 servers · auto"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := startParity(t, parityScenario{Name: tc.name, Query: "state=CONNECTED&servers=many"}, "")
			var sub, node string
			r.l.Post(func() {
				p := r.p
				p.pinnedNodeId = tc.pinned
				p.serverSelect.SetValue(tc.selected)
				region := view.RegionOfServer(p.visibleRegions, "us-west-1")
				if region == nil {
					t.Fatal("the mock has no us-west region")
				}
				node = p.nodeForRegion(region).ID
				if found := p.buildRegionRow(region, false).QuerySelector(".region-sub"); found != nil {
					sub = found.TextContent()
				}
			})
			r.l.RunPending()
			if len(r.err) > 0 {
				t.Fatal(r.err)
			}
			if sub != tc.want {
				t.Errorf("subtitle = %q, want %q", sub, tc.want)
			}
			if tc.selected == "us-west-2" && node != "us-west-2" {
				t.Errorf("the row stands for %q, want the selected us-west-2", node)
			}
		})
	}
}
