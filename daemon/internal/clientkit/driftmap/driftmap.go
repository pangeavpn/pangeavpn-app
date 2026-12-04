// Package driftmap is the continental-drift map from
// apps/desktop/src/renderer/driftMap.ts, as data every native shell draws.
//
// Geometry is ported from the marketing site's DriftMap so the two stay
// visually identical. The plates' position is the connection state; the
// shells animate between Drift (apart) and zero (whole).
//
// The coastline is fractal noise from a seeded PRNG, so it must be computed
// with JavaScript's arithmetic exactly: products are forced to round before
// they are added (Go would otherwise fuse them into FMA on arm64), hypot is
// V8's, and coordinates are printed with Number#toFixed(1).
package driftmap

import (
	"math"
	"strconv"
	"strings"
)

// Point is an [x, y] pair in the 800x800 view box.
type Point [2]float64

// Drift is how far a plate moves when the world is apart, in CSS px at the
// map's rendered size (336px for an 800-unit view box) and degrees.
//
// Site drift vectors, amplified 2.6x: at 640x440 the originals read as a
// nudge rather than a continental split.
type Drift struct {
	DX float64 `json:"dx"`
	DY float64 `json:"dy"`
	DR float64 `json:"dr"`
}

// Fragment is one plate: its outline, an optional ridge line, its stipple
// dots and its drift.
type Fragment struct {
	ID      string  `json:"id"`
	D       string  `json:"d"`
	Ridge   string  `json:"ridge,omitempty"`
	Stipple []Point `json:"stipple"`
	Drift   Drift   `json:"drift"`
}

// Circle and Ellipse and Line are the static strokes: graticule, orbit, rose.
type Circle struct {
	CX float64 `json:"cx"`
	CY float64 `json:"cy"`
	R  float64 `json:"r"`
}

type Ellipse struct {
	CX float64 `json:"cx"`
	CY float64 `json:"cy"`
	RX float64 `json:"rx"`
	RY float64 `json:"ry"`
}

type Line struct {
	X1 float64 `json:"x1"`
	Y1 float64 `json:"y1"`
	X2 float64 `json:"x2"`
	Y2 float64 `json:"y2"`
}

// Map is everything buildDriftMap() draws, with the stroke widths and
// opacities the SVG uses, so no shell has to copy a constant.
type Map struct {
	ViewBox float64 `json:"viewBox"`
	// Graticule: stroke 0.75, opacity 0.16.
	GraticuleCircles  []Circle  `json:"graticuleCircles"`
	GraticuleEllipses []Ellipse `json:"graticuleEllipses"`
	GraticuleLines    []Line    `json:"graticuleLines"`
	// Orbit: stroke 0.75, dash "2 10", opacity 0.14, one turn per 90s.
	Orbit Circle `json:"orbit"`
	// Fragments: outline stroke 2 with fill-opacity 0.05, ridge stroke 1 at
	// opacity 0.4, stipple r 1.6 at opacity 0.3.
	Fragments []Fragment `json:"fragments"`
	// Rose: stroke 0.9, opacity 0.5; RoseDot is filled.
	RoseLines  []Line   `json:"roseLines"`
	RoseCircle Circle   `json:"roseCircle"`
	RoseDot    Circle   `json:"roseDot"`
	Style      MapStyle `json:"style"`
}

// MapStyle carries the stroke constants of buildDriftMap() and styles.css.
type MapStyle struct {
	GraticuleStroke  float64    `json:"graticuleStroke"`
	GraticuleOpacity float64    `json:"graticuleOpacity"`
	OrbitStroke      float64    `json:"orbitStroke"`
	OrbitDash        [2]float64 `json:"orbitDash"`
	OrbitOpacity     float64    `json:"orbitOpacity"`
	OrbitPeriodMs    int        `json:"orbitPeriodMs"`
	FragStroke       float64    `json:"fragStroke"`
	FragFillOpacity  float64    `json:"fragFillOpacity"`
	RidgeStroke      float64    `json:"ridgeStroke"`
	RidgeOpacity     float64    `json:"ridgeOpacity"`
	StippleRadius    float64    `json:"stippleRadius"`
	StippleOpacity   float64    `json:"stippleOpacity"`
	RoseStroke       float64    `json:"roseStroke"`
	RoseOpacity      float64    `json:"roseOpacity"`
	RenderedSize     float64    `json:"renderedSize"`
	DriftDurationMs  int        `json:"driftDurationMs"`
	ColorDurationMs  int        `json:"colorDurationMs"`
	ConnectingFactor float64    `json:"connectingFactor"`
}

