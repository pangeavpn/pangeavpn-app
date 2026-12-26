package geo

import (
	"math"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

type server struct{ city, country string }

func (s server) place() (Point, bool) { return ServerPlace(s.city, s.country) }

// The cities PangeaVPN has servers in.
var servers = []server{
	{"London", "GB"}, {"New York", "US"}, {"Amsterdam", "NL"}, {"Madrid", "ES"}, {"Singapore", "SG"}, {"Sydney", "AU"},
	{"São Paulo", "BR"},
}

func names(list []server) string {
	out := make([]string, len(list))
	for i, s := range list {
		out[i] = s.city
	}
	return strings.Join(out, ", ")
}

func zone(t *testing.T, name string) Zone {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return ZoneOf(loc, time.Date(2026, time.October, 1, 0, 0, 0, 0, time.UTC))
}

func TestNearestServersOfATimeZone(t *testing.T) {
	const europe = "London, Amsterdam, Madrid"
	const all = "London, New York, Amsterdam, Madrid, Singapore, Sydney, São Paulo"
	cases := map[string]string{
		"Europe/London":       europe,
		"Europe/Berlin":       europe,
		"Europe/Kyiv":         europe,
		"Europe/Istanbul":     europe,
		"Europe/Moscow":       europe,
		"Asia/Tehran":         europe,
		"Africa/Lagos":        europe,
		"Africa/Johannesburg": europe,
		"Asia/Shanghai":       "Singapore",
		"Asia/Ho_Chi_Minh":    "Singapore",
		"Australia/Sydney":    "Sydney",
		"Pacific/Auckland":    "Sydney",
		"America/New_York":    "New York",
		"America/Chicago":     "New York",
		"America/Los_Angeles": "New York",
		"America/Mexico_City": "New York",
		"Asia/Tokyo":          "Singapore",
		// South America and the Caribbean, with summer time and without.
		"America/Sao_Paulo":              "São Paulo",
		"America/Argentina/Buenos_Aires": "São Paulo",
		"America/Santiago":               "São Paulo",
		"America/Caracas":                "New York, São Paulo",
		"America/Bogota":                 "New York, São Paulo",
		"America/Lima":                   "New York, São Paulo",
		// Unknown, or no different from a clock left on UTC.
		"UTC":                all,
		"Atlantic/Reykjavik": all,
	}
	for name, want := range cases {
		if got := names(Nearest(servers, zone(t, name), server.place)); got != want {
			t.Errorf("%s: near %s, want %s", name, got, want)
		}
	}
}

// A server in the south of Africa is nearer to it than Europe is, though the
// clock there is also that of places in the north.
func TestNearestServersOfSouthernAfrica(t *testing.T) {
	withJohannesburg := append([]server{{"Johannesburg", "ZA"}}, servers...)
	if got := names(Nearest(withJohannesburg, zone(t, "Africa/Johannesburg"), server.place)); got != "Johannesburg" {
		t.Errorf("near %s, want Johannesburg", got)
	}
}

func TestNearestWithoutPlaces(t *testing.T) {
	berlin := zone(t, "Europe/Berlin")
	unplaced := []server{{"Atlantis", ""}, {"", "XX"}}
	if got := Nearest(unplaced, berlin, server.place); len(got) != 2 {
		t.Errorf("with nothing to go by, near = %v, want everything", got)
	}
	if got := names(Nearest(append(unplaced, servers...), berlin, server.place)); got != "London, Amsterdam, Madrid" {
		t.Errorf("near = %s: a server without a place counts as far", got)
	}
	if got := Nearest(nil, berlin, server.place); len(got) != 0 {
		t.Errorf("of no servers, near = %v", got)
	}
}

func TestZonePlace(t *testing.T) {
	for _, z := range []Zone{{}, {-13 * 3600, -13 * 3600}, {15 * 3600, 15 * 3600}} {
		if p, ok := z.Place(); ok {
			t.Errorf("%v is placed at %v", z, p)
		}
	}
	cases := []struct {
		zone Zone
		want Reach
	}{
		{Zone{0, 3600}, Reach{40, 40, 0}},
		{Zone{12600, 12600}, Reach{40, 40, 52.5}},
		{Zone{39600, 36000}, Reach{-30, -30, 150}},
		{Zone{-18000, -14400}, Reach{40, 40, -75}},
		{Zone{-7200, -10800}, Reach{-30, -30, -45}},
		{Zone{-10800, -10800}, Reach{-35, 20, -45}},
		{Zone{-18000, -18000}, Reach{-35, 20, -75}},
		{Zone{-21600, -21600}, Reach{40, 40, -90}},
		{Zone{7200, 7200}, Reach{-35, 20, 30}},
		{Zone{10800, 10800}, Reach{40, 40, 45}},
	}
	for _, c := range cases {
		if p, ok := c.zone.Place(); !ok || p != c.want {
			t.Errorf("%v is placed at %v, want %v", c.zone, p, c.want)
		}
	}
}

func TestServerPlace(t *testing.T) {
	cases := []struct {
		city, country string
		want          Point
		ok            bool
	}{
		{"New York", "US", cities["new york"], true},
		{" new york ", "", cities["new york"], true},
		{"Boise", "us", countries["US"], true},
		{"Amsterdam", "NL", countries["NL"], true},
		{"Amsterdam", "", Point{}, false},
	}
	for _, c := range cases {
		if p, ok := ServerPlace(c.city, c.country); p != c.want || ok != c.ok {
			t.Errorf("ServerPlace(%q, %q) = %v, %v, want %v, %v", c.city, c.country, p, ok, c.want, c.ok)
		}
	}
	for name, p := range countries {
		if math.Abs(p.Lat) > 90 || math.Abs(p.Lon) > 180 || len(name) != 2 {
			t.Errorf("%s is at %v", name, p)
		}
	}
}

func TestDistance(t *testing.T) {
	london, sydney := countries["GB"], cities["sydney"]
	if d := distanceKm(london, sydney); math.Abs(d-16990) > 50 {
		t.Errorf("London to Sydney is %.0f km", d)
	}
	if d := distanceKm(Point{0, 179}, Point{0, -179}); d > 300 {
		t.Errorf("across the date line is %.0f km", d)
	}
}

func TestDistanceFromAReach(t *testing.T) {
	r := Reach{South: -35, North: 20, Lon: -45}
	for _, c := range []struct {
		to   Point
		from Point
	}{
		{countries["BR"], Point{-23.5, -45}},
		{Point{0, 30}, Point{0, -45}},
		{cities["new york"], Point{20, -45}},
		{Point{-60, -45}, Point{-35, -45}},
	} {
		if got, want := r.distanceKm(c.to), distanceKm(c.from, c.to); math.Abs(got-want) > 1 {
			t.Errorf("%v is %.0f km away, want %.0f", c.to, got, want)
		}
	}
}
