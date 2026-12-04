package uitree

import (
	"encoding/json"
	"testing"

	"github.com/pangeavpn/pangeavpn-desktop/daemon/desktopcore/ui/dom"
)

func patch(t *testing.T, raw string) dom.Patch {
	t.Helper()
	var p dom.Patch
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

const snapshot = `{"rev":3,"root":1,"nodes":[
 {"nid":1,"key":"","tag":"html","attrs":{"data-theme":"dark"},"style":{"--accent-rgb":"195 86 43"},"children":[2]},
 {"nid":2,"key":"/body:0","tag":"body","attrs":{"data-state":"CONNECTED"},"children":[3,6]},
 {"nid":3,"key":"#hero","tag":"h2","id":"hero","classes":["hero-headline"],"children":[4,5]},
 {"nid":4,"key":"#hero/#text:0","tag":"#text","text":"The world is "},
 {"nid":5,"key":"#hero/strong:0","tag":"strong","children":[7]},
 {"nid":7,"key":"#hero/strong:0/#text:0","tag":"#text","text":"whole"},
 {"nid":6,"key":"#box","tag":"div","id":"box","hidden":true,"children":[8,9]},
 {"nid":8,"key":"#in","tag":"input","id":"in","value":"abc","disabled":true},
 {"nid":9,"key":"#flag","tag":"svg","ns":"svg","id":"flag","attrs":{"viewBox":"0 0 30 21"},"svg":"<rect width=\"30\" height=\"21\"/>"}
]}`

func TestSnapshotBuildsTheTree(t *testing.T) {
	d := New()
	ch := d.Apply(patch(t, snapshot), true)
	if !ch.Replaced || len(ch.Nodes) != 9 || d.Rev() != 3 {
		t.Fatalf("change %+v rev %d", ch, d.Rev())
	}
	if d.Root().Attr("data-theme") != "dark" || d.Root().CSS("--accent-rgb") != "195 86 43" {
		t.Fatal("html attributes")
	}
	if d.Body() == nil || d.Body().Attr("data-state") != "CONNECTED" {
		t.Fatal("body")
	}
	hero := d.Get("hero")
	if hero == nil || !hero.Has("hero-headline") || hero.TextContent() != "The world is whole" {
		t.Fatalf("hero %+v", hero)
	}
	if hero.Parent() != d.Body() || len(hero.Elements()) != 1 || hero.FindTag("strong").TextContent() != "whole" {
		t.Fatal("hero relations")
	}
	in := d.Get("in")
	if !in.Disabled || in.ValueOr("") != "abc" || !in.HiddenInTree() || hero.HiddenInTree() {
		t.Fatalf("input %+v", in)
	}
	if got := d.Get("flag").SVGMarkup(); got != `<svg viewBox="0 0 30 21"><rect width="30" height="21"/></svg>` {
		t.Fatalf("svg markup %q", got)
	}
}

func TestPatchesReplaceNodesAndDropRemoved(t *testing.T) {
	d := New()
	d.Apply(patch(t, snapshot), true)
	p := patch(t, `{"rev":4,"root":1,"nodes":[
	 {"nid":6,"key":"#box2","tag":"div","id":"box2","children":[8]}
	],"removed":[9],"requests":[{"kind":"focus","nid":8,"key":"#in"}]}`)
	if d.Stale(p) || d.Gap(p) {
		t.Fatal("rev 4 after 3 is neither stale nor a gap")
	}
	ch := d.Apply(p, false)
	if ch.Replaced || len(ch.Nodes) != 1 || len(ch.Removed) != 1 || len(ch.Requests) != 1 || ch.Requests[0].Kind != "focus" {
		t.Fatalf("change %+v", ch)
	}
	if d.Get("box") != nil || d.Get("box2") == nil || d.Get("flag") != nil || d.ByNID(9) != nil {
		t.Fatal("ids not updated")
	}
	if d.Get("in").HiddenInTree() {
		t.Fatal("box2 is not hidden")
	}
	if !d.Stale(patch(t, `{"rev":4}`)) || !d.Gap(patch(t, `{"rev":6}`)) {
		t.Fatal("stale/gap")
	}
}

func TestAnIdMovingToAnotherNodeFollowsIt(t *testing.T) {
	d := New()
	d.Apply(patch(t, snapshot), true)
	// A new node takes the id, then the old holder is removed: the id stays
	// with the new node.
	d.Apply(patch(t, `{"rev":4,"root":1,"nodes":[{"nid":20,"key":"#hero","tag":"h2","id":"hero"},
	 {"nid":2,"key":"/body:0","tag":"body","children":[20,6]}],"removed":[3,4,5,7]}`), false)
	if h := d.Get("hero"); h == nil || h.NID != 20 {
		t.Fatalf("hero %+v", h)
	}
}

func TestCollapseSpace(t *testing.T) {
	if got := CollapseSpace("\n   Sign   in \t"); got != "Sign in" {
		t.Fatalf("%q", got)
	}
}
