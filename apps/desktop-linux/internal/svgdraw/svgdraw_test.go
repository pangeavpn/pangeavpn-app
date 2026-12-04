package svgdraw

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

func segString(segs []Seg) string {
	parts := make([]string, len(segs))
	for i, s := range segs {
		parts[i] = s.String()
	}
	return strings.Join(parts, " ")
}

func TestPathCommands(t *testing.T) {
	for _, tc := range []struct{ d, want string }{
		{"M 285 165 L 370 120 L 470 105 Z", "M285,165 L370,120 L470,105 Z"},
		{"M1 2 3 4 5 6", "M1,2 L3,4 L5,6"},
		{"m1 1 2 0 0 2z", "M1,1 L3,1 L3,3 Z"},
		{"M2 2h3v4H1V0", "M2,2 L5,2 L5,6 L1,6 L1,0"},
		{"M0 0c1 1 2 2 3 3s4 4 5 5", "M0,0 C1,1 2,2 3,3 C4,4 7,7 8,8"},
		{"M0 0Q3 3 6 0", "M0,0 C2,2 4,2 6,0"},
		{"M1-2.5.5.5", "M1,-2.5 L0.5,0.5"},
		{"M0 0 1e1 0", "M0,0 L10,0"},
		// After Z the pen is back at the subpath start, and a drawing command starts a new subpath there.
		{"M5 5 L6 6 Z L7 7", "M5,5 L6,6 Z M5,5 L7,7"},
	} {
		segs, err := ParsePath(tc.d)
		if err != nil {
			t.Errorf("%q: %v", tc.d, err)
			continue
		}
		if got := segString(segs); got != tc.want {
			t.Errorf("%q\n got %s\nwant %s", tc.d, got, tc.want)
		}
	}
}

func TestPackedArcFlagsAndArcGeometry(t *testing.T) {
	// A half circle of radius 5 from (0,0) to (10,0), sweeping clockwise (y down): through (5,-5).
	segs, err := ParsePath("M0 0a5 5 0 0110 0")
	if err != nil {
		t.Fatal(err)
	}
	if len(segs) != 3 || segs[0].Op != MoveTo || segs[1].Op != CubicTo || segs[2].Op != CubicTo {
		t.Fatalf("segments %s", segString(segs))
	}
	mid := segs[1].P[2]
	if math.Abs(mid[0]-5) > 1e-9 || math.Abs(mid[1]+5) > 1e-9 {
		t.Fatalf("arc midpoint %v", mid)
	}
	end := segs[2].P[2]
	if end != [2]float64{10, 0} {
		t.Fatalf("arc end %v", end)
	}
}

func TestMalformedPathKeepsWhatParsed(t *testing.T) {
	segs, err := ParsePath("M0 0 L5 5 L x")
	if err == nil || segString(segs) != "M0,0 L5,5" {
		t.Fatalf("%s %v", segString(segs), err)
	}
}

// rec is a Canvas that records what is drawn.
type rec struct{ ops []string }

func (r *rec) add(f string, a ...any)           { r.ops = append(r.ops, fmt.Sprintf(f, a...)) }
func (r *rec) Save()                            { r.add("save") }
func (r *rec) Restore()                         { r.add("restore") }
func (r *rec) Translate(x, y float64)           { r.add("translate %g %g", x, y) }
func (r *rec) Scale(x, y float64)               { r.add("scale %g %g", x, y) }
func (r *rec) NewPath()                         {}
func (r *rec) NewSubPath()                      {}
func (r *rec) MoveTo(x, y float64)              { r.add("M %g %g", x, y) }
func (r *rec) LineTo(x, y float64)              { r.add("L %g %g", x, y) }
func (r *rec) CurveTo(a, b, c, d, e, f float64) { r.add("C") }
func (r *rec) ClosePath()                       { r.add("Z") }
func (r *rec) SetSourceRGBA(cr, cg, cb, ca float64) {
	r.add("rgba %.3g %.3g %.3g %.3g", cr, cg, cb, ca)
}
func (r *rec) SetLineWidth(w float64)        { r.add("width %g", w) }
func (r *rec) SetLineStyle(cap, join string) { r.add("line %s %s", cap, join) }
func (r *rec) SetEvenOdd(bool)               {}
func (r *rec) FillPreserve()                 { r.add("fill") }
func (r *rec) Stroke()                       { r.add("stroke") }

