// Package mapdraw draws the continental-drift map (driftMap.ts and the
// .drift-* rules in styles.css) on any cairo-like canvas: the geometry
// comes from the core's view.driftMap, and the plates' position and the
// ink's colour follow the connection state with the CSS transitions'
// timings. It has no GTK dependency; the shell hands it a cairo adapter.
package mapdraw

import (
	"math"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/svgdraw"
)

// Map is view.driftMap's answer.
type Map struct {
	ViewBox           float64    `json:"viewBox"`
	GraticuleCircles  []Circle   `json:"graticuleCircles"`
	GraticuleEllipses []Ellipse  `json:"graticuleEllipses"`
	GraticuleLines    []Line     `json:"graticuleLines"`
	Orbit             Circle     `json:"orbit"`
	Fragments         []Fragment `json:"fragments"`
	RoseLines         []Line     `json:"roseLines"`
	RoseCircle        Circle     `json:"roseCircle"`
	RoseDot           Circle     `json:"roseDot"`
	Style             Style      `json:"style"`
}

// Circle, Ellipse and Line are in the view box's units (JSON cx, cy, r,
// rx, ry, x1...: encoding/json matches field names without case).
type Circle struct{ CX, CY, R float64 }
type Ellipse struct{ CX, CY, RX, RY float64 }
type Line struct{ X1, Y1, X2, Y2 float64 }

// Fragment is one plate.
type Fragment struct {
	ID      string       `json:"id"`
	D       string       `json:"d"`
	Ridge   string       `json:"ridge"`
	Stipple [][2]float64 `json:"stipple"`
	Drift   struct {
		DX float64 `json:"dx"`
		DY float64 `json:"dy"`
		DR float64 `json:"dr"` // degrees
	} `json:"drift"`
}

