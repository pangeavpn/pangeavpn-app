package driftmap

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"
)

// testdata/paths.json is the TS module's own output: driftMap.ts with
//
//	console.log(JSON.stringify({north: NORTH_PATH, southWest: SOUTH_WEST_PATH, southEast: SOUTH_EAST_PATH}, null, 1))
//
// appended, run with `node --experimental-strip-types`. Regenerate it the
// same way if the TS geometry ever changes.
func TestPathsMatchTheRenderer(t *testing.T) {
	raw, err := os.ReadFile("testdata/paths.json")
	if err != nil {
		t.Fatal(err)
	}
	var want struct{ North, SouthWest, SouthEast string }
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	north, southWest, southEast := Paths()
	for _, c := range []struct{ name, got, want string }{
		{"north", north, want.North},
		{"southWest", southWest, want.SouthWest},
		{"southEast", southEast, want.SouthEast},
	} {
		if c.got != c.want {
			t.Errorf("%s path differs from driftMap.ts\n got: %.120s...\nwant: %.120s...", c.name, c.got, c.want)
		}
	}
}

func TestMulberry32MatchesJS(t *testing.T) {
	r := mulberry32(11)
	want := []string{"0.5115870486479253", "0.5299464082345366", "0.6081185641232878"}
	for i, w := range want {
		if got := strconv.FormatFloat(r(), 'g', -1, 64); got != w {
			t.Errorf("draw %d = %s, want %s", i, got, w)
		}
	}
}

// Values from Number#toFixed(1) in Node.
func TestToFixed1MatchesJS(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{0.25, "0.3"}, {0.35, "0.3"}, {1.45, "1.4"}, {2.05, "2.0"}, {0.05, "0.1"},
		{-0.04, "-0.0"}, {-0.25, "-0.3"}, {9.95, "9.9"}, {99.96, "100.0"}, {123.449999, "123.4"},
		{205, "205.0"},
	} {
		if got := toFixed1(c.in); got != c.want {
			t.Errorf("toFixed1(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestJSHypot(t *testing.T) {
	for _, c := range []struct {
		a, b float64
		want string
	}{
		{3, 4, "5"}, {1e-300, 1e-300, "1.4142135623730952e-300"}, {5, 12, "13"}, {0.1, 0.2, "0.223606797749979"},
	} {
		if got := strconv.FormatFloat(jsHypot(c.a, c.b), 'g', -1, 64); got != c.want {
			t.Errorf("jsHypot(%v, %v) = %s, want %s", c.a, c.b, got, c.want)
		}
	}
}

func TestBuildCarriesEveryFragment(t *testing.T) {
	m := Build()
	if len(m.Fragments) != 3 || m.Fragments[0].ID != "north" || m.Fragments[2].Ridge != "" {
		t.Fatalf("fragments = %+v", m.Fragments)
	}
	if _, err := json.Marshal(m); err != nil {
		t.Fatal(err)
	}
}