// mulberry32 is the deterministic PRNG; the coastline must be identical on
// every render. uint32 arithmetic gives the bits JavaScript's |0, >>> and
// Math.imul give.
func mulberry32(seed uint32) func() float64 {
	return func() float64 {
		seed += 0x6d2b79f5
		t := (seed ^ seed>>15) * (1 | seed)
		t = (t + (t^t>>7)*(61|t)) ^ t
		return float64(t^t>>14) / 4294967296
	}
}

// jsHypot is V8's Math.hypot for two arguments (Kahan-compensated sum of
// squares scaled by the larger magnitude), not Go's math.Hypot, whose last
// bit can differ.
func jsHypot(a, b float64) float64 {
	if math.IsInf(a, 0) || math.IsInf(b, 0) {
		return math.Inf(1)
	}
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.NaN()
	}
	abs := [2]float64{math.Abs(a), math.Abs(b)}
	max := 0.0
	for _, v := range abs {
		if v > max {
			max = v
		}
	}
	if max == 0 {
		return 0
	}
	sum, compensation := 0.0, 0.0
	for _, v := range abs {
		n := v / max
		summand := float64(n*n) - compensation
		preliminary := sum + summand
		compensation = (preliminary - sum) - summand
		sum = preliminary
	}
	return float64(math.Sqrt(sum) * max)
}

// fractalLine keeps its endpoints fixed so the shared joints between
// fragments keep meeting.
func fractalLine(points []Point, iterations int, amplitude float64, rng func() float64) []Point {
	if iterations == 0 {
		return points
	}
	next := make([]Point, 0, len(points)*2)
	for i := 0; i < len(points)-1; i++ {
		ax, ay := points[i][0], points[i][1]
		bx, by := points[i+1][0], points[i+1][1]
		dx := bx - ax
		dy := by - ay
		length := jsHypot(dx, dy)
		if length == 0 || math.IsNaN(length) {
			length = 1
		}
		// (rng() - 0.5) * 2 * len * amplitude, left to right.
		offset := float64(float64(float64((rng()-0.5)*2)*length) * amplitude)
		mx := (ax+bx)/2 - float64((dy/length)*offset)
		my := (ay+by)/2 + float64((dx/length)*offset)
		next = append(next, Point{ax, ay}, Point{mx, my})
	}
	next = append(next, points[len(points)-1])
	return fractalLine(next, iterations-1, float64(amplitude*0.8), rng)
}

// toFixed1 is Number#toFixed(1): the exact binary value rounded half away
// from zero, where Go's formatting would round half to even.
func toFixed1(x float64) string {
	sign := ""
	if x < 0 {
		sign = "-"
		x = -x
	}
	// 80 fraction digits print a coordinate's exact binary value.
	exact := strconv.FormatFloat(x, 'f', 80, 64)
	dot := strings.IndexByte(exact, '.')
	intPart, frac := exact[:dot], exact[dot+1:]
	digits := []byte(intPart + frac[:1])
	if frac[1] >= '5' {
		// The tail is "5" followed by anything: at or past the half, and
		// toFixed takes the larger n on a tie.
		i := len(digits) - 1
		for ; i >= 0; i-- {
			if digits[i] == '9' {
				digits[i] = '0'
				continue
			}
			digits[i]++
			break
		}
		if i < 0 {
			digits = append([]byte{'1'}, digits...)
		}
	}
	return sign + string(digits[:len(digits)-1]) + "." + string(digits[len(digits)-1:])
}

func toPath(pts []Point) string {
	var b strings.Builder
	b.WriteString("M ")
	for i, p := range pts {
		if i > 0 {
			b.WriteString(" L ")
		}
		b.WriteString(toFixed1(p[0]))
		b.WriteByte(' ')
		b.WriteString(toFixed1(p[1]))
	}
	b.WriteString(" Z")
	return b.String()
}

func reversed(pts []Point) []Point {
	out := make([]Point, len(pts))
	for i, p := range pts {
		out[len(pts)-1-i] = p
	}
	return out
}