// Style is the strokes, opacities and timings.
type Style struct {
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

// Canvas is svgdraw's canvas plus what the map needs on top: rotation,
// dashes, plain fill and group opacity (CSS opacity on a <g>).
type Canvas interface {
	svgdraw.Canvas
	Rotate(rad float64)
	SetDash(dashes []float64, offset float64)
	Fill()
	PushGroup()
	PopGroup(alpha float64)
}

// RGBA is a colour, components in 0..1.
type RGBA struct{ R, G, B, A float64 }

// Palette is the theme's colours the map's ink takes.
type Palette struct {
	Accent, TextMuted, Success, Danger, Warning RGBA
}

type plate struct {
	outline, ridge []svgdraw.Seg
	stipple        [][2]float64
	cx, cy         float64
	dx, dy, dr     float64
}

// tween is a CSS transition of one value.
type tween struct {
	from, to float64
	start    time.Time
	dur      time.Duration
	ease     Bezier
}

func (t tween) at(now time.Time) float64 {
	if t.dur <= 0 || !now.Before(t.start.Add(t.dur)) {
		return t.to
	}
	p := float64(now.Sub(t.start)) / float64(t.dur)
	if p < 0 {
		p = 0
	}
	return t.from + (t.to-t.from)*t.ease.At(p)
}

func (t tween) running(now time.Time) bool { return t.dur > 0 && now.Before(t.start.Add(t.dur)) }

// The transitions' timing functions.
var (
	driftEase = Bezier{0.32, 0.72, 0, 1}   // transform 1400ms
	cssEase   = Bezier{0.25, 0.1, 0.25, 1} // "ease": color and opacity 700ms
	loginEase = Bezier{0.45, 0, 0.55, 1}   // login-drift 9s alternate
	loginLoop = 9 * time.Second            // one direction of login-drift
)

// Painter holds the map and its animation state. Not safe for concurrent
// use: the shell calls it on the UI thread.
type Painter struct {
	m      Map
	plates []plate
	// Login draws the plates breathing in and out, accent-coloured.
	Login bool // set by New

	state   string
	offline bool
	palette Palette
	epoch   time.Time

	drift       tween
	r, g, b, op tween
}

// New prepares a painter; the epoch starts the orbit's turn and the
// login breathing. login is the sign-in screen's map.
func New(m Map, palette Palette, login bool, now time.Time) (*Painter, error) {
	p := &Painter{m: m, palette: palette, Login: login, epoch: now}
	for _, f := range m.Fragments {
		outline, err := svgdraw.ParsePath(f.D)
		if err != nil {
			return nil, err
		}
		pl := plate{outline: outline, stipple: f.Stipple, dx: f.Drift.DX, dy: f.Drift.DY, dr: f.Drift.DR}
		b := bounds{}
		b.addSegs(outline)
		if f.Ridge != "" {
			if pl.ridge, err = svgdraw.ParsePath(f.Ridge); err != nil {
				return nil, err
			}
			b.addSegs(pl.ridge)
		}
		rr := m.Style.StippleRadius
		for _, s := range f.Stipple {
			b.add(s[0]-rr, s[1]-rr)
			b.add(s[0]+rr, s[1]+rr)
		}
		// transform-box: fill-box; transform-origin: center.
		pl.cx, pl.cy = (b.x0+b.x1)/2, (b.y0+b.y1)/2
		p.plates = append(p.plates, pl)
	}
	p.jump()
	return p, nil
}

// Map is the geometry the painter draws.
func (p *Painter) Map() Map { return p.m }

// SetState is body[data-state] and body[data-offline]; the change animates.
func (p *Painter) SetState(state string, offline bool, now time.Time) {
	if state == p.state && offline == p.offline {
		return
	}
	p.state, p.offline = state, offline
	dur := time.Duration(p.m.Style.DriftDurationMs) * time.Millisecond
	p.drift = tween{from: p.drift.at(now), to: p.factor(), start: now, dur: dur, ease: driftEase}
	c, o := p.target()
	cd := time.Duration(p.m.Style.ColorDurationMs) * time.Millisecond
	p.r = tween{from: p.r.at(now), to: c.R, start: now, dur: cd, ease: cssEase}
	p.g = tween{from: p.g.at(now), to: c.G, start: now, dur: cd, ease: cssEase}
	p.b = tween{from: p.b.at(now), to: c.B, start: now, dur: cd, ease: cssEase}
	p.op = tween{from: p.op.at(now), to: o, start: now, dur: cd, ease: cssEase}
}

// SetPalette is a theme or accent change: the ink jumps to its colour.
func (p *Painter) SetPalette(palette Palette) {
	p.palette = palette
	c, o := p.target()
	p.r, p.g, p.b, p.op = tween{to: c.R}, tween{to: c.G}, tween{to: c.B}, tween{to: o}
}

// jump puts everything at its target with no transition.
func (p *Painter) jump() {
	p.drift = tween{to: p.factor()}
	p.SetPalette(p.palette)
}

// Factor is how far apart the plates are for a state.
func Factor(state string, connecting float64) float64 {
	switch state {
	case "CONNECTED":
		return 0
	case "CONNECTING":
		return connecting
	case "DISCONNECTED", "DISCONNECTING", "ERROR", "KILL_SWITCH":
		return 1
	}
	return 0
}

func (p *Painter) factor() float64 {
	c := p.m.Style.ConnectingFactor
	if c == 0 {
		c = 0.12
	}
	return Factor(p.state, c)
}

// target is the ink's colour and the map's opacity for the state.
func (p *Painter) target() (RGBA, float64) {
	pl := p.palette
	if p.Login {
		return pl.Accent, 1
	}
	if p.offline {
		return pl.Warning, 0.55
	}
	switch p.state {
	case "DISCONNECTED", "DISCONNECTING":
		return pl.TextMuted, 0.5
	case "CONNECTING":
		return pl.Accent, 0.85
	case "CONNECTED":
		return pl.Success, 1
	case "ERROR":
		return pl.Danger, 0.55
	case "KILL_SWITCH":
		return pl.Warning, 0.55
	}
	return pl.Accent, 1
}

// Ink is the colour and the map's opacity at now.
func (p *Painter) Ink(now time.Time) (RGBA, float64) {
	return RGBA{p.r.at(now), p.g.at(now), p.b.at(now), 1}, p.op.at(now)
}

// DriftAt is the plates' drift factor at now.
func (p *Painter) DriftAt(now time.Time) float64 {
	if p.Login {
		// login-drift: alternate between 0.55 and 0.08 of each plate's drift.
		e := now.Sub(p.epoch) % (2 * loginLoop)
		t := float64(e) / float64(loginLoop)
		if t > 1 {
			t = 2 - t
		}
		return 0.55 + (0.08-0.55)*loginEase.At(t)
	}
	return p.drift.at(now)
}

// OrbitAngle is the orbit's rotation at now, in radians.
func (p *Painter) OrbitAngle(now time.Time) float64 {
	period := time.Duration(p.m.Style.OrbitPeriodMs) * time.Millisecond
	if period <= 0 {
		return 0
	}
	return 2 * math.Pi * float64(now.Sub(p.epoch)%period) / float64(period)
}

// Transitioning reports whether a state transition is still running (the
// orbit always turns; this is for callers that throttle frames).
func (p *Painter) Transitioning(now time.Time) bool {
	return p.drift.running(now) || p.op.running(now) || p.r.running(now)
}

// Layers picks parts of the map, bottom to top: the graticule, the orbit,
// then the plates and the rose over them. At rest only the orbit moves, so
// a caller can keep the other two drawn from one frame to the next.
type Layers uint8

const (
	Graticule Layers = 1 << iota
	Orbit
	Plates    // the plates and the rose
	AllLayers = Graticule | Orbit | Plates
)

// Draw paints the map with its top-left corner at (x, y), size px square.
func (p *Painter) Draw(c Canvas, x, y, size float64, now time.Time) {
	if p.m.ViewBox <= 0 || size <= 0 {
		return
	}
	_, opacity := p.Ink(now)
	c.PushGroup()
	p.DrawLayers(c, x, y, size, now, AllLayers)
	c.PopGroup(opacity)
}

// DrawLayers paints some of the map's layers as Draw does, but not at the
// map's opacity, which applies to the layers together (CSS opacity on the
// <svg>): Draw composites them in a group at Ink's opacity, and a caller
// drawing them apart composites them the same way.
func (p *Painter) DrawLayers(c Canvas, x, y, size float64, now time.Time, layers Layers) {
	m := p.m
	st := m.Style
	if m.ViewBox <= 0 || size <= 0 {
		return
	}
	ink, _ := p.Ink(now)
	k := p.DriftAt(now)

	c.Save()
	defer c.Restore()
	c.Translate(x, y)
	c.Scale(size/m.ViewBox, size/m.ViewBox)
	c.SetLineStyle("round", "round")

	set := func(a float64) { c.SetSourceRGBA(ink.R, ink.G, ink.B, a) }
	stroke := func(w float64) { c.SetLineWidth(w); c.Stroke() }
	circle := func(cc Circle) { c.NewPath(); svgdraw.Trace(c, svgdraw.Ellipse(cc.CX, cc.CY, cc.R, cc.R)) }
	line := func(l Line) { c.NewPath(); c.MoveTo(l.X1, l.Y1); c.LineTo(l.X2, l.Y2) }

	// Graticule: <g stroke="currentColor" opacity="0.16">.
	if layers&Graticule != 0 {
		c.PushGroup()
		set(1)
		for _, cc := range m.GraticuleCircles {
			circle(cc)
			stroke(st.GraticuleStroke)
		}
		for _, e := range m.GraticuleEllipses {
			c.NewPath()
			svgdraw.Trace(c, svgdraw.Ellipse(e.CX, e.CY, e.RX, e.RY))
			stroke(st.GraticuleStroke)
		}
		for _, l := range m.GraticuleLines {
			line(l)
			stroke(st.GraticuleStroke)
		}
		c.PopGroup(st.GraticuleOpacity)
	}

	// The dashed orbit turns once a period around its centre.
	if layers&Orbit != 0 {
		o := m.Orbit
		c.Save()
		c.Translate(o.CX, o.CY)
		c.Rotate(p.OrbitAngle(now))
		c.Translate(-o.CX, -o.CY)
		c.SetDash(st.OrbitDash[:], 0)
		set(st.OrbitOpacity)
		circle(o)
		stroke(st.OrbitStroke)
		c.SetDash(nil, 0)
		c.Restore()
	}

	if layers&Plates == 0 {
		return
	}
	for _, pl := range p.plates {
		c.Save()
		// translate(dx, dy) rotate(dr) about the plate's centre.
		c.Translate(pl.cx+pl.dx*k, pl.cy+pl.dy*k)
		c.Rotate(pl.dr * k * math.Pi / 180)
		c.Translate(-pl.cx, -pl.cy)
		c.NewPath()
		svgdraw.Trace(c, pl.outline)
		c.SetEvenOdd(false)
		set(st.FragFillOpacity)
		c.FillPreserve()
		set(1)
		stroke(st.FragStroke)
		if len(pl.ridge) > 0 {
			c.NewPath()
			svgdraw.Trace(c, pl.ridge)
			set(st.RidgeOpacity)
			stroke(st.RidgeStroke)
		}
		c.PushGroup()
		set(1)
		for _, s := range pl.stipple {
			circle(Circle{s[0], s[1], st.StippleRadius})
			c.Fill()
		}
		c.PopGroup(st.StippleOpacity)
		c.Restore()
	}

	c.PushGroup()
	set(1)
	for _, l := range m.RoseLines {
		line(l)
		stroke(st.RoseStroke)
	}
	circle(m.RoseCircle)
	stroke(st.RoseStroke)
	circle(m.RoseDot)
	c.Fill()
	c.PopGroup(st.RoseOpacity)
}

// Rest is how the layers that only move in a transition look: where the
// plates sit and the ink's colour. Equal Rests draw them the same.
type Rest struct{ Drift, R, G, B float64 }

// Resting is the map's Rest at now, and false while a transition runs
// and on the sign-in map, whose plates are always moving.
func (p *Painter) Resting(now time.Time) (Rest, bool) {
	if p.Login || p.Transitioning(now) {
		return Rest{}, false
	}
	ink, _ := p.Ink(now)
	return Rest{Drift: p.DriftAt(now), R: ink.R, G: ink.G, B: ink.B}, true
}

// Bounds is the box the layers cover, strokes included, drawn at (x, y),
// size px square at now: the plates' drift can carry them past the map's
// square. It holds the curves' control points, so it is never too small.
func (p *Painter) Bounds(x, y, size float64, now time.Time, layers Layers) (x0, y0, x1, y1 float64) {
	m := p.m
	st := m.Style
	if m.ViewBox <= 0 || size <= 0 {
		return x, y, x, y
	}
	var b bounds
	pad := func(cx, cy, r float64) {
		b.add(cx-r, cy-r)
		b.add(cx+r, cy+r)
	}
	if layers&Graticule != 0 {
		w := st.GraticuleStroke / 2
		for _, c := range m.GraticuleCircles {
			pad(c.CX, c.CY, c.R+w)
		}
		for _, e := range m.GraticuleEllipses {
			b.add(e.CX-e.RX-w, e.CY-e.RY-w)
			b.add(e.CX+e.RX+w, e.CY+e.RY+w)
		}
		for _, l := range m.GraticuleLines {
			pad(l.X1, l.Y1, w)
			pad(l.X2, l.Y2, w)
		}
	}
	if layers&Orbit != 0 {
		// A circle turned about its centre covers the same box.
		pad(m.Orbit.CX, m.Orbit.CY, m.Orbit.R+st.OrbitStroke/2)
	}
	if layers&Plates != 0 {
		k := p.DriftAt(now)
		w := max(st.FragStroke, st.RidgeStroke) / 2
		for _, pl := range p.plates {
			sin, cos := math.Sincos(pl.dr * k * math.Pi / 180)
			tx, ty := pl.cx+pl.dx*k, pl.cy+pl.dy*k
			at := func(px, py, r float64) {
				dx, dy := px-pl.cx, py-pl.cy
				pad(tx+dx*cos-dy*sin, ty+dx*sin+dy*cos, r)
			}
			for _, segs := range [][]svgdraw.Seg{pl.outline, pl.ridge} {
				for _, sg := range segs {
					n := 0 // Close has no point
					switch sg.Op {
					case svgdraw.MoveTo, svgdraw.LineTo:
						n = 1
					case svgdraw.CubicTo:
						n = 3
					}
					for i := range n {
						at(sg.P[i][0], sg.P[i][1], w)
					}
				}
			}
			for _, s := range pl.stipple {
				at(s[0], s[1], st.StippleRadius)
			}
		}
		w = st.RoseStroke / 2
		for _, l := range m.RoseLines {
			pad(l.X1, l.Y1, w)
			pad(l.X2, l.Y2, w)
		}
		pad(m.RoseCircle.CX, m.RoseCircle.CY, m.RoseCircle.R+w)
		pad(m.RoseDot.CX, m.RoseDot.CY, m.RoseDot.R)
	}
	if !b.set {
		return x, y, x, y
	}
	s := size / m.ViewBox
	return x + b.x0*s, y + b.y0*s, x + b.x1*s, y + b.y1*s
}

type bounds struct {
	x0, y0, x1, y1 float64
	set            bool
}

func (b *bounds) add(x, y float64) {
	if !b.set {
		b.x0, b.y0, b.x1, b.y1, b.set = x, y, x, y, true
		return
	}
	b.x0, b.y0 = math.Min(b.x0, x), math.Min(b.y0, y)
	b.x1, b.y1 = math.Max(b.x1, x), math.Max(b.y1, y)
}

// addSegs adds a path's points. Control points can lie outside a curve,
// so the box is the curves' true extent only approximately; the plates'
// outlines are dense polylines, where the two agree.
func (b *bounds) addSegs(segs []svgdraw.Seg) {
	for _, s := range segs {
		switch s.Op {
		case svgdraw.MoveTo, svgdraw.LineTo:
			b.add(s.P[0][0], s.P[0][1])
		case svgdraw.CubicTo:
			b.add(s.P[2][0], s.P[2][1])
		}
	}
}

// Bezier is a CSS cubic-bezier() timing function.
type Bezier struct{ X1, Y1, X2, Y2 float64 }

// At is the eased progress at p in 0..1.
func (e Bezier) At(p float64) float64 {
	if p <= 0 {
		return 0
	}
	if p >= 1 {
		return 1
	}
	bx := func(t float64) float64 { return 3*e.X1*t*(1-t)*(1-t) + 3*e.X2*t*t*(1-t) + t*t*t }
	by := func(t float64) float64 { return 3*e.Y1*t*(1-t)*(1-t) + 3*e.Y2*t*t*(1-t) + t*t*t }
	// x(t) is monotonic for x1, x2 in 0..1: bisect.
	lo, hi := 0.0, 1.0
	for i := 0; i < 50; i++ {
		mid := (lo + hi) / 2
		if bx(mid) < p {
			lo = mid
		} else {
			hi = mid
		}
	}
	return by((lo + hi) / 2)
}
