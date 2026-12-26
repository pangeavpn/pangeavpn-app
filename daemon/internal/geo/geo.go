// Package geo says roughly where servers and this device are, so a connect
// with no server chosen can go to one near by. It asks nobody: a server's
// place comes from a table of cities and countries, and the device's from its
// own time zone.
package geo

import (
	"math"
	"strings"
	"time"
)

// Point is a place on the globe in degrees, north and east positive.
type Point struct{ Lat, Lon float64 }

// NearKm is how much farther than the closest server another may be and still
// count as near: about as wrong as a time zone is about where a device is.
const NearKm = 2000

const earthRadiusKm = 6371

func distanceKm(a, b Point) float64 {
	const rad = math.Pi / 180
	sinLat := math.Sin((b.Lat - a.Lat) * rad / 2)
	sinLon := math.Sin((b.Lon - a.Lon) * rad / 2)
	h := sinLat*sinLat + math.Cos(a.Lat*rad)*math.Cos(b.Lat*rad)*sinLon*sinLon
	return 2 * earthRadiusKm * math.Asin(math.Min(1, math.Sqrt(h)))
}

// Zone is a time zone as its offsets from UTC, in seconds, in January and in
// July. The zero Zone is unknown: it is also what a device without a time
// zone reports.
type Zone struct{ January, July int }

// ZoneOf reads loc's offsets in the year of now.
func ZoneOf(loc *time.Location, now time.Time) Zone {
	offset := func(month time.Month) int {
		_, seconds := time.Date(now.Year(), month, 1, 12, 0, 0, 0, time.UTC).In(loc).Zone()
		return seconds
	}
	return Zone{January: offset(time.January), July: offset(time.July)}
}

// Reach is where on its meridian a device may be: anywhere from South to
// North.
type Reach struct{ South, North, Lon float64 }

// Place is where the zone is as far as its clock tells: 15 degrees of
// longitude an hour, and south of the equator when its summer is in January.
// A zone without summer time is taken to be in Asia, except from UTC-5 to
// UTC+2: those are South America, the Caribbean and Africa, which lie on both
// sides of the equator. ok is false for an unknown zone.
func (z Zone) Place() (r Reach, ok bool) {
	standard := min(z.January, z.July)
	if z == (Zone{}) || standard < -12*3600 || standard > 14*3600 {
		return Reach{}, false
	}
	r = Reach{South: 40, North: 40, Lon: float64(standard) / 3600 * 15}
	switch {
	case z.January > z.July:
		r.South, r.North = -30, -30
	case z.January == z.July && standard >= -5*3600 && standard <= 2*3600:
		r.South, r.North = -35, 20
	}
	return r, true
}

// distanceKm is how far p is from the closest place in r.
func (r Reach) distanceKm(p Point) float64 {
	const rad = math.Pi / 180
	// Where the great circle from p meets the meridian squarely.
	lat := math.Atan2(math.Sin(p.Lat*rad), math.Cos(p.Lat*rad)*math.Cos((p.Lon-r.Lon)*rad)) / rad
	return distanceKm(Point{Lat: min(max(lat, r.South), r.North), Lon: r.Lon}, p)
}

// Nearest is the items within NearKm of the one closest to zone, in their
// order. An item that cannot be placed is left out, unless none can be or the
// zone is unknown: then it is all of them.
func Nearest[T any](items []T, zone Zone, place func(T) (Point, bool)) []T {
	here, ok := zone.Place()
	if !ok {
		return items
	}
	away := make([]float64, len(items))
	closest := math.Inf(1)
	for i, item := range items {
		away[i] = math.Inf(1)
		if p, ok := place(item); ok {
			away[i] = here.distanceKm(p)
			closest = min(closest, away[i])
		}
	}
	if math.IsInf(closest, 1) {
		return items
	}
	var near []T
	for i, item := range items {
		if away[i] <= closest+NearKm {
			near = append(near, item)
		}
	}
	return near
}

// ServerPlace is where a server stands: its city when that is in the table,
// else the middle of its country (ISO 3166 alpha-2). ok is false for neither.
func ServerPlace(city, country string) (p Point, ok bool) {
	if p, ok = cities[strings.ToLower(strings.TrimSpace(city))]; ok {
		return p, true
	}
	p, ok = countries[strings.ToUpper(strings.TrimSpace(country))]
	return p, ok
}

// Cities of the countries too wide for one point, by the hub's names for them.
var cities = map[string]Point{
	"ashburn":       {39.0, -77.5},
	"atlanta":       {33.7, -84.4},
	"chicago":       {41.9, -87.6},
	"dallas":        {32.8, -96.8},
	"los angeles":   {34.1, -118.2},
	"miami":         {25.8, -80.2},
	"new york":      {40.7, -74.0},
	"san francisco": {37.8, -122.4},
	"seattle":       {47.6, -122.3},
	"montreal":      {45.5, -73.6},
	"toronto":       {43.7, -79.4},
	"vancouver":     {49.3, -123.1},
	"melbourne":     {-37.8, 145.0},
	"perth":         {-32.0, 115.9},
	"sydney":        {-33.9, 151.2},
}

// The place in each country a server is most likely to stand.
var countries = map[string]Point{
	"AE": {25.2, 55.3},
	"AU": {-33.9, 151.2},
	"AT": {48.2, 16.4},
	"BE": {50.8, 4.4},
	"BG": {42.7, 23.3},
	"BR": {-23.5, -46.6},
	"CA": {43.7, -79.4},
	"CH": {47.4, 8.5},
	"CL": {-33.4, -70.7},
	"CZ": {50.1, 14.4},
	"DE": {50.1, 8.7},
	"DK": {55.7, 12.6},
	"EE": {59.4, 24.8},
	"ES": {40.4, -3.7},
	"FI": {60.2, 24.9},
	"FR": {48.9, 2.4},
	"GB": {51.5, -0.1},
	"HK": {22.3, 114.2},
	"IE": {53.3, -6.3},
	"IN": {19.1, 72.9},
	"IS": {64.1, -21.9},
	"IT": {45.5, 9.2},
	"JP": {35.7, 139.7},
	"KR": {37.6, 127.0},
	"LT": {54.7, 25.3},
	"LV": {56.9, 24.1},
	"MD": {47.0, 28.9},
	"MX": {19.4, -99.1},
	"NL": {52.4, 4.9},
	"NO": {59.9, 10.8},
	"NZ": {-36.8, 174.8},
	"PL": {52.2, 21.0},
	"PT": {38.7, -9.1},
	"RO": {44.4, 26.1},
	"RS": {44.8, 20.5},
	"SE": {59.3, 18.1},
	"SG": {1.4, 103.8},
	"TR": {41.0, 29.0},
	"TW": {25.0, 121.6},
	"US": {39.0, -95.0},
	"ZA": {-26.2, 28.0},
}