func concat(parts ...[]Point) []Point {
	var out []Point
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

var skeleton = []Point{
	{285, 165}, {370, 120}, {470, 105}, {560, 145}, {610, 215},
	{625, 280}, {505, 300}, {450, 360}, {505, 405}, {595, 420},
	{640, 475}, {620, 545}, {585, 635}, {470, 655}, {380, 665},
	{285, 610}, {225, 520}, {230, 435}, {205, 360}, {235, 285},
	{250, 220},
}

var bottomSplit = Point{432, 658}

func coast(pts []Point, seed uint32) []Point {
	return fractalLine(pts, 3, 0.14, mulberry32(seed))
}

// Paths returns the three plate outlines, in the order north, southWest,
// southEast, exactly as driftMap.ts builds them.
func Paths() (north, southWest, southEast string) {
	S := skeleton
	// Each rift is fractalised once and shared by the fragments either side,
	// so the facing coastlines still fit when the plates pull apart.
	riftA := fractalLine([]Point{S[7], {385, 342}, {318, 368}, {258, 348}, S[18]}, 3, 0.09, mulberry32(11))
	riftB := fractalLine([]Point{S[8], {488, 470}, {502, 540}, {462, 600}, bottomSplit}, 3, 0.09, mulberry32(12))

	north = toPath(concat(
		coast([]Point{S[18], S[19], S[20], S[0], S[1], S[2], S[3], S[4], S[5], S[6], S[7]}, 21),
		riftA[1:len(riftA)-1],
	))
	southEast = toPath(concat(
		coast([]Point{S[8], S[9], S[10], S[11], S[12], S[13], bottomSplit}, 22),
		reversed(riftB)[1:len(riftB)-1],
	))
	southWest = toPath(concat(
		coast([]Point{S[7], S[8]}, 23),
		riftB[1:],
		coast([]Point{bottomSplit, S[14], S[15], S[16], S[17], S[18]}, 24)[1:],
		reversed(riftA)[1:len(riftA)-1],
	))
	return north, southWest, southEast
}

// Build returns the whole map.
func Build() Map {
	north, southWest, southEast := Paths()
	return Map{
		ViewBox:          800,
		GraticuleCircles: []Circle{{400, 400, 340}},
		GraticuleEllipses: []Ellipse{
			{400, 400, 240, 340},
			{400, 400, 120, 340},
			{400, 400, 340, 240},
			{400, 400, 340, 120},
		},
		GraticuleLines: []Line{{60, 400, 740, 400}, {400, 60, 400, 740}},
		Orbit:          Circle{400, 400, 356},
		Fragments: []Fragment{
			{
				ID:      "north",
				D:       north,
				Ridge:   "M 296 220 C 330 208, 366 224, 400 212 C 424 204, 448 214, 470 226",
				Stipple: []Point{{330, 180}, {392, 158}, {450, 180}, {520, 230}, {280, 260}, {300, 310}, {560, 200}},
				Drift:   Drift{20.8, -88.4, -3.2},
			},
			{
				ID:      "southWest",
				D:       southWest,
				Ridge:   "M 268 440 C 296 464, 306 500, 334 524 C 356 542, 382 556, 400 574",
				Stipple: []Point{{300, 470}, {260, 520}, {340, 560}, {310, 610}, {270, 410}},
				Drift:   Drift{-78, 57.2, -4},
			},
			{
				ID:      "southEast",
				D:       southEast,
				Stipple: []Point{{560, 470}, {540, 560}, {530, 610}, {590, 505}},
				Drift:   Drift{83.2, 67.6, 4.8},
			},
		},
		RoseLines: []Line{
			{676, 138, 676, 198},
			{646, 168, 706, 168},
			{657, 149, 695, 187},
			{695, 149, 657, 187},
		},
		RoseCircle: Circle{676, 168, 6},
		RoseDot:    Circle{676, 168, 1.5},
		Style: MapStyle{
			GraticuleStroke:  0.75,
			GraticuleOpacity: 0.16,
			OrbitStroke:      0.75,
			OrbitDash:        [2]float64{2, 10},
			OrbitOpacity:     0.14,
			OrbitPeriodMs:    90000,
			FragStroke:       2,
			FragFillOpacity:  0.05,
			RidgeStroke:      1,
			RidgeOpacity:     0.4,
			StippleRadius:    1.6,
			StippleOpacity:   0.3,
			RoseStroke:       0.9,
			RoseOpacity:      0.5,
			RenderedSize:     336,
			DriftDurationMs:  1400,
			ColorDurationMs:  700,
			ConnectingFactor: 0.12,
		},
	}
}