func TestIconInheritsPresentationAttributes(t *testing.T) {
	icon, err := Parse(`<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M4 4L20 20"/><circle cx="12" cy="12" r="3" fill="#fff" stroke="none"/></svg>`)
	if err != nil {
		t.Fatal(err)
	}
	if len(icon.Shapes) != 2 || !icon.Shapes[0].Fill.None || !icon.Shapes[0].Stroke.Current || icon.Shapes[0].StrokeWidth != 1.8 {
		t.Fatalf("shapes %+v", icon.Shapes)
	}
	r := &rec{}
	icon.Draw(r, 0, 0, 48, 24, Colors{Current: [4]float64{1, 0, 0, 1}})
	got := strings.Join(r.ops, "; ")
	want := "save; translate 12 0; scale 1 1; translate -0 -0; M 4 4; L 20 20; rgba 1 0 0 1; width 1.8; line round miter; stroke; " +
		"M 15 12; C; C; C; C; Z; rgba 1 1 1 1; fill; restore"
	if got != want {
		t.Fatalf("ops\n got %s\nwant %s", got, want)
	}
}

func TestGroupsTransformAndVars(t *testing.T) {
	icon, err := Parse(`<svg viewBox="0 0 30 21"><g fill="none" stroke="var(--text-muted)" stroke-width="1.1" transform="translate(15 10.5)"><rect x="-1" y="-1" width="2" height="2"/></g></svg>`)
	if err != nil {
		t.Fatal(err)
	}
	sh := icon.Shapes[0]
	if sh.Stroke.Var != "--text-muted" || sh.Segs[0].P[0] != [2]float64{14, 9.5} {
		t.Fatalf("shape %+v", sh)
	}
	muted := [4]float64{0.5, 0.5, 0.5, 1}
	r := &rec{}
	icon.Draw(r, 0, 0, 30, 21, Colors{Var: func(n string) ([4]float64, bool) { return muted, n == "--text-muted" }})
	if !strings.Contains(strings.Join(r.ops, ";"), "rgba 0.5 0.5 0.5 1") {
		t.Fatalf("var colour not used: %v", r.ops)
	}
	m := parseTransform("rotate(90 12 12)")
	if x, y := m.apply(12, 0); math.Abs(x-24) > 1e-9 || math.Abs(y-12) > 1e-9 {
		t.Fatalf("rotate about a point: %g %g", x, y)
	}
}

func TestPaints(t *testing.T) {
	if p := ParsePaint("#21468B"); math.Abs(p.R-0x21/255.0) > 1e-9 || p.A != 1 {
		t.Fatalf("%+v", p)
	}
	if p := ParsePaint("rgb(255 255 255 / 0.5)"); p.R != 1 || p.A != 0.5 {
		t.Fatalf("%+v", p)
	}
	if p := ParsePaint("none"); !p.None {
		t.Fatal("none")
	}
}

// Every icon and flag in the vector catalogue parses, with every path
// fully understood.
func TestTheCatalogueParses(t *testing.T) {
	raw, err := os.ReadFile("../../../../daemon/internal/clientkit/vectors/vectors.json")
	if err != nil {
		t.Skip("vector catalogue not found:", err)
	}
	var set struct {
		Icons map[string]string `json:"icons"`
		Flags struct {
			ViewBox string            `json:"viewBox"`
			Marks   map[string]string `json:"marks"`
			Globe   string            `json:"globe"`
		} `json:"flags"`
	}
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"globe": `<svg viewBox="` + set.Flags.ViewBox + `">` + set.Flags.Globe + `</svg>`}
	for k, v := range set.Icons {
		all["icon "+k] = v
	}
	for k, v := range set.Flags.Marks {
		all["flag "+k] = `<svg viewBox="` + set.Flags.ViewBox + `">` + v + `</svg>`
	}
	for name, markup := range all {
		icon, err := Parse(markup)
		if err != nil || len(icon.Shapes) == 0 {
			t.Errorf("%s: %v (%d shapes)", name, err, len(icon.Shapes))
		}
		for _, frag := range strings.Split(markup, ` d="`)[1:] {
			d := frag[:strings.IndexByte(frag, '"')]
			if _, err := ParsePath(d); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}
