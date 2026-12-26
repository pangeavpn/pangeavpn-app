package view

import (
	"slices"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/internal/geo"
)

func pickable(id, name, country string, load float64) ServerInfo {
	return ServerInfo{ID: id, Name: name, Region: name, Country: country, Load: &load}
}

// everyPick is the ids PickRandomServer can land on, sorted.
func everyPick(servers []ServerInfo, zone geo.Zone) []string {
	var ids []string
	for roll := 0.0; roll < 1; roll += 0.01 {
		ids = append(ids, PickRandomServer(servers, zone, func() float64 { return roll }).ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func TestPickRandomServerStaysNearTheDevice(t *testing.T) {
	servers := []ServerInfo{
		pickable("lon-1", "London", "GB", 20), pickable("lon-2", "London", "GB", 90), pickable("nyc-1", "New York", "US", 10),
		pickable("ams-1", "Amsterdam", "NL", 40), pickable("sin-1", "Singapore", "SG", 5),
	}
	congested := slices.Clone(servers)
	for i := range congested {
		full := 99.0
		congested[i].Load = &full
	}
	europeFull := slices.Clone(servers)
	for _, i := range []int{0, 1, 3} {
		europeFull[i].Load = congested[i].Load
	}
	berlin, unknown := geo.Zone{January: 3600, July: 7200}, geo.Zone{}
	cases := []struct {
		name    string
		servers []ServerInfo
		zone    geo.Zone
		want    []string
	}{
		{"light and near", servers, berlin, []string{"ams-1", "lon-1"}},
		{"zone unknown: light anywhere", servers, unknown, []string{"ams-1", "lon-1", "nyc-1", "sin-1"}},
		{"near ones congested: the nearest light one", europeFull, berlin, []string{"nyc-1"}},
		{"all congested: near", congested, berlin, []string{"ams-1", "lon-1", "lon-2"}},
		{"all congested, zone unknown", congested, unknown, []string{"ams-1", "lon-1", "lon-2", "nyc-1", "sin-1"}},
	}
	for _, c := range cases {
		if got := everyPick(c.servers, c.zone); !slices.Equal(got, c.want) {
			t.Errorf("%s: picks %v, want %v", c.name, got, c.want)
		}
	}
	if got := PickRandomServer(nil, berlin, nil); got != nil {
		t.Errorf("of no servers, picked %v", got)
	}
}
