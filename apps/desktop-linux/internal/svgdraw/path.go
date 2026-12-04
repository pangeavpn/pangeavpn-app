// Package svgdraw draws the renderer's inline SVG (icons, flags, the drift
// map's outlines) on a cairo-like canvas. It parses SVG path data and the
// handful of shape elements index.html and the vector catalogue use, and
// reduces everything to move/line/cubic/close segments in absolute
// coordinates, which cairo draws directly.
//
// It has no GTK dependency, so it builds and tests anywhere; the GTK shell
// adapts a cairo.Context to Canvas.
package svgdraw

import (
	"fmt"
	"math"
	"strconv"
)

// Op is a segment kind.
type Op uint8

const (
	MoveTo Op = iota
	LineTo
	CubicTo
	Close
)

// Seg is one segment; P holds 1 point (move, line) or 3 (cubic: two
// control points and the end).
type Seg struct {
	Op Op
	P  [3][2]float64
}

func (s Seg) String() string {
	switch s.Op {
	case MoveTo:
		return fmt.Sprintf("M%g,%g", s.P[0][0], s.P[0][1])
	case LineTo:
		return fmt.Sprintf("L%g,%g", s.P[0][0], s.P[0][1])
	case CubicTo:
		return fmt.Sprintf("C%g,%g %g,%g %g,%g", s.P[0][0], s.P[0][1], s.P[1][0], s.P[1][1], s.P[2][0], s.P[2][1])
	}
	return "Z"
}

var arity = map[byte]int{'M': 2, 'L': 2, 'H': 1, 'V': 1, 'C': 6, 'S': 4, 'Q': 4, 'T': 2, 'A': 7, 'Z': 0}

// ParsePath parses SVG path data ("M 285 165 L 370 120 Z", "m12 3a9 9 0 011 1z").
// On malformed data it returns what parsed before the error, as browsers
// render a path up to its first error.
func ParsePath(d string) ([]Seg, error) {
	p := pathParser{s: d}
	return p.parse()
}

type pathParser struct {
	s   string
	i   int
	out []Seg
	// current point, subpath start, last control point (for S and T)
	cx, cy, sx, sy float64
	lastCubic      [2]float64
	lastQuad       [2]float64
	prev           byte
}

func (p *pathParser) skipSep() {
	for p.i < len(p.s) {
		switch p.s[p.i] {
		case ' ', '\t', '\n', '\r', '\f', ',':
			p.i++
		default:
			return
		}
	}
}

func isCmd(c byte) bool {
	_, ok := arity[c&^0x20]
	return ok && (c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z')
}

// number reads one number; flag reads a single 0/1 digit (arc flags may
// be packed: "011").
func (p *pathParser) number() (float64, error) {
	p.skipSep()
	start := p.i
	if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
		p.i++
	}
	digits, dot, exp := false, false, false
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c >= '0' && c <= '9':
			digits = true
			p.i++
		case c == '.' && !dot && !exp:
			dot = true
			p.i++
		case (c == 'e' || c == 'E') && digits && !exp:
			exp = true
			p.i++
			if p.i < len(p.s) && (p.s[p.i] == '+' || p.s[p.i] == '-') {
				p.i++
			}
		default:
			goto done
		}
	}
done:
	if !digits {
		return 0, fmt.Errorf("svgdraw: number expected at %d in %q", start, p.s)
	}
	return strconv.ParseFloat(p.s[start:p.i], 64)
}

func (p *pathParser) flag() (float64, error) {
	p.skipSep()
	if p.i < len(p.s) && (p.s[p.i] == '0' || p.s[p.i] == '1') {
		p.i++
		return float64(p.s[p.i-1] - '0'), nil
	}
	return 0, fmt.Errorf("svgdraw: arc flag expected at %d in %q", p.i, p.s)
}

func (p *pathParser) parse() ([]Seg, error) {
	var cmd byte
	for {
		p.skipSep()
		if p.i >= len(p.s) {
			return p.out, nil
		}
		c := p.s[p.i]
		if isCmd(c) {
			cmd = c
			p.i++
		} else if cmd == 0 {
			return p.out, fmt.Errorf("svgdraw: path must start with a command: %q", p.s)
		}
		upper := cmd &^ 0x20
		n := arity[upper]
		var a [7]float64
		for k := 0; k < n; k++ {
			var err error
			if upper == 'A' && (k == 3 || k == 4) {
				a[k], err = p.flag()
			} else {
				a[k], err = p.number()
			}
			if err != nil {
				return p.out, err
			}
		}
		p.apply(cmd, a)
		// After a moveto, implicit repeats are linetos.
		switch cmd {
		case 'M':
			cmd = 'L'
		case 'm':
			cmd = 'l'
		case 'Z', 'z':
			cmd = 0
			// Another command must follow a closepath.
		}
	}
}

