package svgdraw

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// Paint is a fill or stroke: none, currentColor, a CSS custom property
// (var(--text-muted)) or a colour.
type Paint struct {
	None    bool
	Current bool
	Var     string
	R, G, B float64 // 0..1
	A       float64
}

// Shape is one drawable element with its resolved presentation attributes.
type Shape struct {
	Segs        []Seg
	Fill        Paint
	Stroke      Paint
	StrokeWidth float64
	LineCap     string // butt, round, square
	LineJoin    string // miter, round, bevel
	Opacity     float64
	FillOpacity float64
	EvenOdd     bool
}

// Icon is a parsed <svg>: its viewBox and shapes in document order.
type Icon struct {
	ViewBox [4]float64
	Shapes  []Shape
}

type style struct {
	fill, stroke         Paint
	strokeWidth          float64
	cap, join            string
	opacity, fillOpacity float64
	evenOdd              bool
	transform            matrix
}

func defaultStyle() style {
	return style{
		fill:        Paint{A: 1}, // black
		stroke:      Paint{None: true},
		strokeWidth: 1,
		cap:         "butt",
		join:        "miter",
		opacity:     1,
		fillOpacity: 1,
		transform:   identity,
	}
}

// Parse reads an <svg> element (as uitree.Node.SVGMarkup or the vector
// catalogue gives it) or a bare fragment of shapes, which then gets a
// 24x24 viewBox.
func Parse(markup string) (*Icon, error) {
	if !strings.HasPrefix(strings.TrimSpace(markup), "<svg") {
		markup = `<svg viewBox="0 0 24 24">` + markup + `</svg>`
	}
	dec := xml.NewDecoder(strings.NewReader(markup))
	dec.Strict = false
	dec.AutoClose = xml.HTMLAutoClose
	dec.Entity = xml.HTMLEntity
	icon := &Icon{ViewBox: [4]float64{0, 0, 24, 24}}
	stack := []style{defaultStyle()}
	root := true
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return icon, fmt.Errorf("svgdraw: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			attrs := map[string]string{}
			for _, a := range t.Attr {
				attrs[a.Name.Local] = a.Value
			}
			st := inherit(stack[len(stack)-1], attrs)
			stack = append(stack, st)
			name := t.Name.Local
			if name == "svg" && root {
				if vb := numbers(attrs["viewBox"]); len(vb) == 4 {
					icon.ViewBox = [4]float64{vb[0], vb[1], vb[2], vb[3]}
				} else if w, h := num(attrs["width"]), num(attrs["height"]); w > 0 && h > 0 {
					icon.ViewBox = [4]float64{0, 0, w, h}
				}
			}
			root = false
			if segs := geometry(name, attrs); segs != nil {
				icon.Shapes = append(icon.Shapes, Shape{
					Segs:        st.transform.applyAll(segs),
					Fill:        st.fill,
					Stroke:      st.stroke,
					StrokeWidth: st.strokeWidth * st.transform.scale(),
					LineCap:     st.cap,
					LineJoin:    st.join,
					Opacity:     st.opacity,
					FillOpacity: st.fillOpacity,
					EvenOdd:     st.evenOdd,
				})
			}
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	return icon, nil
}

func inherit(parent style, a map[string]string) style {
	st := parent
	// opacity is not inherited: it multiplies down the tree.
	st.opacity = parent.opacity
	if v, ok := a["fill"]; ok {
		st.fill = ParsePaint(v)
	}
	if v, ok := a["stroke"]; ok {
		st.stroke = ParsePaint(v)
	}
	if v, ok := a["stroke-width"]; ok {
		st.strokeWidth = num(v)
	}
	if v, ok := a["stroke-linecap"]; ok {
		st.cap = v
	}
	if v, ok := a["stroke-linejoin"]; ok {
		st.join = v
	}
	if v, ok := a["opacity"]; ok {
		st.opacity *= num(v)
	}
	if v, ok := a["fill-opacity"]; ok {
		st.fillOpacity = num(v)
	}
	if v, ok := a["fill-rule"]; ok {
		st.evenOdd = v == "evenodd"
	}
	if v, ok := a["transform"]; ok {
		st.transform = parent.transform.mul(parseTransform(v))
	}
	return st
}

func geometry(name string, a map[string]string) []Seg {
	switch name {
	case "path":
		segs, _ := ParsePath(a["d"])
		return segs
	case "circle":
		r := num(a["r"])
		if r <= 0 {
			return nil
		}
		return Ellipse(num(a["cx"]), num(a["cy"]), r, r)
	case "ellipse":
		rx, ry := num(a["rx"]), num(a["ry"])
		if rx <= 0 || ry <= 0 {
			return nil
		}
		return Ellipse(num(a["cx"]), num(a["cy"]), rx, ry)
	case "rect":
		rx, okx := a["rx"]
		ry, oky := a["ry"]
		rxv, ryv := num(rx), num(ry)
		if okx && !oky {
			ryv = rxv
		} else if oky && !okx {
			rxv = ryv
		}
		return RoundRect(num(a["x"]), num(a["y"]), num(a["width"]), num(a["height"]), rxv, ryv)
	case "line":
		return []Seg{
			{Op: MoveTo, P: [3][2]float64{{num(a["x1"]), num(a["y1"])}}},
			{Op: LineTo, P: [3][2]float64{{num(a["x2"]), num(a["y2"])}}},
		}
	case "polyline", "polygon":
		pts := numbers(a["points"])
		if len(pts) < 4 {
			return nil
		}
		segs := []Seg{{Op: MoveTo, P: [3][2]float64{{pts[0], pts[1]}}}}
		for i := 2; i+1 < len(pts); i += 2 {
			segs = append(segs, Seg{Op: LineTo, P: [3][2]float64{{pts[i], pts[i+1]}}})
		}
		if name == "polygon" {
			segs = append(segs, Seg{Op: Close})
		}
		return segs
	}
	return nil
}

func num(s string) float64 {
	s = strings.TrimSuffix(strings.TrimSpace(s), "px")
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func numbers(s string) []float64 {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' || r == '\n' })
	out := make([]float64, 0, len(f))
	for _, x := range f {
		v, err := strconv.ParseFloat(x, 64)
		if err != nil {
			return nil
		}
		out = append(out, v)
	}
	return out
}

var named = map[string][3]float64{
	"white": {1, 1, 1}, "black": {0, 0, 0}, "red": {1, 0, 0}, "blue": {0, 0, 1},
	"green": {0, 128.0 / 255, 0}, "yellow": {1, 1, 0}, "gold": {1, 215.0 / 255, 0},
}

// ParsePaint reads a fill/stroke value.
func ParsePaint(v string) Paint {
	v = strings.TrimSpace(v)
	switch {
	case v == "none" || v == "transparent":
		return Paint{None: true}
	case v == "currentColor":
		return Paint{Current: true, A: 1}
	case strings.HasPrefix(v, "var("):
		name := strings.TrimSuffix(strings.TrimPrefix(v, "var("), ")")
		if i := strings.IndexByte(name, ','); i >= 0 {
			name = name[:i]
		}
		return Paint{Var: strings.TrimSpace(name), A: 1}
	case strings.HasPrefix(v, "#"):
		h := v[1:]
		if len(h) == 3 {
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		n, err := strconv.ParseUint(h, 16, 32)
		if err != nil || len(h) != 6 {
			return Paint{A: 1}
		}
		return Paint{R: float64(n>>16) / 255, G: float64(n>>8&0xff) / 255, B: float64(n&0xff) / 255, A: 1}
	case strings.HasPrefix(v, "rgb"):
		inner := v[strings.IndexByte(v, '(')+1 : strings.LastIndexByte(v, ')')]
		parts := numbers(strings.ReplaceAll(inner, "/", " "))
		if len(parts) < 3 {
			return Paint{A: 1}
		}
		p := Paint{R: parts[0] / 255, G: parts[1] / 255, B: parts[2] / 255, A: 1}
		if len(parts) > 3 {
			p.A = parts[3]
		}
		return p
	}
	if c, ok := named[strings.ToLower(v)]; ok {
		return Paint{R: c[0], G: c[1], B: c[2], A: 1}
	}
	return Paint{A: 1}
}

// matrix is an affine transform [a b c d e f]: x' = a x + c y + e, y' = b x + d y + f.
type matrix [6]float64

var identity = matrix{1, 0, 0, 1, 0, 0}

func (m matrix) mul(n matrix) matrix {
	return matrix{
		m[0]*n[0] + m[2]*n[1],
		m[1]*n[0] + m[3]*n[1],
		m[0]*n[2] + m[2]*n[3],
		m[1]*n[2] + m[3]*n[3],
		m[0]*n[4] + m[2]*n[5] + m[4],
		m[1]*n[4] + m[3]*n[5] + m[5],
	}
}

func (m matrix) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]
}

// scale is the transform's mean scale, for stroke widths.
func (m matrix) scale() float64 { return math.Sqrt(math.Abs(m[0]*m[3] - m[1]*m[2])) }

func (m matrix) applyAll(segs []Seg) []Seg {
	if m == identity {
		return segs
	}
	out := make([]Seg, len(segs))
	for i, s := range segs {
		out[i] = s
		for k := range s.P {
			out[i].P[k][0], out[i].P[k][1] = m.apply(s.P[k][0], s.P[k][1])
		}
	}
	return out
}

func parseTransform(s string) matrix {
	m := identity
	for s = strings.TrimSpace(s); s != ""; s = strings.TrimSpace(s) {
		open := strings.IndexByte(s, '(')
		end := strings.IndexByte(s, ')')
		if open < 0 || end < open {
			break
		}
		name := strings.TrimSpace(strings.Trim(s[:open], ", "))
		a := numbers(s[open+1 : end])
		s = s[end+1:]
		var t matrix
		switch {
		case name == "translate" && len(a) >= 1:
			ty := 0.0
			if len(a) > 1 {
				ty = a[1]
			}
			t = matrix{1, 0, 0, 1, a[0], ty}
		case name == "scale" && len(a) >= 1:
			sy := a[0]
			if len(a) > 1 {
				sy = a[1]
			}
			t = matrix{a[0], 0, 0, sy, 0, 0}
		case name == "rotate" && len(a) >= 1:
			r := a[0] * math.Pi / 180
			cos, sin := math.Cos(r), math.Sin(r)
			t = matrix{cos, sin, -sin, cos, 0, 0}
			if len(a) >= 3 {
				t = matrix{1, 0, 0, 1, a[1], a[2]}.mul(t).mul(matrix{1, 0, 0, 1, -a[1], -a[2]})
			}
		case name == "matrix" && len(a) == 6:
			t = matrix{a[0], a[1], a[2], a[3], a[4], a[5]}
		default:
			continue
		}
		m = m.mul(t)
	}
	return m
}

// Canvas is what Draw needs from cairo.
type Canvas interface {
	Save()
	Restore()
	Translate(x, y float64)
	Scale(x, y float64)
	NewPath()
	MoveTo(x, y float64)
	LineTo(x, y float64)
	CurveTo(x1, y1, x2, y2, x3, y3 float64)
	ClosePath()
	SetSourceRGBA(r, g, b, a float64)
	SetLineWidth(w float64)
	// SetLineStyle sets the cap (butt, round, square) and join (miter, round, bevel).
	SetLineStyle(cap, join string)
	SetEvenOdd(evenOdd bool)
	FillPreserve()
	Stroke()
	NewSubPath()
}

// Colors resolves currentColor and CSS custom properties.
type Colors struct {
	Current [4]float64 // r, g, b, a in 0..1
	Var     func(name string) ([4]float64, bool)
}

func (c Colors) resolve(p Paint) ([4]float64, bool) {
	switch {
	case p.None:
		return [4]float64{}, false
	case p.Current:
		return c.Current, true
	case p.Var != "":
		if c.Var != nil {
			if v, ok := c.Var(p.Var); ok {
				return v, true
			}
		}
		return c.Current, true
	}
	return [4]float64{p.R, p.G, p.B, p.A}, true
}

// Trace adds segments to the canvas's current path.
func Trace(c Canvas, segs []Seg) {
	for _, s := range segs {
		switch s.Op {
		case MoveTo:
			c.MoveTo(s.P[0][0], s.P[0][1])
		case LineTo:
			c.LineTo(s.P[0][0], s.P[0][1])
		case CubicTo:
			c.CurveTo(s.P[0][0], s.P[0][1], s.P[1][0], s.P[1][1], s.P[2][0], s.P[2][1])
		case Close:
			c.ClosePath()
		}
	}
}

// Draw paints the icon into the w x h box at (x, y), fitted as
// preserveAspectRatio="xMidYMid meet" does.
func (ic *Icon) Draw(c Canvas, x, y, w, h float64, colors Colors) {
	vb := ic.ViewBox
	if vb[2] <= 0 || vb[3] <= 0 || w <= 0 || h <= 0 {
		return
	}
	s := math.Min(w/vb[2], h/vb[3])
	c.Save()
	defer c.Restore()
	c.Translate(x+(w-vb[2]*s)/2, y+(h-vb[3]*s)/2)
	c.Scale(s, s)
	c.Translate(-vb[0], -vb[1])
	for _, sh := range ic.Shapes {
		c.NewPath()
		Trace(c, sh.Segs)
		if fill, ok := colors.resolve(sh.Fill); ok {
			c.SetEvenOdd(sh.EvenOdd)
			c.SetSourceRGBA(fill[0], fill[1], fill[2], fill[3]*sh.Opacity*sh.FillOpacity)
			c.FillPreserve()
		}
		if stroke, ok := colors.resolve(sh.Stroke); ok && sh.StrokeWidth > 0 {
			c.SetSourceRGBA(stroke[0], stroke[1], stroke[2], stroke[3]*sh.Opacity)
			c.SetLineWidth(sh.StrokeWidth)
			c.SetLineStyle(sh.LineCap, sh.LineJoin)
			c.Stroke()
		}
		c.NewPath()
	}
}
