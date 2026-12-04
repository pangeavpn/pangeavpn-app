package hub

import (
	"slices"
	"testing"
)

func TestNormalHubHostsPrimaryFirst(t *testing.T) {
	if got := NormalHubHosts(); !slices.Equal(got, []string{HubHostname, HubMirrorHostname}) {
		t.Fatalf("NormalHubHosts() = %v", got)
	}
}