func (p *pathParser) apply(cmd byte, a [7]float64) {
	rel := cmd >= 'a'
	ox, oy := 0.0, 0.0
	if rel {
		ox, oy = p.cx, p.cy
	}
	upper := cmd &^ 0x20
	switch upper {
	case 'M':
		p.cx, p.cy = ox+a[0], oy+a[1]
		p.sx, p.sy = p.cx, p.cy
		p.add(Seg{Op: MoveTo, P: [3][2]float64{{p.cx, p.cy}}})
	case 'L':
		p.lineTo(ox+a[0], oy+a[1])
	case 'H':
		x := a[0]
		if rel {
			x += p.cx
		}
		p.lineTo(x, p.cy)
	case 'V':
		y := a[0]
		if rel {
			y += p.cy
		}
		p.lineTo(p.cx, y)
	case 'C':
		p.cubic(ox+a[0], oy+a[1], ox+a[2], oy+a[3], ox+a[4], oy+a[5])
	case 'S':
		x1, y1 := p.cx, p.cy
		if p.prev == 'C' || p.prev == 'S' {
			x1, y1 = 2*p.cx-p.lastCubic[0], 2*p.cy-p.lastCubic[1]
		}
		p.cubic(x1, y1, ox+a[0], oy+a[1], ox+a[2], oy+a[3])
	case 'Q':
		p.quad(ox+a[0], oy+a[1], ox+a[2], oy+a[3])
	case 'T':
		x1, y1 := p.cx, p.cy
		if p.prev == 'Q' || p.prev == 'T' {
			x1, y1 = 2*p.cx-p.lastQuad[0], 2*p.cy-p.lastQuad[1]
		}
		p.quad(x1, y1, ox+a[0], oy+a[1])
	case 'A':
		p.arc(a[0], a[1], a[2], a[3] != 0, a[4] != 0, ox+a[5], oy+a[6])
	case 'Z':
		p.add(Seg{Op: Close})
		p.cx, p.cy = p.sx, p.sy
	}
	p.prev = upper
}

func (p *pathParser) add(s Seg) {
	// A drawing command with no current subpath starts one where the pen is.
	if s.Op != MoveTo && (len(p.out) == 0 || p.out[len(p.out)-1].Op == Close) && s.Op != Close {
		p.out = append(p.out, Seg{Op: MoveTo, P: [3][2]float64{{p.cx, p.cy}}})
	}
	p.out = append(p.out, s)
}

func (p *pathParser) lineTo(x, y float64) {
	p.add(Seg{Op: LineTo, P: [3][2]float64{{x, y}}})
	p.cx, p.cy = x, y
}

func (p *pathParser) cubic(x1, y1, x2, y2, x, y float64) {
	p.add(Seg{Op: CubicTo, P: [3][2]float64{{x1, y1}, {x2, y2}, {x, y}}})
	p.lastCubic = [2]float64{x2, y2}
	p.cx, p.cy = x, y
}

func (p *pathParser) quad(qx, qy, x, y float64) {
	// Degree elevation: a quadratic is a cubic with controls 2/3 of the way
	// to the quadratic control point.
	p.add(Seg{Op: CubicTo, P: [3][2]float64{
		{p.cx + 2.0/3*(qx-p.cx), p.cy + 2.0/3*(qy-p.cy)},
		{x + 2.0/3*(qx-x), y + 2.0/3*(qy-y)},
		{x, y},
	}})
	p.lastQuad = [2]float64{qx, qy}
	p.cx, p.cy = x, y
}

// arc converts an SVG elliptical arc to cubics (SVG 1.1 F.6.5/F.6.6).
func (p *pathParser) arc(rx, ry, phiDeg float64, large, sweep bool, x, y float64) {
	x0, y0 := p.cx, p.cy
	if x0 == x && y0 == y {
		return
	}
	rx, ry = math.Abs(rx), math.Abs(ry)
	if rx == 0 || ry == 0 {
		p.lineTo(x, y)
		return
	}
	for _, s := range ArcToCubics(x0, y0, rx, ry, phiDeg, large, sweep, x, y) {
		p.add(s)
	}
	p.cx, p.cy = x, y
}

