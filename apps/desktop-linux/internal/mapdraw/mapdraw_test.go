package mapdraw

import (
	"encoding/json"
	"math"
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
