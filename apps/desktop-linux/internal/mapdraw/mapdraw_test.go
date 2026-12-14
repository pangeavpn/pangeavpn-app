package mapdraw

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/pangeavpn/pangeavpn-desktop/apps/desktop-linux/internal/uisession"
	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore"
)

func realMap(t *testing.T) Map {
	t.Helper()
	core := desktopcore.New(desktopcore.Options{DaemonURL: "http://127.0.0.1:1", UserData: t.TempDir()})
	defer core.Close()
	var raw json.RawMessage
	if err := uisession.Call(core, "view.driftMap", nil, &raw); err != nil {
		t.Fatal(err)
	}
	var m Map
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

var palette = Palette{
	Accent:    RGBA{0.76, 0.34, 0.17, 1},
	TextMuted: RGBA{0.52, 0.52, 0.49, 1},
	Success:   RGBA{0.06, 0.73, 0.51, 1},
	Danger:    RGBA{0.96, 0.25, 0.37, 1},
	Warning:   RGBA{0.96, 0.62, 0.04, 1},
}

func TestMapDecodes(t *testing.T) {
	m := realMap(t)
	if m.ViewBox != 800 || len(m.Fragments) != 3 || m.Orbit.R == 0 || m.Style.OrbitPeriodMs == 0 {
		t.Fatalf("map: viewBox %v, %d fragments, orbit %+v, style %+v", m.ViewBox, len(m.Fragments), m.Orbit, m.Style)
	}
	if len(m.GraticuleCircles) == 0 || len(m.GraticuleLines) == 0 || len(m.Fragments[0].Stipple) == 0 {
		t.Fatal("graticule or stipple missing")
	}
	if m.Fragments[0].Drift.DX == 0 && m.Fragments[0].Drift.DY == 0 {
		t.Fatal("drift missing")
	}
}

func TestBezier(t *testing.T) {
	for _, e := range []Bezier{driftEase, cssEase, loginEase} {
		if e.At(0) != 0 || e.At(1) != 1 {
			t.Errorf("%v: ends %v %v", e, e.At(0), e.At(1))
		}
		prev := 0.0
		for i := 1; i <= 100; i++ {
			v := e.At(float64(i) / 100)
			if v < prev-1e-9 {
				t.Errorf("%v not monotonic at %d", e, i)
			}
			prev = v
		}
	}
	// linear is the identity; the symmetric login ease is 0.5 at 0.5.
	if v := (Bezier{0, 0, 1, 1}).At(0.3); math.Abs(v-0.3) > 1e-6 {
		t.Errorf("linear(0.3) = %v", v)
	}
	if v := loginEase.At(0.5); math.Abs(v-0.5) > 1e-6 {
		t.Errorf("login(0.5) = %v", v)
	}
	// "ease" at 0.5 is about 0.8024 (Chromium's table).
	if v := cssEase.At(0.5); math.Abs(v-0.8024) > 0.001 {
		t.Errorf("ease(0.5) = %v", v)
	}
}

func TestStateTransitions(t *testing.T) {
	t0 := time.Unix(1000, 0)
	p, err := New(realMap(t), palette, false, t0)
	if err != nil {
		t.Fatal(err)
	}
	p.SetState("DISCONNECTED", false, t0)
	if p.DriftAt(t0) != 0 {
		t.Fatalf("drift jumps: %v", p.DriftAt(t0))
	}
	if d := p.DriftAt(t0.Add(700 * time.Millisecond)); d <= 0.5 || d >= 1 {
		t.Fatalf("mid-transition drift %v", d)
	}
	end := t0.Add(1400 * time.Millisecond)
	if p.DriftAt(end) != 1 || p.Transitioning(end) {
		t.Fatalf("end drift %v", p.DriftAt(end))
	}
	if c, o := p.Ink(end); c != palette.TextMuted || o != 0.5 {
		t.Fatalf("disconnected ink %v %v", c, o)
	}
	// A change mid-flight starts from where the plates are.
	mid := end.Add(time.Second)
	p.SetState("CONNECTING", false, mid)
	if p.DriftAt(mid) != 1 || p.DriftAt(mid.Add(2*time.Second)) != 0.12 {
		t.Fatal("connecting drift")
	}
	p.SetState("CONNECTING", true, mid.Add(2*time.Second))
	if c, o := p.Ink(mid.Add(3 * time.Second)); c != palette.Warning || o != 0.55 {
		t.Fatalf("offline ink %v %v", c, o)
	}
	p.SetState("CONNECTED", false, mid.Add(3*time.Second))
	if c, o := p.Ink(mid.Add(5 * time.Second)); c != palette.Success || o != 1 || p.DriftAt(mid.Add(5*time.Second)) != 0 {
		t.Fatalf("connected %v %v", c, o)
	}
	p.SetPalette(Palette{Success: RGBA{1, 0, 0, 1}})
	if c, _ := p.Ink(mid.Add(5 * time.Second)); c.R != 1 {
		t.Fatal("palette change does not jump")
	}
}

func TestLoginBreathes(t *testing.T) {
	t0 := time.Unix(1000, 0)
	p, err := New(realMap(t), palette, true, t0)
	if err != nil {
		t.Fatal(err)
	}
	if d := p.DriftAt(t0); math.Abs(d-0.55) > 1e-9 {
		t.Fatalf("start %v", d)
	}
	if d := p.DriftAt(t0.Add(9 * time.Second)); math.Abs(d-0.08) > 1e-9 {
		t.Fatalf("turn %v", d)
	}
	if d := p.DriftAt(t0.Add(18 * time.Second)); math.Abs(d-0.55) > 1e-9 {
		t.Fatalf("back %v", d)
	}
	if c, o := p.Ink(t0); c != palette.Accent || o != 1 {
		t.Fatalf("login ink %v %v", c, o)
	}
}

type recorder struct {
	depth, groups, maxGroups int
	fills, strokes           int
	rotations                []float64
	dashes                   int
	lastAlpha                []float64
}

func (r *recorder) Save()                            { r.depth++ }
func (r *recorder) Restore()                         { r.depth-- }
func (r *recorder) Translate(x, y float64)           {}
func (r *recorder) Scale(x, y float64)               {}
func (r *recorder) NewPath()                         {}
func (r *recorder) MoveTo(x, y float64)              {}
func (r *recorder) LineTo(x, y float64)              {}
func (r *recorder) CurveTo(a, b, c, d, e, f float64) {}
func (r *recorder) ClosePath()                       {}
func (r *recorder) SetSourceRGBA(_, _, _, a float64) { r.lastAlpha = append(r.lastAlpha, a) }
func (r *recorder) SetLineWidth(w float64)           {}
func (r *recorder) SetLineStyle(cap, join string)    {}
func (r *recorder) SetEvenOdd(bool)                  {}
func (r *recorder) FillPreserve()                    { r.fills++ }
func (r *recorder) Fill()                            { r.fills++ }
func (r *recorder) Stroke()                          { r.strokes++ }
func (r *recorder) NewSubPath()                      {}
func (r *recorder) Rotate(rad float64)               { r.rotations = append(r.rotations, rad) }
func (r *recorder) SetDash(d []float64, off float64) { r.dashes++ }
func (r *recorder) PushGroup()                       { r.groups++; r.maxGroups = max(r.maxGroups, r.groups) }
func (r *recorder) PopGroup(alpha float64)           { r.groups-- }

func TestDrawBalances(t *testing.T) {
	t0 := time.Unix(1000, 0)
	m := realMap(t)
	p, err := New(m, palette, false, t0)
	if err != nil {
		t.Fatal(err)
	}
	p.SetState("DISCONNECTED", false, t0)
	var r recorder
	p.Draw(&r, -44, 60, 336, t0.Add(30*time.Second))
	if r.depth != 0 || r.groups != 0 || r.maxGroups != 2 {
		t.Fatalf("unbalanced: depth %d groups %d max %d", r.depth, r.groups, r.maxGroups)
	}
	wantStrokes := len(m.GraticuleCircles) + len(m.GraticuleEllipses) + len(m.GraticuleLines) + 1 + len(m.RoseLines) + 1
	for _, f := range m.Fragments {
		wantStrokes++
		if f.Ridge != "" {
			wantStrokes++
		}
	}
	if r.strokes != wantStrokes {
		t.Fatalf("strokes %d, want %d", r.strokes, wantStrokes)
	}
	// The orbit is a third of the way round 30s into a 90s period, and each
	// plate rotates by its full drift.
	if a := r.rotations[0]; math.Abs(a-2*math.Pi*30000/float64(m.Style.OrbitPeriodMs)) > 1e-9 {
		t.Fatalf("orbit angle %v", a)
	}
	if a := r.rotations[1]; math.Abs(a-m.Fragments[0].Drift.DR*math.Pi/180) > 1e-9 {
		t.Fatalf("plate rotation %v", a)
	}
}

// tracer records what reaches the canvas in its own pixels: each fill,
// stroke and group, with the path's points under the transform then in
// force and the colour, so two ways of drawing compare by what they draw.
type tracer struct {
	m     [6]float64 // cairo's xx, yx, xy, yy, x0, y0
	saved [][6]float64
	path  [][2]float64
	rgba  [4]float64
	width float64
	dash  int
	ops   []string
	pts   [][2]float64
}

func newTracer() *tracer { return &tracer{m: [6]float64{1, 0, 0, 1, 0, 0}} }

func (t *tracer) to(x, y float64) [2]float64 {
	m := t.m
	return [2]float64{m[0]*x + m[2]*y + m[4], m[1]*x + m[3]*y + m[5]}
}

func (t *tracer) Save()    { t.saved = append(t.saved, t.m) }
func (t *tracer) Restore() { t.m, t.saved = t.saved[len(t.saved)-1], t.saved[:len(t.saved)-1] }
func (t *tracer) Translate(x, y float64) {
	t.m[4], t.m[5] = t.m[0]*x+t.m[2]*y+t.m[4], t.m[1]*x+t.m[3]*y+t.m[5]
}
func (t *tracer) Scale(x, y float64) {
	t.m[0], t.m[1], t.m[2], t.m[3] = t.m[0]*x, t.m[1]*x, t.m[2]*y, t.m[3]*y
}
func (t *tracer) Rotate(r float64) {
	sin, cos := math.Sincos(r)
	m := t.m
	t.m[0], t.m[1] = m[0]*cos+m[2]*sin, m[1]*cos+m[3]*sin
	t.m[2], t.m[3] = m[2]*cos-m[0]*sin, m[3]*cos-m[1]*sin
}
func (t *tracer) NewPath()            { t.path = nil }
func (t *tracer) NewSubPath()         {}
func (t *tracer) MoveTo(x, y float64) { t.path = append(t.path, t.to(x, y)) }
func (t *tracer) LineTo(x, y float64) { t.path = append(t.path, t.to(x, y)) }

// CurveTo records points along the curve, not its control points, which
// lie off it (a circle's, outside it).
func (t *tracer) CurveTo(a, b, c, d, e, f float64) {
	p1, p2, p3 := t.to(a, b), t.to(c, d), t.to(e, f)
	p0 := p1
	if n := len(t.path); n > 0 {
		p0 = t.path[n-1]
	}
	for i := 1; i <= 16; i++ {
		u := float64(i) / 16
		v := 1 - u
		var q [2]float64
		for j := range q {
			q[j] = v*v*v*p0[j] + 3*v*v*u*p1[j] + 3*v*u*u*p2[j] + u*u*u*p3[j]
		}
		t.path = append(t.path, q)
	}
}

func (t *tracer) ClosePath()                       {}
func (t *tracer) SetSourceRGBA(r, g, b, a float64) { t.rgba = [4]float64{r, g, b, a} }
func (t *tracer) SetLineWidth(w float64)           { t.width = w * math.Hypot(t.m[0], t.m[1]) }
func (t *tracer) SetLineStyle(cap, join string)    {}
func (t *tracer) SetEvenOdd(bool)                  {}
func (t *tracer) SetDash(d []float64, off float64) { t.dash = len(d) }
func (t *tracer) PushGroup()                       { t.ops = append(t.ops, "push") }
func (t *tracer) PopGroup(alpha float64)           { t.ops = append(t.ops, fmt.Sprintf("pop %.6f", alpha)) }
func (t *tracer) Fill()                            { t.paint("fill"); t.path = nil }
func (t *tracer) FillPreserve()                    { t.paint("fill") }
func (t *tracer) Stroke()                          { t.paint(fmt.Sprintf("stroke %.6f dash %d", t.width, t.dash)); t.path = nil }
func (t *tracer) paint(op string) {
	t.ops = append(t.ops, fmt.Sprintf("%s %.6f %.6f", op, t.rgba, t.path))
	t.pts = append(t.pts, t.path...)
}

// The map drawn a layer at a time, in a group at the map's opacity, is
// the map drawn whole, in every state, with the orbit anywhere in its turn.
func TestLayersMakeTheMap(t *testing.T) {
	m := realMap(t)
	t0 := time.Unix(1000, 0)
	for _, state := range []string{"CONNECTED", "CONNECTING", "DISCONNECTED", "ERROR"} {
		p, err := New(m, palette, false, t0)
		if err != nil {
			t.Fatal(err)
		}
		p.SetState(state, false, t0.Add(-time.Hour))
		for _, at := range []time.Duration{0, 17 * time.Second, 61 * time.Second} {
			now := t0.Add(at)
			whole := newTracer()
			p.Draw(whole, -44, 61.5, 336, now)
			parts := newTracer()
			_, opacity := p.Ink(now)
			parts.PushGroup()
			for _, l := range []Layers{Graticule, Orbit, Plates} {
				p.DrawLayers(parts, -44, 61.5, 336, now, l)
			}
			parts.PopGroup(opacity)
			if len(whole.ops) < 10 || !slices.Equal(whole.ops, parts.ops) {
				t.Fatalf("%s at %v: layers drew %d ops, the whole map %d", state, at, len(parts.ops), len(whole.ops))
			}
		}
	}
}

// Bounds holds every point each layer draws, the drifted plates too, and
// is not much bigger than the map.
func TestBoundsHoldTheDrawing(t *testing.T) {
	m := realMap(t)
	t0 := time.Unix(1000, 0)
	const x, y, size = -44.0, 61.5, 336.0
	for _, state := range []string{"CONNECTED", "CONNECTING", "DISCONNECTED"} {
		p, err := New(m, palette, false, t0)
		if err != nil {
			t.Fatal(err)
		}
		p.SetState(state, false, t0.Add(-time.Hour))
		for _, l := range []Layers{Graticule, Orbit, Plates, AllLayers} {
			now := t0.Add(23 * time.Second)
			tr := newTracer()
			p.DrawLayers(tr, x, y, size, now, l)
			x0, y0, x1, y1 := p.Bounds(x, y, size, now, l)
			if len(tr.pts) == 0 {
				t.Fatalf("%s layers %b drew nothing", state, l)
			}
			for _, pt := range tr.pts {
				if pt[0] < x0-1e-9 || pt[0] > x1+1e-9 || pt[1] < y0-1e-9 || pt[1] > y1+1e-9 {
					t.Fatalf("%s layers %b: %v outside %v,%v %v,%v", state, l, pt, x0, y0, x1, y1)
				}
			}
			if x1-x0 > 1.5*size || y1-y0 > 1.5*size {
				t.Fatalf("%s layers %b: bounds %vx%v for a %v map", state, l, x1-x0, y1-y0, size)
			}
		}
	}
}

// A map rests between transitions; the sign-in map never does. Each state
// rests its own way.
func TestResting(t *testing.T) {
	m := realMap(t)
	t0 := time.Unix(1000, 0)
	p, err := New(m, palette, false, t0)
	if err != nil {
		t.Fatal(err)
	}
	p.SetState("CONNECTED", false, t0.Add(-time.Hour))
	connected, ok := p.Resting(t0)
	if !ok {
		t.Fatal("a settled map is not resting")
	}
	p.SetState("DISCONNECTED", false, t0)
	if _, ok := p.Resting(t0.Add(100 * time.Millisecond)); ok {
		t.Fatal("resting mid-transition")
	}
	disconnected, ok := p.Resting(t0.Add(10 * time.Second))
	if !ok || disconnected == connected {
		t.Fatalf("after the transition: %v %v (connected %v)", disconnected, ok, connected)
	}
	if again, _ := p.Resting(t0.Add(20 * time.Second)); again != disconnected {
		t.Fatalf("rest moved: %v then %v", disconnected, again)
	}
	login, err := New(m, palette, true, t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := login.Resting(t0.Add(time.Hour)); ok {
		t.Fatal("the sign-in map rests")
	}
}