// ArcToCubics approximates an endpoint-parameterised elliptical arc with
// cubic segments of at most 90 degrees each.
func ArcToCubics(x0, y0, rx, ry, phiDeg float64, large, sweep bool, x, y float64) []Seg {
	phi := phiDeg * math.Pi / 180
	cosPhi, sinPhi := math.Cos(phi), math.Sin(phi)
	dx, dy := (x0-x)/2, (y0-y)/2
	x1p := cosPhi*dx + sinPhi*dy
	y1p := -sinPhi*dx + cosPhi*dy
	// Scale up radii that cannot reach.
	lambda := x1p*x1p/(rx*rx) + y1p*y1p/(ry*ry)
	if lambda > 1 {
		s := math.Sqrt(lambda)
		rx, ry = rx*s, ry*s
	}
	num := rx*rx*ry*ry - rx*rx*y1p*y1p - ry*ry*x1p*x1p
	den := rx*rx*y1p*y1p + ry*ry*x1p*x1p
	coef := 0.0
	if den != 0 && num > 0 {
		coef = math.Sqrt(num / den)
	}
	if large == sweep {
		coef = -coef
	}
	cxp := coef * rx * y1p / ry
	cyp := -coef * ry * x1p / rx
	cx := cosPhi*cxp - sinPhi*cyp + (x0+x)/2
	cy := sinPhi*cxp + cosPhi*cyp + (y0+y)/2
	angle := func(ux, uy, vx, vy float64) float64 {
		a := math.Atan2(ux*vy-uy*vx, ux*vx+uy*vy)
		return a
	}
	theta1 := angle(1, 0, (x1p-cxp)/rx, (y1p-cyp)/ry)
	dtheta := angle((x1p-cxp)/rx, (y1p-cyp)/ry, (-x1p-cxp)/rx, (-y1p-cyp)/ry)
	if !sweep && dtheta > 0 {
		dtheta -= 2 * math.Pi
	} else if sweep && dtheta < 0 {
		dtheta += 2 * math.Pi
	}
	n := int(math.Ceil(math.Abs(dtheta) / (math.Pi / 2)))
	if n < 1 {
		n = 1
	}
	delta := dtheta / float64(n)
	k := 4.0 / 3 * math.Tan(delta/4)
	point := func(t float64) (float64, float64) {
		ex, ey := rx*math.Cos(t), ry*math.Sin(t)
		return cosPhi*ex - sinPhi*ey + cx, sinPhi*ex + cosPhi*ey + cy
	}
	deriv := func(t float64) (float64, float64) {
		ex, ey := -rx*math.Sin(t), ry*math.Cos(t)
		return cosPhi*ex - sinPhi*ey, sinPhi*ex + cosPhi*ey
	}
	out := make([]Seg, 0, n)
	t := theta1
	for i := 0; i < n; i++ {
		ax, ay := point(t)
		adx, ady := deriv(t)
		bx, by := point(t + delta)
		bdx, bdy := deriv(t + delta)
		if i == n-1 {
			bx, by = x, y
		}
		out = append(out, Seg{Op: CubicTo, P: [3][2]float64{
			{ax + k*adx, ay + k*ady},
			{bx - k*bdx, by - k*bdy},
			{bx, by},
		}})
		t += delta
	}
	return out
}

// Ellipse is a closed ellipse as four cubics, starting at its rightmost point.
func Ellipse(cx, cy, rx, ry float64) []Seg {
	const k = 0.5522847498307936 // 4/3 * (sqrt(2) - 1)
	return []Seg{
		{Op: MoveTo, P: [3][2]float64{{cx + rx, cy}}},
		{Op: CubicTo, P: [3][2]float64{{cx + rx, cy + k*ry}, {cx + k*rx, cy + ry}, {cx, cy + ry}}},
		{Op: CubicTo, P: [3][2]float64{{cx - k*rx, cy + ry}, {cx - rx, cy + k*ry}, {cx - rx, cy}}},
		{Op: CubicTo, P: [3][2]float64{{cx - rx, cy - k*ry}, {cx - k*rx, cy - ry}, {cx, cy - ry}}},
		{Op: CubicTo, P: [3][2]float64{{cx + k*rx, cy - ry}, {cx + rx, cy - k*ry}, {cx + rx, cy}}},
		{Op: Close},
	}
}

// RoundRect is SVG's <rect> with corner radii (already clamped to half the
// sides by the caller or here).
func RoundRect(x, y, w, h, rx, ry float64) []Seg {
	if w <= 0 || h <= 0 {
		return nil
	}
	rx, ry = math.Min(rx, w/2), math.Min(ry, h/2)
	if rx <= 0 || ry <= 0 {
		return []Seg{
			{Op: MoveTo, P: [3][2]float64{{x, y}}},
			{Op: LineTo, P: [3][2]float64{{x + w, y}}},
			{Op: LineTo, P: [3][2]float64{{x + w, y + h}}},
			{Op: LineTo, P: [3][2]float64{{x, y + h}}},
			{Op: Close},
		}
	}
	const k = 0.5522847498307936
	return []Seg{
		{Op: MoveTo, P: [3][2]float64{{x + rx, y}}},
		{Op: LineTo, P: [3][2]float64{{x + w - rx, y}}},
		{Op: CubicTo, P: [3][2]float64{{x + w - rx + k*rx, y}, {x + w, y + ry - k*ry}, {x + w, y + ry}}},
		{Op: LineTo, P: [3][2]float64{{x + w, y + h - ry}}},
		{Op: CubicTo, P: [3][2]float64{{x + w, y + h - ry + k*ry}, {x + w - rx + k*rx, y + h}, {x + w - rx, y + h}}},
		{Op: LineTo, P: [3][2]float64{{x + rx, y + h}}},
		{Op: CubicTo, P: [3][2]float64{{x + rx - k*rx, y + h}, {x, y + h - ry + k*ry}, {x, y + h - ry}}},
		{Op: LineTo, P: [3][2]float64{{x, y + ry}}},
		{Op: CubicTo, P: [3][2]float64{{x, y + ry - k*ry}, {x + rx - k*rx, y}, {x + rx, y}}},
		{Op: Close},
	}
}
